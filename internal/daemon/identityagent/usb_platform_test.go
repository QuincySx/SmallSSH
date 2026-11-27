//go:build linux || windows

package identityagent

import (
	"context"
	"errors"
	"sshclient/internal/shared/identitymodel"
	"testing"
)

// Exercise the installed provider through the owner API without probing any
// real device or showing a prompt on machines that have the optional tools.
func TestAbsentPlatformUSBToolsExplainUnavailable(t *testing.T) {
	if _, err := systemUSBTools(); !errors.Is(err, missingUSBTools) {
		t.Skip("requires a host without libfido2 tools")
	}
	b := newBackend(t.TempDir(), func([]byte) ([]byte, error) { return make([]byte, 32), nil })
	s, _ := startFake(t, b)
	ctx := context.Background()
	state, err := s.State(ctx)
	if err != nil || state.Supported || state.Provider != "usb" || state.UnavailableReason != missingUSBTools.Error() || len(state.Keys) != 0 {
		t.Fatal(state, err)
	}
	if err := s.Change(ctx, identitymodel.Change{Action: "create", Authentication: "touch", Name: "offline"}); !errors.Is(err, missingUSBTools) {
		t.Fatal("missing device allowed creation", err)
	}
}
