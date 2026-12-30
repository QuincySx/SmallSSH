package broker

import (
	"context"
	"errors"
	"sync"
	"time"

	"sshclient/internal/daemon/sshconn"
	"sshclient/internal/model/monitor"
	"sshclient/internal/platform/localipc"
)

var errMonitorUnsupported = errors.New("当前服务器未提供 Linux 或 Windows 状态接口，终端仍可正常使用")
var errMonitorRead = errors.New("服务器状态读取未成功")

// The connected peer and verified host key, rather than a profile alias or
// remote-reported hostname, identify the peer. The saved profile also separates
// credentials that may have different forced commands for the same SSH user.
type monitorTarget struct {
	profileID, user, peer, fingerprint string
	route                              poolLease
}

type monitorUpdate struct {
	stats *monitor.Stats
	err   error
}

type monitorSubscription struct {
	ctx     context.Context
	cancel  context.CancelFunc
	client  *sshconn.Client
	updates chan monitorUpdate
	// active is whether the client still shows these samples. The collector
	// probes only while at least one subscriber does, so a collapsed panel or an
	// inactive terminal costs nothing on the server.
	active bool
}

type monitorCollector struct {
	platform         *monitorPlatform
	server           *Server
	target           monitorTarget
	sourceID         string
	ctx              context.Context
	cancel           context.CancelFunc
	probes           context.Context
	stopProbes       context.CancelFunc
	mu               sync.Mutex
	subscribers      []*monitorSubscription
	wake             chan struct{}
	nextProvider     int
	latest           *monitorUpdate
	inventory        *monitor.Inventory
	inventoryWindows bool
	docker           *monitor.DockerSnapshot
}

// Called only after Approvals.Start and SSH host verification, for an approved
// monitor operation or a terminal whose immutable grant includes ServerStatus.
func (s *Server) subscribeMonitor(ctx context.Context, client *sshconn.Client, profileID, fingerprint string, route ...poolLease) (*monitorCollector, *monitorSubscription, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	target := monitorTarget{profileID: profileID, user: client.SSH.User(), peer: client.SSH.RemoteAddr().String(), fingerprint: fingerprint}
	if len(route) != 0 {
		target.route = route[0]
	}
	return s.telemetry.monitor.subscribe(ctx, s, target, client)
}

// activateMonitor records whether a reader still shows what this collector sends.
// Nothing else distinguishes "the user collapsed the panel" from "the client went
// away", and the probes stop in the first case without ending the terminal.
func (s *Server) activateMonitor(collector *monitorCollector, sub *monitorSubscription, active bool) {
	if collector == nil || sub == nil {
		return
	}
	collector.mu.Lock()
	defer collector.mu.Unlock()
	wasActive := collector.anyActiveLocked()
	sub.active = active
	nowActive := collector.anyActiveLocked()
	if wasActive == nowActive {
		return
	}
	// Wake the probe loops, which wait on this channel while nothing is shown.
	close(collector.wake)
	collector.wake = make(chan struct{})
	if nowActive && collector.latest != nil {
		// A panel that comes back shows the last sample at once instead of an
		// empty page while the first fresh round runs.
		select {
		case <-sub.updates:
		default:
		}
		select {
		case sub.updates <- *collector.latest:
		default:
		}
	}
}

func (c *monitorCollector) anyActiveLocked() bool {
	for _, sub := range c.subscribers {
		if sub.active && sub.ctx.Err() == nil {
			return true
		}
	}
	return false
}

// awaitActive blocks while no subscriber shows the samples, and reports whether
// probing may continue.
func (c *monitorCollector) awaitActive(ctx context.Context) bool {
	for {
		c.mu.Lock()
		active, wake := c.anyActiveLocked(), c.wake
		c.mu.Unlock()
		if active {
			return ctx.Err() == nil
		}
		select {
		case <-ctx.Done():
			return false
		case <-wake:
		}
	}
}

func (s *Server) streamSharedMonitor(ctx context.Context, client *sshconn.Client, profileID, fingerprint string, w *localipc.Wire, route ...poolLease) error {
	return s.streamSharedMonitorWith(ctx, client, profileID, fingerprint, w, nil, route...)
}

// streamSharedMonitorWith hands the subscription to register, so a session that
// owns the transport can later report whether the samples are still on screen.
func (s *Server) streamSharedMonitorWith(ctx context.Context, client *sshconn.Client, profileID, fingerprint string, w *localipc.Wire, register func(*monitorCollector, *monitorSubscription), route ...poolLease) error {
	collector, sub, err := s.subscribeMonitor(ctx, client, profileID, fingerprint, route...)
	if err != nil {
		return err
	}
	if register != nil {
		register(collector, sub)
	}
	defer s.telemetry.monitor.unsubscribe(collector, sub)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-sub.ctx.Done():
			return sub.ctx.Err()
		case <-collector.ctx.Done():
			return collector.ctx.Err()
		case update := <-sub.updates:
			if err := sub.ctx.Err(); err != nil {
				return err
			}
			message := Message{Action: "stats", Stats: update.stats}
			if update.err != nil {
				detail := "服务器状态暂时无法更新，稍后自动重试"
				if update.err == errMonitorUnsupported {
					detail = update.err.Error()
				}
				message = Message{Action: "monitor-error", MonitorError: detail}
			}
			if err := w.Send(message); err != nil {
				return err
			}
		}
	}
}

func (c *monitorCollector) provider() *monitorSubscription {
	c.mu.Lock()
	defer c.mu.Unlock()
	count := len(c.subscribers)
	for range count {
		index := c.nextProvider % count
		c.nextProvider = (index + 1) % count
		sub := c.subscribers[index]
		if sub.ctx.Err() == nil {
			return sub
		}
	}
	return nil
}

func (c *monitorCollector) execute(command string, timeout time.Duration) (sshconn.Result, error) {
	// Validate before acquiring a provider or consuming the remote-work budget.
	if _, err := monitorProbeInterval(command); err != nil {
		return sshconn.Result{}, err
	}
	for c.probes.Err() == nil {
		provider := c.provider()
		if provider == nil {
			return sshconn.Result{}, context.Canceled
		}
		ctx, cancel := context.WithCancel(provider.ctx)
		stop := context.AfterFunc(c.probes, cancel)
		result, err := c.server.monitorExecutor(provider.client, c.target.fingerprint, monitorAuditSource{Host: c.target.profileID})(ctx, command, timeout)
		stop()
		cancel()
		if provider.ctx.Err() != nil && c.probes.Err() == nil {
			continue
		}
		return result, err
	}
	return sshconn.Result{}, c.probes.Err()
}

func (c *monitorCollector) publish(update monitorUpdate) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ctx.Err() != nil {
		return
	}
	c.latest = &update
	for _, sub := range c.subscribers {
		if sub.ctx.Err() != nil {
			continue
		}
		// A slow local reader can lose intermediate samples, never remote work.
		select {
		case <-sub.updates:
		default:
		}
		select {
		case sub.updates <- update:
		default:
		}
	}
}

func monitorDelay(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func (c *monitorCollector) runCounters() {
	var previous *monitor.Stats
	retryDelay := monitorCounterRetryDelay
	for c.probes.Err() == nil {
		if !c.awaitActive(c.probes) {
			return
		}
		windows := c.platform.windows.Load()
		command, interval := monitor.Command, monitorCounterInterval
		if windows {
			command, interval = monitor.WindowsStatsCommand, monitorWindowsCounterInterval
		}
		result, err := c.execute(command, 6*time.Second)
		if c.probes.Err() != nil {
			return
		}
		var stats monitor.Stats
		if err == nil {
			if result.ExitCode != 0 {
				err = errMonitorRead
			} else if windows {
				stats, err = monitor.ParseWindows(result.Stdout, previous)
			} else {
				stats, err = monitor.Parse(result.Stdout, previous)
			}
			if err != nil && !windows && c.platform.detectWindows(c.probes, func(_ context.Context, command string, timeout time.Duration) (sshconn.Result, error) {
				return c.execute(command, timeout)
			}) {
				previous = nil
				c.mu.Lock()
				c.docker = nil
				c.mu.Unlock()
				continue
			}
			if err != nil && !windows && result.ExitCode == 69 && c.platform.knownPOSIX() {
				c.publish(monitorUpdate{err: errMonitorUnsupported})
				c.stopProbes()
				return
			}
		}
		if err != nil {
			c.publish(monitorUpdate{err: err})
			if !monitorDelay(c.probes, retryDelay) {
				return
			}
			retryDelay = min(2*retryDelay, time.Minute)
			continue
		}
		stats.SourceID = c.sourceID
		c.mu.Lock()
		if c.inventoryWindows == windows {
			stats.Inventory = c.inventory
		}
		if !windows {
			stats.DockerStats = c.docker
		}
		c.mu.Unlock()
		c.publish(monitorUpdate{stats: &stats})
		previous = &stats
		retryDelay = monitorCounterRetryDelay
		if !c.platform.delay(c.probes, interval, windows) {
			return
		}
	}
}

func (c *monitorCollector) runInventory() {
	for c.probes.Err() == nil {
		if !c.awaitActive(c.probes) {
			return
		}
		windows := c.platform.windows.Load()
		command, interval := monitor.InventoryCommand, monitorInventoryInterval
		if windows {
			command, interval = monitor.WindowsInventoryCommand, monitorWindowsInventoryInterval
		}
		started := time.Now().UTC()
		result, err := c.execute(command, 6*time.Second)
		if c.probes.Err() != nil {
			return
		}
		info := monitor.ParseInventory(result.Stdout)
		if windows {
			info = monitor.ParseWindowsInventory(result.Stdout, started)
		}
		info.Time = started
		if err != nil || result.ExitCode != 0 {
			info.ServiceNote = "系统资料读取不完整；实时资源更新继续"
			if info.Docker != nil && info.Docker.Status == "checking" {
				info.Docker.Status = "unavailable"
				info.Docker.Note = "Docker 读取超时或失败，稍后自动重试"
			}
		}
		c.mu.Lock()
		if c.ctx.Err() == nil && windows == c.platform.windows.Load() {
			c.inventory = &info
			c.inventoryWindows = windows
		}
		c.mu.Unlock()
		if !c.platform.delay(c.probes, interval, windows) {
			return
		}
	}
}

func (c *monitorCollector) runDocker() {
	for c.probes.Err() == nil {
		if c.platform.windows.Load() || !c.awaitActive(c.probes) {
			return
		}
		result, err := c.execute(monitor.DockerStatsCommand, 4*time.Second)
		if c.probes.Err() != nil {
			return
		}
		if c.platform.windows.Load() {
			return
		}
		snapshot := monitor.ParseDockerSnapshot(result.Stdout)
		if err != nil || result.ExitCode != 0 {
			snapshot.Status = "unavailable"
			snapshot.Note = "容器资源读取超时或失败"
			snapshot.Rows = nil
		}
		c.mu.Lock()
		if c.ctx.Err() == nil && !c.platform.windows.Load() {
			c.docker = &snapshot
		}
		c.mu.Unlock()
		delay := monitorDockerInterval
		if snapshot.Status != "ready" {
			delay = time.Minute
		}
		if !c.platform.delay(c.probes, delay, false) {
			return
		}
	}
}
