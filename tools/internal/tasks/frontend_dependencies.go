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

// Backend packages are matched with their subpackages; a new
// internal/sshconn/... package must not slip past the gate.
var forbiddenFrontendPackages = []string{
	"sshclient/internal/broker",
	"sshclient/internal/identityagent",
	"sshclient/internal/netroute",
	"sshclient/internal/service",
	"sshclient/internal/sshconn",
	"sshclient/internal/terminalcodec",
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
// the engine that stores or encrypts them, nor any connection backend. Package
// vaultmodel carries the shared data types so this holds.
var forbiddenProtocolPackages = []string{
	"sshclient/internal/vault",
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
	cmd := exec.Command("go", "list", "-mod=vendor", "-tags", project.RuntimeTags, "-deps", "-f", "{{.ImportPath}}", "./internal/protocol")
	var result bytes.Buffer
	cmd.Stdout = &result
	cmd.Stderr = out
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("协议契约依赖图检查: %w", err)
	}
	for _, path := range strings.Fields(result.String()) {
		if forbiddenProtocolDependency(path) {
			return fmt.Errorf("internal/protocol 不得依赖存储引擎或连接后端: %s", path)
		}
	}
	fmt.Fprintln(out, "== internal/protocol 依赖图通过：无保险库引擎、argon2 或连接后端")
	return nil
}
