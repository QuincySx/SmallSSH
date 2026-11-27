package identityagent

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

func systemUSBTools() (usbTools, error) {
	dir := "/usr/bin"
	for _, name := range []string{"fido2-token", "fido2-cred", "fido2-assert"} {
		st, e := os.Stat(filepath.Join(dir, name))
		if e != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0022 != 0 || st.Mode().Perm()&0111 == 0 || st.Sys().(*syscall.Stat_t).Uid != 0 {
			return usbTools{}, missingUSBTools
		}
	}
	return usbTools{dir + "/fido2-token", dir + "/fido2-cred", dir + "/fido2-assert", func(cmd *exec.Cmd) { cmd.Dir = dir; cmd.Env = []string{"PATH=/usr/bin", "LC_ALL=C"} }}, nil
}
