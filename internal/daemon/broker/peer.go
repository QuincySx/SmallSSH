package broker

import (
	"sshclient/internal/core/approval"
	"sshclient/internal/platform/localipc"
)

// RequestPeer snapshots the transport peer for both locked and unlocked review.
func RequestPeer(p *localipc.ProcessIdentity) approval.Peer {
	return approval.Peer{PID: p.PID, Path: p.Path, Instance: p.Instance, CodeID: p.CodeID, Bundle: p.AppID}
}
