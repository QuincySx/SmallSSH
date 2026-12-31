//go:build darwin

package localipc

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/ebitengine/purego/objc"
)

func TestResolveLaunchAgentSpecRequiresBundlePlistAndDefaultDir(t *testing.T) {
	bundle := t.TempDir()
	contents := filepath.Join(bundle, "Contents")
	resources := filepath.Join(contents, "Resources")
	agents := filepath.Join(contents, "Library", "LaunchAgents")
	if err := os.MkdirAll(resources, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(agents, 0o755); err != nil {
		t.Fatal(err)
	}
	infoPlist := `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key>
<string>dev.quincy.sshworkbench.preview</string>
</dict></plist>`
	if err := os.WriteFile(filepath.Join(contents, "Info.plist"), []byte(infoPlist), 0o644); err != nil {
		t.Fatal(err)
	}
	daemonPath := filepath.Join(resources, "smallsshd")
	plistPath := filepath.Join(agents, "dev.quincy.sshworkbench.preview.smallsshd.plist")
	if err := os.WriteFile(plistPath, []byte("<plist/>"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Non-default data dir must never use the production LaunchAgent.
	if _, ok := resolveLaunchAgentSpec(daemonPath, t.TempDir()); ok {
		t.Fatal("non-default dataDir unexpectedly resolved LaunchAgent")
	}

	// Default data dir with matching bundle plist resolves cleanly.
	spec, ok := resolveLaunchAgentSpec(daemonPath, DefaultDir())
	if !ok {
		t.Fatal("expected LaunchAgent spec to resolve for DefaultDir")
	}
	if spec.bundleID != "dev.quincy.sshworkbench.preview" || spec.label != "dev.quincy.sshworkbench.preview.smallsshd" || spec.plistPath != plistPath {
		t.Fatalf("unexpected spec: %+v", spec)
	}

	// Missing plist rejects.
	if err := os.Remove(plistPath); err != nil {
		t.Fatal(err)
	}
	if _, ok := resolveLaunchAgentSpec(daemonPath, DefaultDir()); ok {
		t.Fatal("missing plist unexpectedly resolved LaunchAgent")
	}
}

func TestLoadSMFrameworkAndTeamCheck(t *testing.T) {
	if err := loadSMFramework(); err != nil {
		t.Fatalf("loadSMFramework failed: %v", err)
	}
	pool := objc.ID(smFramework.clsAutoreleasePool).Send(smFramework.selNew)
	defer pool.Send(smFramework.selDrain)
	nsName := objc.ID(smFramework.clsNSString).Send(smFramework.selStringWithUTF8, "dev.quincy.sshworkbench.preview.smallsshd.plist")
	svc := objc.ID(smFramework.clsSMAppService).Send(smFramework.selAgentServiceWithPlist, nsName)
	st := objc.Send[int64](svc, smFramework.selStatus)
	t.Logf("processHasAppleTeamID=%v nsName=%#x svc=%#x status=%d", processHasAppleTeamID(), nsName, svc, st)
}
