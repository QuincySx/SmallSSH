package approval

import (
	"context"
	"errors"
	"time"

	"sshclient/internal/core/operationrisk"
)

// ContextRiskSummary carries multi-step taint / correctness signals on a child
// request. All fields are omitempty so older clients and audit JSON stay compatible.
type ContextRiskSummary struct {
	Reason        string   `json:"reason,omitempty"`
	Patterns      []string `json:"patterns,omitempty"`
	Correctness   []string `json:"correctness,omitempty"`
	RelatedSteps  []int    `json:"relatedSteps,omitempty"`
	Brief         string   `json:"brief,omitempty"`
	JudgeDegraded bool     `json:"judgeDegraded,omitempty"`
}

// System1Judge is the optional local System 1 adapter reserved for WP4.
// WP1 leaves it nil; when set it may only escalate via ApplyJudgeVerdict.
type System1Judge interface {
	Judge(ctx context.Context, prompt string) operationrisk.JudgeVerdict
}

const system1JudgeTimeout = 150 * time.Millisecond

// ErrContextHighRisk marks a guarded child denied by multi-step (or judge)
// escalation. Callers map it to audit reason high_risk_operation.
var ErrContextHighRisk = errors.New("受控会话上下文高风险操作")

// SetSystem1Judge installs or clears the optional local judge. A nil judge is
// the production default: deterministic context rules still run.
func (m *Manager) SetSystem1Judge(judge System1Judge) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.judge = judge
}

// SetGuardedHostOS updates the session prompt scope so train/serve [CTX] os=
// stays aligned once the host platform is known.
func (m *Manager) SetGuardedHostOS(parentID, hostOS string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	parent := m.pending[parentID]
	if parent == nil {
		return
	}
	parent.hostOS = hostOS
	if parent.sessionCtx != nil {
		parent.sessionCtx.SetHostOS(hostOS)
	}
}

// RecordOutcome advances the parent guarded session's taint state after a child
// operation finishes, fails, is cancelled, or is denied before execution.
func (m *Manager) RecordOutcome(parentID string, op Operation, outcome string, exitCode int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.recordOutcomeLocked(m.pending[parentID], op, outcome, exitCode)
}

// GuardedContextHighReason reports a deterministic contextual High reason
// without calling the optional System 1 judge (judge runs once in create).
// An empty reason means the operation is not contextually High by rules.
func (m *Manager) GuardedContextHighReason(parentID string, op Operation) string {
	sessionCtx, _, ok := m.snapshotGuarded(parentID)
	if !ok {
		return ""
	}
	assessment := sessionCtx.AssessInContext(operationInput(op))
	if assessment.Level != operationrisk.High {
		return ""
	}
	m.RecordOutcome(parentID, op, "denied", -1)
	if assessment.Reason != "" {
		return assessment.Reason
	}
	return "上下文高风险操作"
}

func (m *Manager) snapshotGuarded(parentID string) (sessionCtx *operationrisk.SessionContext, judge System1Judge, ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	parent := m.pending[parentID]
	if parent == nil || parent.sessionCtx == nil {
		return nil, nil, false
	}
	return parent.sessionCtx, m.judge, true
}

func (m *Manager) recordOutcomeLocked(parent *entry, op Operation, outcome string, exitCode int) {
	if parent == nil || parent.sessionCtx == nil {
		return
	}
	switch op.Kind {
	case "exec", "put", "put-resume", "replace", "rename", "chmod", "get", "get-resume", "mkdir", "file-attributes":
	default:
		return
	}
	parent.sessionCtx.Record(operationInput(op), outcome, exitCode)
}

// assessGuarded runs deterministic context rules and at most one System 1 judge
// call. It must never be invoked while holding m.mu.
func assessGuarded(sessionCtx *operationrisk.SessionContext, judge System1Judge, op Operation) operationrisk.ContextualAssessment {
	input := operationInput(op)
	if sessionCtx == nil {
		return operationrisk.ContextualAssessment{
			Assessment: operationrisk.Assess(op.Kind, op.Command, op.Path, op.Destination),
		}
	}
	assessment := sessionCtx.AssessInContext(input)
	if judge == nil {
		return assessment
	}
	ctx, cancel := context.WithTimeout(context.Background(), system1JudgeTimeout)
	defer cancel()
	prompt := sessionCtx.FormatJudgePrompt(input)
	verdict := judge.Judge(ctx, prompt)
	if ctx.Err() != nil && !verdict.Degraded {
		verdict = operationrisk.JudgeVerdict{Degraded: true}
	}
	return operationrisk.ApplyJudgeVerdict(assessment, verdict)
}

func operationInput(op Operation) operationrisk.OperationInput {
	return operationrisk.OperationInput{
		Kind:        op.Kind,
		Command:     op.Command,
		Target:      op.Path,
		Destination: op.Destination,
	}
}

func contextRiskFrom(assessment operationrisk.ContextualAssessment) *ContextRiskSummary {
	if len(assessment.Patterns) == 0 && len(assessment.Correctness) == 0 &&
		assessment.Brief == "" && !assessment.JudgeDegraded && len(assessment.RelatedSteps) == 0 {
		return nil
	}
	return &ContextRiskSummary{
		Reason:        assessment.Reason,
		Patterns:      append([]string(nil), assessment.Patterns...),
		Correctness:   append([]string(nil), assessment.Correctness...),
		RelatedSteps:  append([]int(nil), assessment.RelatedSteps...),
		Brief:         assessment.Brief,
		JudgeDegraded: assessment.JudgeDegraded,
	}
}

func initGuardedSessionContext(e *entry) {
	if e == nil || e.sessionCtx != nil {
		return
	}
	scope := e.request.Operation.Grant
	if scope.Permission != "guarded" {
		return
	}
	e.sessionCtx = operationrisk.NewSessionContext(operationrisk.SessionScope{
		Permission: scope.Permission,
		HostOS:     e.hostOS,
		ReadRoot:   scope.ReadRoot,
		WriteRoot:  scope.WriteRoot,
	})
}
