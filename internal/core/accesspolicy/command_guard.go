package accesspolicy

import "sshclient/internal/core/operationrisk"

// DestructiveCommand retains the persistent policy's existing best-effort guard.
func DestructiveCommand(command string) string { return operationrisk.DestructiveCommand(command) }
