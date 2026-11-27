package broker

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"sshclient/internal/core/vault"
	"sshclient/internal/daemon/sshconn"
	"sshclient/internal/shared/monitor"
	"sshclient/internal/shared/serverops"
	"sshclient/internal/testkit/testserver"
)

func (h *hostWriteLocks) size() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.locks)
}

func TestHostWriteLocksIsolateServersAndCancelWaiters(t *testing.T) {
	var locks hostWriteLocks
	releaseA, err := locks.acquire(context.Background(), "A")
	if err != nil {
		t.Fatal(err)
	}
	other, stop := context.WithTimeout(context.Background(), time.Second)
	defer stop()
	releaseB, err := locks.acquire(other, "B")
	if err != nil {
		t.Fatal("a write on server A blocked server B:", err)
	}
	releaseB()

	waiting, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		release, err := locks.acquire(waiting, "A")
		if release != nil {
			release()
		}
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatal("second writer on server A did not wait for the first:", err)
	case <-time.After(100 * time.Millisecond):
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal("cancelled waiter returned", err)
		}
	case <-time.After(time.Second):
		t.Fatal("cancelled waiter stayed blocked behind server A's writer")
	}
	releaseA()
	releaseA()
	again, err := locks.acquire(context.Background(), "A")
	if err != nil {
		t.Fatal(err)
	}
	again()
	if locks.size() != 0 {
		t.Fatal("idle servers stayed in the lock table", locks.size())
	}
}

func TestHostWriteKeyGroupsProfilesOfOneMachine(t *testing.T) {
	fixture := testserver.New(t)
	first := fixture.Profile()
	second := first
	second.ID, second.User = "same-machine", "another-account"
	if hostWriteKey(first) != hostWriteKey(second) {
		t.Fatal("two profiles of one server took different write locks")
	}
	other := testserver.New(t).Profile()
	if hostWriteKey(first) == hostWriteKey(other) {
		t.Fatal("two servers shared a write lock")
	}
}

func TestPoolDropsDeadIdleConnectionAndRedials(t *testing.T) {
	fixture := testserver.New(t)
	profile := fixture.Profile()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	dead, err := sshconn.Dial(ctx, profile)
	if err != nil {
		t.Fatal(err)
	}
	defer dead.Close()
	var pool connPool
	lease := pool.lease(pooledKey(profile))
	pool.put(lease, dead)
	dead.SSH.Close()
	waitFor(t, func() bool { return !dead.Alive() })
	if reused, _ := pool.takeIdle(ctx, lease); reused != nil {
		t.Fatal("a closed transport was handed out")
	}
	if len(pool.entries) != 0 {
		t.Fatal("a closed transport stayed in the pool")
	}

	server := &Server{}
	before := fixture.Auths.Load()
	fresh, err := server.connect(ctx, []vault.Profile{profile}, dead, time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.Close()
	if fresh == dead || fixture.Auths.Load() != before+1 {
		t.Fatal("a dead reused transport was not replaced by one fresh dial")
	}
	if _, err := fresh.Exec(ctx, "after-redial"); err != nil {
		t.Fatal("redialled transport is unusable:", err)
	}

	// A live connection idle past the probe threshold answers the keepalive
	// and is reused without another authentication.
	before = fixture.Auths.Load()
	reused, err := server.connect(ctx, []vault.Profile{profile}, fresh, pooledProbeAfter+time.Second)
	if err != nil || reused != fresh || fixture.Auths.Load() != before {
		t.Fatal("a healthy pooled transport was not reused", err)
	}
}

func TestPooledKindsExcludeStreamsThatCloseTheirTransport(t *testing.T) {
	for _, kind := range []string{"grant", "monitor", "shell", "put", "get", "tunnel"} {
		if pooledKinds[kind] {
			t.Errorf("%s hands its connection to the pool", kind)
		}
	}
}

func TestComposePlanErrorKeepsMultibyteOutputValid(t *testing.T) {
	stderr := strings.Repeat("镜像", 1500)
	fixture := testserver.NewWithExec(t, func(string) (string, string, int) { return "", stderr, 1 })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, err := sshconn.Dial(ctx, fixture.Profile())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	target := serverops.ComposeRequest{Target: serverops.DockerTarget{Socket: "/var/run/docker.sock", Engine: "engine", ID: strings.Repeat("a", 64)}, Project: "sample", Directory: "/srv/sample", Files: "/srv/sample/compose.yaml", Services: "web"}
	_, err = readComposePlan(ctx, c, target)
	if err == nil {
		t.Fatal("failed plan was accepted")
	}
	message := err.Error()
	if !utf8.ValidString(message) || !strings.HasSuffix(message, "镜…") && !strings.HasSuffix(message, "像…") {
		t.Fatalf("truncated plan error is not valid text: %q", message[len(message)-16:])
	}
	if len(message) > 4096+len("无法读取 Compose 计划：")+len("…") {
		t.Fatal("plan error exceeded its bound", len(message))
	}
	for _, limit := range []int{0, 1, 2, 3, 4, 4095, 4096} {
		if got := truncateUTF8(stderr, limit); !utf8.ValidString(got) {
			t.Fatalf("limit %d cut a character: %q", limit, got)
		}
	}
	if truncateUTF8("short", 10) != "short" {
		t.Fatal("text within the limit was changed")
	}
}

func TestMonitorBudgetSweepRetiresOnlyIdleBudgets(t *testing.T) {
	server := &Server{}
	now := time.Now()
	idle, busy, recent := newMonitorBudget(), newMonitorBudget(), newMonitorBudget()
	recent.next = now
	server.telemetry.monitor.budgets.Store("idle", idle)
	server.telemetry.monitor.budgets.Store("busy", busy)
	server.telemetry.monitor.budgets.Store("recent", recent)
	busy.slot <- struct{}{}
	server.telemetry.monitor.sweepBudgets(now.Add(time.Minute))
	<-busy.slot
	if _, ok := server.telemetry.monitor.budgets.Load("idle"); ok {
		t.Fatal("an idle budget was kept")
	}
	for _, key := range []string{"busy", "recent"} {
		if _, ok := server.telemetry.monitor.budgets.Load(key); !ok {
			t.Fatalf("%s budget was dropped", key)
		}
	}
	var calls atomic.Int32
	if _, err := idle.run(context.Background(), time.Second, func() (sshconn.Result, error) {
		calls.Add(1)
		return sshconn.Result{}, nil
	}); !errors.Is(err, errMonitorBudgetRetired) || calls.Load() != 0 {
		t.Fatal("a retired budget still ran a probe", err)
	}
}

func TestMonitorExecutorRetriesAfterBudgetRetirement(t *testing.T) {
	var calls atomic.Int32
	fixture := testserver.NewWithExec(t, func(string) (string, string, int) {
		calls.Add(1)
		return "ok", "", 0
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, err := sshconn.Dial(ctx, fixture.Profile())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	server := &Server{}
	execute := server.monitorExecutor(c, fixture.Profile().Fingerprint)
	if _, err := execute(ctx, monitor.Command, time.Second); err != nil {
		t.Fatal(err)
	}
	server.telemetry.monitor.sweepBudgets(time.Now().Add(monitorBudgetIdleTTL + time.Minute))
	count := 0
	server.telemetry.monitor.budgets.Range(func(_, _ any) bool { count++; return true })
	if count != 0 {
		t.Fatal("sweep kept a budget idle past its TTL")
	}
	if _, err := execute(ctx, monitor.Command, time.Second); err != nil || calls.Load() != 2 {
		t.Fatal("probe after retirement did not run on a fresh budget", err, calls.Load())
	}
}

func TestProtectedRootCacheSweepsAndBoundsEntries(t *testing.T) {
	now := time.Now()
	cache := protectedRootCache{now: func() time.Time { return now }}
	for i := range protectedRootsMax + 32 {
		cache.put(rootCacheKey(poolLease{key: poolKey{profile: strings.Repeat("p", i%7+1)}, generation: uint64(i)}, []string{"/srv"}), []string{"/srv"})
		now = now.Add(time.Millisecond)
	}
	if len(cache.entries) > protectedRootsMax {
		t.Fatal("cache grew past its bound", len(cache.entries))
	}
	now = now.Add(protectedRootsTTL + time.Second)
	cache.sweep()
	if len(cache.entries) != 0 {
		t.Fatal("sweep kept expired roots", len(cache.entries))
	}
}

func waitFor(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatal("condition not reached")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
