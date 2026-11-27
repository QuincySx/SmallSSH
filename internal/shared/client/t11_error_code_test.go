package client

import (
	"errors"
	"testing"

	"sshclient/internal/shared/protocol"
	"sshclient/internal/shared/sshdata"
)

func TestResponseErrorRecognisesHostKeyMismatchByCode(t *testing.T) {
	r := protocol.Message{Action: "error", Error: "anything", ErrorCode: protocol.ErrorHostKeyMismatch}
	if !errors.Is(responseError(r), sshdata.ErrHostKeyMismatch) {
		t.Fatal("the error code did not decode to the host key sentinel")
	}
}

// A service started before the code existed sends only the text. It is wrapped
// by the SSH handshake, so the prefix must not defeat recognition.
func TestResponseErrorRecognisesLegacyHostKeyText(t *testing.T) {
	r := protocol.Message{Action: "error", Error: "ssh: handshake failed: " + sshdata.ErrHostKeyMismatch.Error()}
	if !errors.Is(responseError(r), sshdata.ErrHostKeyMismatch) {
		t.Fatal("legacy host key text was not recognised")
	}
	if errors.Is(responseError(protocol.Message{Action: "error", Error: "连接被拒绝"}), sshdata.ErrHostKeyMismatch) {
		t.Fatal("an unrelated error was taken for a host key mismatch")
	}
}

// The desktop now matches these failures only with errors.Is, so an older
// service's text must still decode to the sentinels.
func TestResponseErrorRecognisesEveryLegacySentinelText(t *testing.T) {
	for _, sentinel := range []error{sshdata.ErrUploadTargetExists, sshdata.ErrDirectoryNotRemovable} {
		r := protocol.Message{Action: "error", Error: sentinel.Error() + ": permission denied"}
		if !errors.Is(responseError(r), sentinel) {
			t.Fatalf("legacy text %q was not recognised", r.Error)
		}
	}
}
