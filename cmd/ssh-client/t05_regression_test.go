package main

import (
	"errors"
	"os"
	"runtime"
	"slices"
	"syscall"
	"testing"
)

func TestT05TunnelRecognizesLegacySessionSelection(t *testing.T) {
	for _, command := range [][]string{{"tunnel"}, {"tunnel", "local"}, {"tunnel", "socks5"}} {
		if got := sessionForCommand(command, "", false, "my-ai.json"); got != "my-ai.json" {
			t.Fatal("tunnel did not refuse the legacy session selection", command, got)
		}
		if got := sessionForCommand(command, "", true, "my-ai.json"); got != "" {
			t.Fatal("explicit empty flag did not opt out", command, got)
		}
	}
}

func TestT05ShutdownSignalsIncludeSIGTERMOnUnix(t *testing.T) {
	if !slices.Contains(shutdownSignals, os.Interrupt) {
		t.Fatal("Ctrl+C no longer cancels the command context")
	}
	hasTerm := slices.Contains(shutdownSignals, os.Signal(syscall.SIGTERM))
	if runtime.GOOS != "windows" && !hasTerm {
		t.Fatal("SIGTERM skips agent locking and shell terminal restore")
	}
}

func TestT05DockerWithdrawsOnlyBeforeStart(t *testing.T) {
	started := false
	withdrawn := 0
	withdrawUnlessStarted(&started, func() { withdrawn++ })()
	if withdrawn != 1 {
		t.Fatal("a pending request was not withdrawn")
	}
	started = true
	withdrawUnlessStarted(&started, func() { withdrawn++ })()
	if withdrawn != 1 {
		t.Fatal("a started operation sent a redundant withdraw")
	}
}

func TestT05DockerTerminalUsesLocalTerminalSize(t *testing.T) {
	size := func(cols, rows int, err error) func() (int, int, error) {
		return func() (int, int, error) { return cols, rows, err }
	}
	for _, tc := range []struct {
		name       string
		kind       string
		size       func() (int, int, error)
		cols, rows int
	}{
		{"real terminal", "docker-terminal", size(132, 41, nil), 132, 41},
		{"not a terminal", "docker-terminal", size(0, 0, errors.New("not a terminal")), 80, 24},
		{"zero size", "docker-terminal", size(0, 0, nil), 80, 24},
		{"logs", "docker-logs", size(132, 41, nil), 100, 30},
	} {
		if cols, rows := dockerStartSize(tc.kind, tc.size); cols != tc.cols || rows != tc.rows {
			t.Fatalf("%s: size = %dx%d, want %dx%d", tc.name, cols, rows, tc.cols, tc.rows)
		}
	}
}
