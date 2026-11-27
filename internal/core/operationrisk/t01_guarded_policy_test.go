package operationrisk_test

import (
	"errors"
	"testing"

	"sshclient/internal/core/accesspolicy"
	"sshclient/internal/core/approval"
)

// An unrestricted server policy leaves the guarded check as the only barrier,
// so relative write targets must be refused there as high risk.
func TestUnrestrictedHostGuardedSessionRefusesRelativeWrites(t *testing.T) {
	policy := accesspolicy.Policy{Unrestricted: true}
	for _, op := range []approval.Operation{
		{Kind: "put", Path: ".ssh/authorized_keys"},
		{Kind: "replace", Path: ".ssh/authorized_keys"},
		{Kind: "put", Path: "../../etc/cron.d/x"},
		{Kind: "mkdir", Path: "../../etc/cron.d"},
		{Kind: "rename", Path: "/srv/source", Destination: "../../etc/cron.d/x"},
		{Kind: "rename", Path: ".ssh/authorized_keys", Destination: "/srv/destination"},
	} {
		if err := policy.Check(op); err != nil {
			t.Fatalf("fixture policy is not unrestricted: %v", err)
		}
		if err := accesspolicy.CheckGuarded(op); !errors.Is(err, accesspolicy.ErrHighRisk) {
			t.Fatalf("guarded %s %q -> %q: %v", op.Kind, op.Path, op.Destination, err)
		}
	}
	if err := accesspolicy.CheckGuarded(approval.Operation{Kind: "put", Path: "/srv/app/value"}); err != nil {
		t.Fatalf("guarded canonical write refused: %v", err)
	}
}
