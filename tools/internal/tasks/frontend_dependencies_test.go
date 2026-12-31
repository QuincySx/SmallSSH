package tasks

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"sshclient/tools/internal/project"
)

func TestFrontendExcludesConnectionRuntimesWhileAllowingNativeRFB(t *testing.T) {
	if !forbiddenFrontendDependency("sshclient/internal/daemon/identityagent") {
		t.Fatal("native signing runtime may be linked into a frontend")
	}
	for _, path := range []string{"sshclient/internal/daemon/broker", "sshclient/internal/daemon/service", "sshclient/internal/daemon/sshconn", "sshclient/internal/daemon/netroute", "sshclient/pkg/ftp", "github.com/sagernet/sing", "github.com/sagernet/sing-box/outbound", "github.com/anytls/sing-anytls", "github.com/sagernet/ws", "github.com/sagernet/ws/wsutil"} {
		if !forbiddenFrontendDependency(path) {
			t.Errorf("frontend may link backend runtime %s", path)
		}
	}
	for _, path := range []string{"sshclient/pkg/rfb", "sshclient/pkg/rfb/linuxassist", "sshclient/pkg/rfbui"} {
		if forbiddenFrontendDependency(path) {
			t.Errorf("standalone VNC package rejected: %s", path)
		}
	}
}

func TestFrontendGateCoversSubpackagesAndTransportLibraries(t *testing.T) {
	for _, path := range []string{
		"sshclient/internal/daemon/broker/workspace",
		"sshclient/internal/daemon/service/quickunlock",
		"sshclient/internal/daemon/sshconn/internal/x",
		"sshclient/internal/daemon/netroute/embedded",
		"sshclient/internal/daemon/identityagent/usb",
		"sshclient/internal/daemon/terminalcodec",
		"sshclient/internal/daemon/terminalcodec/gbk",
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
		"sshclient/internal/model/sshdata",
		"sshclient/internal/model/sshkey",
		"sshclient/internal/model/serverops",
		"sshclient/internal/brokerclient",
		"sshclient/internal/model/fileattrs",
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
	for _, path := range []string{"sshclient/internal/core/vault", "sshclient/internal/core/vault/internal/x", "golang.org/x/crypto/argon2", "sshclient/internal/daemon/broker", "sshclient/internal/daemon/sshconn", "github.com/pkg/sftp"} {
		if !forbiddenProtocolDependency(path) {
			t.Errorf("protocol contract may link %s", path)
		}
	}
	for _, path := range []string{"sshclient/internal/core/vaultmodel", "sshclient/internal/model/sshdata", "sshclient/internal/core/approval", "golang.org/x/crypto/ssh"} {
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
	if err := verifyFrontendDependencies(&tee{file: log, stdout: log}, project.RuntimeTags); err != nil {
		data, _ := os.ReadFile(log.Name())
		t.Fatalf("%v\n%s", err, data)
	}
}

// Whole-layer rules: a package added under daemon or testkit is covered without
// a list edit, and the wire contract may not reach the UI or the fixtures.
func TestLayerGatesCoverWholeLayers(t *testing.T) {
	for _, path := range []string{"sshclient/internal/daemon/future/x", "sshclient/internal/testkit/future"} {
		if !forbiddenFrontendDependency(path) {
			t.Errorf("frontend may link %s", path)
		}
	}
	for _, path := range []string{"sshclient/internal/ui/desktop", "sshclient/internal/testkit/testserver", "sshclient/internal/core/vault"} {
		if !forbiddenProtocolDependency(path) {
			t.Errorf("protocol contract may link %s", path)
		}
	}
	if forbiddenProtocolDependency("sshclient/internal/core/vaultmodel") {
		t.Error("protocol contract rejects the vault data model")
	}
	if !layerViolation("sshclient/internal/ui/desktop", uiLayer) || layerViolation("sshclient/internal/uiharness", uiLayer) {
		t.Error("layer rule must match the ui subtree and not a sibling with the same prefix")
	}
	if !layerViolation("sshclient/internal/testkit", testkitLayer) {
		t.Error("layer rule missed the testkit root")
	}
	for _, path := range []string{"sshclient/internal/core/vault", "sshclient/internal/shared/client", "sshclient/internal/platform/localipc", "sshclient/internal/daemon/broker", "sshclient/internal/ui/desktop", "sshclient/internal/testkit/testserver"} {
		if !layerViolation(path, uiLayer, daemonLayer, coreLayer, platformLayer, sharedLayer, testkitLayer) {
			t.Errorf("the model layer may link %s", path)
		}
	}
	if layerViolation("sshclient/internal/model/connectcfg", uiLayer, daemonLayer, coreLayer, platformLayer, sharedLayer, testkitLayer) {
		t.Error("the model layer must be allowed to link itself")
	}
}

func TestStandaloneVNCGraphsEnforceBoundaries(t *testing.T) {
	okGraph := map[string][]string{
		"sshclient/pkg/rfb":             {"sshclient/pkg/rfb", "bufio", "compress/zlib", "crypto/des", "crypto/tls", "image/jpeg", "net"},
		"sshclient/pkg/rfb/linuxassist": {"sshclient/pkg/rfb/linuxassist", "fmt", "strings"},
		"sshclient/pkg/ftp":             {"sshclient/pkg/ftp", "bufio", "crypto/tls", "net", "net/textproto"},
		"sshclient/pkg/serial":          {"sshclient/pkg/serial", "os", "syscall"},
		"sshclient/pkg/rdp":             {"sshclient/pkg/rdp", "bufio", "crypto/tls", "encoding/asn1", "image", "net"},
		"sshclient/pkg/rfbui":           {"sshclient/pkg/rfbui", "sshclient/pkg/rfb", "github.com/egoist/mygo/ui", "net", "sync"},
		"sshclient/pkg/rdpui":           {"sshclient/pkg/rdpui", "sshclient/pkg/rdp", "github.com/egoist/mygo/ui", "net", "sync"},
	}
	if err := validateStandaloneVNCGraphs(okGraph); err != nil {
		t.Fatalf("valid standalone VNC/FTP graph rejected: %v", err)
	}
	for _, bad := range []string{"sshclient/internal/core/vault", "sshclient/internal/ui/desktop", "golang.org/x/crypto/ssh", "github.com/egoist/mygo/ui"} {
		badGraph := map[string][]string{
			"sshclient/pkg/rfb":             {"sshclient/pkg/rfb", "net", bad},
			"sshclient/pkg/rfb/linuxassist": {"sshclient/pkg/rfb/linuxassist", "fmt"},
			"sshclient/pkg/ftp":             {"sshclient/pkg/ftp", "net"},
			"sshclient/pkg/serial":          {"sshclient/pkg/serial", "os"},
			"sshclient/pkg/rdp":             {"sshclient/pkg/rdp", "net"},
			"sshclient/pkg/rfbui":           {"sshclient/pkg/rfbui", "sshclient/pkg/rfb", "github.com/egoist/mygo/ui"},
			"sshclient/pkg/rdpui":           {"sshclient/pkg/rdpui", "sshclient/pkg/rdp", "github.com/egoist/mygo/ui"},
		}
		if err := validateStandaloneVNCGraphs(badGraph); err == nil {
			t.Errorf("pkg/rfb accepted disallowed dependency %s", bad)
		}
		badFTP := map[string][]string{
			"sshclient/pkg/rfb":             {"sshclient/pkg/rfb", "net"},
			"sshclient/pkg/rfb/linuxassist": {"sshclient/pkg/rfb/linuxassist", "fmt"},
			"sshclient/pkg/ftp":             {"sshclient/pkg/ftp", "net", bad},
			"sshclient/pkg/serial":          {"sshclient/pkg/serial", "os"},
			"sshclient/pkg/rdp":             {"sshclient/pkg/rdp", "net"},
			"sshclient/pkg/rfbui":           {"sshclient/pkg/rfbui", "sshclient/pkg/rfb", "github.com/egoist/mygo/ui"},
			"sshclient/pkg/rdpui":           {"sshclient/pkg/rdpui", "sshclient/pkg/rdp", "github.com/egoist/mygo/ui"},
		}
		if err := validateStandaloneVNCGraphs(badFTP); err == nil {
			t.Errorf("pkg/ftp accepted disallowed dependency %s", bad)
		}
	}
	for _, bad := range []string{"sshclient/internal/core/vault", "sshclient/internal/ui/desktop", "sshclient/internal/ui/localize", "sshclient/internal/daemon/broker", "github.com/sagernet/ws"} {
		badGraph := map[string][]string{
			"sshclient/pkg/rfb":             {"sshclient/pkg/rfb", "net"},
			"sshclient/pkg/rfb/linuxassist": {"sshclient/pkg/rfb/linuxassist", "fmt"},
			"sshclient/pkg/ftp":             {"sshclient/pkg/ftp", "net"},
			"sshclient/pkg/serial":          {"sshclient/pkg/serial", "os"},
			"sshclient/pkg/rdp":             {"sshclient/pkg/rdp", "net"},
			"sshclient/pkg/rfbui":           {"sshclient/pkg/rfbui", "sshclient/pkg/rfb", "github.com/egoist/mygo/ui", bad},
			"sshclient/pkg/rdpui":           {"sshclient/pkg/rdpui", "sshclient/pkg/rdp", "github.com/egoist/mygo/ui"},
		}
		if err := validateStandaloneVNCGraphs(badGraph); err == nil {
			t.Errorf("pkg/rfbui accepted disallowed dependency %s", bad)
		}
	}
}
