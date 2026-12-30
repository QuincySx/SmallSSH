// test runs the static checks and the tests from one entry point and keeps the
// full output in a log under build/logs, so a run can be repeated, quoted in a
// review, or compared with the previous one instead of living in a temporary path.
package tasks

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"sshclient/tools/internal/project"
)

// pipeline is what test and check share: go vet, then go test with one log.
type pipeline struct {
	packages   string
	runPattern string
	tags       string
	race       bool
	short      bool
	vet        bool
	serial     bool
	nocache    bool
	failfast   bool
	prodKDF    bool
	verbose    bool
	timeout    time.Duration
}

func bindPipeline(fs *flag.FlagSet) *pipeline {
	p := &pipeline{}
	fs.StringVar(&p.packages, "pkg", "./...", "packages to check and test")
	fs.StringVar(&p.runPattern, "run", "", "run tests matching this expression")
	fs.StringVar(&p.tags, "tags", "", "additional Go build tags, including preview_qa for opt-in offline snapshots")
	fs.BoolVar(&p.race, "race", false, "run the tests with the race detector")
	fs.BoolVar(&p.short, "short", false, "skip tests that take longer")
	fs.BoolVar(&p.vet, "vet", true, "run go vet before the tests")
	fs.BoolVar(&p.serial, "serial", false, "test one package at a time; timing-sensitive tests assume a quiet machine")
	fs.BoolVar(&p.nocache, "nocache", false, "disable Go's test cache (-count=1) for a fresh full run")
	fs.BoolVar(&p.failfast, "failfast", false, "stop starting new tests in a package after the first failure")
	fs.BoolVar(&p.prodKDF, "prod-kdf", false, "use full production Argon2id parameters instead of test_fast_kdf")
	fs.BoolVar(&p.verbose, "v", false, "verbose go test output (per-test timing)")
	fs.DurationVar(&p.timeout, "timeout", 20*time.Minute, "test timeout")
	return p
}

// testBuildTags returns the build tags used for go vet / go test. Production
// binaries never enable test_fast_kdf; cross-process integration and preview QA
// fixtures also keep production KDF so vaults created in tests match real
// packaged daemons.
func (p *pipeline) testBuildTags() (string, error) {
	base := project.Tags(p.tags)
	hasFast := hasBuildTag(base, "test_fast_kdf")
	if p.prodKDF && hasFast {
		return "", errors.New("-prod-kdf 与 -tags test_fast_kdf 不能同时使用")
	}
	if usesExternalProdVault(base) && hasFast {
		return "", errors.New("外部守护进程或离线预览测试必须使用生产 KDF，不得启用 test_fast_kdf")
	}
	if p.prodKDF || usesExternalProdVault(base) {
		return base, nil
	}
	return project.Tags(base + ",test_fast_kdf"), nil
}

func hasBuildTag(tags, want string) bool {
	for _, tag := range strings.Split(tags, ",") {
		if strings.TrimSpace(tag) == want {
			return true
		}
	}
	return false
}

// forbidFastTestKDFBuild rejects test_fast_kdf in production build/compile
// paths (including GOFLAGS), catching accidental contamination before packaging.
func forbidFastTestKDFBuild() error {
	if hasBuildTag(project.RuntimeTags, "test_fast_kdf") {
		return errors.New("禁止在 build/compile 中启用 test_fast_kdf")
	}
	for _, field := range strings.Fields(os.Getenv("GOFLAGS")) {
		if strings.Contains(field, "test_fast_kdf") {
			return errors.New("禁止通过 GOFLAGS 在 build/compile 中启用 test_fast_kdf")
		}
	}
	return nil
}

func usesExternalProdVault(tags string) bool {
	if os.Getenv("SSH_CLIENT_TEST_DAEMON") != "" || os.Getenv("SSH_CLIENT_TEST_CLI") != "" {
		return true
	}
	for _, tag := range strings.Split(tags, ",") {
		switch strings.TrimSpace(tag) {
		case "service_integration", "preview_qa":
			return true
		}
	}
	return false
}

func runTest(args []string) error {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	p := bindPipeline(fs)
	if e := parse(fs, args); e != nil {
		return e
	}
	out, logPath, e := openLog("test", p.race)
	if e != nil {
		return e
	}
	defer out.Close()
	return p.run(out, logPath)
}

// run is the pipeline itself: vet, then test, both on the vendored tree so a
// stray GOFLAGS cannot bypass the patched dependencies.
func (p *pipeline) run(out *tee, logPath string) error {
	tags, err := p.testBuildTags()
	if err != nil {
		return err
	}
	pkgs := strings.Fields(p.packages)
	if len(pkgs) == 0 {
		pkgs = []string{"./..."}
	}
	pkgLabel := strings.Join(pkgs, " ")
	if p.vet {
		fmt.Fprintf(out, "== go vet -mod=vendor %s\n", pkgLabel)
		arguments := []string{"vet", "-mod=vendor"}
		arguments = append(arguments, "-tags", tags)
		if e := step(out, "go", append(arguments, pkgs...)...); e != nil {
			fmt.Fprintf(out, "\n静态检查失败：%s\n", logPath)
			return errors.New("go vet 失败")
		}
	}
	args := []string{"test", "-mod=vendor", "-timeout", p.timeout.String()}
	if p.nocache {
		args = append(args, "-count=1")
	}
	if p.failfast {
		args = append(args, "-failfast")
	}
	if p.verbose {
		args = append(args, "-v")
	}
	args = append(args, "-tags", tags, "-ldflags", project.RuntimeLinkFlags)
	if p.serial {
		// Several suites assert on timing windows; running packages in parallel
		// makes those windows depend on what else the machine is doing.
		args = append(args, "-p", "1")
	}
	if p.race {
		args = append(args, "-race")
	}
	if p.short {
		args = append(args, "-short")
	}
	if p.runPattern != "" {
		args = append(args, "-run", p.runPattern)
	}
	fmt.Fprintf(out, "\n== go %s %s\n", strings.Join(args, " "), pkgLabel)
	if e := step(out, "go", append(args, pkgs...)...); e != nil {
		fmt.Fprintf(out, "\n测试失败：%s\n", logPath)
		return errors.New("go test 失败")
	}
	fmt.Fprintf(out, "\n全部通过：%s\n", logPath)
	return nil
}

// openLog makes the run's log under build/logs, which is ignored like the rest
// of build/, and returns the writer that feeds both it and the terminal.
func openLog(prefix string, race bool) (*tee, string, error) {
	if _, e := project.Chdir(); e != nil {
		return nil, "", e
	}
	logDir := filepath.Join("build", "logs")
	if e := os.MkdirAll(logDir, 0o755); e != nil {
		return nil, "", e
	}
	name := prefix + "-" + time.Now().Format("20060102-150405")
	if race {
		name += "-race"
	}
	log, e := os.CreateTemp(logDir, name+"-*.log")
	if e != nil {
		return nil, "", e
	}
	return &tee{file: log, stdout: os.Stdout}, log.Name(), nil
}

// tee writes to the log and the terminal, so the log stays authoritative while
// the run is still visible.
type tee struct {
	file, stdout *os.File
}

func (t *tee) Write(b []byte) (int, error) {
	if _, e := t.stdout.Write(b); e != nil {
		return 0, e
	}
	return t.file.Write(b)
}

// Close closes the log file; the terminal stays open.
func (t *tee) Close() error { return t.file.Close() }

// step runs one command, sending its output through the log.
func step(out *tee, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Stdout, cmd.Stderr = out, out
	return cmd.Run()
}
