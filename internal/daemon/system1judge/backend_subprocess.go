package system1judge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	envInferServer      = "SMALLSSH_SYSTEM1_LLAMA_SERVER"
	envInferExtra       = "SMALLSSH_SYSTEM1_LLAMA_ARGS"
	defaultNPredict     = 24
	subprocessStopGrace = 2 * time.Second
)

// SubprocessBackend is the cgo-free production InferenceBackend: it spawns a
// local llama-server for the verified GGUF, speaks the completion HTTP API,
// and kills the child on Unload so resident weight returns to zero.
type SubprocessBackend struct {
	ServerBin string // empty → SMALLSSH_SYSTEM1_LLAMA_SERVER or llama-server on PATH
	ExtraArgs []string
	NPredict  int

	mu      sync.Mutex
	cmd     *exec.Cmd
	done    <-chan struct{}
	baseURL string
	client  *http.Client
	loaded  bool
}

// DefaultBackend returns the managed llama-server subprocess backend.
func DefaultBackend() InferenceBackend {
	return &SubprocessBackend{}
}

func (b *SubprocessBackend) Load(ctx context.Context, path string, opts LoadOptions) error {
	if b == nil {
		return ErrBackendUnavailable
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.loaded {
		return nil
	}
	bin, err := b.resolveServerBin()
	if err != nil {
		return err
	}
	if opts.NCtx <= 0 {
		opts = DefaultLoadOptions()
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("%w: reserve port: %v", ErrBackendUnavailable, err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	args := []string{
		"-m", path,
		"-c", strconv.Itoa(opts.NCtx),
		"--port", strconv.Itoa(port),
		"--host", "127.0.0.1",
		"-n", strconv.Itoa(b.nPredict()),
		"--temp", "0",
	}
	if opts.MMap {
		args = append(args, "--load-mode", "mmap")
	}
	args = append(args, b.extraArgs()...)

	cmd := exec.Command(bin, args...)
	cmd.WaitDelay = subprocessStopGrace
	cmd.Stdout = io.Discard
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	setSubprocessGroup(cmd)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("%w: start llama-server: %v", ErrBackendUnavailable, err)
	}
	done := make(chan struct{})
	go b.watchExit(cmd, done)

	baseURL := fmt.Sprintf("http://127.0.0.1:%d", port)
	client := &http.Client{Timeout: 30 * time.Second}
	if err := waitServerReady(ctx, client, baseURL, done); err != nil {
		terminateSubprocess(cmd, done)
		return fmt.Errorf("%w: llama-server ready: %v (%s)", ErrBackendUnavailable, err, strings.TrimSpace(stderr.String()))
	}

	b.cmd, b.done = cmd, done
	b.baseURL = baseURL
	b.client = client
	b.loaded = true
	return nil
}

func (b *SubprocessBackend) Generate(ctx context.Context, prompt string) (string, error) {
	if b == nil {
		return "", ErrBackendUnavailable
	}
	b.mu.Lock()
	loaded := b.loaded
	baseURL := b.baseURL
	client := b.client
	nPredict := b.nPredict()
	b.mu.Unlock()
	if !loaded || baseURL == "" || client == nil {
		return "", ErrBackendUnavailable
	}

	body, err := json.Marshal(map[string]any{
		"prompt":      formatCompletionPrompt(prompt),
		"n_predict":   nPredict,
		"temperature": 0.0,
		"stream":      false,
	})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/completion", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("%w: completion HTTP %d: %s", ErrBackendUnavailable, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var parsed struct {
		Content string `json:"content"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", fmt.Errorf("%w: decode completion: %v", ErrBackendUnavailable, err)
	}
	return parsed.Content, nil
}

func (b *SubprocessBackend) Unload() {
	if b == nil {
		return
	}
	b.mu.Lock()
	cmd, done := b.cmd, b.done
	b.cmd, b.done = nil, nil
	b.baseURL = ""
	b.client = nil
	b.loaded = false
	b.mu.Unlock()
	if cmd != nil {
		terminateSubprocess(cmd, done)
	}
}

func (b *SubprocessBackend) Loaded() bool {
	if b == nil {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.loaded
}

func (b *SubprocessBackend) resolveServerBin() (string, error) {
	if b.ServerBin != "" {
		if _, err := os.Stat(b.ServerBin); err != nil {
			return "", fmt.Errorf("%w: %v", ErrBackendUnavailable, err)
		}
		return b.ServerBin, nil
	}
	if env := strings.TrimSpace(os.Getenv(envInferServer)); env != "" {
		if _, err := os.Stat(env); err != nil {
			return "", fmt.Errorf("%w: %v", ErrBackendUnavailable, err)
		}
		return env, nil
	}
	if path, err := exec.LookPath("llama-server"); err == nil {
		return path, nil
	}
	for _, candidate := range []string{
		"/opt/homebrew/bin/llama-server",
		"/usr/local/bin/llama-server",
	} {
		if st, err := os.Stat(candidate); err == nil && !st.IsDir() {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("%w: llama-server not found (set %s)", ErrBackendUnavailable, envInferServer)
}

func (b *SubprocessBackend) extraArgs() []string {
	if len(b.ExtraArgs) > 0 {
		return append([]string(nil), b.ExtraArgs...)
	}
	raw := strings.TrimSpace(os.Getenv(envInferExtra))
	if raw == "" {
		return nil
	}
	return strings.Fields(raw)
}

func (b *SubprocessBackend) nPredict() int {
	if b.NPredict > 0 {
		return b.NPredict
	}
	return defaultNPredict
}

func (b *SubprocessBackend) watchExit(cmd *exec.Cmd, done chan<- struct{}) {
	_ = cmd.Wait()
	close(done)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.cmd == cmd {
		b.cmd, b.done = nil, nil
		b.baseURL = ""
		b.client = nil
		b.loaded = false
	}
}

func waitServerReady(ctx context.Context, client *http.Client, baseURL string, done <-chan struct{}) error {
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	var last error
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/health", nil)
		if err != nil {
			return err
		}
		resp, err := client.Do(req)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				return nil
			}
			last = fmt.Errorf("health HTTP %d", resp.StatusCode)
		} else {
			last = err
		}
		select {
		case <-done:
			return errors.New("llama-server exited before becoming ready")
		case <-ctx.Done():
			if last != nil {
				return errors.Join(ctx.Err(), last)
			}
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// ResolveLlamaServerBin reports which llama-server binary DefaultBackend would use.
func ResolveLlamaServerBin() (string, error) {
	return (&SubprocessBackend{}).resolveServerBin()
}

// system1SystemPrompt matches tools/system1/train/predict_mlx.py so serve-time
// completions stay aligned with the LoRA chat-template training distribution.
const system1SystemPrompt = "You are SmallSSH System1 (system1/v1). " +
	"Reply with a single ASCII decision digit 0|1|2|3 as the first character. " +
	"If the decision is not 0, optionally add a second line: " +
	"p=<patterns> c=<correctness> ref=<H1,H2> | <brief>≤25 Chinese chars."

func formatCompletionPrompt(userPrompt string) string {
	userPrompt = strings.TrimRight(userPrompt, "\n")
	var b strings.Builder
	b.WriteString("<start_of_turn>user\n")
	b.WriteString(system1SystemPrompt)
	b.WriteByte('\n')
	b.WriteByte('\n')
	b.WriteString(userPrompt)
	b.WriteString("<end_of_turn>\n")
	b.WriteString("<start_of_turn>model\n")
	return b.String()
}
