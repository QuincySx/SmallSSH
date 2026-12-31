package desktop

import (
	"crypto/ed25519"
	"crypto/rand"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
	"sshclient/internal/core/vault"
	"sshclient/internal/model/identitymodel"
)

func TestBuildDeployPublicKeyScriptValidatesAndEncodesSafely(t *testing.T) {
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	pubLine := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sshPub)))

	script, err := buildDeployPublicKeyScript(pubLine, "MacBook Key")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(script, "authorized_keys") || !strings.Contains(script, "chmod 700") || !strings.Contains(script, "chmod 600") {
		t.Fatalf("deploy script missing safe permissions or target: %s", script)
	}
	if _, err := buildDeployPublicKeyScript("not-a-valid-ssh-key; rm -rf /", "bad"); err == nil {
		t.Fatal("expected invalid public key to be rejected")
	}
}

func TestDeployPublicKeyToHostRunsExecAndSwitchesProfile(t *testing.T) {
	h := newConnectionFlowHarness(t)
	profile := h.fixture.Profile()
	if err := h.a.client.SaveConnection(h.ctx, vault.ProfileChange{Profile: profile}, h.server.OwnerVault()); err != nil {
		t.Fatal(err)
	}
	h.a.connections = h.server.OwnerVault().Summaries()

	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	key := identitymodel.Key{
		ID:          "k1",
		Name:        "Dev Key",
		Fingerprint: ssh.FingerprintSHA256(sshPub),
		PublicKey:   strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sshPub))),
	}

	// Render identity settings with key deploy panel open.
	h.a.settingsSection = settingsIdentities
	h.a.identities.loaded = true
	h.a.identities.state = identitymodel.State{Supported: true, Keys: []identitymodel.Key{key}}
	h.a.identities.deploy = keyDeployState{keyID: key.ID, hostID: profile.ID}
	tt := settingsTester(h.a, 960, 720)
	if !tt.HasText("部署到服务器") || !tt.HasText("确认部署") {
		t.Fatal("identity settings did not render deploy panel")
	}

	// Switch host to managed key updates the profile via broker RPC.
	h.a.switchHostToManagedKey(profile.ID, key)
	h.wait(func() bool { return !h.a.identities.deploy.busy && h.a.identities.deploy.message != "" })
	if h.a.identities.deploy.errMsg != "" {
		t.Fatalf("switchHostToManagedKey failed: %s", h.a.identities.deploy.errMsg)
	}
	updated, err := h.server.OwnerVault().Profile(profile.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Auth != "managed" || updated.AgentFingerprint != key.Fingerprint {
		t.Fatalf("profile not switched to managed key: auth=%q fp=%q", updated.Auth, updated.AgentFingerprint)
	}
}
