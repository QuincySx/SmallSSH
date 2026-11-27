package broker

import (
	"fmt"
	"testing"

	"sshclient/internal/shared/protocol"
	"sshclient/internal/shared/sshdata"
)

func TestBrokerReportsRecognisedFailuresByCode(t *testing.T) {
	wrapped := fmt.Errorf("ssh: handshake failed: %w", sshdata.ErrHostKeyMismatch)
	if got := errorResponse(wrapped).ErrorCode; got != protocol.ErrorHostKeyMismatch {
		t.Fatalf("control reply code = %q", got)
	}
	if got := runErrorMessage(wrapped).ErrorCode; got != protocol.ErrorHostKeyMismatch {
		t.Fatalf("operation reply code = %q", got)
	}
	if got := runErrorMessage(sshdata.ErrUploadTargetExists).ErrorCode; got != protocol.ErrorUploadTargetExists {
		t.Fatalf("upload conflict code = %q", got)
	}
}
