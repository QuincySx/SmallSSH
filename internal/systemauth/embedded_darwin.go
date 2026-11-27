//go:build darwin

package systemauth

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"sync"

	"github.com/ebitengine/purego"
)

var embeddedComponent = nativeComponent{
	hashKey: "darwin/" + runtime.GOARCH + "/embedded", identifier: embeddedIdentifier, file: "libsmallssh-auth.dylib",
	unbuilt: "请先构建窗口内指纹验证组件", mismatch: "窗口内指纹验证组件缺失或校验不匹配",
}

type nativeEmbeddedBridge struct {
	start   func(uintptr, []byte, int32, float64, float64, float64, float64) uint64
	move    func(uint64, float64, float64, float64, float64)
	cancel  func(uint64)
	poll    func(uint64, []byte, int32) int32
	release func(uint64)
}

func (b *nativeEmbeddedBridge) Start(window uintptr, input []byte, rect EmbeddedRect) uint64 {
	token := b.start(window, input, int32(len(input)), rect.X, rect.Y, rect.Width, rect.Height)
	runtime.KeepAlive(input)
	return token
}
func (b *nativeEmbeddedBridge) Move(token uint64, rect EmbeddedRect) {
	b.move(token, rect.X, rect.Y, rect.Width, rect.Height)
}
func (b *nativeEmbeddedBridge) Cancel(token uint64) { b.cancel(token) }
func (b *nativeEmbeddedBridge) Poll(token uint64, output []byte) int32 {
	n := b.poll(token, output, int32(len(output)))
	runtime.KeepAlive(output)
	return n
}
func (b *nativeEmbeddedBridge) Release(token uint64) { b.release(token) }

var embeddedLibrary struct {
	sync.Once
	bridge embeddedBridge
	err    error
}

func loadEmbeddedBridge() (embeddedBridge, error) {
	embeddedLibrary.Do(func() {
		exe, err := os.Executable()
		if err != nil {
			embeddedLibrary.err = err
			return
		}
		library, err := verifiedEmbeddedLibrary(exe, hashes)
		if err != nil {
			embeddedLibrary.err = err
			return
		}
		// A release host loads with library validation, so dyld itself refuses
		// a library of another team. The image check below also covers ad-hoc
		// hosts, where the file could change between verifying and loading.
		handle, err := purego.Dlopen(library.path, purego.RTLD_NOW|purego.RTLD_LOCAL)
		if err != nil {
			// The loader's reason (missing architecture, broken signature) is the
			// only way to diagnose a field failure, and it carries no secret.
			embeddedLibrary.err = fmt.Errorf("窗口内指纹验证组件无法加载: %w", err)
			return
		}
		bridge := &nativeEmbeddedBridge{}
		symbols := []struct {
			name   string
			fn     any
			symbol uintptr
		}{
			{name: "smallssh_auth_start", fn: &bridge.start},
			{name: "smallssh_auth_move", fn: &bridge.move},
			{name: "smallssh_auth_cancel", fn: &bridge.cancel},
			{name: "smallssh_auth_poll", fn: &bridge.poll},
			{name: "smallssh_auth_release", fn: &bridge.release},
		}
		for i := range symbols {
			symbols[i].symbol, err = purego.Dlsym(handle, symbols[i].name)
			if err != nil {
				_ = purego.Dlclose(handle)
				embeddedLibrary.err = fmt.Errorf("窗口内指纹验证组件接口不完整: 缺少 %s", symbols[i].name)
				return
			}
		}
		if err := library.matchesImage(symbols[0].symbol); err != nil {
			_ = purego.Dlclose(handle)
			embeddedLibrary.err = fmt.Errorf("窗口内指纹验证组件与校验结果不一致: %w", err)
			return
		}
		for _, binding := range symbols {
			purego.RegisterFunc(binding.fn, binding.symbol)
		}
		// A successfully loaded library stays resident while any session can use
		// its function pointers; only failed loads are closed.
		embeddedLibrary.bridge = bridge
	})
	return embeddedLibrary.bridge, embeddedLibrary.err
}

// verifiedEmbeddedLibrary accepts the library by its pinned hash or, on a
// release host, by its Team ID signature, before anything maps it.
func verifiedEmbeddedLibrary(executable string, manifest []byte) (nativeCode, error) {
	return locateNative(executable, manifest, embeddedComponent)
}

func (b *macBackend) UnwrapEmbedded(ctx context.Context, raw json.RawMessage, reason string, presentation *EmbeddedPresentation) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !presentation.Ready() {
		return nil, &EmbeddedError{Code: "notReady", Message: "窗口内指纹验证区域尚未就绪"}
	}
	input, err := embeddedInput(raw, reason)
	if err != nil {
		return nil, err
	}
	defer wipe(input)
	bridge, err := loadEmbeddedBridge()
	if err != nil {
		return nil, err
	}
	return runEmbedded(ctx, presentation, bridge, input)
}
