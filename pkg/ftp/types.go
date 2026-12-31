// Package ftp implements a pure-Go FTP and FTPS (Explicit AUTH TLS and Implicit
// TLS) client using only the Go standard library. It has zero external or
// internal application dependencies so any Go project can reuse it directly.
package ftp

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"os"
	"time"
)

// TLSMode selects the transport security mode of an FTP connection.
type TLSMode uint8

const (
	// TLSNone uses unencrypted FTP (default port 21).
	TLSNone TLSMode = iota
	// TLSExplicit starts in plaintext and upgrades via AUTH TLS + PBSZ 0 + PROT P (default port 21).
	TLSExplicit
	// TLSImplicit negotiates TLS immediately upon TCP connect (default port 990).
	TLSImplicit
	// TLSAuto automatically negotiates Implicit TLS on port 990, or tries Explicit
	// AUTH TLS on other ports and falls back to plain FTP when the server does not
	// advertise TLS support.
	TLSAuto
)

// String returns the canonical protocol identifier ("ftp", "ftpes", "ftps").
func (m TLSMode) String() string {
	switch m {
	case TLSExplicit:
		return "ftpes"
	case TLSImplicit:
		return "ftps"
	default:
		return "ftp"
	}
}

// ParseTLSMode parses a protocol string into a TLSMode.
func ParseTLSMode(proto string) (TLSMode, bool) {
	switch proto {
	case "ftp":
		return TLSNone, true
	case "ftpes":
		return TLSExplicit, true
	case "ftps":
		return TLSImplicit, true
	default:
		return TLSNone, false
	}
}

// DefaultPort returns the standard TCP port for the TLSMode.
func (m TLSMode) DefaultPort() int {
	if m == TLSImplicit {
		return 990
	}
	return 21
}

// Entry describes a remote file, directory, or symbolic link returned by MLSD/MLST/LIST.
type Entry struct {
	Name      string
	Size      int64
	Mode      os.FileMode
	ModTime   time.Time
	IsDir     bool
	IsSymlink bool
	Target    string
	Owner     string
	Group     string
	UID       uint32
	GID       uint32
	HasOwner  bool
}

// Config configures a native FTP/FTPS client connection.
type Config struct {
	TLSMode  TLSMode
	Username string
	Password string

	// DialContext optionally dials control and passive data connections
	// (for example through an HTTP/SOCKS5 proxy or SSH tunnel).
	DialContext func(ctx context.Context, network, addr string) (net.Conn, error)

	// ServerName overrides the TLS SNI hostname. Defaults to the host part of addr.
	ServerName string

	// TLSFingerprint pins the expected leaf certificate SHA-256 fingerprint
	// ("SHA256:<base64>") for TLSExplicit / TLSImplicit connections.
	TLSFingerprint string

	// OnVerifyCertificate is invoked when TLSFingerprint is empty on a TLS
	// connection, allowing callers to implement TOFU certificate approval.
	OnVerifyCertificate func(fingerprint string) error

	// Timeout bounds dial and individual command handshakes. Defaults to 15s.
	Timeout time.Duration
}

// Common sentinel errors returned by Client operations.
var (
	ErrNotFound            = os.ErrNotExist
	ErrPermission          = os.ErrPermission
	ErrNotSupported        = errors.New("ftp: operation not supported by server")
	ErrFingerprintMismatch = errors.New("ftp: server TLS certificate fingerprint mismatch")
)

// ProtoError represents a negative FTP reply (4xx or 5xx).
type ProtoError struct {
	Code    int
	Message string
}

func (e *ProtoError) Error() string {
	return fmt.Sprintf("ftp %d: %s", e.Code, e.Message)
}

// Is implements errors.Is matching against ErrNotFound / ErrPermission / ErrNotSupported.
func (e *ProtoError) Is(target error) bool {
	switch target {
	case ErrNotFound:
		return e.Code == 550
	case ErrNotSupported:
		return e.Code == 500 || e.Code == 502 || e.Code == 504
	}
	return false
}

// CertificateFingerprint formats a DER-encoded X.509 certificate's SHA-256 digest
// using the canonical "SHA256:<base64>" notation shared with SSH and VNC.
func CertificateFingerprint(rawCert []byte) string {
	sum := sha256.Sum256(rawCert)
	return "SHA256:" + base64.RawStdEncoding.EncodeToString(sum[:])
}
