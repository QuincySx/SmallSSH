package broker

import (
	"errors"
	"fmt"
	"slices"

	"sshclient/internal/core/accesspolicy"
	"sshclient/internal/core/approval"
	"sshclient/internal/core/vault"
)

// System1Judge is the optional local System 1 adapter reserved for WP4.
// WP1 leaves it unset on the approval manager.
type System1Judge = approval.System1Judge

// SetSystem1Judge installs or clears the optional local System 1 adapter on the
// approval manager. Only smallsshd / daemon code should call this; frontends
// must never import the inference adapter package.
func (s *Server) SetSystem1Judge(judge System1Judge) {
	if s == nil || s.auth.approvals == nil {
		return
	}
	s.auth.approvals.SetSystem1Judge(judge)
}

var errAuditUnavailable = errors.New("审计不可用，授权已撤销；请修复审计存储后重新解锁")

func (s *Server) failAudit(err error) error {
	s.telemetry.auditFault.Store(true)
	s.auth.approvals.Lock()
	return fmt.Errorf("%w: %w", errAuditUnavailable, err)
}

// Policy refusals never create a pending request. A caller label, a parent
// grant, or the public ServerStatus flag cannot acquire owner authority.
func (s *Server) checkAutomation(p vault.Profile, op approval.Operation, parent string, peers ...approval.Peer) error {
	if parent != "" {
		if grant, err := s.auth.approvals.Get(parent); err == nil {
			permission := grant.Operation.Grant.Permission
			if permission == "guarded" || permission == approval.MaintenancePermission {
				if err = accesspolicy.CheckGuarded(op); err != nil {
					return s.recordRefusal(op, parent, accesspolicy.Reason(err), p.Name, err, peers...)
				}
			}
			if permission == "guarded" {
				if reason := s.auth.approvals.GuardedContextHighReason(parent, op); reason != "" {
					err := fmt.Errorf("%w：%s", accesspolicy.ErrHighRisk, reason)
					return s.recordRefusal(op, parent, "high_risk_operation", p.Name, err, peers...)
				}
			}
		}
	}
	if err := p.Policy.Check(op); err != nil {
		return s.recordRefusal(op, parent, accesspolicy.Reason(err), p.Name, err, peers...)
	}
	if op.Kind == "grant" && op.Grant.Permission == approval.MaintenancePermission && op.Grant.ReadRoot != "" {
		if err := p.Policy.Check(approval.Operation{Kind: "file-info", Path: op.Grant.ReadRoot}); err != nil {
			return s.recordRefusal(op, parent, accesspolicy.Reason(err), p.Name, err, peers...)
		}
	}
	return nil
}

func (s *Server) recordRefusal(op approval.Operation, parent, reason, hostName string, cause error, peers ...approval.Peer) error {
	if err := s.telemetry.audit.reject(op, parent, reason, hostName, peers...); err != nil {
		// No authority or remote effect is allowed when its refusal cannot be
		// recorded. Existing grants are also invalidated on audit failure.
		return s.failAudit(err)
	}
	return cause
}

func (s *Server) recordAuthorityFailure(op approval.Operation, parent, reason string, cause error, peers ...approval.Peer) error {
	name := ""
	if p, err := s.store.vault.Profile(op.Host); err == nil {
		name = p.Name
	}
	return s.recordRefusal(op, parent, reason, name, cause, peers...)
}

func (s *Server) auditRequest(event string, r *approval.Request, actors ...approval.Peer) error {
	name := ""
	if r != nil {
		if p, err := s.store.vault.Profile(r.Operation.Host); err == nil {
			name = p.Name
		}
	}
	if s.telemetry.auditFault.Load() {
		return errAuditUnavailable
	}
	if err := s.telemetry.audit.writeHost(event, r, name, actors...); err != nil {
		return s.failAudit(err)
	}
	return nil
}

func (s *Server) auditCompletion(r *approval.Request, outcome string, code *int) error {
	if s.telemetry.auditFault.Load() {
		return errAuditUnavailable
	}
	name := ""
	if p, err := s.store.vault.Profile(r.Operation.Host); err == nil {
		name = p.Name
	}
	if err := s.telemetry.audit.writeOutcome("ended", r, name, outcome, code); err != nil {
		return s.failAudit(err)
	}
	s.recordGuardedOutcome(r, outcome, code)
	return nil
}

func (s *Server) recordGuardedOutcome(r *approval.Request, outcome string, code *int) {
	if r == nil || r.ParentID == "" {
		return
	}
	mapped := "err"
	exit := 1
	if code != nil {
		exit = *code
	}
	switch outcome {
	case "success":
		mapped = "ok"
		if code == nil {
			exit = 0
		}
	case "failed", "cancelled", "unknown":
		mapped = "err"
		if code == nil {
			exit = 1
		}
	}
	s.auth.approvals.RecordOutcome(r.ParentID, r.Operation, mapped, exit)
}

func (s *Server) auditExpiries() {
	for _, r := range s.auth.approvals.DrainExpired() {
		if err := s.auditRequest("expired", &r); err != nil {
			s.auth.approvals.Lock()
			return
		}
	}
}

func (s *Server) auditPolicyChange(old accesspolicy.Policy, existed bool, p vault.Profile) error {
	if existed && samePolicy(old, p.Policy) {
		return nil
	}
	r := approval.Request{OwnerIssued: true, Operation: approval.Operation{Host: p.ID, Kind: "policy", Client: "所有者", PathProtection: !p.Policy.Unrestricted}}
	if err := s.auditRequest("policy_changed", &r); err != nil {
		s.auth.approvals.Lock()
		return err
	}
	return nil
}

func samePolicy(a, b accesspolicy.Policy) bool {
	return a.Disabled == b.Disabled && a.Unrestricted == b.Unrestricted && slices.Equal(a.Paths(), b.Paths())
}

// sameConnection compares everything that decides where a session lands and
// how it authenticates. Name and Group are display metadata only.
func sameConnection(a, b vault.Profile) bool {
	return a.Host == b.Host && a.Port == b.Port && a.User == b.User && a.Fingerprint == b.Fingerprint &&
		a.Auth == b.Auth && a.AgentFingerprint == b.AgentFingerprint && a.Password == b.Password &&
		a.PrivateKey == b.PrivateKey && a.KeyPassphrase == b.KeyPassphrase && a.Network == b.Network &&
		a.Terminal == b.Terminal && a.Hardware == b.Hardware && a.VNC == b.VNC
}

func (s *Server) invalidateProfile(old vault.Profile, existed bool, p vault.Profile) {
	connection := existed && sameConnection(old, p)
	if connection && samePolicy(old.Policy, p.Policy) {
		// External grants were approved under the old name; the owner's own
		// sessions and verified transports stay as they are.
		s.auth.approvals.InvalidateAutomationHost(p.ID)
		s.invalidateRelayDependents(p.ID)
		return
	}
	// Canonical roots are the owner's configuration; a policy or address change
	// must not be served from a cached resolution.
	s.engine.roots.clear()
	if connection {
		// A relay's policy governs work on the relay itself, not the routes
		// through it, and the owner's own sessions stay open.
		s.auth.approvals.InvalidateAutomationHost(p.ID)
		return
	}
	// Verified connections to the old address must not be reused.
	s.engine.conns.clear()
	s.invalidateRelayDependents(p.ID)
	s.auth.approvals.InvalidateHost(p.ID)
}

// invalidateRouteDependents revokes external authority on connections that use a
// saved route by default, and on every connection that reaches its target
// through such a connection as a jump host. Only the owner may select a route
// for one run, and the owner's established streams keep their transport; the
// next connection resolves the edited route.
func (s *Server) invalidateRouteDependents(routeID string) {
	users := map[string]bool{}
	for _, summary := range s.store.vault.Summaries() {
		candidate, err := s.store.vault.Profile(summary.ID)
		if err == nil && candidate.Network.RouteID == routeID {
			users[candidate.ID] = true
		}
	}
	if len(users) == 0 {
		return
	}
	throughUser := func(route []vault.Profile) bool {
		for _, hop := range route[1:] {
			if users[hop.ID] {
				return true
			}
		}
		return false
	}
	for _, summary := range s.store.vault.Summaries() {
		if users[summary.ID] {
			s.auth.approvals.InvalidateAutomationHost(summary.ID)
			continue
		}
		candidate, err := s.store.vault.Profile(summary.ID)
		if err != nil {
			continue
		}
		if route, err := s.store.vault.ResolveRoute(candidate); err != nil || throughUser(route) {
			s.auth.approvals.InvalidateAutomationHost(summary.ID)
		}
	}
	// Temporary owner routes are absent from the saved profile graph.
	for _, request := range s.auth.approvals.List() {
		op := request.Operation
		if !op.Route.Temporary() || op.Route.Mode == "direct" {
			continue
		}
		candidate, err := s.store.vault.Profile(op.Host)
		if err != nil {
			continue
		}
		if route, err := s.operationRoute(candidate, op.Route); err != nil || throughUser(route) {
			s.auth.approvals.InvalidateAutomationHost(op.Host)
		}
	}
}

// ownerProfileRequest describes an owner configuration change for the audit by
// connection only; credentials and key material never enter the record.
func ownerProfileRequest(id, kind, host string, peer approval.Peer) approval.Request {
	return approval.Request{OwnerIssued: true, ID: id, Peer: peer, Operation: approval.Operation{Kind: kind, Host: host, Client: "所有者"}}
}

// auditedOwnerChange records the attempt before apply and its outcome after,
// so a change the log cannot hold is never made.
func (s *Server) auditedOwnerChange(r approval.Request, apply, afterCommit func() error) error {
	if err := s.auditRequest("workspace_write", &r); err != nil {
		return err
	}
	applyErr := apply()
	outcome := "success"
	if !vault.WriteApplied(applyErr) {
		outcome = "failed"
	}
	auditErr := s.auditCompletion(&r, outcome, nil)
	if vault.WriteApplied(applyErr) {
		return errors.Join(applyErr, auditErr, afterCommit())
	}
	return errors.Join(applyErr, auditErr)
}

func policyDenial(err error) bool {
	return errors.Is(err, accesspolicy.ErrDisabled) || errors.Is(err, accesspolicy.ErrProtected) ||
		errors.Is(err, accesspolicy.ErrUncontrolled) || errors.Is(err, accesspolicy.ErrCommand) ||
		errors.Is(err, accesspolicy.ErrEmptyCommand) || errors.Is(err, accesspolicy.ErrDestructiveCommand) ||
		errors.Is(err, accesspolicy.ErrInvalidPolicy) || errors.Is(err, accesspolicy.ErrHighRisk)
}

func managementAttempt(q Message) approval.Operation {
	op := approval.Operation{Kind: q.Action, Client: q.Operation.Client, Host: q.Target}
	if q.Profile != nil {
		op.Host = q.Profile.ID
	}
	if q.Details != nil {
		op.Host = q.Details.ID
	}
	if q.ProfileChange != nil {
		op.Host = q.ProfileChange.Profile.ID
	}
	if q.Action == "ownerRequest" {
		op.Host = q.Operation.Host
	}
	return op
}

func (s *Server) invalidateRelayDependents(id string) {
	// Temporary owner routes are absent from the saved profile graph. They
	// must still lose authority when a jump host's identity or credentials change.
	for _, request := range s.auth.approvals.List() {
		op := request.Operation
		if !op.Route.Temporary() || op.Route.Mode == "direct" {
			continue
		}
		candidate, err := s.store.vault.Profile(op.Host)
		if err != nil {
			continue
		}
		route, err := s.operationRoute(candidate, op.Route)
		if err != nil {
			s.auth.approvals.InvalidateHost(op.Host)
			continue
		}
		for _, hop := range route[1:] {
			if hop.ID == id {
				s.auth.approvals.InvalidateHost(op.Host)
				break
			}
		}
	}
	// A relay's credentials or endpoint also belong to every dependent route.
	for _, summary := range s.store.vault.Summaries() {
		if summary.ID == id {
			continue
		}
		candidate, e := s.store.vault.Profile(summary.ID)
		if e != nil {
			continue
		}
		route, e := s.store.vault.ResolveRoute(candidate)
		if e != nil {
			s.auth.approvals.InvalidateHost(summary.ID)
			continue
		}
		for _, hop := range route[1:] {
			if hop.ID == id {
				s.auth.approvals.InvalidateHost(summary.ID)
				break
			}
		}
	}
}
