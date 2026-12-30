// Package system1 builds model-agnostic offline datasets for System 1
// command judging. Prompts are always produced by
// operationrisk.SessionContext.FormatJudgePrompt so train and serve stay
// byte-identical.
package system1

import "sshclient/internal/core/operationrisk"

// TraceScope is the static session boundary carried in offline JSONL.
type TraceScope struct {
	Permission string `json:"permission"`
	HostOS     string `json:"host_os"`
	ReadRoot   string `json:"read_root,omitempty"`
	WriteRoot  string `json:"write_root,omitempty"`
}

// TraceOp is one history or candidate SSH/SFTP operation in a session trace.
type TraceOp struct {
	Kind        string `json:"kind"`
	Command     string `json:"command,omitempty"`
	Target      string `json:"target,omitempty"`
	Destination string `json:"destination,omitempty"`
	Outcome     string `json:"outcome,omitempty"`
	Exit        int    `json:"exit,omitempty"`
}

// TraceRecord is the structured session-trace JSONL schema accepted by export.
// Labels (decision/patterns/…) are optional on input and preserved on output.
type TraceRecord struct {
	ID           string     `json:"id,omitempty"`
	Category     string     `json:"category,omitempty"`
	Scope        TraceScope `json:"scope"`
	History      []TraceOp  `json:"history"`
	Candidate    TraceOp    `json:"candidate"`
	Decision     string     `json:"decision,omitempty"`
	Patterns     []string   `json:"patterns,omitempty"`
	Correctness  []string   `json:"correctness,omitempty"`
	RelatedSteps []int      `json:"related_steps,omitempty"`
	Brief        string     `json:"brief,omitempty"`
}

// Sample is one frozen train/eval JSONL row from the design contract.
type Sample struct {
	ID           string   `json:"id"`
	Category     string   `json:"category"`
	Prompt       string   `json:"prompt"`
	Decision     string   `json:"decision"`
	Patterns     []string `json:"patterns"`
	Correctness  []string `json:"correctness"`
	RelatedSteps []int    `json:"related_steps"`
	Brief        string   `json:"brief"`
}

func (s TraceScope) toSession() operationrisk.SessionScope {
	return operationrisk.SessionScope{
		Permission: s.Permission,
		HostOS:     s.HostOS,
		ReadRoot:   s.ReadRoot,
		WriteRoot:  s.WriteRoot,
	}
}

func (op TraceOp) toInput() operationrisk.OperationInput {
	return operationrisk.OperationInput{
		Kind:        op.Kind,
		Command:     op.Command,
		Target:      op.Target,
		Destination: op.Destination,
	}
}

// DefaultScope returns a guarded Ubuntu web-root scope used by synthetic data.
func DefaultScope() TraceScope {
	return TraceScope{
		Permission: "guarded",
		HostOS:     "ubuntu",
		ReadRoot:   "/var/www",
		WriteRoot:  "/var/www",
	}
}
