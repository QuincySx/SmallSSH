package approval

import (
	"strings"
	"testing"
	"time"
)

var nonCanonicalRemotePaths = []string{
	"", ".ssh/authorized_keys", "../../etc/cron.d/x", "srv/value", "./srv/value",
	"/srv/../etc/passwd", "/srv/value/", "/srv//value", "/srv/./value",
	"/srv/value\x00", "/srv/value\nnext", "/srv/value\rnext",
}

func pathOperation(kind, target string) Operation {
	op := Operation{Host: "fixture", Client: "path fixture", Kind: kind, Path: target}
	switch kind {
	case "chmod":
		op.Mode = 0o600
	case "rename":
		op.Destination = "/srv/destination"
	case "put", "replace", "put-resume":
		op.ContentHash = strings.Repeat("a", 64)
		if kind == "replace" {
			op.OriginalHash = strings.Repeat("b", 64)
		}
	}
	if kind == "put-resume" || kind == "get-resume" {
		op.TransferID = strings.Repeat("A", 24)
	}
	return op
}

// Every typed SFTP operation names a canonical absolute path, the same form the
// SFTP client accepts, so the reviewed name is the one that will be used.
func TestRemoteOperationPathsMustBeCanonicalAbsolute(t *testing.T) {
	m := New(prove)
	for _, kind := range []string{"list", "get", "file-info", "remove", "mkdir", "chmod", "rename", "file-attributes", "put", "replace", "put-resume", "get-resume"} {
		if err := validateFields(pathOperation(kind, "/srv/value")); err != nil {
			t.Fatalf("%s canonical path refused: %v", kind, err)
		}
		for _, target := range nonCanonicalRemotePaths {
			op := pathOperation(kind, target)
			if err := validateFields(op); err == nil {
				t.Fatalf("%s accepted path %q", kind, target)
			}
			if _, _, err := m.Create(op, time.Minute); err == nil {
				t.Fatalf("%s stored path %q", kind, target)
			}
		}
	}
	for _, destination := range nonCanonicalRemotePaths {
		op := pathOperation("rename", "/srv/source")
		op.Destination = destination
		if err := validateFields(op); err == nil {
			t.Fatalf("rename accepted destination %q", destination)
		}
	}
	if len(m.List()) != 0 {
		t.Fatal("non-canonical path created authority")
	}
}

func TestUpgradePreviewCarriesNoCallerFields(t *testing.T) {
	if err := validateFields(Operation{Host: "fixture", Client: "preview", Kind: "upgrade-preview"}); err != nil {
		t.Fatal(err)
	}
	for _, op := range []Operation{
		{Kind: "upgrade-preview", Command: "apt-get upgrade -y"},
		{Kind: "upgrade-preview", Path: "/srv/value"},
		{Kind: "upgrade-preview", ServerStatus: true},
	} {
		op.Host, op.Client = "fixture", "preview"
		if err := validateFields(op); err == nil {
			t.Fatalf("upgrade preview accepted caller field: %+v", op)
		}
	}
}

// A guarded session on a host whose persistent policy is unrestricted is held
// back only by the risk assessment. Relative names must not slip past it as
// medium risk, neither through the public challenge nor the grant check itself.
func TestGuardedSessionRefusesRelativeWriteTargets(t *testing.T) {
	m, p, _, key := grantFixture(t, "guarded")
	approve(t, m, p)
	parent := p
	parent.Status = "approved"
	before := len(m.List())
	for _, target := range []string{".ssh/authorized_keys", "../../etc/cron.d/x"} {
		for _, kind := range []string{"put", "replace", "mkdir", "remove", "rename", "chmod", "file-attributes", "put-resume"} {
			op := pathOperation(kind, target)
			op.Host, op.Endpoint, op.HostFingerprint = p.Operation.Host, p.Operation.Endpoint, p.Operation.HostFingerprint
			if _, _, err := mintGuarded(m, p, key, op); err == nil {
				t.Fatalf("guarded %s minted %q", kind, target)
			}
			if grantAllows(parent, op) {
				t.Fatalf("guarded grant allowed %s %q", kind, target)
			}
		}
		op := pathOperation("rename", "/srv/source")
		op.Destination = target
		op.Host, op.Endpoint, op.HostFingerprint = p.Operation.Host, p.Operation.Endpoint, p.Operation.HostFingerprint
		if grantAllows(parent, op) {
			t.Fatalf("guarded grant allowed rename to %q", target)
		}
	}
	if len(m.List()) != before {
		t.Fatal("refused relative write created pending reviews")
	}
	op := pathOperation("put", "/srv/app/value")
	op.Host, op.Endpoint, op.HostFingerprint = p.Operation.Host, p.Operation.Endpoint, p.Operation.HostFingerprint
	if !grantAllows(parent, op) {
		t.Fatal("guarded grant refused a canonical medium-risk write")
	}
}
