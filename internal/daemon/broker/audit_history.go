package broker

import (
	"sshclient/internal/core/auditlog"
	"sshclient/internal/shared/protocol"
)

// AuditHistoryProof binds an owner challenge to the exact page query, including
// its cursor and limit. Reading history never creates an audit event of its own.
func AuditHistoryProof(challenge string, q auditlog.Query, prove func([]byte) ([]byte, error)) ([]byte, error) {
	return protocol.AuditHistoryProof(challenge, q, prove)
}
