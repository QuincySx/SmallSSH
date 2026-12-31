//go:build !darwin

package localipc

import "context"

// StartManagedDaemon is a no-op outside macOS.
func StartManagedDaemon(_ context.Context, _, _ string) (bool, error) {
	return false, nil
}
