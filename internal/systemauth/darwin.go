//go:build darwin

package systemauth

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	_ "embed"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"github.com/ebitengine/purego"
)

//go:embed native-hashes.json
var hashes []byte

// Signing identifiers of release-signed native components. They must match
// nativeComponents in tools/internal/tasks/build.go.
const (
	helperIdentifier   = "dev.quincy.sshworkbench.biometric-helper"
	embeddedIdentifier = "dev.quincy.sshworkbench.auth"
	identityIdentifier = "dev.quincy.sshworkbench.identity-agent"
)

const (
	maxNativeSize  = 64 << 20
	maxHelperReply = 65536
)

var helperComponent = nativeComponent{
	hashKey: "darwin/" + runtime.GOARCH, identifier: helperIdentifier, file: "biometric-helper",
	unbuilt: "请先构建本机系统认证组件", mismatch: "本机认证组件缺失或校验不匹配",
}

type macBackend struct{ touchID atomic.Bool }

func newBackend(window uintptr) Backend { return &macBackend{} }
func (b *macBackend) Name() string {
	if b.touchID.Load() {
		return "Touch ID"
	}
	return "系统验证"
}

type nativeReply struct {
	Supported bool   `json:"supported"`
	TouchID   bool   `json:"touchID"`
	Blob      []byte `json:"blob"`
	Key       []byte `json:"key"`
	Error     string `json:"error"`
}

// boundedOutput keeps at most cap(data) bytes of a helper's reply in a single
// allocation, so wiping it clears every copy, and drains the rest so the
// helper never blocks on a full pipe.
type boundedOutput struct {
	data     []byte
	overflow bool
}

func newBoundedOutput(limit int) *boundedOutput { return &boundedOutput{data: make([]byte, 0, limit)} }
func (o *boundedOutput) Write(p []byte) (int, error) {
	n := min(len(p), cap(o.data)-len(o.data))
	o.data = append(o.data, p[:n]...)
	if n < len(p) {
		o.overflow = true
	}
	return len(p), nil
}

// ReadFrom lets os/exec copy the pipe straight into data. Without it io.Copy
// stages the reply, which carries the unlock key, in a 32 KiB buffer nobody
// wipes.
func (o *boundedOutput) ReadFrom(r io.Reader) (int64, error) {
	var total int64
	var drain [512]byte
	defer wipe(drain[:])
	for {
		target := o.data[len(o.data):cap(o.data)]
		if len(target) == 0 {
			target = drain[:]
		}
		n, err := r.Read(target)
		total += int64(n)
		if len(o.data) < cap(o.data) {
			o.data = o.data[:len(o.data)+n]
		} else if n > 0 {
			o.overflow = true
		}
		if err == io.EOF {
			return total, nil
		}
		if err != nil {
			return total, err
		}
	}
}
func (o *boundedOutput) wipe() { wipe(o.data[:cap(o.data)]) }

func (*macBackend) call(ctx context.Context, action string, key, blob []byte, reason string) (reply nativeReply, err error) {
	exe, e := os.Executable()
	if e != nil {
		return reply, e
	}
	helper, e := locateNative(exe, hashes, helperComponent)
	if e != nil {
		return reply, e
	}
	input, e := json.Marshal(map[string]any{"action": action, "key": key, "blob": blob, "reason": reason})
	if e != nil {
		return reply, e
	}
	defer wipe(input)
	cmd := exec.CommandContext(ctx, helper.path)
	stdin, e := cmd.StdinPipe()
	if e != nil {
		return reply, e
	}
	output := newBoundedOutput(maxHelperReply + 1)
	defer output.wipe()
	cmd.Stdout = output
	if e = cmd.Start(); e != nil {
		return reply, e
	}
	// The secret goes only to the process the kernel actually started, checked
	// against the signature accepted above; a file swapped in between fails.
	if e = checkProcess(cmd.Process.Pid, helper.requirement); e != nil {
		_ = stdin.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return reply, fmt.Errorf("本机认证组件签名与校验结果不一致: %w", e)
	}
	_, writeErr := stdin.Write(input)
	_ = stdin.Close()
	e = cmd.Wait()
	if e == nil {
		e = writeErr
	}
	defer func() {
		if err != nil {
			wipe(reply.Key)
			reply.Key = nil
		}
	}()
	if output.overflow || len(output.data) > maxHelperReply {
		return reply, errors.New("认证组件响应过大")
	}
	if json.Unmarshal(output.data, &reply) != nil {
		return reply, fmt.Errorf("认证组件未正常响应: %w", e)
	}
	if reply.Error != "" {
		return reply, errors.New(reply.Error)
	}
	if e != nil {
		return reply, e
	}
	return reply, nil
}
func (b *macBackend) Probe(ctx context.Context) error {
	r, e := b.call(ctx, "probe", nil, nil, "")
	b.touchID.Store(e == nil && r.Supported && r.TouchID)
	if e == nil && !r.Supported {
		return errors.New("本机不支持系统验证")
	}
	return e
}
func (b *macBackend) Wrap(ctx context.Context, key []byte) (json.RawMessage, error) {
	r, e := b.call(ctx, "wrap", key, nil, "")
	if e != nil {
		return nil, e
	}
	wipe(r.Key)
	return json.Marshal(r.Blob)
}
func (b *macBackend) Unwrap(ctx context.Context, raw json.RawMessage, reason string) ([]byte, error) {
	var blob []byte
	if e := json.Unmarshal(raw, &blob); e != nil {
		return nil, e
	}
	r, e := b.call(ctx, "unwrap", nil, blob, reason)
	if e != nil {
		return nil, e
	}
	if len(r.Key) != 32 {
		wipe(r.Key)
		return nil, errors.New("设备密钥长度错误")
	}
	return r.Key, nil
}

// nativeComponent is a macOS component shipped beside the app. An ad-hoc
// build pins its SHA-256 in native-hashes.json. A release build re-signs it
// with the app's Developer ID, which changes its bytes, so a host signed by
// an Apple team also accepts the component when it is signed by that same
// team with its fixed identifier.
type nativeComponent struct {
	hashKey, identifier string
	file                string // the Mach-O, relative to a resource directory
	bundle              string // the bundle sealing it, if any
	unbuilt, mismatch   string
}

// nativeCode is an accepted component and what binds it to the code that
// later runs from it: the code directory hashes of the accepted signature and
// the requirement a process started from it has to satisfy.
type nativeCode struct {
	path        string
	cdhashes    [][]byte
	requirement string
}

func locateNative(executable string, manifest []byte, c nativeComponent) (nativeCode, error) {
	var expected map[string]string
	_ = json.Unmarshal(manifest, &expected)
	want, err := hex.DecodeString(expected[c.hashKey])
	pinned := err == nil && len(want) == sha256.Size
	team := hostTeam()
	if !pinned && team == "" {
		return nativeCode{}, errors.New(c.unbuilt)
	}
	base := filepath.Dir(executable)
	for _, dir := range []string{base, filepath.Join(base, "..", "Resources"), filepath.Join(base, "..")} {
		path := filepath.Join(dir, c.file)
		if pinned {
			if code, err := pinnedCode(path, want); err == nil {
				return code, nil
			}
		}
		if team != "" {
			sealed := path
			if c.bundle != "" {
				sealed = filepath.Join(dir, c.bundle)
			}
			requirement := teamRequirement(team, c.identifier)
			if cdhashes, err := checkStaticCode(sealed, requirement); err == nil {
				return nativeCode{path: path, cdhashes: cdhashes, requirement: requirement}, nil
			}
		}
	}
	return nativeCode{}, errors.New(c.mismatch)
}

// pinnedCode reads path once, without following a final symlink, and takes
// the code directory hashes from the same bytes it compared with the pin.
func pinnedCode(path string, want []byte) (nativeCode, error) {
	data, err := readNative(path)
	if err != nil {
		return nativeCode{}, err
	}
	sum := sha256.Sum256(data)
	if !bytes.Equal(sum[:], want) {
		return nativeCode{}, errors.New("native component does not match its pin")
	}
	cdhashes, err := fileCodeDirectoryHashes(data, runtime.GOARCH)
	if err != nil {
		return nativeCode{}, err
	}
	return nativeCode{path: path, cdhashes: cdhashes, requirement: cdhashRequirement(cdhashes)}, nil
}

func readNative(path string) ([]byte, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	st, err := file.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() > maxNativeSize {
		return nil, errors.New("not a native component")
	}
	data, err := io.ReadAll(io.LimitReader(file, maxNativeSize+1))
	if err != nil || len(data) > maxNativeSize {
		return nil, errors.New("native component unreadable or too large")
	}
	return data, nil
}

func (c nativeCode) matches(cdhashes [][]byte) bool {
	for _, a := range c.cdhashes {
		for _, b := range cdhashes {
			if len(a) > 0 && bytes.Equal(a, b) {
				return true
			}
		}
	}
	return false
}

// matchesImage reports whether the image dyld loaded around symbol carries
// the signature that was accepted for c, closing the gap between checking
// the file and loading it by path.
func (c nativeCode) matchesImage(symbol uintptr) error {
	api, err := loadSecurity()
	if err != nil {
		return err
	}
	var info dlInfo
	if api.dladdr(symbol, &info) == 0 || info.base == nil {
		return errors.New("loaded image not found")
	}
	loaded, err := imageCodeDirectoryHashes(info.base)
	if err != nil {
		return err
	}
	if !c.matches(loaded) {
		return errors.New("loaded image differs from the verified file")
	}
	return nil
}

func cdhashRequirement(cdhashes [][]byte) string {
	clauses := make([]string, len(cdhashes))
	for i, h := range cdhashes {
		clauses[i] = `cdhash H"` + hex.EncodeToString(h) + `"`
	}
	return strings.Join(clauses, " or ")
}

// teamRequirement is the designated requirement of code that team signed
// with an Apple-issued certificate; identifier narrows it to one component.
func teamRequirement(team, identifier string) string {
	requirement := "anchor apple generic"
	if identifier != "" {
		requirement += ` and identifier "` + identifier + `"`
	}
	return requirement + ` and certificate leaf[subject.OU] = "` + team + `"`
}

func validTeam(team string) bool {
	if len(team) != 10 {
		return false
	}
	for _, r := range team {
		if (r < 'A' || r > 'Z') && (r < '0' || r > '9') {
			return false
		}
	}
	return true
}

var host struct {
	sync.Once
	team string
}

// hostTeam is the Apple team whose certificate signed this process, or ""
// for an ad-hoc, linker or otherwise unverifiable signature.
func hostTeam() string {
	host.Do(func() { host.team = selfTeam() })
	return host.team
}

func selfTeam() string {
	api, err := loadSecurity()
	if err != nil {
		return ""
	}
	var self uintptr
	if api.copySelf(0, &self) != 0 || self == 0 {
		return ""
	}
	defer api.release(self)
	info, err := api.signingInformation(self)
	if err != nil {
		return ""
	}
	team := api.stringValue(info, api.teamKey)
	api.release(info)
	if !validTeam(team) {
		return ""
	}
	requirement, err := api.requirement(teamRequirement(team, ""))
	if err != nil {
		return ""
	}
	defer api.release(requirement)
	if api.checkCode(self, 0, requirement) != 0 {
		return ""
	}
	return team
}

// checkStaticCode validates the signature of the file or bundle at path
// against requirement and returns its code directory hashes.
func checkStaticCode(path, requirement string) ([][]byte, error) {
	api, err := loadSecurity()
	if err != nil {
		return nil, err
	}
	directory := uint8(0)
	if strings.HasSuffix(path, ".app") {
		directory = 1
	}
	url := api.createURL(0, path, len(path), directory)
	if url == 0 {
		return nil, errors.New("invalid code path")
	}
	defer api.release(url)
	var code uintptr
	if status := api.staticCode(url, 0, &code); status != 0 || code == 0 {
		return nil, fmt.Errorf("unsigned or unreadable code (%d)", status)
	}
	defer api.release(code)
	compiled, err := api.requirement(requirement)
	if err != nil {
		return nil, err
	}
	defer api.release(compiled)
	const flags = secCSCheckAllArchitectures | secCSCheckNestedCode | secCSStrictValidate | secCSRestrictSymlinks
	if status := api.checkStatic(code, flags, compiled); status != 0 {
		return nil, fmt.Errorf("code signature rejected (%d)", status)
	}
	info, err := api.signingInformation(code)
	if err != nil {
		return nil, err
	}
	defer api.release(info)
	cdhashes := api.cdhashes(info)
	if len(cdhashes) == 0 {
		return nil, errors.New("code signature without code directory hash")
	}
	return cdhashes, nil
}

// checkProcess validates the running code of pid against requirement. The
// caller has not reaped pid, so it cannot name another process meanwhile.
func checkProcess(pid int, requirement string) error {
	api, err := loadSecurity()
	if err != nil {
		return err
	}
	value := int64(pid)
	number := api.createNumber(0, cfNumberSInt64Type, &value)
	if number == 0 {
		return errors.New("process attribute unavailable")
	}
	defer api.release(number)
	keys, values := []uintptr{api.pidKey}, []uintptr{number}
	attributes := api.createDictionary(0, &keys[0], &values[0], 1, api.keyCallbacks, api.valueCallbacks)
	if attributes == 0 {
		return errors.New("process attribute unavailable")
	}
	defer api.release(attributes)
	var code uintptr
	if status := api.copyGuest(0, attributes, 0, &code); status != 0 || code == 0 {
		return fmt.Errorf("process code unavailable (%d)", status)
	}
	defer api.release(code)
	compiled, err := api.requirement(requirement)
	if err != nil {
		return err
	}
	defer api.release(compiled)
	if status := api.checkCode(code, 0, compiled); status != 0 {
		return fmt.Errorf("process signature rejected (%d)", status)
	}
	return nil
}

const (
	secCSCheckAllArchitectures = 1 << 0
	secCSSigningInformation    = 1 << 1
	secCSCheckNestedCode       = 1 << 3
	secCSStrictValidate        = 1 << 4
	secCSRestrictSymlinks      = 1 << 7
	cfStringEncodingUTF8       = 0x08000100
	cfNumberSInt64Type         = 4
)

type dlInfo struct {
	name   *byte
	base   unsafe.Pointer
	symbol *byte
	addr   unsafe.Pointer
}

type securityAPI struct {
	release           func(uintptr)
	createString      func(uintptr, string, uint32) uintptr
	createURL         func(uintptr, string, int, uint8) uintptr
	createNumber      func(uintptr, int, *int64) uintptr
	createDictionary  func(uintptr, *uintptr, *uintptr, int, unsafe.Pointer, unsafe.Pointer) uintptr
	dictionaryValue   func(uintptr, uintptr) uintptr
	typeOf            func(uintptr) uint
	stringTypeID      func() uint
	dataTypeID        func() uint
	arrayTypeID       func() uint
	stringBytes       func(uintptr, *byte, int, uint32) uint8
	dataLength        func(uintptr) int
	dataBytes         func(uintptr) *byte
	arrayCount        func(uintptr) int
	arrayValue        func(uintptr, int) uintptr
	staticCode        func(uintptr, uint32, *uintptr) int32
	checkStatic       func(uintptr, uint32, uintptr) int32
	checkCode         func(uintptr, uint32, uintptr) int32
	copySelf          func(uint32, *uintptr) int32
	copyGuest         func(uintptr, uintptr, uint32, *uintptr) int32
	copyInformation   func(uintptr, uint32, *uintptr) int32
	createRequirement func(uintptr, uint32, *uintptr) int32
	dladdr            func(uintptr, *dlInfo) int32

	stringType, dataType, arrayType uint
	teamKey, uniqueKey, cdhashesKey uintptr
	pidKey                          uintptr
	keyCallbacks, valueCallbacks    unsafe.Pointer
}

var security struct {
	sync.Once
	api *securityAPI
	err error
}

func loadSecurity() (*securityAPI, error) {
	security.Do(func() { security.api, security.err = openSecurity() })
	return security.api, security.err
}

func openSecurity() (*securityAPI, error) {
	const frameworks = "/System/Library/Frameworks/"
	cf, err := purego.Dlopen(frameworks+"CoreFoundation.framework/CoreFoundation", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return nil, err
	}
	sec, err := purego.Dlopen(frameworks+"Security.framework/Security", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return nil, err
	}
	api := &securityAPI{}
	for _, binding := range []struct {
		lib  uintptr
		name string
		fn   any
	}{
		{cf, "CFRelease", &api.release},
		{cf, "CFStringCreateWithCString", &api.createString},
		{cf, "CFURLCreateFromFileSystemRepresentation", &api.createURL},
		{cf, "CFNumberCreate", &api.createNumber},
		{cf, "CFDictionaryCreate", &api.createDictionary},
		{cf, "CFDictionaryGetValue", &api.dictionaryValue},
		{cf, "CFGetTypeID", &api.typeOf},
		{cf, "CFStringGetTypeID", &api.stringTypeID},
		{cf, "CFDataGetTypeID", &api.dataTypeID},
		{cf, "CFArrayGetTypeID", &api.arrayTypeID},
		{cf, "CFStringGetCString", &api.stringBytes},
		{cf, "CFDataGetLength", &api.dataLength},
		{cf, "CFDataGetBytePtr", &api.dataBytes},
		{cf, "CFArrayGetCount", &api.arrayCount},
		{cf, "CFArrayGetValueAtIndex", &api.arrayValue},
		{sec, "SecStaticCodeCreateWithPath", &api.staticCode},
		{sec, "SecStaticCodeCheckValidity", &api.checkStatic},
		{sec, "SecCodeCheckValidity", &api.checkCode},
		{sec, "SecCodeCopySelf", &api.copySelf},
		{sec, "SecCodeCopyGuestWithAttributes", &api.copyGuest},
		{sec, "SecCodeCopySigningInformation", &api.copyInformation},
		{sec, "SecRequirementCreateWithString", &api.createRequirement},
		{purego.RTLD_DEFAULT, "dladdr", &api.dladdr},
	} {
		symbol, err := purego.Dlsym(binding.lib, binding.name)
		if err != nil {
			return nil, fmt.Errorf("系统代码签名接口缺少 %s", binding.name)
		}
		purego.RegisterFunc(binding.fn, symbol)
	}
	var symbolPointer func(uintptr, string) unsafe.Pointer
	purego.RegisterLibFunc(&symbolPointer, cf, "dlsym")
	for _, binding := range []struct {
		lib  uintptr
		name string
		out  *uintptr
	}{
		{sec, "kSecCodeInfoTeamIdentifier", &api.teamKey},
		{sec, "kSecCodeInfoUnique", &api.uniqueKey},
		{sec, "kSecCodeInfoCdHashes", &api.cdhashesKey},
		{sec, "kSecGuestAttributePid", &api.pidKey},
	} {
		symbol := symbolPointer(binding.lib, binding.name)
		if symbol == nil || *(*uintptr)(symbol) == 0 {
			return nil, fmt.Errorf("系统代码签名接口缺少 %s", binding.name)
		}
		*binding.out = *(*uintptr)(symbol)
	}
	api.keyCallbacks = symbolPointer(cf, "kCFTypeDictionaryKeyCallBacks")
	api.valueCallbacks = symbolPointer(cf, "kCFTypeDictionaryValueCallBacks")
	if api.keyCallbacks == nil || api.valueCallbacks == nil {
		return nil, errors.New("系统代码签名接口缺少字典回调")
	}
	api.stringType, api.dataType, api.arrayType = api.stringTypeID(), api.dataTypeID(), api.arrayTypeID()
	return api, nil
}

func (api *securityAPI) requirement(text string) (uintptr, error) {
	source := api.createString(0, text, cfStringEncodingUTF8)
	if source == 0 {
		return 0, errors.New("invalid code requirement")
	}
	defer api.release(source)
	var requirement uintptr
	if status := api.createRequirement(source, 0, &requirement); status != 0 || requirement == 0 {
		return 0, fmt.Errorf("invalid code requirement (%d)", status)
	}
	return requirement, nil
}

func (api *securityAPI) signingInformation(code uintptr) (uintptr, error) {
	var info uintptr
	if status := api.copyInformation(code, secCSSigningInformation, &info); status != 0 || info == 0 {
		return 0, fmt.Errorf("signing information unavailable (%d)", status)
	}
	return info, nil
}

func (api *securityAPI) stringValue(dictionary, key uintptr) string {
	value := api.dictionaryValue(dictionary, key)
	if value == 0 || api.typeOf(value) != api.stringType {
		return ""
	}
	buffer := make([]byte, 256)
	if api.stringBytes(value, &buffer[0], len(buffer), cfStringEncodingUTF8) == 0 {
		return ""
	}
	end := bytes.IndexByte(buffer, 0)
	if end < 0 {
		return ""
	}
	return string(buffer[:end])
}

func (api *securityAPI) dataValue(value uintptr) []byte {
	if value == 0 || api.typeOf(value) != api.dataType {
		return nil
	}
	n, p := api.dataLength(value), api.dataBytes(value)
	if n <= 0 || p == nil {
		return nil
	}
	return bytes.Clone(unsafe.Slice(p, n))
}

func (api *securityAPI) cdhashes(info uintptr) [][]byte {
	var result [][]byte
	if list := api.dictionaryValue(info, api.cdhashesKey); list != 0 && api.typeOf(list) == api.arrayType {
		for i := range api.arrayCount(list) {
			if h := api.dataValue(api.arrayValue(list, i)); len(h) > 0 {
				result = append(result, h)
			}
		}
	}
	if h := api.dataValue(api.dictionaryValue(info, api.uniqueKey)); len(h) > 0 {
		result = append(result, h)
	}
	return result
}

const (
	machMagic64     = 0xfeedfacf
	fatMagic        = 0xcafebabe
	fatMagic64      = 0xcafebabf
	lcSegment64     = 0x19
	lcCodeSignature = 0x1d
	csSuperBlob     = 0xfade0cc0
	csCodeDirectory = 0xfade0c02
)

var errNotSigned = errors.New("not a signed 64-bit Mach-O")

func cpuType(goarch string) uint32 {
	switch goarch {
	case "arm64":
		return 0x0100000c
	case "amd64":
		return 0x01000007
	}
	return 0
}

// fileCodeDirectoryHashes returns the cdhashes of the slice of a thin or
// universal Mach-O file that runs on goarch.
func fileCodeDirectoryHashes(data []byte, goarch string) ([][]byte, error) {
	slice, err := machOSlice(data, cpuType(goarch))
	if err != nil {
		return nil, err
	}
	layout, err := parseLoadCommands(slice)
	if err != nil {
		return nil, err
	}
	end := uint64(layout.dataoff) + uint64(layout.datasize)
	if end > uint64(len(slice)) {
		return nil, errNotSigned
	}
	return codeDirectoryHashes(slice[layout.dataoff:end])
}

func machOSlice(data []byte, cpu uint32) ([]byte, error) {
	if len(data) < 32 {
		return nil, errNotSigned
	}
	if magic := binary.BigEndian.Uint32(data); magic == fatMagic || magic == fatMagic64 {
		size := 20
		if magic == fatMagic64 {
			size = 32
		}
		count := binary.BigEndian.Uint32(data[4:])
		if count > 64 || 8+int(count)*size > len(data) {
			return nil, errNotSigned
		}
		for i := range int(count) {
			entry := data[8+i*size:]
			if binary.BigEndian.Uint32(entry) != cpu {
				continue
			}
			offset, length := uint64(binary.BigEndian.Uint32(entry[8:])), uint64(binary.BigEndian.Uint32(entry[12:]))
			if magic == fatMagic64 {
				offset, length = binary.BigEndian.Uint64(entry[8:]), binary.BigEndian.Uint64(entry[16:])
			}
			// A slice starts after the fat header and is never itself fat, so a
			// header pointing back at itself cannot recurse.
			if offset < uint64(8+int(count)*size) || offset > uint64(len(data)) || length > uint64(len(data))-offset {
				return nil, errNotSigned
			}
			return thinMachO(data[offset:offset+length], cpu)
		}
		return nil, errors.New("no slice for this architecture")
	}
	return thinMachO(data, cpu)
}

func thinMachO(data []byte, cpu uint32) ([]byte, error) {
	if len(data) < 32 || binary.LittleEndian.Uint32(data) != machMagic64 || binary.LittleEndian.Uint32(data[4:]) != cpu {
		return nil, errNotSigned
	}
	return data, nil
}

type signatureLayout struct {
	textAddr, linkeditAddr, linkeditOffset, linkeditSize uint64
	dataoff, datasize                                    uint32
}

// parseLoadCommands locates the code signature through the load commands of
// the 64-bit Mach-O header at the start of image.
func parseLoadCommands(image []byte) (signatureLayout, error) {
	var layout signatureLayout
	if len(image) < 32 || binary.LittleEndian.Uint32(image) != machMagic64 {
		return layout, errNotSigned
	}
	count, size := binary.LittleEndian.Uint32(image[16:]), uint64(binary.LittleEndian.Uint32(image[20:]))
	if 32+size > uint64(len(image)) {
		return layout, errNotSigned
	}
	commands := image[32 : 32+size]
	var text, linkedit, signature bool
	for range count {
		if len(commands) < 8 {
			return layout, errNotSigned
		}
		cmd, length := binary.LittleEndian.Uint32(commands), binary.LittleEndian.Uint32(commands[4:])
		if length < 8 || uint64(length) > uint64(len(commands)) {
			return layout, errNotSigned
		}
		command := commands[:length]
		switch {
		case cmd == lcSegment64 && len(command) >= 56:
			switch string(bytes.TrimRight(command[8:24], "\x00")) {
			case "__TEXT":
				if binary.LittleEndian.Uint64(command[40:]) != 0 {
					return layout, errNotSigned
				}
				layout.textAddr, text = binary.LittleEndian.Uint64(command[24:]), true
			case "__LINKEDIT":
				layout.linkeditAddr = binary.LittleEndian.Uint64(command[24:])
				layout.linkeditOffset = binary.LittleEndian.Uint64(command[40:])
				layout.linkeditSize = binary.LittleEndian.Uint64(command[48:])
				linkedit = true
			}
		case cmd == lcCodeSignature && len(command) >= 16:
			layout.dataoff, layout.datasize = binary.LittleEndian.Uint32(command[8:]), binary.LittleEndian.Uint32(command[12:])
			signature = true
		}
		commands = commands[length:]
	}
	if !text || !linkedit || !signature || layout.linkeditAddr < layout.textAddr ||
		uint64(layout.dataoff) < layout.linkeditOffset ||
		uint64(layout.dataoff)+uint64(layout.datasize) > layout.linkeditOffset+layout.linkeditSize {
		return layout, errNotSigned
	}
	return layout, nil
}

// imageCodeDirectoryHashes reads the signature of a loaded image from its
// mapped __LINKEDIT: the bytes dyld mapped, not a fresh read of the path.
func imageCodeDirectoryHashes(header unsafe.Pointer) ([][]byte, error) {
	head := unsafe.Slice((*byte)(header), 32)
	if binary.LittleEndian.Uint32(head) != machMagic64 {
		return nil, errNotSigned
	}
	size := binary.LittleEndian.Uint32(head[20:])
	if size > 1<<20 {
		return nil, errNotSigned
	}
	layout, err := parseLoadCommands(unsafe.Slice((*byte)(header), 32+int(size)))
	if err != nil {
		return nil, err
	}
	if layout.datasize > maxNativeSize {
		return nil, errNotSigned
	}
	offset := layout.linkeditAddr - layout.textAddr + uint64(layout.dataoff) - layout.linkeditOffset
	return codeDirectoryHashes(unsafe.Slice((*byte)(unsafe.Add(header, uintptr(offset))), layout.datasize))
}

// codeDirectoryHashes returns the cdhash of every code directory in an
// embedded signature: the digest of the directory, truncated to 20 bytes.
func codeDirectoryHashes(signature []byte) ([][]byte, error) {
	if len(signature) < 12 || binary.BigEndian.Uint32(signature) != csSuperBlob {
		return nil, errNotSigned
	}
	length := binary.BigEndian.Uint32(signature[4:])
	if length < 12 || uint64(length) > uint64(len(signature)) {
		return nil, errNotSigned
	}
	signature = signature[:length]
	count := binary.BigEndian.Uint32(signature[8:])
	if 12+uint64(count)*8 > uint64(len(signature)) {
		return nil, errNotSigned
	}
	var result [][]byte
	for i := range count {
		index := signature[12+8*i:]
		slot, offset := binary.BigEndian.Uint32(index), binary.BigEndian.Uint32(index[4:])
		if slot != 0 && (slot < 0x1000 || slot >= 0x1005) {
			continue
		}
		if uint64(offset)+44 > uint64(len(signature)) {
			return nil, errNotSigned
		}
		directory := signature[offset:]
		size := binary.BigEndian.Uint32(directory[4:])
		if binary.BigEndian.Uint32(directory) != csCodeDirectory || size < 44 || uint64(size) > uint64(len(directory)) {
			return nil, errNotSigned
		}
		directory = directory[:size]
		switch directory[37] {
		case 1:
			digest := sha1.Sum(directory)
			result = append(result, digest[:])
		case 2, 3:
			digest := sha256.Sum256(directory)
			result = append(result, digest[:20])
		case 4:
			digest := sha512.Sum384(directory)
			result = append(result, digest[:20])
		}
	}
	if len(result) == 0 {
		return nil, errNotSigned
	}
	return result, nil
}
