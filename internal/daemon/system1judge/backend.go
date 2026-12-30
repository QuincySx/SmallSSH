package system1judge

import "context"

// InferenceBackend is the injectable token-generation surface. Production may
// bind llama.cpp / a managed subprocess behind this; tests inject fakes so no
// real GGUF weights are required. The default build links only the unavailable
// stub so cmd/desktop and cmd/ssh-client never pull an inference runtime.
type InferenceBackend interface {
	Load(ctx context.Context, path string, opts LoadOptions) error
	Generate(ctx context.Context, prompt string) (string, error)
	Unload()
	Loaded() bool
}

// UnavailableBackend is the injectable fail-closed stub used by tests (and as
// a fallback when no llama-server binary is available). SHA verification and
// Adapter lifecycle still run; Generate/Load return ErrBackendUnavailable so
// Judge degrades to the deterministic rules path.
type UnavailableBackend struct{}

func (UnavailableBackend) Load(context.Context, string, LoadOptions) error {
	return ErrBackendUnavailable
}

func (UnavailableBackend) Generate(context.Context, string) (string, error) {
	return "", ErrBackendUnavailable
}

func (UnavailableBackend) Unload() {}

func (UnavailableBackend) Loaded() bool { return false }
