//go:build with_utls && with_quic

package testproxy

import (
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func TestNewRetriesWhenTheProbedPortIsTakenBeforeBinding(t *testing.T) {
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()
	taken := occupied.Addr().(*net.TCPAddr).Port
	original := allocatePort
	t.Cleanup(func() { allocatePort = original })
	calls := 0
	allocatePort = func(udp bool) (int, error) {
		calls++
		if calls == 1 {
			return taken, nil
		}
		return original(udp)
	}
	p := New(t, "anytls")
	if calls < 2 {
		t.Fatal("collision on the probed port was not retried", calls)
	}
	if strings.HasSuffix(p.Address, ":"+strconv.Itoa(taken)) {
		t.Fatal("fixture reported the port another listener holds", p.Address)
	}
}

func TestParallelFixturesGetDistinctPorts(t *testing.T) {
	const fixtures = 8
	var mu sync.Mutex
	seen := map[string]bool{}
	var wg sync.WaitGroup
	for range fixtures {
		wg.Go(func() {
			p := New(t, "anytls")
			mu.Lock()
			defer mu.Unlock()
			if seen[p.Address] {
				t.Error("two fixtures share", p.Address)
			}
			seen[p.Address] = true
		})
	}
	wg.Wait()
}
