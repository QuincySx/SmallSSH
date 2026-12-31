//go:build darwin

package localipc

import (
	"context"
	"encoding/xml"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

const (
	smAppServiceNotRegistered    int64 = 0
	smAppServiceEnabled          int64 = 1
	smAppServiceRequiresApproval int64 = 2
	smAppServiceNotFound         int64 = 3
)

type launchAgentSpec struct {
	bundlePath string
	bundleID   string
	label      string
	plistName  string
	plistPath  string
}

func resolveLaunchAgentSpec(daemonPath, dataDir string) (launchAgentSpec, bool) {
	if daemonPath == "" || dataDir == "" {
		return launchAgentSpec{}, false
	}
	if filepath.Clean(dataDir) != filepath.Clean(DefaultDir()) {
		return launchAgentSpec{}, false
	}
	cleanDaemon := filepath.Clean(daemonPath)
	resourcesDir := filepath.Dir(cleanDaemon)
	contentsDir := filepath.Dir(resourcesDir)
	if filepath.Base(cleanDaemon) != "smallsshd" || filepath.Base(resourcesDir) != "Resources" || filepath.Base(contentsDir) != "Contents" {
		return launchAgentSpec{}, false
	}
	bundlePath := filepath.Dir(contentsDir)
	bundleID, err := readBundleIdentifier(filepath.Join(contentsDir, "Info.plist"))
	if err != nil || bundleID == "" {
		return launchAgentSpec{}, false
	}
	label := bundleID + ".smallsshd"
	plistName := label + ".plist"
	plistPath := filepath.Join(contentsDir, "Library", "LaunchAgents", plistName)
	info, err := os.Lstat(plistPath)
	if err != nil || !info.Mode().IsRegular() {
		return launchAgentSpec{}, false
	}
	return launchAgentSpec{
		bundlePath: bundlePath,
		bundleID:   bundleID,
		label:      label,
		plistName:  plistName,
		plistPath:  plistPath,
	}, true
}

func readBundleIdentifier(infoPlistPath string) (string, error) {
	data, err := os.ReadFile(infoPlistPath)
	if err != nil {
		return "", err
	}
	dec := xml.NewDecoder(strings.NewReader(string(data)))
	expectID := false
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		start, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch start.Name.Local {
		case "key":
			var key string
			if err := dec.DecodeElement(&key, &start); err != nil {
				return "", err
			}
			expectID = key == "CFBundleIdentifier"
		case "string":
			if expectID {
				var value string
				if err := dec.DecodeElement(&value, &start); err != nil {
					return "", err
				}
				return strings.TrimSpace(value), nil
			}
		default:
			expectID = false
		}
	}
	return "", os.ErrNotExist
}

var smFramework struct {
	once                     sync.Once
	err                      error
	clsAutoreleasePool       objc.Class
	clsNSString              objc.Class
	clsSMAppService          objc.Class
	selNew                   objc.SEL
	selDrain                 objc.SEL
	selStringWithUTF8        objc.SEL
	selUTF8String            objc.SEL
	selLocalizedDescription  objc.SEL
	selAgentServiceWithPlist objc.SEL
	selStatus                objc.SEL
	selRegisterAndReturnErr  objc.SEL
}

func loadSMFramework() error {
	smFramework.once.Do(func() {
		if _, err := purego.Dlopen("/System/Library/Frameworks/Foundation.framework/Foundation", purego.RTLD_NOW|purego.RTLD_GLOBAL); err != nil {
			smFramework.err = err
			return
		}
		if _, err := purego.Dlopen("/System/Library/Frameworks/ServiceManagement.framework/ServiceManagement", purego.RTLD_NOW|purego.RTLD_GLOBAL); err != nil {
			smFramework.err = err
			return
		}
		smFramework.clsAutoreleasePool = objc.GetClass("NSAutoreleasePool")
		smFramework.clsNSString = objc.GetClass("NSString")
		smFramework.clsSMAppService = objc.GetClass("SMAppService")
		if smFramework.clsAutoreleasePool == 0 || smFramework.clsNSString == 0 || smFramework.clsSMAppService == 0 {
			smFramework.err = fmt.Errorf("SMAppService 不可用")
			return
		}
		smFramework.selNew = objc.RegisterName("new")
		smFramework.selDrain = objc.RegisterName("drain")
		smFramework.selStringWithUTF8 = objc.RegisterName("stringWithUTF8String:")
		smFramework.selUTF8String = objc.RegisterName("UTF8String")
		smFramework.selLocalizedDescription = objc.RegisterName("localizedDescription")
		smFramework.selAgentServiceWithPlist = objc.RegisterName("agentServiceWithPlistName:")
		smFramework.selStatus = objc.RegisterName("status")
		smFramework.selRegisterAndReturnErr = objc.RegisterName("registerAndReturnError:")
	})
	return smFramework.err
}

func nsErrorMessage(nsErr objc.ID) string {
	if nsErr == 0 {
		return ""
	}
	desc := nsErr.Send(smFramework.selLocalizedDescription)
	if desc == 0 {
		return ""
	}
	return objc.Send[string](desc, smFramework.selUTF8String)
}

var selfTeamCheck struct {
	once sync.Once
	has  bool
}

func processHasAppleTeamID() bool {
	selfTeamCheck.once.Do(func() {
		cf, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_NOW|purego.RTLD_LOCAL)
		if err != nil {
			return
		}
		sec, err := purego.Dlopen("/System/Library/Frameworks/Security.framework/Security", purego.RTLD_NOW|purego.RTLD_LOCAL)
		if err != nil {
			return
		}
		var (
			copySelf    func(uint32, *uintptr) int32
			copyInfo    func(uintptr, uint32, *uintptr) int32
			dictValue   func(uintptr, uintptr) uintptr
			cfStrLen    func(uintptr) int64
			cfRelease   func(uintptr)
			dlsymHelper func(uintptr, string) unsafe.Pointer
		)
		purego.RegisterLibFunc(&copySelf, sec, "SecCodeCopySelf")
		purego.RegisterLibFunc(&copyInfo, sec, "SecCodeCopySigningInformation")
		purego.RegisterLibFunc(&dictValue, cf, "CFDictionaryGetValue")
		purego.RegisterLibFunc(&cfStrLen, cf, "CFStringGetLength")
		purego.RegisterLibFunc(&cfRelease, cf, "CFRelease")
		purego.RegisterLibFunc(&dlsymHelper, cf, "dlsym")

		sym := dlsymHelper(sec, "kSecCodeInfoTeamIdentifier")
		if sym == nil {
			return
		}
		teamKey := *(*uintptr)(sym)
		var selfCode uintptr
		if copySelf(0, &selfCode) != 0 || selfCode == 0 {
			return
		}
		defer cfRelease(selfCode)
		var info uintptr
		// kSecCSSigningInformation = 2
		if copyInfo(selfCode, 2, &info) != 0 || info == 0 {
			return
		}
		defer cfRelease(info)
		team := dictValue(info, teamKey)
		selfTeamCheck.has = team != 0 && cfStrLen(team) > 0
	})
	return selfTeamCheck.has
}

func kickstartLaunchAgent(ctx context.Context, label string) error {
	target := fmt.Sprintf("gui/%d/%s", os.Getuid(), label)
	cmd := exec.CommandContext(ctx, "/bin/launchctl", "kickstart", target)
	return cmd.Run()
}

// StartManagedDaemon starts the bundle-embedded smallsshd LaunchAgent via
// macOS SMAppService so launchd manages it independently while preserving
// SmallSSH.app's Local Network privacy attribution (AssociatedBundleIdentifiers).
// Ad-hoc builds, non-default data directories, and non-bundle invocations
// return (false, nil) so callers keep direct process startup.
func StartManagedDaemon(ctx context.Context, daemonPath, dataDir string) (bool, error) {
	spec, ok := resolveLaunchAgentSpec(daemonPath, dataDir)
	if !ok || !processHasAppleTeamID() {
		return false, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return false, nil
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	inAppMain := filepath.Dir(filepath.Clean(exe)) == filepath.Join(spec.bundlePath, "Contents", "MacOS")
	if !inAppMain {
		// CLI invocations cannot register an app's SMAppService, but can
		// kickstart an already-registered LaunchAgent in the user's gui domain.
		if err := kickstartLaunchAgent(ctx, spec.label); err == nil {
			return true, nil
		}
		return false, nil
	}

	if err := loadSMFramework(); err != nil {
		return false, err
	}
	pool := objc.ID(smFramework.clsAutoreleasePool).Send(smFramework.selNew)
	defer pool.Send(smFramework.selDrain)

	nsName := objc.ID(smFramework.clsNSString).Send(smFramework.selStringWithUTF8, spec.plistName)
	if nsName == 0 {
		return false, nil
	}
	svc := objc.ID(smFramework.clsSMAppService).Send(smFramework.selAgentServiceWithPlist, nsName)
	if svc == 0 {
		return false, nil
	}
	status := objc.Send[int64](svc, smFramework.selStatus)
	switch status {
	case smAppServiceEnabled:
		// Already registered & approved; kickstart starts it if currently stopped.
		if err := kickstartLaunchAgent(ctx, spec.label); err != nil {
			return false, fmt.Errorf("kickstart %s 失败: %w", spec.label, err)
		}
		return true, nil
	case smAppServiceNotRegistered, smAppServiceNotFound:
		var nsErr objc.ID
		registered := objc.Send[bool](svc, smFramework.selRegisterAndReturnErr, unsafe.Pointer(&nsErr))
		after := objc.Send[int64](svc, smFramework.selStatus)
		if !registered {
			msg := nsErrorMessage(nsErr)
			return false, fmt.Errorf("SMAppService 注册失败（status=%s, err=%s）", strconv.FormatInt(after, 10), msg)
		}
		if after == smAppServiceEnabled {
			return true, nil
		}
		return false, fmt.Errorf("SMAppService 等待用户在系统设置批准（status=%s）", strconv.FormatInt(after, 10))
	case smAppServiceRequiresApproval:
		return false, fmt.Errorf("SMAppService 需在系统设置→登录项与扩展中允许 SmallSSH 后台运行")
	default:
		return false, fmt.Errorf("SMAppService 未知状态 %d", status)
	}
}
