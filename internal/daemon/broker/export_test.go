package broker

import (
	"testing"
	"time"
)

// Deterministic clocks are available to external integration tests only.
var OpenSessionWithClockForTest = openSession

// UseFastMonitorIntervalsForTest shortens background telemetry intervals for
// deterministic tests and restores production defaults in t.Cleanup.
func UseFastMonitorIntervalsForTest(t testing.TB) {
	t.Helper()
	prevCounter := monitorCounterInterval
	prevRetry := monitorCounterRetryDelay
	prevDocker := monitorDockerInterval
	prevInventory := monitorInventoryInterval
	prevWinCounter := monitorWindowsCounterInterval
	prevWinInventory := monitorWindowsInventoryInterval

	monitorCounterInterval = 80 * time.Millisecond
	monitorCounterRetryDelay = 120 * time.Millisecond
	monitorDockerInterval = 200 * time.Millisecond
	monitorInventoryInterval = 2 * time.Second
	monitorWindowsCounterInterval = 120 * time.Millisecond
	monitorWindowsInventoryInterval = 5 * time.Second

	t.Cleanup(func() {
		monitorCounterInterval = prevCounter
		monitorCounterRetryDelay = prevRetry
		monitorDockerInterval = prevDocker
		monitorInventoryInterval = prevInventory
		monitorWindowsCounterInterval = prevWinCounter
		monitorWindowsInventoryInterval = prevWinInventory
	})
}
