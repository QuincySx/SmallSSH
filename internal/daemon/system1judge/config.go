// Package system1judge is the optional local GGUF System 1 adapter for smallsshd.
// It must never be imported by cmd/desktop or cmd/ssh-client.
package system1judge

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// ProtocolVersion is the fixed wire/protocol tag for System 1 prompts and
// first-token verdicts. Replacing a GGUF only requires updating the hash list.
const ProtocolVersion = "system1/v1"

const (
	defaultNCtx       = 512
	defaultIdleUnload = 60 * time.Second
	// Digit + short brief on Apple Silicon with llama-server is typically
	// ~80–250ms after warmup; 150ms clipped the brief and failed closed.
	defaultTimeout = 300 * time.Millisecond
)

// Config enables the local System 1 adapter. Default is off: Enabled must be
// true and both ModelPath and ExpectedSHA256 must be set by the operator.
type Config struct {
	Enabled         bool   `json:"enabled"`
	ModelPath       string `json:"modelPath,omitempty"`
	ExpectedSHA256  string `json:"expectedSHA256,omitempty"`
	ProtocolVersion string `json:"protocolVersion,omitempty"`
}

// LoadOptions are fixed runtime constraints passed to the inference backend.
type LoadOptions struct {
	NCtx int
	MMap bool
}

// DefaultLoadOptions returns the locked System 1 load policy.
func DefaultLoadOptions() LoadOptions {
	return LoadOptions{NCtx: defaultNCtx, MMap: true}
}

var (
	// ErrDisabled means the operator has not opted into local System 1.
	ErrDisabled = errors.New("system1: disabled")
	// ErrProtocol means the declared protocol version is not supported.
	ErrProtocol = errors.New("system1: unsupported protocol version")
	// ErrIntegrity means the GGUF failed SHA-256 verification.
	ErrIntegrity = errors.New("system1: model integrity check failed")
	// ErrBackendUnavailable means no native inference runtime is linked.
	ErrBackendUnavailable = errors.New("system1: inference backend unavailable")
	// ErrNotConfigured means enable was requested without a path or hash.
	ErrNotConfigured = errors.New("system1: model path or sha256 not configured")
)

// Validate checks explicit-enable requirements without touching the filesystem.
func (c Config) Validate() error {
	if !c.Enabled {
		return ErrDisabled
	}
	version := strings.TrimSpace(c.ProtocolVersion)
	if version == "" {
		version = ProtocolVersion
	}
	if version != ProtocolVersion {
		return fmt.Errorf("%w: %q (want %s)", ErrProtocol, version, ProtocolVersion)
	}
	if strings.TrimSpace(c.ModelPath) == "" || strings.TrimSpace(c.ExpectedSHA256) == "" {
		return ErrNotConfigured
	}
	return nil
}

// Normalized returns a copy with the default protocol version filled in.
func (c Config) Normalized() Config {
	out := c
	if strings.TrimSpace(out.ProtocolVersion) == "" {
		out.ProtocolVersion = ProtocolVersion
	}
	out.ExpectedSHA256 = strings.ToLower(strings.TrimSpace(out.ExpectedSHA256))
	out.ModelPath = strings.TrimSpace(out.ModelPath)
	out.ProtocolVersion = strings.TrimSpace(out.ProtocolVersion)
	return out
}
