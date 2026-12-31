package tasks

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
)

// frontendTargets are the release platforms of both frontends. Build tags and
// cgo select different files per platform, so one host's graph proves nothing
// about another's.
var frontendTargets = []target{{"darwin", "arm64"}, {"linux", "amd64"}, {"windows", "amd64"}}

// Whole layers are matched with their subpackages, so a new package under
// internal/daemon or internal/testkit cannot slip past the gate. The daemon
// layer is the background service's code; testkit is test fixtures.
var forbiddenFrontendPackages = []string{
	"sshclient/internal/daemon",
	"sshclient/internal/testkit",
	"sshclient/pkg/ftp",
	"github.com/pkg/sftp",
	"google.golang.org/grpc",
	"github.com/refraction-networking/utls",
}

var forbiddenFrontendPrefixes = []string{
	"github.com/sagernet/",
	"github.com/anytls/",
	"github.com/metacubex/",
	"github.com/quic-go/",
	"github.com/caddyserver/",
}

type listedPackage struct {
	ImportPath string   `json:"ImportPath"`
	Deps       []string `json:"Deps"`
}

func listPackageGraphs(tags string, env map[string]string, patterns ...string) (map[string][]string, error) {
	args := append([]string{"list", "-mod=vendor", "-tags", tags, "-json"}, patterns...)
	cmd := exec.Command("go", args...)
	if len(env) > 0 {
		cmd.Env = proxyProbeEnv(os.Environ(), env)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return nil, fmt.Errorf("%w: %s", err, msg)
		}
		return nil, err
	}
	dec := json.NewDecoder(&stdout)
	graphs := make(map[string][]string)
	for {
		var pkg listedPackage
		if err := dec.Decode(&pkg); err != nil {
			if err == io.EOF {
				break
			}
			return nil, err
		}
		all := make([]string, 0, len(pkg.Deps)+1)
		all = append(all, pkg.ImportPath)
		all = append(all, pkg.Deps...)
		graphs[pkg.ImportPath] = all
	}
	return graphs, nil
}

// verifyDependencyGraphs runs all frontend, protocol, and layer dependency
// checks in a single concurrent batch of `go list -json` queries (3 targets ×
// layer/protocol graph + 3 targets × 2 CGO frontend graphs) instead of 28
// sequential `go list` subprocesses.
func verifyDependencyGraphs(out *tee, tags string) error {
	frontendErrs := make([]error, len(frontendTargets))
	layerErrs := make([]error, len(frontendTargets))
	var protocolErr, rfbErr error

	var wg sync.WaitGroup
	for i, t := range frontendTargets {
		i, t := i, t
		wg.Add(2)
		go func() {
			defer wg.Done()
			frontendErrs[i] = checkFrontendTarget(t, tags)
		}()
		go func() {
			defer wg.Done()
			graphs, err := listPackageGraphs(tags, map[string]string{"GOOS": t.goos, "GOARCH": t.goarch},
				"./cmd/smallsshd", "./cmd/ssh-client", "./internal/...")
			if err != nil {
				layerErrs[i] = fmt.Errorf("层级依赖图检查（%s）: %w", t, err)
				return
			}
			layerErrs[i] = validateLayerGraphs(t, graphs)
		}()
	}
	wg.Add(2)
	go func() {
		defer wg.Done()
		graphs, err := listPackageGraphs(tags, nil, "./internal/shared/protocol")
		if err != nil {
			protocolErr = fmt.Errorf("协议契约依赖图检查: %w", err)
			return
		}
		protocolErr = validateProtocolGraph(graphs)
	}()
	go func() {
		defer wg.Done()
		graphs, err := listPackageGraphs(tags, nil, "./pkg/rfb/...", "./pkg/rfbui", "./pkg/ftp/...", "./pkg/serial/...", "./pkg/rdp/...", "./pkg/rdpui")
		if err != nil {
			rfbErr = fmt.Errorf("pkg/rfb、pkg/rfbui、pkg/ftp、pkg/serial、pkg/rdp 与 pkg/rdpui 独立依赖图检查: %w", err)
			return
		}
		rfbErr = validateStandaloneVNCGraphs(graphs)
	}()
	wg.Wait()

	for i, t := range frontendTargets {
		if frontendErrs[i] != nil {
			return frontendErrs[i]
		}
		fmt.Fprintf(out, "== %s 前端依赖图通过：无 broker/SSH/SFTP/代理运行时\n", t)
	}
	if protocolErr != nil {
		return protocolErr
	}
	fmt.Fprintln(out, "== internal/shared/protocol 依赖图通过：无保险库引擎、界面、测试夹具、argon2 或连接后端")
	if rfbErr != nil {
		return rfbErr
	}
	fmt.Fprintln(out, "== pkg/rfb/...、pkg/ftp/...、pkg/serial/...、pkg/rdp/...（纯标准库）与 pkg/rfbui、pkg/rdpui（零 internal）独立依赖图通过")
	for i, t := range frontendTargets {
		if layerErrs[i] != nil {
			return layerErrs[i]
		}
		fmt.Fprintf(out, "== %s 层级依赖图通过：底层不依赖 ui，cmd 不依赖 ui 与 testkit，model 不依赖其他层，core 与 platform 不依赖 shared，底层不依赖 daemon\n", t)
	}
	return nil
}

func checkFrontendTarget(t target, tags string) error {
	var wg sync.WaitGroup
	cgoValues := []string{"1", "0"}
	errs := make([]error, len(cgoValues))
	for idx, cgo := range cgoValues {
		idx, cgo := idx, cgo
		wg.Add(1)
		go func() {
			defer wg.Done()
			graphs, err := listPackageGraphs(tags, map[string]string{"GOOS": t.goos, "GOARCH": t.goarch, "CGO_ENABLED": cgo},
				"./cmd/desktop", "./cmd/ssh-client")
			if err != nil {
				errs[idx] = fmt.Errorf("前端依赖图检查（%s，CGO_ENABLED=%s）: %w", t, cgo, err)
				return
			}
			for _, entry := range []string{"sshclient/cmd/desktop", "sshclient/cmd/ssh-client"} {
				deps, ok := graphs[entry]
				if !ok {
					errs[idx] = fmt.Errorf("前端依赖图缺少入口包 %s（%s，CGO_ENABLED=%s）", entry, t, cgo)
					return
				}
				for _, path := range deps {
					if forbiddenFrontendDependency(path) {
						errs[idx] = fmt.Errorf("前端 %s（%s，CGO_ENABLED=%s）不得编入连接后端: %s", entry, t, cgo, path)
						return
					}
				}
			}
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

func verifyFrontendDependencies(out *tee, tags string) error {
	errs := make([]error, len(frontendTargets))
	var wg sync.WaitGroup
	for i, t := range frontendTargets {
		i, t := i, t
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = checkFrontendTarget(t, tags)
		}()
	}
	wg.Wait()
	for i, t := range frontendTargets {
		if errs[i] != nil {
			return errs[i]
		}
		fmt.Fprintf(out, "== %s 前端依赖图通过：无 broker/SSH/SFTP/代理运行时\n", t)
	}
	return nil
}

func forbiddenFrontendDependency(path string) bool {
	for _, p := range forbiddenFrontendPackages {
		if path == p || strings.HasPrefix(path, p+"/") {
			return true
		}
	}
	for _, p := range forbiddenFrontendPrefixes {
		if strings.HasPrefix(path, p) {
			return true
		}
	}
	return false
}

// The wire contract describes profiles, routes and requests; it must not link
// the engine that stores or encrypts them, the UI, the test fixtures, nor any
// connection backend. Package vaultmodel carries the shared data types so this
// holds.
var forbiddenProtocolPackages = []string{
	"sshclient/internal/core/vault",
	"sshclient/internal/ui",
	"golang.org/x/crypto/argon2",
}

func forbiddenProtocolDependency(path string) bool {
	for _, p := range forbiddenProtocolPackages {
		if path == p || strings.HasPrefix(path, p+"/") {
			return true
		}
	}
	return forbiddenFrontendDependency(path)
}

func validateProtocolGraph(graphs map[string][]string) error {
	deps, ok := graphs["sshclient/internal/shared/protocol"]
	if !ok {
		return fmt.Errorf("协议契约依赖图缺少入口包 sshclient/internal/shared/protocol")
	}
	for _, path := range deps {
		if forbiddenProtocolDependency(path) {
			return fmt.Errorf("internal/shared/protocol 不得依赖存储引擎、界面、测试夹具或连接后端: %s", path)
		}
	}
	return nil
}

func verifyProtocolContractDependencies(out *tee, tags string) error {
	graphs, err := listPackageGraphs(tags, nil, "./internal/shared/protocol")
	if err != nil {
		return fmt.Errorf("协议契约依赖图检查: %w", err)
	}
	if err := validateProtocolGraph(graphs); err != nil {
		return err
	}
	fmt.Fprintln(out, "== internal/shared/protocol 依赖图通过：无保险库引擎、界面、测试夹具、argon2 或连接后端")
	return nil
}

// Layers below the UI never link it, the two binaries never link the UI or the
// test fixtures, internal/model is the bottom layer and links no other internal
// layer, and core and platform never link shared or the daemon, whatever the
// platform. The check runs the transitive graph, so a violation hidden behind
// an intermediate package is still found.
var (
	uiLayer       = "sshclient/internal/ui"
	daemonLayer   = "sshclient/internal/daemon"
	coreLayer     = "sshclient/internal/core"
	platformLayer = "sshclient/internal/platform"
	sharedLayer   = "sshclient/internal/shared"
	modelLayerPkg = "sshclient/internal/model"
	testkitLayer  = "sshclient/internal/testkit"
)

func layerViolation(path string, forbidden ...string) bool {
	for _, p := range forbidden {
		if path == p || strings.HasPrefix(path, p+"/") {
			return true
		}
	}
	return false
}

func matchesLayerPrefix(pkg string, prefixes ...string) bool {
	return layerViolation(pkg, prefixes...)
}

func validateStandaloneVNCGraphs(graphs map[string][]string) error {
	for _, stdlibPkg := range []string{"sshclient/pkg/rfb", "sshclient/pkg/rfb/linuxassist", "sshclient/pkg/ftp", "sshclient/pkg/serial", "sshclient/pkg/rdp"} {
		deps, ok := graphs[stdlibPkg]
		if !ok {
			return fmt.Errorf("独立协议包依赖图缺少入口包 %s", stdlibPkg)
		}
		for _, path := range deps {
			if path == stdlibPkg || strings.HasPrefix(path, "sshclient/pkg/rfb/") && path == stdlibPkg {
				continue
			}
			if strings.HasPrefix(path, "sshclient/") {
				return fmt.Errorf("%s 必须保持独立可复用，不得依赖本仓包: %s", stdlibPkg, path)
			}
			first, _, _ := strings.Cut(path, "/")
			if strings.Contains(first, ".") {
				return fmt.Errorf("%s 必须保持零外部依赖，不得依赖第三方包: %s", stdlibPkg, path)
			}
		}
	}
	for _, uiSpec := range []struct {
		pkg      string
		protocol string
	}{
		{"sshclient/pkg/rfbui", "sshclient/pkg/rfb"},
		{"sshclient/pkg/rdpui", "sshclient/pkg/rdp"},
	} {
		uiDeps, ok := graphs[uiSpec.pkg]
		if !ok {
			return fmt.Errorf("独立 UI 依赖图缺少入口包 %s", uiSpec.pkg)
		}
		for _, path := range uiDeps {
			if path == uiSpec.pkg || path == uiSpec.protocol {
				continue
			}
			if strings.HasPrefix(path, "sshclient/") {
				return fmt.Errorf("%s 必须与 SmallSSH 业务解耦，不得依赖本仓内部包: %s", uiSpec.pkg, path)
			}
			if forbiddenFrontendDependency(path) {
				return fmt.Errorf("%s 不得依赖后端或代理运行时: %s", uiSpec.pkg, path)
			}
		}
	}
	return nil
}

func validateLayerGraphs(t target, graphs map[string][]string) error {
	rules := []struct {
		label     string
		match     func(pkg string) bool
		forbidden []string
	}{
		{
			label: "底层",
			match: func(pkg string) bool {
				return matchesLayerPrefix(pkg, daemonLayer, coreLayer, platformLayer, sharedLayer, modelLayerPkg)
			},
			forbidden: []string{uiLayer},
		},
		{
			label:     "cmd/smallsshd 与 cmd/ssh-client",
			match:     func(pkg string) bool { return pkg == "sshclient/cmd/smallsshd" || pkg == "sshclient/cmd/ssh-client" },
			forbidden: []string{uiLayer, testkitLayer},
		},
		{
			label:     "internal/model",
			match:     func(pkg string) bool { return matchesLayerPrefix(pkg, modelLayerPkg) },
			forbidden: []string{uiLayer, daemonLayer, coreLayer, platformLayer, sharedLayer, testkitLayer},
		},
		{
			label:     "internal/core 与 internal/platform",
			match:     func(pkg string) bool { return matchesLayerPrefix(pkg, coreLayer, platformLayer) },
			forbidden: []string{sharedLayer},
		},
		{
			label: "底层（非 daemon）",
			match: func(pkg string) bool {
				return matchesLayerPrefix(pkg, coreLayer, platformLayer, sharedLayer, modelLayerPkg)
			},
			forbidden: []string{daemonLayer},
		},
	}
	for _, required := range []string{"sshclient/cmd/smallsshd", "sshclient/cmd/ssh-client"} {
		if _, ok := graphs[required]; !ok {
			return fmt.Errorf("层级依赖图缺少入口包 %s（%s）", required, t)
		}
	}
	matchedRule := make([]bool, len(rules))
	for pkg, deps := range graphs {
		for idx, rule := range rules {
			if !rule.match(pkg) {
				continue
			}
			matchedRule[idx] = true
			for _, dep := range deps {
				if layerViolation(dep, rule.forbidden...) {
					return fmt.Errorf("层级依赖违规（%s）：%s（%s）不得依赖 %s", t, pkg, rule.label, dep)
				}
			}
		}
	}
	for idx, ok := range matchedRule {
		if !ok {
			return fmt.Errorf("层级依赖图未匹配任何 %s 包（%s）", rules[idx].label, t)
		}
	}
	return nil
}

func verifyLayerDependencies(out *tee, tags string) error {
	errs := make([]error, len(frontendTargets))
	var wg sync.WaitGroup
	for i, t := range frontendTargets {
		i, t := i, t
		wg.Add(1)
		go func() {
			defer wg.Done()
			graphs, err := listPackageGraphs(tags, map[string]string{"GOOS": t.goos, "GOARCH": t.goarch},
				"./cmd/smallsshd", "./cmd/ssh-client", "./internal/...")
			if err != nil {
				errs[i] = fmt.Errorf("层级依赖图检查（%s）: %w", t, err)
				return
			}
			errs[i] = validateLayerGraphs(t, graphs)
		}()
	}
	wg.Wait()
	for i, t := range frontendTargets {
		if errs[i] != nil {
			return errs[i]
		}
		fmt.Fprintf(out, "== %s 层级依赖图通过：底层不依赖 ui，cmd 不依赖 ui 与 testkit，model 不依赖其他层，core 与 platform 不依赖 shared，底层不依赖 daemon\n", t)
	}
	return nil
}
