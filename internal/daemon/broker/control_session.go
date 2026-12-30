package broker

import (
	"errors"
	"fmt"
	"net"
	"time"

	"sshclient/internal/core/approval"
)

func (s *Server) ctlOpenOperation(q Message, channel *callerChannel) (Message, error) {
	s.auth.mu.Lock()
	defer s.auth.mu.Unlock()
	if len(channel.requests) != 0 || channel.operation || channel.identity == nil || channel.identity.Verify() != nil {
		return Message{}, approval.ErrDenied
	}
	waiting := 0
	for _, other := range s.auth.channels {
		if other.operation && len(other.requests) == 0 && other.peer.Instance == channel.peer.Instance {
			waiting++
		}
	}
	if waiting >= 8 {
		return Message{}, approval.ErrDenied
	}
	channel.operation = true
	return Message{Action: "channel", Channel: channel.id}, nil
}

func (s *Server) ctlRenewalChallenge(q Message, channel *callerChannel) (Message, error) {
	peer := channel.peer
	recordAuthorityFailure := s.authorityFailure(channel)
	s.store.mu.RLock()
	defer s.store.mu.RUnlock()
	s.auth.mu.Lock()
	defer s.auth.mu.Unlock()
	parent := q.ID
	if q.Action == "renewSession" {
		_, parent, _ = s.auth.approvals.RenewalOperation(q.ID)
	}
	if !s.ownsSession(channel, parent) {
		return Message{}, recordAuthorityFailure(managementAttempt(q), parent, "invalid_authority", approval.ErrDenied)
	}
	result, e := s.renewSession(q, peer)
	if e != nil {
		return Message{}, e
	}
	return result, nil
}

func (s *Server) ctlSessionStatus(q Message, channel *callerChannel) (Message, error) {
	r, e := s.queryRequest(q, channel)
	if e != nil {
		return Message{}, e
	}
	return Message{Request: &r}, nil
}

func (s *Server) ctlDelegationChallenge(q Message, channel *callerChannel) (Message, error) {
	peer := channel.peer
	recordAuthorityFailure := s.authorityFailure(channel)
	s.store.mu.RLock()
	defer s.store.mu.RUnlock()
	s.auth.mu.Lock()
	defer s.auth.mu.Unlock()
	destination := s.auth.channels[q.Channel]
	if !s.ownsSession(channel, q.ID) || destination == nil || !destination.operation || len(destination.requests) != 0 || destination.ctx.Err() != nil || !channel.identity.Same(destination.identity) {
		return Message{}, recordAuthorityFailure(q.Operation, q.ID, "invalid_authority", approval.ErrDenied)
	}
	p, e := s.store.vault.Profile(q.Operation.Host)
	if e != nil {
		return Message{}, recordAuthorityFailure(q.Operation, q.ID, "invalid_authority", e)
	}
	q.Operation.Endpoint = fmt.Sprintf("%s@%s", p.User, net.JoinHostPort(p.Host, fmt.Sprint(p.Port)))
	q.Operation.HostFingerprint = p.Fingerprint
	if e = s.checkAutomation(p, q.Operation, q.ID, peer); e != nil {
		return Message{}, e
	}
	if _, e := s.auth.approvals.GetForTicket(q.ID, q.Ticket); e != nil {
		return Message{}, recordAuthorityFailure(q.Operation, q.ID, "invalid_authority", e)
	}
	challenge, e := s.auth.approvals.DelegationChallengeForChannel(q.ID, q.Operation, time.Duration(q.TTL)*time.Second, destination.id)
	if e != nil {
		if !errors.Is(e, approval.ErrSessionExpired) && !errors.Is(e, approval.ErrSessionRenewing) {
			e = s.recordRefusal(q.Operation, q.ID, "scope_denied", p.Name, e, peer)
		}
		return Message{}, e
	}
	return Message{Delegation: &challenge}, nil
}

func (s *Server) ctlDelegate(q Message, channel *callerChannel) (Message, error) {
	peer := channel.peer
	recordAuthorityFailure := s.authorityFailure(channel)
	s.store.mu.RLock()
	defer s.store.mu.RUnlock()
	s.auth.mu.Lock()
	defer s.auth.mu.Unlock()
	op, parent, known := s.auth.approvals.DelegationOperation(q.ID)
	destination := s.auth.channels[s.auth.approvals.DelegationChannel(q.ID)]
	if !known || !s.ownsSession(channel, parent) || destination == nil || !destination.operation || len(destination.requests) != 0 || destination.ctx.Err() != nil || !channel.identity.Same(destination.identity) {
		return Message{}, recordAuthorityFailure(op, parent, "invalid_authority", approval.ErrDenied)
	}
	// The policy is checked before the challenge is consumed, so a refusal
	// mints nothing and leaves the host's other grants alone.
	p, e := s.store.vault.Profile(op.Host)
	if e != nil {
		return Message{}, recordAuthorityFailure(op, parent, "invalid_authority", e)
	}
	if e = s.checkAutomation(p, op, parent, peer); e != nil {
		return Message{}, e
	}
	r, t, e := s.auth.approvals.MintDelegated(q.ID, q.Proof)
	if e != nil {
		if errors.Is(e, approval.ErrReviewPending) {
			return Message{}, e
		}
		if errors.Is(e, approval.ErrContextHighRisk) {
			return Message{}, s.recordRefusal(op, parent, "high_risk_operation", p.Name, e, peer)
		}
		return Message{}, recordAuthorityFailure(op, parent, "invalid_authority", e)
	}
	s.bindRequest(destination, r.ID)
	destination.parent = channel
	event := "delegated"
	if r.Status == "pending" {
		event = "requested"
	}
	if e = s.auditRequest(event, &r, peer); e != nil {
		s.auth.approvals.Lock()
		return Message{}, e
	}
	return Message{Request: &r, Ticket: t, Channel: destination.id}, nil
}

func (s *Server) ctlOwnerRequest(q Message, channel *callerChannel) (Message, error) {
	peer := channel.peer
	recordAuthorityFailure := s.authorityFailure(channel)
	s.auth.mu.Lock()
	if len(channel.requests) != 0 || channel.operation {
		s.auth.mu.Unlock()
		return Message{}, approval.ErrDenied
	}
	s.auth.mu.Unlock()
	sessionID, ok := s.verifyOwnerChallenge(channel, q.ID, func(prove func([]byte) ([]byte, error)) ([]byte, error) {
		return OwnerRequestProof(q.ID, q.Operation, prove)
	}, q.Proof)
	if !ok {
		return Message{}, recordAuthorityFailure(managementAttempt(q), "", "owner_required", approval.ErrDenied)
	}
	if sessionID != "" && q.Operation.Kind == "grant" {
		return Message{}, recordAuthorityFailure(q.Operation, "", "invalid_operation", approval.ErrDenied)
	}
	s.store.mu.RLock()
	defer s.store.mu.RUnlock()
	s.auth.mu.Lock()
	defer s.auth.mu.Unlock()
	if len(channel.requests) != 0 || channel.operation || channel.ctx.Err() != nil || s.auth.channels[channel.id] != channel {
		return Message{}, approval.ErrDenied
	}
	if sessionID != "" && s.auth.leases[sessionID] == nil {
		return Message{}, approval.ErrDenied
	}
	profile, e := s.store.vault.Profile(q.Operation.Host)
	if e != nil {
		return Message{}, e
	}
	endpoint := fmt.Sprintf("%s@%s", profile.User, net.JoinHostPort(profile.Host, fmt.Sprint(profile.Port)))
	if (q.Operation.Endpoint != "" && q.Operation.Endpoint != endpoint) || (q.Operation.HostFingerprint != "" && q.Operation.HostFingerprint != profile.Fingerprint) {
		return Message{}, errors.New("连接目标已变化，请重新连接后操作")
	}
	q.Operation.Endpoint = endpoint
	q.Operation.HostFingerprint = profile.Fingerprint
	r, t, e := s.auth.approvals.CreateOwnerFromPeer(q.Operation, peer)
	if e != nil {
		return Message{}, e
	}
	s.bindRequest(channel, r.ID)
	if sessionID != "" {
		s.auth.requestOwners[r.ID] = sessionID
	}
	return Message{Request: &r, Ticket: t, Channel: channel.id}, nil
}

func (s *Server) ctlWithdraw(q Message, channel *callerChannel) (Message, error) {
	peer := channel.peer
	recordAuthorityFailure := s.authorityFailure(channel)
	s.auth.mu.Lock()
	defer s.auth.mu.Unlock()
	if !s.ownsRequest(channel, q.ID) {
		return Message{}, recordAuthorityFailure(managementAttempt(q), q.ID, "invalid_authority", approval.ErrDenied)
	}
	r, changed, e := s.auth.approvals.WithdrawRequest(q.ID, q.Ticket)
	if e != nil {
		attempt := managementAttempt(q)
		if r, err := s.auth.approvals.Get(q.ID); err == nil {
			attempt.Host = r.Operation.Host
		}
		return Message{}, recordAuthorityFailure(attempt, q.ID, "invalid_authority", e)
	}
	if changed {
		if e = s.auditRequest("withdrawn", &r, peer); e != nil {
			return Message{}, e
		}
	}
	return Message{Action: "ok"}, nil
}

func (s *Server) ctlRequest(q Message, channel *callerChannel) (Message, error) {
	peer := channel.peer
	bucket := channel.bucket
	recordAuthorityFailure := s.authorityFailure(channel)
	s.store.mu.RLock()
	defer s.store.mu.RUnlock()
	s.auth.mu.Lock()
	defer s.auth.mu.Unlock()
	if len(channel.requests) != 0 || channel.operation || channel.identity == nil || channel.identity.Verify() != nil {
		return Message{}, recordAuthorityFailure(q.Operation, "", "invalid_authority", approval.ErrDenied)
	}
	p, e := s.store.vault.Profile(q.Operation.Host)
	if e != nil {
		return Message{}, recordAuthorityFailure(q.Operation, "", "invalid_authority", e)
	}
	q.Operation.Endpoint = fmt.Sprintf("%s@%s", p.User, net.JoinHostPort(p.Host, fmt.Sprint(p.Port)))
	q.Operation.HostFingerprint = p.Fingerprint
	q.Operation.PathProtection = q.Operation.Kind == "grant" && !p.Policy.Unrestricted
	if e = s.checkAutomation(p, q.Operation, "", peer); e != nil {
		return Message{}, e
	}
	r, t, e := s.auth.approvals.CreateFromPeer(q.Operation, time.Duration(q.TTL)*time.Second, bucket, peer)
	if e != nil {
		return Message{}, s.recordRefusal(q.Operation, "", "invalid_operation", p.Name, e, peer)
	}
	s.bindRequest(channel, r.ID)
	if r.Operation.Kind == "grant" {
		channel.session = r.ID
	}
	if e = s.auditRequest("requested", &r, peer); e != nil {
		s.auth.approvals.Lock()
		return Message{}, e
	}
	return Message{Request: &r, Ticket: t, Channel: channel.id}, nil
}

func (s *Server) ctlStatus(q Message, channel *callerChannel) (Message, error) {
	r, e := s.queryRequest(q, channel)
	if e != nil {
		return Message{}, e
	}
	return Message{Request: &r}, nil
}
