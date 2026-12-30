package system1judge

import "sshclient/internal/core/approval"

// JudgeHost is the daemon-side surface that can receive a System1Judge.
// broker.Server satisfies this via SetSystem1Judge.
type JudgeHost interface {
	SetSystem1Judge(judge approval.System1Judge)
}

// MountIfEnabled validates cfg and, when explicitly enabled, constructs an
// Adapter, installs it on host, and returns it for later Close. Disabled or
// invalid-but-disabled configs leave the host unchanged and return (nil, nil).
// A misconfigured enable attempt returns an error and does not install a judge.
// Warmup is optional work owned by the adapter. Unlock can finish while the
// model is loading, and Close cancels a load in progress.
func MountIfEnabled(host JudgeHost, cfg Config, opts Options) (*Adapter, error) {
	adapter, err := New(cfg, opts)
	if err != nil {
		return nil, err
	}
	if adapter == nil || host == nil {
		return nil, nil
	}
	host.SetSystem1Judge(adapter)
	go func() { _ = adapter.Warmup(adapter.ctx) }()
	return adapter, nil
}
