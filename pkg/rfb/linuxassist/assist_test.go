package linuxassist

import (
	"strings"
	"testing"
)

func TestParseDiagnosisAndTigerVNCCommand(t *testing.T) {
	sample := `=== SESSIONS ===
Class=user Type=x11 Active=no Display=:0
Class=greeter Type=x11 Active=yes Display=:1
=== DPMS ===
  Monitor is Off
=== LISTEN ===
LISTEN 0 5 127.0.0.1:5901 0.0.0.0:* users:(("Xtigervnc",pid=221,fd=8))`
	d := ParseDiagnosis(sample)
	if !d.HasVT8Lock || !d.HasDPMSOff || !d.HasTigerVNC || d.TigerPort != "5901" {
		t.Fatalf("unexpected diagnosis: %+v", d)
	}

	cmd := TigerVNCSetupCommand(5901)
	if !strings.Contains(cmd, "-localhost yes") || !strings.Contains(cmd, "-AcceptSetDesktopSize=1") || !strings.Contains(cmd, "install -m 755 /dev/stdin") {
		t.Fatalf("unexpected TigerVNC setup command: %s", cmd)
	}
	if strings.Contains(cmd, "/etc/") {
		t.Fatal("TigerVNC setup command must not write to /etc/")
	}
}
