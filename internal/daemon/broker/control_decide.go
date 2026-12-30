package broker

import (
	"crypto/hmac"

	"sshclient/internal/core/approval"
)

func (s *Server) ctlDecide(q Message, channel *callerChannel) (Message, error) {
	peer := channel.peer
	recordAuthorityFailure := s.authorityFailure(channel)
	reviewed, getErr := s.auth.approvals.Get(q.ID)
	proof := q.Proof
	managementSession := ""
	consumeUnlockCommand := false
	initialReview := getErr == nil && reviewed.InitialGrant() && len(q.InitialReviewCertificate) > 0
	if initialReview {
		var err error
		reviewed, err = approval.ReviewedTerms(reviewed, q.Allow, q.TTL, q.Idle, q.SkipMediumReview)
		if err != nil {
			return Message{}, recordAuthorityFailure(managementAttempt(q), q.ID, "invalid_authority", err)
		}
	}
	if getErr == nil && (reviewed.Operation.Kind != "grant" || initialReview) {
		sessionID, payload, ok := s.verifyDecisionProof(channel, reviewed, q.Allow, q.Proof)
		if !ok {
			attempt := managementAttempt(q)
			attempt.Host = reviewed.Operation.Host
			return Message{}, recordAuthorityFailure(attempt, q.ID, "invalid_authority", approval.ErrDenied)
		}
		if sessionID != "" {
			managementSession = sessionID
			authorized := false
			switch {
			case initialReview:
				authorized = s.validReviewCertificate(approval.InitialReviewAuthority(sessionID), q.InitialReviewCertificate)
			case len(q.OperationReviewCertificate) > 0 && reviewed.PendingExternalOperation() && !q.Allow:
				authorized = s.validReviewCertificate(approval.DenialAuthority(sessionID), q.OperationReviewCertificate)
			case len(q.OperationReviewCertificate) > 0 && reviewed.LockedCommand() && q.Allow:
				consumeUnlockCommand = true
				authorized = s.validReviewCertificate(approval.LockedCommandAuthority(sessionID, reviewed), q.OperationReviewCertificate)
			default:
				authorized = s.ownerSessionMayDecide(reviewed, sessionID)
			}
			if !authorized {
				attempt := managementAttempt(q)
				attempt.Host = reviewed.Operation.Host
				return Message{}, recordAuthorityFailure(attempt, q.ID, "invalid_authority", approval.ErrDenied)
			}
			var e error
			proof, e = s.store.vault.Proof(payload)
			if e != nil {
				return Message{}, recordAuthorityFailure(reviewed.Operation, q.ID, "invalid_authority", approval.ErrDenied)
			}
		}
	}
	s.auth.mu.Lock()
	defer s.auth.mu.Unlock()
	if managementSession != "" && (s.auth.leases[managementSession] == nil || channel.ctx.Err() != nil || s.auth.channels[channel.id] != channel) {
		return Message{}, recordAuthorityFailure(reviewed.Operation, q.ID, "invalid_authority", approval.ErrDenied)
	}
	if consumeUnlockCommand && s.auth.leases[managementSession].consumedUnlockCommand {
		return Message{}, recordAuthorityFailure(reviewed.Operation, q.ID, "invalid_authority", approval.ErrDenied)
	}
	if e := s.auth.approvals.DecideWithTerms(q.ID, q.Allow, q.TTL, q.Idle, q.SkipMediumReview, proof); e != nil {
		attempt := managementAttempt(q)
		if r, err := s.auth.approvals.Get(q.ID); err == nil {
			attempt.Host = r.Operation.Host
		}
		return Message{}, recordAuthorityFailure(attempt, q.ID, "invalid_authority", e)
	}
	if consumeUnlockCommand {
		s.auth.leases[managementSession].consumedUnlockCommand = true
	}
	r, e := s.auth.approvals.Get(q.ID)
	if e != nil {
		return Message{}, e
	}
	if e = s.auditRequest(r.Status, &r, peer); e != nil {
		s.auth.approvals.Lock()
		return Message{}, e
	}
	return Message{Action: "ok"}, nil
}

func (s *Server) validReviewCertificate(payload, certificate []byte) bool {
	expected, err := s.store.vault.Proof(payload)
	return err == nil && hmac.Equal(expected, certificate)
}

func (s *Server) ctlRevoke(q Message, channel *callerChannel) (Message, error) {
	peer := channel.peer
	recordAuthorityFailure := s.authorityFailure(channel)
	proof := q.Proof
	reviewed, getErr := s.auth.approvals.Get(q.ID)
	managementSession := ""
	if getErr == nil && reviewed.Operation.Kind != "grant" {
		sessionID, payload, ok := s.verifyRevokeProof(channel, reviewed, q.Proof)
		if !ok {
			attempt := managementAttempt(q)
			attempt.Host = reviewed.Operation.Host
			return Message{}, recordAuthorityFailure(attempt, q.ID, "invalid_authority", approval.ErrDenied)
		}
		if sessionID != "" {
			managementSession = sessionID
			if !s.ownerSessionMayDecide(reviewed, sessionID) {
				attempt := managementAttempt(q)
				attempt.Host = reviewed.Operation.Host
				return Message{}, recordAuthorityFailure(attempt, q.ID, "invalid_authority", approval.ErrDenied)
			}
			var e error
			proof, e = s.store.vault.Proof(payload)
			if e != nil {
				return Message{}, recordAuthorityFailure(reviewed.Operation, q.ID, "invalid_authority", approval.ErrDenied)
			}
		}
	}
	s.auth.mu.Lock()
	if managementSession != "" && (s.auth.leases[managementSession] == nil || channel.ctx.Err() != nil || s.auth.channels[channel.id] != channel) {
		s.auth.mu.Unlock()
		return Message{}, recordAuthorityFailure(reviewed.Operation, q.ID, "invalid_authority", approval.ErrDenied)
	}
	r, changed, revokeErr := s.auth.approvals.RevokeRequest(q.ID, proof)
	s.auth.mu.Unlock()
	if revokeErr != nil {
		attempt := managementAttempt(q)
		if r, err := s.auth.approvals.Get(q.ID); err == nil {
			attempt.Host = r.Operation.Host
		}
		return Message{}, recordAuthorityFailure(attempt, q.ID, "invalid_authority", revokeErr)
	}
	if changed {
		if e := s.auditRequest("revoked", &r, peer); e != nil {
			return Message{}, e
		}
	}
	return Message{Action: "ok"}, nil
}
