package broker

import (
	"errors"

	"sshclient/internal/core/approval"
	"sshclient/internal/shared/protocol"
)

// authorityFailure binds the caller's peer to recordAuthorityFailure so a
// handler only supplies what was attempted and why it was refused.
func (s *Server) authorityFailure(channel *callerChannel) func(approval.Operation, string, string, error) error {
	peer := channel.peer
	return func(op approval.Operation, parent, reason string, cause error) error {
		return s.recordAuthorityFailure(op, parent, reason, cause, peer)
	}
}

// ownerRequiredFailure audits a request that needed the owner's proof and did
// not carry it, then returns the denial.
func (s *Server) ownerRequiredFailure(q Message, channel *callerChannel) error {
	var peers []approval.Peer
	if channel != nil {
		peers = append(peers, channel.peer)
	}
	return s.recordAuthorityFailure(managementAttempt(q), "", "owner_required", approval.ErrDenied, peers...)
}

// controlMessage changes authorization state and returns a response value.
// It has no transport: every deferred unlock completes before the caller writes.
func (s *Server) controlMessage(q Message, channel *callerChannel) (Message, error) {
	if s.telemetry.auditFault.Load() {
		switch q.Action {
		case "request", "ownerRequest", "decide", "delegate", "renewSession", "profileChange", "profilePut", "profileDetails", "profileDelete", "workspaceWrite":
			return Message{}, errAuditUnavailable
		}
	}
	switch q.Action {
	case "workspaceRead":
		return s.workspaceRead(q, channel)
	case "workspaceWrite":
		return s.workspaceWrite(q, channel)
	}
	if handler, ok := controlHandlers[q.Action]; ok {
		return handler(s, q, channel)
	}
	return Message{}, errors.New("不支持的本地操作")
}

func errorResponse(err error) Message {
	code := ""
	if errors.Is(err, approval.ErrSessionExpired) {
		code = "session_expired"
	}
	if errors.Is(err, approval.ErrSessionRenewing) {
		code = "session_renewing"
	}
	if errors.Is(err, approval.ErrReviewPending) {
		code = "operation_review_pending"
	}
	if policyDenial(err) {
		code = "automation_policy"
	}
	if sentinel := protocol.ErrorCodeFor(err); sentinel != "" {
		code = sentinel
	}
	return Message{Action: "error", Error: err.Error(), ErrorCode: code}
}

// controlHandlers routes each local control action to its handler. The handlers
// are grouped by what they change: sessions and requests (control_session.go),
// decisions (control_decide.go) and saved configuration (control_config.go).
var controlHandlers = map[string]func(*Server, Message, *callerChannel) (Message, error){
	"agentIdentities":     (*Server).ctlAgentIdentities,
	"auditHistory":        (*Server).ctlAuditHistory,
	"decide":              (*Server).ctlDecide,
	"delegate":            (*Server).ctlDelegate,
	"delegationChallenge": (*Server).ctlDelegationChallenge,
	"hosts":               (*Server).ctlHosts,
	"openOperation":       (*Server).ctlOpenOperation,
	"ownerRequest":        (*Server).ctlOwnerRequest,
	"pending":             (*Server).ctlPending,
	"profileChallenge":    (*Server).ctlProfileChallenge,
	"profileChange":       (*Server).ctlProfileChange,
	"profileDelete":       (*Server).ctlProfileDelete,
	"profileDetails":      (*Server).ctlProfileDetails,
	"profilePut":          (*Server).ctlProfilePut,
	"renewSession":        (*Server).ctlRenewalChallenge,
	"renewalChallenge":    (*Server).ctlRenewalChallenge,
	"request":             (*Server).ctlRequest,
	"revoke":              (*Server).ctlRevoke,
	"sessionStatus":       (*Server).ctlSessionStatus,
	"status":              (*Server).ctlStatus,
	"withdraw":            (*Server).ctlWithdraw,
}
