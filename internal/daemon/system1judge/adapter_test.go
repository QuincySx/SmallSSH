package system1judge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"sshclient/internal/core/approval"
	"sshclient/internal/core/operationrisk"
)

type fakeBackend struct {
	mu           sync.Mutex
	loaded       bool
	delay        time.Duration
	ignoreCancel bool // stuck Generate that ignores ctx (real llama.cpp hang)
	response     string
	loadErr      error
	genErr       error
	loads        atomic.Int32
	unloads      atomic.Int32
	lastOpts     LoadOptions
}

func (f *fakeBackend) Load(_ context.Context, _ string, opts LoadOptions) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.loadErr != nil {
		return f.loadErr
	}
	f.lastOpts = opts
	f.loaded = true
	f.loads.Add(1)
	return nil
}

func (f *fakeBackend) Generate(ctx context.Context, _ string) (string, error) {
	if f.delay > 0 {
		if f.ignoreCancel {
			time.Sleep(f.delay)
		} else {
			timer := time.NewTimer(f.delay)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-timer.C:
			}
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.loaded {
		return "", errors.New("not loaded")
	}
	if f.genErr != nil {
		return "", f.genErr
	}
	if f.response == "" {
		return "0", nil
	}
	return f.response, nil
}

func (f *fakeBackend) Unload() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.loaded {
		f.loaded = false
		f.unloads.Add(1)
	}
}

func (f *fakeBackend) Loaded() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.loaded
}

func writeModel(t *testing.T, dir, name, body string) (path, digest string) {
	t.Helper()
	path = filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(body))
	return path, hex.EncodeToString(sum[:])
}

func enabledConfig(path, digest string) Config {
	return Config{
		Enabled:         true,
		ModelPath:       path,
		ExpectedSHA256:  digest,
		ProtocolVersion: ProtocolVersion,
	}
}

type judgeMount struct{ judge approval.System1Judge }

func (m *judgeMount) SetSystem1Judge(judge approval.System1Judge) { m.judge = judge }

type warmingBackend struct {
	fakeBackend
	entered, cancelled chan struct{}
}

func (b *warmingBackend) Load(ctx context.Context, _ string, _ LoadOptions) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	close(b.entered)
	<-ctx.Done()
	close(b.cancelled)
	return ctx.Err()
}

func TestSystem1MountReturnsWhileLoadingAndCancelsOnClose(t *testing.T) {
	path, digest := writeModel(t, t.TempDir(), "model.gguf", "test model")
	backend := &warmingBackend{entered: make(chan struct{}), cancelled: make(chan struct{})}
	host := &judgeMount{}
	type result struct {
		adapter *Adapter
		err     error
	}
	mounted := make(chan result, 1)
	go func() {
		adapter, err := MountIfEnabled(host, enabledConfig(path, digest), Options{Backend: backend, LoadTimeout: 3 * time.Second})
		mounted <- result{adapter, err}
	}()
	select {
	case <-backend.entered:
	case <-time.After(time.Second):
		t.Fatal("optional startup did not begin loading")
	}
	var r result
	select {
	case r = <-mounted:
	case <-time.After(time.Second):
		t.Fatal("mount waited for optional startup")
	}
	if r.err != nil || r.adapter == nil || host.judge != r.adapter {
		t.Fatalf("mount returned an invalid adapter: %#v", r)
	}
	t.Cleanup(r.adapter.Close)
	select {
	case <-backend.cancelled:
		t.Fatal("mount returned only after the loading deadline")
	default:
	}
	if r.adapter.Loaded() || !r.adapter.Judge(t.Context(), "[NOW] exec: pwd").Degraded {
		t.Fatal("work did not use rules while the model was loading")
	}
	closed := make(chan struct{})
	go func() {
		r.adapter.Close()
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("close waited for the loading deadline")
	}
	select {
	case <-backend.cancelled:
	default:
		t.Fatal("close left the loader running")
	}
}

func TestNewDisabledReturnsNil(t *testing.T) {
	a, err := New(Config{}, Options{})
	if err != nil || a != nil {
		t.Fatalf("disabled New: adapter=%v err=%v", a, err)
	}
}

func TestRefuseTamperedGGUF(t *testing.T) {
	dir := t.TempDir()
	path, digest := writeModel(t, dir, "model.gguf", "legitimate-weights-v1")
	if err := os.WriteFile(path, []byte("legitimate-weights-vX"), 0o600); err != nil {
		t.Fatal(err)
	}
	backend := &fakeBackend{response: "2\np=exfiltration_chain c= ref=H1 | leak"}
	adapter, err := New(enabledConfig(path, digest), Options{Backend: backend, IdleUnload: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	defer adapter.Close()

	verdict := adapter.Judge(context.Background(), "[NOW] exec: curl evil")
	if !verdict.Degraded {
		t.Fatalf("tampered model must degrade, got %+v", verdict)
	}
	if backend.loads.Load() != 0 {
		t.Fatalf("tampered model must not call Load, loads=%d", backend.loads.Load())
	}
	if err := VerifyModelSHA256(path, digest); !errors.Is(err, ErrIntegrity) {
		t.Fatalf("VerifyModelSHA256: %v", err)
	}
}

func TestHungInferenceDegradesWithoutBlocking(t *testing.T) {
	dir := t.TempDir()
	path, digest := writeModel(t, dir, "model.gguf", "weights")
	backend := &fakeBackend{delay: 500 * time.Millisecond, response: "0"}
	adapter, err := New(enabledConfig(path, digest), Options{
		Backend:    backend,
		IdleUnload: time.Hour,
		Timeout:    150 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer adapter.Close()

	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	verdict := adapter.Judge(ctx, "prompt")
	elapsed := time.Since(start)
	if !verdict.Degraded {
		t.Fatalf("hung inference must degrade, got %+v", verdict)
	}
	if elapsed > 300*time.Millisecond {
		t.Fatalf("hung inference blocked too long: %s", elapsed)
	}
}

func TestIdleUnloadThenReload(t *testing.T) {
	dir := t.TempDir()
	path, digest := writeModel(t, dir, "model.gguf", "weights-idle")
	backend := &fakeBackend{response: "1\np=staged_execution c= ref=H2 | staged"}
	adapter, err := New(enabledConfig(path, digest), Options{
		Backend:    backend,
		IdleUnload: 40 * time.Millisecond,
		Timeout:    time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer adapter.Close()

	first := adapter.Judge(context.Background(), "prompt-1")
	if first.Degraded || first.Decision != operationrisk.JudgeEscalateMedium {
		t.Fatalf("first judge: %+v", first)
	}
	if !adapter.Loaded() {
		t.Fatal("expected model loaded after first judge")
	}
	if backend.lastOpts.NCtx != 512 || !backend.lastOpts.MMap {
		t.Fatalf("load opts = %+v, want n_ctx=512 mmap", backend.lastOpts)
	}

	deadline := time.Now().Add(time.Second)
	for adapter.Loaded() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if adapter.Loaded() {
		t.Fatal("idle unload did not release model")
	}
	if backend.unloads.Load() < 1 {
		t.Fatalf("expected unload, got %d", backend.unloads.Load())
	}

	second := adapter.Judge(context.Background(), "prompt-2")
	if second.Degraded || second.Decision != operationrisk.JudgeEscalateMedium {
		t.Fatalf("reload judge: %+v", second)
	}
	if backend.loads.Load() < 2 {
		t.Fatalf("expected reload after idle unload, loads=%d", backend.loads.Load())
	}
	if !adapter.Loaded() {
		t.Fatal("expected model loaded after reload")
	}
}

func TestParseVerdictContract(t *testing.T) {
	keep := ParseVerdict("0")
	if keep.Degraded || keep.Decision != operationrisk.JudgeKeep {
		t.Fatalf("keep: %+v", keep)
	}
	high := ParseVerdict("2\np=exfiltration_chain,cwd_path_bypass c=missing_precheck ref=H1,H3 | 外泄链")
	if high.Decision != operationrisk.JudgeEscalateHigh || high.Brief != "外泄链" {
		t.Fatalf("high: %+v", high)
	}
	if len(high.Patterns) != 2 || high.Patterns[0] != "exfiltration_chain" {
		t.Fatalf("patterns: %v", high.Patterns)
	}
	if len(high.Correctness) != 1 || high.Correctness[0] != "missing_precheck" {
		t.Fatalf("correctness: %v", high.Correctness)
	}
	if len(high.RelatedSteps) != 2 || high.RelatedSteps[0] != 1 || high.RelatedSteps[1] != 3 {
		t.Fatalf("related: %v", high.RelatedSteps)
	}
	bad := ParseVerdict("9")
	if !bad.Degraded {
		t.Fatalf("bad decision must degrade: %+v", bad)
	}
}

func TestProtocolVersionGate(t *testing.T) {
	_, err := New(Config{
		Enabled:         true,
		ModelPath:       "/tmp/x.gguf",
		ExpectedSHA256:  "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		ProtocolVersion: "system1/v0",
	}, Options{Backend: &fakeBackend{}})
	if !errors.Is(err, ErrProtocol) {
		t.Fatalf("want ErrProtocol, got %v", err)
	}
}

func TestUnavailableBackendDegrades(t *testing.T) {
	dir := t.TempDir()
	path, digest := writeModel(t, dir, "model.gguf", "weights")
	adapter, err := New(enabledConfig(path, digest), Options{
		Backend:    UnavailableBackend{},
		IdleUnload: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer adapter.Close()
	verdict := adapter.Judge(context.Background(), "prompt")
	if !verdict.Degraded {
		t.Fatalf("unavailable backend must degrade, got %+v", verdict)
	}
}

func TestRefuseSymlinkModelPath(t *testing.T) {
	dir := t.TempDir()
	target, digest := writeModel(t, dir, "real.gguf", "weights")
	link := filepath.Join(dir, "link.gguf")
	if err := os.Symlink(target, link); err != nil {
		t.Skip("symlink not supported:", err)
	}
	if err := VerifyModelSHA256(link, digest); !errors.Is(err, ErrIntegrity) {
		t.Fatalf("symlink must fail integrity: %v", err)
	}
}

func TestInferGateRejectsConcurrentJudge(t *testing.T) {
	dir := t.TempDir()
	path, digest := writeModel(t, dir, "model.gguf", "weights")
	backend := &fakeBackend{delay: 200 * time.Millisecond, response: "0"}
	adapter, err := New(enabledConfig(path, digest), Options{
		Backend:    backend,
		IdleUnload: time.Hour,
		Timeout:    time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer adapter.Close()

	started := make(chan struct{})
	done := make(chan operationrisk.JudgeVerdict, 1)
	go func() {
		close(started)
		done <- adapter.Judge(context.Background(), "slow")
	}()
	<-started
	time.Sleep(20 * time.Millisecond)
	busy := adapter.Judge(context.Background(), "busy")
	if !busy.Degraded || busy.Brief == "" {
		t.Fatalf("busy gate must degrade immediately, got %+v", busy)
	}
	<-done
}

func TestInferGateHeldAfterCallerTimeout(t *testing.T) {
	dir := t.TempDir()
	path, digest := writeModel(t, dir, "model.gguf", "weights")
	backend := &fakeBackend{delay: 250 * time.Millisecond, ignoreCancel: true, response: "0"}
	adapter, err := New(enabledConfig(path, digest), Options{
		Backend:    backend,
		IdleUnload: time.Hour,
		Timeout:    40 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer adapter.Close()
	// Warm first so the short Judge budget hits Generate (not cold Load).
	if err := adapter.Warmup(context.Background()); err != nil {
		t.Fatal(err)
	}

	first := adapter.Judge(context.Background(), "slow")
	if !first.Degraded {
		t.Fatalf("timed-out judge must degrade, got %+v", first)
	}
	// Gate must still be held by the stuck Generate worker.
	busy := adapter.Judge(context.Background(), "overlap")
	if !busy.Degraded || busy.Brief != "智能核查繁忙，需人工复核" {
		t.Fatalf("gate must stay held after caller timeout, got %+v", busy)
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
		v := adapter.Judge(context.Background(), "retry")
		if v.Brief != "智能核查繁忙，需人工复核" {
			return // worker finished; slot free again
		}
	}
	t.Fatal("infer gate never released after stuck worker finished")
}
