//go:build !windows

package main

import (
	"os"
	"syscall"
)

// shutdownSignals cancel the command context, so agent still locks the
// service and shell restores the terminal when a supervisor sends SIGTERM.
var shutdownSignals = []os.Signal{os.Interrupt, syscall.SIGTERM}
