package tasks

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"sshclient/tools/internal/project"
	"strings"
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

func verifyFrontendDependencies(out *tee) error {
	for _, t := range frontendTargets {
		for _, cgo := range []string{"1", "0"} {
			for _, entry := range []string{"./cmd/desktop", "./cmd/ssh-client"} {
				cmd := exec.Command("go", "list", "-mod=vendor", "-tags", project.RuntimeTags, "-deps", "-f", "{{.ImportPath}}", entry)
				cmd.Env = proxyProbeEnv(os.Environ(), map[string]string{"GOOS": t.goos, "GOARCH": t.goarch, "CGO_ENABLED": cgo})
				var result bytes.Buffer
				cmd.Stdout = &result
				cmd.Stderr = out
				if err := cmd.Run(); err != nil {
					return fmt.Errorf("前端依赖图检查 %s（%s，CGO_ENABLED=%s）: %w", entry, t, cgo, err)
				}
				for _, path := range strings.Fields(result.String()) {
					if forbiddenFrontendDependency(path) {
						return fmt.Errorf("前端 %s（%s，CGO_ENABLED=%s）不得编入连接后端: %s", entry, t, cgo, path)
					}
				}
			}
		}
		fmt.Fprintf(out, "== %s 前端依赖图通过：无 broker/SSH/SFTP/代理运行时\n", t)
	}
	return nil
}

func forbiddenFrontendDependency(path string) bool {
	// This standalone WebSocket codec bridges noVNC to a fixed loopback
	// tunnel; it has no SSH or proxy core dependency. All other sagernet
	// packages remain backend-only.
	if path == "github.com/sagernet/ws" || path == "github.com/sagernet/ws/wsutil" {
		return false
	}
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

func verifyProtocolContractDependencies(out *tee) error {
	cmd := exec.Command("go", "list", "-mod=vendor", "-tags", project.RuntimeTags, "-deps", "-f", "{{.ImportPath}}", "./internal/shared/protocol")
	var result bytes.Buffer
	cmd.Stdout = &result
	cmd.Stderr = out
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("协议契约依赖图检查: %w", err)
	}
	for _, path := range strings.Fields(result.String()) {
		if forbiddenProtocolDependency(path) {
			return fmt.Errorf("internal/shared/protocol 不得依赖存储引擎、界面、测试夹具或连接后端: %s", path)
		}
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
	uiBelowLayers = []string{"./internal/daemon/...", "./internal/core/...", "./internal/platform/...", "./internal/shared/...", "./internal/model/..."}
	binaryEntries = []string{"./cmd/smallsshd", "./cmd/ssh-client"}
	modelLayer    = []string{"./internal/model/..."}
	coreAndBelow  = []string{"./internal/core/...", "./internal/platform/..."}
	noDaemon      = []string{"./internal/core/...", "./internal/platform/...", "./internal/shared/...", "./internal/model/..."}
	uiLayer       = "sshclient/internal/ui"
	daemonLayer   = "sshclient/internal/daemon"
	coreLayer     = "sshclient/internal/core"
	platformLayer = "sshclient/internal/platform"
	sharedLayer   = "sshclient/internal/shared"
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

func verifyLayerDependencies(out *tee) error {
	for _, t := range frontendTargets {
		checks := []struct {
			patterns  []string
			forbidden []string
		}{
			{uiBelowLayers, []string{uiLayer}},
			{binaryEntries, []string{uiLayer, testkitLayer}},
			{modelLayer, []string{uiLayer, daemonLayer, coreLayer, platformLayer, sharedLayer, testkitLayer}},
			{coreAndBelow, []string{sharedLayer}},
			{noDaemon, []string{daemonLayer}},
		}
		for _, check := range checks {
			args := append([]string{"list", "-mod=vendor", "-tags", project.RuntimeTags, "-deps", "-f", "{{.ImportPath}}"}, check.patterns...)
			cmd := exec.Command("go", args...)
			cmd.Env = proxyProbeEnv(os.Environ(), map[string]string{"GOOS": t.goos, "GOARCH": t.goarch})
			var result bytes.Buffer
			cmd.Stdout = &result
			cmd.Stderr = out
			if err := cmd.Run(); err != nil {
				return fmt.Errorf("层级依赖图检查 %s（%s）: %w", strings.Join(check.patterns, " "), t, err)
			}
			for _, path := range strings.Fields(result.String()) {
				if layerViolation(path, check.forbidden...) {
					return fmt.Errorf("层级依赖违规（%s）：%s 不得依赖 %s", t, strings.Join(check.patterns, " "), path)
				}
			}
		}
		fmt.Fprintf(out, "== %s 层级依赖图通过：底层不依赖 ui，cmd 不依赖 ui 与 testkit，model 不依赖其他层，core 与 platform 不依赖 shared，底层不依赖 daemon\n", t)
	}
	return nil
}
