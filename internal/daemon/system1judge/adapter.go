package system1judge

import (
	"context"
	"sync"
	"time"

	"sshclient/internal/core/approval"
	"sshclient/internal/core/operationrisk"
)

// Ensure Adapter satisfies the approval System1Judge contract at compile time.
var _ approval.System1Judge = (*Adapter)(nil)

// Options tune testable lifecycle knobs. Zero values select production defaults.
type Options struct {
	Backend     InferenceBackend
	IdleUnload  time.Duration
	Timeout     time.Duration
	LoadTimeout time.Duration
	LoadOpts    LoadOptions
}

const defaultLoadTimeout = 2 * time.Minute

// Adapter is the smallsshd-side System 1 judge: SHA-256 gated load, mmap/n_ctx
// policy, hard inference timeout, and idle unload back to zero resident weight.
type Adapter struct {
	cfg         Config
	backend     InferenceBackend
	idleUnload  time.Duration
	timeout     time.Duration
	loadTimeout time.Duration
	loadOpts    LoadOptions
	ctx         context.Context
	cancel      context.CancelFunc
	closeOnce   sync.Once

	mu        sync.RWMutex
	idleTimer *time.Timer
	closed    bool
	loading   chan struct{}
	// inferGate caps in-flight Judge work at one. Extra callers fail closed
	// immediately instead of stacking blocked goroutines behind a stuck backend.
	inferGate chan struct{}
}

// New constructs an Adapter when Config.Enabled is true and valid.
// Disabled config returns (nil, nil) so callers can treat nil as "leave unset".
func New(cfg Config, opts Options) (*Adapter, error) {
	cfg = cfg.Normalized()
	if !cfg.Enabled {
		return nil, nil
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	backend := opts.Backend
	if backend == nil {
		backend = DefaultBackend()
	}
	idle := opts.IdleUnload
	if idle <= 0 {
		idle = defaultIdleUnload
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	loadTimeout := opts.LoadTimeout
	if loadTimeout <= 0 {
		loadTimeout = defaultLoadTimeout
	}
	loadOpts := opts.LoadOpts
	if loadOpts.NCtx == 0 {
		loadOpts = DefaultLoadOptions()
	}
	if !loadOpts.MMap {
		loadOpts.MMap = true
	}
	if loadOpts.NCtx != defaultNCtx {
		loadOpts.NCtx = defaultNCtx
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Adapter{
		cfg:         cfg,
		backend:     backend,
		idleUnload:  idle,
		timeout:     timeout,
		loadTimeout: loadTimeout,
		loadOpts:    loadOpts,
		ctx:         ctx,
		cancel:      cancel,
		inferGate:   make(chan struct{}, 1),
	}, nil
}

// Judge runs a single System 1 inference. Timeouts, integrity failures, busy
// gate, and backend errors all return Degraded without blocking the SSH hot
// path beyond the caller's context / adapter hard timeout.
func (a *Adapter) Judge(ctx context.Context, prompt string) operationrisk.JudgeVerdict {
	if a == nil {
		return operationrisk.JudgeVerdict{Degraded: true}
	}
	select {
	case a.inferGate <- struct{}{}:
		// Gate is released only when the worker exits, including after Judge
		// has already returned Degraded on timeout. Otherwise a stuck Generate
		// would free the slot and allow overlapping inference.
	default:
		return operationrisk.JudgeVerdict{
			Degraded: true,
			Brief:    "智能核查繁忙，需人工复核",
		}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	deadline := a.timeout
	if dl, ok := ctx.Deadline(); ok {
		if remain := time.Until(dl); remain > 0 && remain < deadline {
			deadline = remain
		}
	}
	runCtx, cancel := context.WithTimeout(ctx, deadline)
	defer cancel()

	type result struct {
		verdict operationrisk.JudgeVerdict
	}
	ch := make(chan result, 1)
	go func() {
		defer func() { <-a.inferGate }()
		ch <- result{verdict: a.judgeOnce(runCtx, prompt)}
	}()
	select {
	case <-runCtx.Done():
		return operationrisk.JudgeVerdict{
			Degraded: true,
			Brief:    "智能核查超时或不可用，需人工复核",
		}
	case out := <-ch:
		if runCtx.Err() != nil && !out.verdict.Degraded {
			return operationrisk.JudgeVerdict{
				Degraded: true,
				Brief:    "智能核查超时或不可用，需人工复核",
			}
		}
		return out.verdict
	}
}

func (a *Adapter) judgeOnce(ctx context.Context, prompt string) operationrisk.JudgeVerdict {
	if err := a.ensureLoaded(ctx); err != nil {
		return operationrisk.JudgeVerdict{
			Degraded: true,
			Brief:    "智能核查未就绪，需人工复核",
		}
	}
	a.mu.RLock()
	if a.closed {
		a.mu.RUnlock()
		return operationrisk.JudgeVerdict{
			Degraded: true,
			Brief:    "智能核查未就绪，需人工复核",
		}
	}
	raw, err := a.backend.Generate(ctx, prompt)
	a.mu.RUnlock()
	if err != nil || ctx.Err() != nil {
		return operationrisk.JudgeVerdict{
			Degraded: true,
			Brief:    "智能核查超时或不可用，需人工复核",
		}
	}
	a.touchIdle()
	return ParseVerdict(raw)
}

func (a *Adapter) ensureLoaded(ctx context.Context) error {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return ErrDisabled
	}
	if a.loading != nil {
		a.mu.Unlock()
		return ErrBackendUnavailable
	}
	if a.backend.Loaded() {
		a.resetIdleTimerLocked()
		a.mu.Unlock()
		return nil
	}
	// Cold llama-server spawn exceeds the Judge hard timeout. When the caller
	// only has a short budget left, kick a background load and degrade this
	// request instead of holding inferGate for minutes.
	remain := a.loadTimeout
	if deadline, ok := ctx.Deadline(); ok {
		if until := time.Until(deadline); until > 0 {
			remain = until
		}
	}
	a.loading = make(chan struct{})
	a.mu.Unlock()
	if remain < 500*time.Millisecond {
		go func() { _ = a.finishLoad(a.ctx) }()
		return ErrBackendUnavailable
	}
	return a.finishLoad(ctx)
}

func (a *Adapter) finishLoad(ctx context.Context) error {
	defer func() {
		a.mu.Lock()
		close(a.loading)
		a.loading = nil
		a.mu.Unlock()
	}()
	loadCtx, cancel := context.WithTimeout(ctx, a.loadTimeout)
	defer cancel()
	stop := context.AfterFunc(a.ctx, cancel)
	defer stop()
	if err := a.ctx.Err(); err != nil {
		return err
	}
	if err := verifyModelSHA256(loadCtx, a.cfg.ModelPath, a.cfg.ExpectedSHA256); err != nil {
		return err
	}
	if err := a.backend.Load(loadCtx, a.cfg.ModelPath, a.loadOpts); err != nil {
		return err
	}
	a.mu.Lock()
	if !a.closed {
		a.resetIdleTimerLocked()
	}
	a.mu.Unlock()
	return nil
}

// Warmup verifies the GGUF and starts the inference child outside the SSH hot
// path. Safe to call once after MountIfEnabled; failures leave the adapter
// installed but Judges will degrade until a later load succeeds.
func (a *Adapter) Warmup(ctx context.Context) error {
	if a == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return ErrDisabled
	}
	if a.loading != nil {
		a.mu.Unlock()
		return ErrBackendUnavailable
	}
	if a.backend.Loaded() {
		a.resetIdleTimerLocked()
		a.mu.Unlock()
		return nil
	}
	a.loading = make(chan struct{})
	a.mu.Unlock()
	return a.finishLoad(ctx)
}

func (a *Adapter) touchIdle() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed || a.loading != nil || !a.backend.Loaded() {
		return
	}
	a.resetIdleTimerLocked()
}

func (a *Adapter) resetIdleTimerLocked() {
	if a.idleTimer != nil {
		a.idleTimer.Stop()
	}
	a.idleTimer = time.AfterFunc(a.idleUnload, a.idleUnloadNow)
}

func (a *Adapter) idleUnloadNow() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed || a.loading != nil {
		return
	}
	a.backend.Unload()
	if a.idleTimer != nil {
		a.idleTimer.Stop()
		a.idleTimer = nil
	}
}

// Close permanently disables the adapter and unloads any resident model.
func (a *Adapter) Close() {
	if a == nil {
		return
	}
	a.closeOnce.Do(func() {
		a.cancel()
		a.mu.Lock()
		a.closed = true
		loading := a.loading
		if a.idleTimer != nil {
			a.idleTimer.Stop()
			a.idleTimer = nil
		}
		a.mu.Unlock()
		if loading != nil {
			<-loading
		}
		a.backend.Unload()
	})
}

// Loaded reports whether the backend currently holds model weights (tests).
func (a *Adapter) Loaded() bool {
	if a == nil {
		return false
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	return !a.closed && a.loading == nil && a.backend.Loaded()
}

// Config returns a copy of the normalized enable config.
func (a *Adapter) Config() Config {
	if a == nil {
		return Config{}
	}
	return a.cfg
}
