package identityagent

import (
	"golang.org/x/sys/windows"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

func systemUSBTools() (usbTools, error) {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return usbTools{}, err
	}
	programs, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	if err != nil {
		return usbTools{}, err
	}
	for _, dir := range []string{filepath.Join(programs, "Yubico", "libfido2", "bin"), system} {
		tool := func(name string) string { return filepath.Join(dir, name+".exe") }
		h := usbTools{tool("fido2-token"), tool("fido2-cred"), tool("fido2-assert"), func(cmd *exec.Cmd) {
			cmd.Dir = dir
			cmd.Env = []string{"SystemRoot=" + filepath.Dir(system), "PATH=" + dir + ";" + system}
			cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
		}}
		valid := true
		for _, p := range []string{h.token, h.cred, h.assert} {
			s, e := os.Stat(p)
			if e != nil || !s.Mode().IsRegular() {
				valid = false
				break
			}
		}
		if valid {
			return h, nil
		}
	}
	return usbTools{}, missingUSBTools
}
