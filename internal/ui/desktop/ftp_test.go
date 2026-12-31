package desktop

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"sshclient/internal/core/vault"
	"sshclient/internal/model/connectcfg"
)

func TestFTPConnectionFormDefaultsAndValidation(t *testing.T) {
	a := &app{online: true}
	a.newConnection()
	if a.form.Protocol != "" || a.port != "22" {
		t.Fatalf("expected SSH defaults, got proto=%q port=%q", a.form.Protocol, a.port)
	}

	// Switch to anonymous plain FTP: no fingerprint or password required, default port 21.
	a.form.Protocol = "ftp"
	a.port = "21"
	a.form.Host = "127.0.0.1"
	a.form.Auth = "anonymous"
	a.form.User = ""
	change, ok := a.connectionDraft()
	if !ok {
		t.Fatalf("anonymous plain FTP draft should validate cleanly, errors=%v", a.connection.errors)
	}
	if change.Profile.User != "anonymous" || change.Profile.Protocol != "ftp" || change.Profile.Port != 21 {
		t.Fatalf("unexpected anonymous FTP draft: %+v", change.Profile)
	}
	if err := vault.Validate(change.Profile); err != nil {
		t.Fatalf("plain FTP profile should pass vault.Validate without fingerprint: %v", err)
	}

	// Explicit FTPS requires a verified certificate fingerprint before dialing.
	a.form.Protocol = "ftpes"
	a.form.Auth = "password"
	a.form.User = "alice"
	changeFTPS, ok := a.connectionDraft()
	if !ok {
		t.Fatalf("FTPS draft should validate for saving, errors=%v", a.connection.errors)
	}
	if err := vault.Validate(changeFTPS.Profile); err == nil {
		t.Fatal("untrusted FTPS profile should require a certificate fingerprint before dialing")
	}

	// Connection editor hides SSH-only terminal settings for FTP connections.
	sections := a.activeConnectionSections()
	for _, s := range sections {
		if s.id == connectionTerminal {
			t.Fatal("FTP connection editor should hide SSH terminal settings section")
		}
	}
}

func TestFTPConnectionEmptyWorkspaceAndTrustPlan(t *testing.T) {
	plainFTP := vault.Summary{ID: "ftp-plain", Name: "Local NAS", Protocol: "ftp", Host: "10.10.1.5", Port: 21, User: "anonymous", Auth: "anonymous"}
	ftpsHost := vault.Summary{ID: "ftp-tls", Name: "Secure NAS", Protocol: "ftpes", Host: "10.10.1.6", Port: 21, User: "admin", Auth: "password"}

	a := &app{
		online:      true,
		selected:    plainFTP.ID,
		connections: []vault.Summary{plainFTP, ftpsHost},
	}

	// Unprobed FTP connection probes once (to auto-detect FTPS vs plain FTP);
	// once confirmed plain FTP, subsequent opens need 0 trust steps.
	steps, err := a.connectionTrustPlan(plainFTP.ID, connectcfg.RouteSelection{})
	if err != nil || len(steps) != 1 || steps[0].target.ID != plainFTP.ID {
		t.Fatalf("unprobed FTP should probe once for auto-FTPS detection, got %+v err=%v", steps, err)
	}
	a.ftpPlainConfirmed = map[string]bool{plainFTP.ID: true}
	steps, err = a.connectionTrustPlan(plainFTP.ID, connectcfg.RouteSelection{})
	if err != nil || len(steps) != 0 {
		t.Fatalf("confirmed plain FTP should need 0 trust steps, got %d err=%v", len(steps), err)
	}
	steps, err = a.connectionTrustPlan(ftpsHost.ID, connectcfg.RouteSelection{})
	if err != nil || len(steps) != 1 || steps[0].target.ID != ftpsHost.ID {
		t.Fatalf("untrusted FTPS should need 1 trust step, got %+v err=%v", steps, err)
	}

	// Empty workspace card adapts seamlessly to FTP without showing "连接终端".
	tt := ui.NewTester(func(c *ui.Context) {
		a.emptyTerminalGroup(c)
	}, 640, 400)
	if !tt.HasText("打开文件管理") {
		t.Fatal("expected FTP empty workspace card to show 打开文件管理")
	}
	if tt.HasText("连接终端") {
		t.Fatal("FTP empty workspace card should not show 连接终端")
	}
}
