package tasks

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestFrontendExcludesConnectionRuntimesWhileAllowingWebSocketCodec(t *testing.T) {
	if !forbiddenFrontendDependency("sshclient/internal/identityagent") {
		t.Fatal("native signing runtime may be linked into a frontend")
	}
	for _, path := range []string{"sshclient/internal/broker", "sshclient/internal/service", "sshclient/internal/sshconn", "sshclient/internal/netroute", "github.com/sagernet/sing", "github.com/sagernet/sing-box/outbound", "github.com/anytls/sing-anytls", "github.com/sagernet/ws/unknown"} {
		if !forbiddenFrontendDependency(path) {
			t.Errorf("frontend may link backend runtime %s", path)
		}
	}
	for _, path := range []string{"github.com/sagernet/ws", "github.com/sagernet/ws/wsutil", "sshclient/internal/vncview"} {
		if forbiddenFrontendDependency(path) {
			t.Errorf("standalone viewer dependency rejected: %s", path)
		}
	}
}

func TestFrontendGateCoversSubpackagesAndTransportLibraries(t *testing.T) {
	for _, path := range []string{
		"sshclient/internal/broker/workspace",
		"sshclient/internal/service/quickunlock",
		"sshclient/internal/sshconn/internal/x",
		"sshclient/internal/netroute/embedded",
		"sshclient/internal/identityagent/usb",
		"sshclient/internal/terminalcodec",
		"sshclient/internal/terminalcodec/gbk",
		"github.com/pkg/sftp",
		"github.com/pkg/sftp/internal/encoding/ssh/filexfer",
		"google.golang.org/grpc",
		"google.golang.org/grpc/credentials",
		"github.com/refraction-networking/utls",
		"github.com/refraction-networking/utls/dicttls",
		"github.com/metacubex/utls",
		"github.com/quic-go/quic-go",
		"github.com/caddyserver/certmagic",
	} {
		if !forbiddenFrontendDependency(path) {
			t.Errorf("frontend gate misses %s", path)
		}
	}
	// Exact-or-subpackage matching must not reject unrelated siblings that
	// merely share a name prefix.
	for _, path := range []string{
		"sshclient/internal/sshdata",
		"sshclient/internal/sshkey",
		"sshclient/internal/serverops",
		"sshclient/internal/brokerclient",
		"sshclient/internal/fileattrs",
		"github.com/pkg/sftpx",
		"google.golang.org/grpcfake",
		"google.golang.org/protobuf/proto",
		"golang.org/x/crypto/ssh",
	} {
		if forbiddenFrontendDependency(path) {
			t.Errorf("frontend gate rejects unrelated %s", path)
		}
	}
}

func TestProtocolContractExcludesStorageEngineAndBackends(t *testing.T) {
	for _, path := range []string{"sshclient/internal/vault", "sshclient/internal/vault/internal/x", "golang.org/x/crypto/argon2", "sshclient/internal/broker", "sshclient/internal/sshconn", "github.com/pkg/sftp"} {
		if !forbiddenProtocolDependency(path) {
			t.Errorf("protocol contract may link %s", path)
		}
	}
	for _, path := range []string{"sshclient/internal/vaultmodel", "sshclient/internal/sshdata", "sshclient/internal/approval", "golang.org/x/crypto/ssh"} {
		if forbiddenProtocolDependency(path) {
			t.Errorf("protocol contract rejects %s", path)
		}
	}
}

func TestFrontendGateCoversEveryReleasePlatform(t *testing.T) {
	var names []string
	for _, target := range frontendTargets {
		names = append(names, target.String())
	}
	for _, want := range []string{"darwin/arm64", "linux/amd64", "windows/amd64"} {
		if !slices.Contains(names, want) {
			t.Errorf("frontend gate skips %s: %v", want, names)
		}
	}
}

// The real graphs of the two frontends, for every release platform, are
// checked from this host exactly as `tools check` does.
func TestFrontendDependencyGraphsPassOnEveryPlatform(t *testing.T) {
	if testing.Short() {
		t.Skip("lists the full dependency graph for three platforms")
	}
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "cmd", "desktop")); err != nil {
		t.Skip("module root not found", err)
	}
	t.Chdir(root)
	log, err := os.CreateTemp(t.TempDir(), "frontend-*.log")
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	if err := verifyFrontendDependencies(&tee{file: log, stdout: log}); err != nil {
		data, _ := os.ReadFile(log.Name())
		t.Fatalf("%v\n%s", err, data)
	}
}
