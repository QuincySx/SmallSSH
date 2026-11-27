package protocol

import (
	"errors"
	"fmt"
	"testing"

	"sshclient/internal/shared/sshdata"
)

func TestErrorCodesRoundTripThroughWrapping(t *testing.T) {
	for _, sentinel := range []error{sshdata.ErrUploadTargetExists, sshdata.ErrHostKeyMismatch, sshdata.ErrDirectoryNotRemovable} {
		wrapped := fmt.Errorf("ssh: handshake failed: %w", sentinel)
		code := ErrorCodeFor(wrapped)
		if code == "" {
			t.Fatalf("%v has no wire code", sentinel)
		}
		if got := ErrorForCode(code); !errors.Is(got, sentinel) {
			t.Fatalf("code %q decoded to %v, want %v", code, got, sentinel)
		}
	}
	if ErrorCodeFor(errors.New("其他错误")) != "" || ErrorForCode("unknown") != nil || ErrorForCode("") != nil {
		t.Fatal("an unrecognised failure received a code")
	}
}

func TestErrorCodesAreUnique(t *testing.T) {
	seen := map[string]bool{}
	for _, entry := range sentinelCodes {
		if entry.code == "" || seen[entry.code] {
			t.Fatalf("duplicate or empty code %q", entry.code)
		}
		seen[entry.code] = true
	}
}

func TestVersionSupportAcceptsLegacyAndCurrentOnly(t *testing.T) {
	for version, want := range map[int]bool{-1: false, 0: true, Version: true, Version + 1: false, 99: false} {
		if Supports(version) != want {
			t.Fatalf("Supports(%d) = %v", version, !want)
		}
	}
	if ErrorCodeFor(ErrUnsupportedVersion) != ErrorUnsupportedVersion {
		t.Fatal("unsupported version has no wire code")
	}
}
