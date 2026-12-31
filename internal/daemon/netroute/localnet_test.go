//go:build darwin

package netroute

import (
	"errors"
	"net"
	"strings"
	"syscall"
	"testing"
)

func TestAnnotateLocalNetworkErrorDarwin(t *testing.T) {
	base := &net.OpError{Op: "dial", Net: "tcp", Err: syscall.EHOSTUNREACH}
	got := annotateLocalNetworkError("10.10.1.21:22", base)
	if !errors.Is(got, syscall.EHOSTUNREACH) {
		t.Fatal("lost wrapped EHOSTUNREACH")
	}
	if !strings.Contains(got.Error(), "本地网络") {
		t.Fatalf("missing macOS local network hint: %v", got)
	}
	// Public IPs and other errors are left untouched.
	if pub := annotateLocalNetworkError("8.8.8.8:22", base); pub != base {
		t.Fatalf("public IP should not be annotated: %v", pub)
	}
	other := &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
	if gotOther := annotateLocalNetworkError("10.10.1.21:22", other); gotOther != other {
		t.Fatalf("non-EHOSTUNREACH should not be annotated: %v", gotOther)
	}
}
