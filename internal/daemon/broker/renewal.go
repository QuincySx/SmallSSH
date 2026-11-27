package broker

import (
	"fmt"
	"net"

	"sshclient/internal/core/approval"
)

func (s *Server) checkRenewalTarget(op approval.Operation, peers ...approval.Peer) error {
	p, err := s.store.vault.Profile(op.Host)
	if err != nil {
		return s.recordAuthorityFailure(op, "", "invalid_authority", err, peers...)
	}
	endpoint := fmt.Sprintf("%s@%s", p.User, net.JoinHostPort(p.Host, fmt.Sprint(p.Port)))
	if endpoint != op.Endpoint || p.Fingerprint != op.HostFingerprint {
		return s.recordAuthorityFailure(op, "", "invalid_authority", approval.ErrDenied, peers...)
	}
	return s.checkAutomation(p, op, "", peers...)
}

// The caller can prove possession of the expired client key; it cannot supply
// a different endpoint, permission, key or duration for a renewal.
func (s *Server) renewSession(q Message, peers ...approval.Peer) (Message, error) {
	if q.Action == "renewalChallenge" {
		if _, err := s.auth.approvals.GetForTicket(q.ID, q.Ticket); err != nil {
			return Message{}, s.recordAuthorityFailure(approval.Operation{Kind: q.Action}, "", "invalid_authority", err, peers...)
		}
		attempt := approval.Operation{Kind: "renewalChallenge", Client: q.Operation.Client}
		if previous, err := s.auth.approvals.SessionStatus(q.ID); err == nil {
			attempt.Host = previous.Operation.Host
		}
		r, c, err := s.auth.approvals.RenewalChallenge(q.ID)
		if err != nil {
			return Message{}, s.recordAuthorityFailure(attempt, q.ID, "invalid_authority", err, peers...)
		}
		op := r.Operation
		if c != nil {
			op = c.Operation
		}
		if err = s.checkRenewalTarget(op, peers...); err != nil {
			if policyDenial(err) {
				s.auth.approvals.InvalidateAutomationHost(op.Host)
			} else {
				s.auth.approvals.InvalidateHost(op.Host)
			}
			return Message{}, err
		}
		if c != nil {
			return Message{Renewal: c}, nil
		}
		return Message{Request: &r}, nil
	}
	op, parent, known := s.auth.approvals.RenewalOperation(q.ID)
	if !known {
		op = approval.Operation{Kind: "renewSession", Client: q.Operation.Client}
	}
	r, created, err := s.auth.approvals.Renew(q.ID, q.Proof)
	if err != nil {
		return Message{}, s.recordAuthorityFailure(op, parent, "invalid_authority", err, peers...)
	}
	if err = s.checkRenewalTarget(r.Operation, peers...); err != nil {
		if policyDenial(err) {
			s.auth.approvals.InvalidateAutomationHost(r.Operation.Host)
		} else {
			s.auth.approvals.InvalidateHost(r.Operation.Host)
		}
		return Message{}, err
	}
	if created {
		if err = s.auditRequest("renewalRequested", &r); err != nil {
			s.auth.approvals.Lock()
			return Message{}, err
		}
	}
	return Message{Request: &r}, nil
}
