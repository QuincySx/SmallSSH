// dev runs the pinned MyGo watcher with silent startup on every rebuild.
package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"sshclient/internal/ui/desktopcontrol"
	"sshclient/tools/internal/project"
)

func runDev(args []string) error {
	fs := flag.NewFlagSet("dev", flag.ContinueOnError)
	dir := fs.String("data-dir", desktopcontrol.DefaultDir(), "独立开发数据目录")
	if e := parse(fs, args); e != nil {
		return e
	}
	abs, err := filepath.Abs(*dir)
	if err != nil {
		return err
	}
	*dir = abs
	if _, e := project.Chdir(); e != nil {
		return e
	}
	action := "run"
	if fs.NArg() > 0 {
		action = fs.Arg(0)
	}
	if fs.NArg() > 1 {
		return errors.New("用法：go run ./tools dev [-data-dir 目录] [run|status|show|stop]")
	}
	if action == "show" || action == "status" || action == "stop" {
		command := action
		if command == "stop" {
			command = "quit"
		}
		state, err := desktopcontrol.Command(context.Background(), *dir, command)
		if err != nil {
			return fmt.Errorf("无法联系开发进程：%w", err)
		}
		return json.NewEncoder(os.Stdout).Encode(state)
	}
	if action != "run" {
		return errors.New("支持 run、status、show、stop；只有 show 会显示窗口")
	}
	if _, err := desktopcontrol.Command(context.Background(), *dir, "status"); err == nil {
		return errors.New("开发进程已运行；状态检查不会显示窗口")
	}
	// MyGo compiles the vendored tree; a dropped password-field patch must
	// stop development builds just as it stops check and build.
	if err := verifyVendorPatch(); err != nil {
		return err
	}
	if err := stageDaemon(target{goos: runtime.GOOS, goarch: runtime.GOARCH}); err != nil {
		return err
	}
	version, err := project.MyGo()
	if err != nil {
		return err
	}
	cmd := exec.Command("go", "run", "github.com/egoist/mygo/cmd/mygo@"+version, "dev")
	cmd.Env = project.RuntimeEnv(developmentEnv(os.Environ(), *dir))
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

func developmentEnv(base []string, dir string) []string {
	return proxyProbeEnv(base, map[string]string{"SSH_WORKBENCH_DEV_BACKGROUND": "1", "SSH_WORKBENCH_DEV_DATA_DIR": dir})
}
