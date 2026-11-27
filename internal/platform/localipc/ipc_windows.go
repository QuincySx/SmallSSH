package localipc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
	"net"
	"os"
	"path/filepath"
	"sshclient/internal/platform/privatefs"
)

var identity = func() (string, error) {
	u, e := windows.GetCurrentProcessToken().GetTokenUser()
	if e != nil {
		return "", e
	}
	return u.User.Sid.String(), nil
}

// Prepare verifies the opened directory handle and applies the protected
// current-user DACL to that handle, never to a path that could be swapped.
func Prepare(dir string) error {
	e := privatefs.EnsureDir(dir)
	switch {
	case errors.Is(e, privatefs.ErrNotDir):
		return errors.New("数据目录不合法")
	case errors.Is(e, privatefs.ErrWrongOwner):
		return errors.New("数据目录不属于当前用户")
	}
	return e
}
func Acquire(dir string) (func(), error) {
	if e := Prepare(dir); e != nil {
		return nil, e
	}
	f, e := privatefs.OpenFile(filepath.Join(dir, "vault.lock"), os.O_CREATE|os.O_RDWR, privatefs.Options{})
	if e != nil {
		return nil, e
	}
	o := new(windows.Overlapped)
	if e = windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, o); e != nil {
		f.Close()
		return nil, errors.New("运维代理或另一写入程序已在运行")
	}
	return func() { windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, o); f.Close() }, nil
}

// pipeName binds the endpoint to this user and directory. Without either, a
// name collapsed to a shared default could reach another user's broker.
func pipeName(dir string) (string, error) {
	p, e := filepath.Abs(dir)
	if e != nil {
		return "", e
	}
	s, e := identity()
	if e != nil {
		return "", e
	}
	if s == "" {
		return "", errors.New("无法确定当前用户身份")
	}
	h := sha256.Sum256([]byte(s + "\x00" + p))
	return `\\.\pipe\ssh-client-` + hex.EncodeToString(h[:16]), nil
}
func Listen(dir string) (net.Listener, error) {
	if e := Prepare(dir); e != nil {
		return nil, e
	}
	sid, e := identity()
	if e != nil {
		return nil, e
	}
	name, e := pipeName(dir)
	if e != nil {
		return nil, e
	}
	return winio.ListenPipe(name, &winio.PipeConfig{SecurityDescriptor: "D:P(A;;GA;;;" + sid + ")", InputBufferSize: 65536, OutputBufferSize: 65536})
}
func Dial(ctx context.Context, dir string) (net.Conn, error) {
	name, e := pipeName(dir)
	if e != nil {
		return nil, e
	}
	return DialEndpoint(ctx, name)
}

// DialEndpoint connects to the address published by a local listener.
func DialEndpoint(ctx context.Context, endpoint string) (net.Conn, error) {
	return winio.DialPipeContext(ctx, endpoint)
}

// PeerPID asks the kernel which process is on the other end of the named pipe.
// The pipe's DACL already limits who may connect; this is what counts a caller's
// share of the approval queue by the process rather than by a label it writes.
func PeerPID(c net.Conn) (int, error) {
	f, ok := c.(interface{ Fd() uintptr })
	if !ok {
		return 0, errors.New("本地连接类型异常")
	}
	var pid uint32
	if e := windows.GetNamedPipeClientProcessId(windows.Handle(f.Fd()), &pid); e != nil {
		return 0, e
	}
	return int(pid), nil
}

func ServerPID(c net.Conn) (int, error) {
	f, ok := c.(interface{ Fd() uintptr })
	if !ok {
		return 0, errors.New("本地连接类型异常")
	}
	var pid uint32
	if err := windows.GetNamedPipeServerProcessId(windows.Handle(f.Fd()), &pid); err != nil {
		return 0, err
	}
	return int(pid), nil
}
