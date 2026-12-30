//go:build windows

package system1judge

import "os/exec"

func setSubprocessGroup(cmd *exec.Cmd) {}

func terminateSubprocess(cmd *exec.Cmd, done <-chan struct{}) {
	_ = cmd.Process.Kill()
	<-done
}
