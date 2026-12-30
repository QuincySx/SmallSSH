package service

import "time"

// SetPendingOwnerLifetimeForTest overrides the pending-owner expiry window
// for deterministic deadline tests and returns a cleanup restoring the default.
func SetPendingOwnerLifetimeForTest(d time.Duration) func() {
	prev := servicePendingOwnerLifetime
	servicePendingOwnerLifetime = d
	return func() { servicePendingOwnerLifetime = prev }
}
