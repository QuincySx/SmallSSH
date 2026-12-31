package desktop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"sshclient/internal/core/vault"
	"sshclient/internal/model/snippet"
)

func TestDataBackupSSHConfigImportExportAndEncryptedRestore(t *testing.T) {
	h := newConnectionFlowHarness(t)
	h.a.settingsSection = settingsData

	// Create a synthetic ~/.ssh/config file with concrete hosts and a wildcard.
	cfgPath := filepath.Join(t.TempDir(), "config")
	cfgContent := `
Host *
    User ops

Host app-one
    HostName 10.10.0.10
    Port 2222

Host app-two
    HostName 10.10.0.20
    ProxyJump app-one

Host *.wildcard
    HostName 10.10.0.99
`
	if err := os.WriteFile(cfgPath, []byte(cfgContent), 0600); err != nil {
		t.Fatal(err)
	}
	h.a.loadSSHConfigPreview(cfgPath)
	h.wait(func() bool { return !h.a.dataBackup.busy && len(h.a.dataBackup.sshItems) > 0 })
	if len(h.a.dataBackup.sshItems) != 2 {
		t.Fatalf("expected 2 concrete SSH config entries, got %+v", h.a.dataBackup.sshItems)
	}
	h.a.applySSHConfigImport()
	h.wait(func() bool { return !h.a.dataBackup.busy && h.a.dataBackup.message != "" })
	if h.a.dataBackup.errMsg != "" {
		t.Fatalf("SSH config import failed: %s", h.a.dataBackup.errMsg)
	}
	summaries := h.server.OwnerVault().Summaries()
	if len(summaries) != 2 {
		t.Fatalf("expected 2 saved connections after import, got %d", len(summaries))
	}
	h.a.connections = summaries

	// Export SSH config must include non-secret host metadata and preserve ProxyJump.
	exported := h.a.exportSSHConfigText()
	if !strings.Contains(exported, "Host app-one") || !strings.Contains(exported, "Port 2222") || !strings.Contains(exported, "ProxyJump app-one") {
		t.Fatalf("exported SSH config missing expected directives:\n%s", exported)
	}

	// Test encrypted backup preview & restore into the running broker.
	backupDir := t.TempDir()
	backupVaultPath := filepath.Join(backupDir, "source-vault.json")
	masterPass := []byte("synthetic source master pass")
	backupPass := []byte("synthetic backup secret pass")
	src, err := vault.New(masterPass)
	if err != nil {
		t.Fatal(err)
	}
	if err := src.SaveProfile(backupVaultPath, vault.Profile{ID: "backup-srv", Name: "Backup Host", Host: "10.20.0.5", Port: 22, User: "admin", Auth: "password", Password: "synthetic-secret"}); err != nil {
		t.Fatal(err)
	}
	if err := src.SaveSnippet(backupVaultPath, snippet.Command{ID: "bk-cmd", Name: "Uptime", Group: "Ops", Body: "uptime"}, false); err != nil {
		t.Fatal(err)
	}
	src.Close()

	blob, err := vault.ExportBackup(backupVaultPath, masterPass, backupPass)
	if err != nil {
		t.Fatal(err)
	}
	backupFile := filepath.Join(backupDir, "smallssh.backup")
	if err := os.WriteFile(backupFile, blob, 0600); err != nil {
		t.Fatal(err)
	}
	h.a.dataBackup.restorePath = backupFile
	h.a.dataBackup.restorePass = string(backupPass)
	h.a.previewBackupRestore()
	h.wait(func() bool { return !h.a.dataBackup.busy && h.a.dataBackup.restoreData != nil })
	if h.a.dataBackup.restorePass != "" {
		t.Fatal("restore password was not cleared after decryption")
	}
	h.a.applyBackupRestore()
	h.wait(func() bool { return !h.a.dataBackup.busy && strings.Contains(h.a.dataBackup.message, "恢复完成") })
	if h.a.dataBackup.errMsg != "" {
		t.Fatalf("backup restore error: %s", h.a.dataBackup.errMsg)
	}
	if len(h.server.OwnerVault().Summaries()) != 3 {
		t.Fatalf("expected 3 connections after restore, got %d", len(h.server.OwnerVault().Summaries()))
	}
	if len(h.server.OwnerVault().Snippets()) != 1 {
		t.Fatalf("expected 1 snippet after restore, got %d", len(h.server.OwnerVault().Snippets()))
	}

	// Render settings category to make sure UI layout renders cleanly.
	tt := settingsTester(h.a, 960, 720)
	if !tt.HasText("SSH Config 导入与导出") || !tt.HasText("加密本地备份与恢复") {
		t.Fatal("data & backup settings UI did not render expected sections")
	}
}
