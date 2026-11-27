package broker

import (
	"encoding/json"
	"errors"
	"time"

	"sshclient/internal/core/approval"
	"sshclient/internal/core/vault"
	"sshclient/internal/daemon/sshconn"
)

func (s *Server) ctlAgentIdentities(q Message, channel *callerChannel) (Message, error) {
	recordAuthorityFailure := s.authorityFailure(channel)
	if !s.ownerQuery(q, channel) {
		return Message{}, recordAuthorityFailure(managementAttempt(q), "", "owner_required", approval.ErrDenied)
	}
	keys, e := sshconn.AgentIdentities(channel.ctx)
	if e != nil {
		return Message{}, e
	}
	return Message{Identities: keys}, nil
}

func (s *Server) ctlProfileChange(q Message, channel *callerChannel) (Message, error) {
	peer := channel.peer
	recordAuthorityFailure := s.authorityFailure(channel)
	_, ok := s.verifyOwnerChallenge(channel, q.ID, func(prove func([]byte) ([]byte, error)) ([]byte, error) {
		if q.ProfileChange == nil {
			return nil, errors.New("配置变更载荷缺失")
		}
		return ProfileChangeProof(q.ID, *q.ProfileChange, prove)
	}, q.Proof)
	if !ok {
		return Message{}, recordAuthorityFailure(managementAttempt(q), "", "owner_required", approval.ErrDenied)
	}
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	id := q.ProfileChange.Profile.ID
	previous, previousErr := s.store.vault.Profile(id)
	var profile vault.Profile
	e := s.auditedOwnerChange(ownerProfileRequest(q.ID, q.Action, id, peer), func() error {
		var err error
		if profile, err = s.store.vault.ResolveChange(*q.ProfileChange); err != nil {
			return err
		}
		if profile.Auth == "key" {
			if _, err = sshconn.InspectPrivateKey(profile.PrivateKey, profile.KeyPassphrase); err != nil {
				return err
			}
		}
		return s.store.vault.SaveProfile(VaultPath(s.dir), profile)
	})
	if e != nil {
		return Message{}, e
	}
	s.invalidateProfile(previous, previousErr == nil, profile)
	if e = s.auditPolicyChange(previous.Policy, previousErr == nil, profile); e != nil {
		return Message{}, e
	}
	return Message{Action: "ok"}, nil
}

func (s *Server) ctlProfileChallenge(q Message, channel *callerChannel) (Message, error) {
	s.auth.mu.Lock()
	defer s.auth.mu.Unlock()
	for k, v := range s.auth.challenges {
		if time.Now().After(v) {
			delete(s.auth.challenges, k)
		}
	}
	if len(s.auth.challenges) >= 128 {
		return Message{}, errors.New("管理请求过多")
	}
	id := vault.ShortID()
	s.auth.challenges[id] = time.Now().Add(time.Minute)
	return Message{ID: id}, nil
}

func (s *Server) ctlAuditHistory(q Message, channel *callerChannel) (Message, error) {
	recordAuthorityFailure := s.authorityFailure(channel)
	denied := approval.Operation{Kind: "audit-history", Client: q.Operation.Client}
	_, ok := s.verifyOwnerChallenge(channel, q.ID, func(prove func([]byte) ([]byte, error)) ([]byte, error) {
		if q.AuditQuery == nil {
			return nil, errors.New("审计查询缺失")
		}
		return AuditHistoryProof(q.ID, *q.AuditQuery, prove)
	}, q.Proof)
	if !ok {
		return Message{}, recordAuthorityFailure(denied, "", "owner_required", approval.ErrDenied)
	}
	page, e := s.telemetry.audit.history(*q.AuditQuery)
	if e != nil {
		return Message{}, e
	}
	return Message{AuditPage: &page}, nil
}

func (s *Server) ctlProfilePut(q Message, channel *callerChannel) (Message, error) {
	peer := channel.peer
	recordAuthorityFailure := s.authorityFailure(channel)
	_, ok := s.verifyOwnerChallenge(channel, q.ID, func(prove func([]byte) ([]byte, error)) ([]byte, error) {
		if q.Profile == nil {
			return nil, errors.New("连接配置载荷缺失")
		}
		return ProfileProof(q.ID, *q.Profile, prove)
	}, q.Proof)
	if !ok {
		return Message{}, recordAuthorityFailure(managementAttempt(q), "", "owner_required", approval.ErrDenied)
	}
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	previous, previousErr := s.store.vault.Profile(q.Profile.ID)
	e := error(nil)
	if e = s.auditedOwnerChange(ownerProfileRequest(q.ID, q.Action, q.Profile.ID, peer), func() error {
		return s.store.vault.SaveProfile(VaultPath(s.dir), *q.Profile)
	}); e != nil {
		return Message{}, e
	}
	s.invalidateProfile(previous, previousErr == nil, *q.Profile)
	if e = s.auditPolicyChange(previous.Policy, previousErr == nil, *q.Profile); e != nil {
		return Message{}, e
	}
	return Message{Action: "ok"}, nil
}

func (s *Server) ctlProfileDetails(q Message, channel *callerChannel) (Message, error) {
	peer := channel.peer
	recordAuthorityFailure := s.authorityFailure(channel)
	_, ok := s.verifyOwnerChallenge(channel, q.ID, func(prove func([]byte) ([]byte, error)) ([]byte, error) {
		if q.Details == nil {
			return nil, errors.New("连接详情载荷缺失")
		}
		b, err := json.Marshal(q.Details)
		if err != nil {
			return nil, err
		}
		return prove(append([]byte("ssh-client/profile-details/v1\x00"+q.ID+"\x00"), b...))
	}, q.Proof)
	if !ok {
		return Message{}, recordAuthorityFailure(managementAttempt(q), "", "owner_required", approval.ErrDenied)
	}
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	previous, previousErr := s.store.vault.Profile(q.Details.ID)
	e := error(nil)
	if e = s.auditedOwnerChange(ownerProfileRequest(q.ID, q.Action, q.Details.ID, peer), func() error {
		return s.store.vault.SaveDetails(VaultPath(s.dir), *q.Details)
	}); e != nil {
		return Message{}, e
	}
	updated, e := s.store.vault.Profile(q.Details.ID)
	if e != nil {
		return Message{}, e
	}
	s.invalidateProfile(previous, previousErr == nil, updated)
	if e = s.auditPolicyChange(previous.Policy, previousErr == nil, updated); e != nil {
		return Message{}, e
	}
	return Message{Action: "ok"}, nil
}

func (s *Server) ctlProfileDelete(q Message, channel *callerChannel) (Message, error) {
	peer := channel.peer
	recordAuthorityFailure := s.authorityFailure(channel)
	_, ok := s.verifyOwnerChallenge(channel, q.ID, func(prove func([]byte) ([]byte, error)) ([]byte, error) {
		if q.Target == "" || len(q.Target) > 128 {
			return nil, errors.New("连接目标无效")
		}
		return prove([]byte("ssh-client/profile-delete/v1\x00" + q.ID + "\x00" + q.Target))
	}, q.Proof)
	if !ok {
		return Message{}, recordAuthorityFailure(managementAttempt(q), "", "owner_required", approval.ErrDenied)
	}
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	e := error(nil)
	if e = s.auditedOwnerChange(ownerProfileRequest(q.ID, q.Action, q.Target, peer), func() error {
		return s.store.vault.DeleteProfile(VaultPath(s.dir), q.Target)
	}); e != nil {
		return Message{}, e
	}
	s.engine.roots.clear()
	s.engine.conns.clear()
	s.auth.approvals.InvalidateHost(q.Target)
	s.invalidateRelayDependents(q.Target)
	return Message{Action: "ok"}, nil
}

func (s *Server) ctlHosts(q Message, channel *callerChannel) (Message, error) {
	recordAuthorityFailure := s.authorityFailure(channel)
	// Without owner proof a caller gets what it needs to ask for access and
	// nothing about where the machine is or how to log in to it.
	if q.Challenge == "" && len(q.Proof) == 0 {
		list := redactedSummaries(s.store.vault.Summaries())
		return Message{Connections: list, Redacted: true}, nil
	}
	owner := s.ownerQuery(q, channel)
	list := s.store.vault.Summaries()
	if !owner {
		return Message{}, recordAuthorityFailure(managementAttempt(q), "", "owner_required", approval.ErrDenied)
	}
	return Message{Hosts: s.store.vault.Names(), Connections: list, Routes: s.store.vault.Routes()}, nil
}

func (s *Server) ctlPending(q Message, channel *callerChannel) (Message, error) {
	recordAuthorityFailure := s.authorityFailure(channel)
	page, e := s.pendingPage(q, channel)
	if e != nil {
		return Message{}, recordAuthorityFailure(managementAttempt(q), "", "owner_required", e)
	}
	return page, nil
}
