package tasks

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"

	"sshclient/tools/internal/project"
)

// depsRecovery is appended to every failure after `go mod` started rewriting
// the tree: go.mod, go.sum and vendor/ may then be half updated, and the
// reviewed patches may be missing from the new vendor tree.
const depsRecovery = "go.mod、go.sum 与 vendor/ 可能已部分更新且未带安全补丁；不要提交或构建。" +
	"恢复：git restore --source=HEAD -- go.mod go.sum vendor/ && git clean -fd -- vendor/；" +
	"或审核补丁后重新运行 go run -mod=mod ./tools deps -update"

func runDeps(args []string) error {
	fs := flag.NewFlagSet("deps", flag.ContinueOnError)
	update := fs.Bool("update", false, "explicitly regenerate vendor using versions already pinned in go.mod")
	if err := parse(fs, args); err != nil {
		return err
	}
	if !*update {
		return errors.New("依赖更新需显式使用 deps -update；版本先在 go.mod 固定")
	}
	if _, err := project.Chdir(); err != nil {
		return err
	}
	if err := verifyVendorPatch(); err != nil {
		return err
	}
	out, logPath, err := openLog("deps", false)
	if err != nil {
		return err
	}
	defer out.Close()
	fail := func(format string, a ...any) error {
		err := fmt.Errorf("%w；%s；日志 %s", fmt.Errorf(format, a...), depsRecovery, logPath)
		fmt.Fprintf(out.file, "\n%v\n", err)
		return err
	}
	for _, arguments := range [][]string{{"mod", "tidy"}, {"mod", "vendor"}} {
		cmd := exec.Command("go", arguments...)
		cmd.Env = proxyProbeEnv(os.Environ(), map[string]string{"GOFLAGS": "", "GOWORK": "off", "GIT_TERMINAL_PROMPT": "0"})
		cmd.Stdout, cmd.Stderr = out, out
		if err := cmd.Run(); err != nil {
			return fail("依赖更新失败（go %s）: %w", arguments[1], err)
		}
	}
	patches := []string{"patches/mygo-macos-password-accessibility.patch", "patches/sing-vmess-vision-pointer.patch"}
	// Check every patch before applying any, so a stale second patch does not
	// leave the first one applied alone.
	for _, patch := range patches {
		if err := step(out, "git", "apply", "--check", patch); err != nil {
			return fail("上游代码有变化，补丁 %s 需要重新审核: %w", patch, err)
		}
	}
	for _, patch := range patches {
		if err := step(out, "git", "apply", patch); err != nil {
			return fail("应用补丁 %s 失败: %w", patch, err)
		}
	}
	// The pinned hashes are never refreshed here: the reapplied patch must
	// reproduce the reviewed native security implementation byte for byte.
	if err := verifyVendorPatch(); err != nil {
		return fail("补丁重新应用后与已审核哈希不一致: %w", err)
	}
	if err := stageNotices(false); err != nil {
		return fail("许可证文本生成失败: %w", err)
	}
	fmt.Fprintln(out, "依赖与许可证已更新；原生密码框补丁及哈希重新验证通过："+logPath)
	return nil
}
