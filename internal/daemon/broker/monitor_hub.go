package broker

import (
	"context"
	"sync"
	"time"

	"sshclient/internal/core/vault"
	"sshclient/internal/daemon/sshconn"
)

// monitorHub owns the shared collectors and probe budgets of one Server. Its
// zero value is ready to use. mu is taken before any collector.mu and never
// under another Server lock.
type monitorHub struct {
	budgets    sync.Map
	mu         sync.Mutex
	collectors map[monitorTarget]*monitorCollector
	closed     bool
	wg         sync.WaitGroup
}

func (h *monitorHub) subscribe(ctx context.Context, owner *Server, target monitorTarget, client *sshconn.Client) (*monitorCollector, *monitorSubscription, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return nil, nil, context.Canceled
	}
	if h.collectors == nil {
		h.collectors = make(map[monitorTarget]*monitorCollector)
	}
	collector := h.collectors[target]
	if collector != nil {
		collector.mu.Lock()
		live := false
		for _, sub := range collector.subscribers {
			if sub.ctx.Err() == nil {
				live = true
				break
			}
		}
		// Cancellation revokes access synchronously, even if its transport
		// close or asynchronous unsubscribe has not completed yet.
		if !live {
			collector.stopProbes()
			collector.cancel()
			collector.latest, collector.inventory, collector.docker = nil, nil, nil
			for _, sub := range collector.subscribers {
				select {
				case <-sub.updates:
				default:
				}
			}
		}
		collector.mu.Unlock()
		if !live {
			collector = nil
		}
	}
	fresh := collector == nil
	if fresh {
		parent := owner.ctx
		if parent == nil {
			parent = context.Background()
		}
		lifetime, cancel := context.WithCancel(parent)
		probes, stopProbes := context.WithCancel(lifetime)
		collector = &monitorCollector{platform: newMonitorPlatform(), server: owner, target: target, sourceID: vault.ShortID(), ctx: lifetime, cancel: cancel, probes: probes, stopProbes: stopProbes, wake: make(chan struct{})}
		h.collectors[target] = collector
	}
	lifetime, cancel := context.WithCancel(ctx)
	sub := &monitorSubscription{ctx: lifetime, cancel: cancel, client: client, updates: make(chan monitorUpdate, 1), active: true}
	collector.mu.Lock()
	wasActive := collector.anyActiveLocked()
	collector.subscribers = append(collector.subscribers, sub)
	if !wasActive {
		// The probe loops may be parked on wake because every other reader
		// had hidden the samples; this reader shows them.
		close(collector.wake)
		collector.wake = make(chan struct{})
	}
	if collector.latest != nil {
		sub.updates <- *collector.latest
	}
	collector.mu.Unlock()
	// A departing grant may be opening an SSH channel, before Exec can install
	// its session cancellation hook. Close only that grant's own transport.
	h.wg.Add(1)
	context.AfterFunc(lifetime, func() {
		defer h.wg.Done()
		client.Close()
		h.unsubscribe(collector, sub)
	})
	h.wg.Go(func() { client.SSH.Wait(); cancel() })
	if fresh {
		h.wg.Go(collector.runCounters)
		h.wg.Go(collector.runInventory)
		h.wg.Go(collector.runDocker)
	}
	return collector, sub, nil
}

func (h *monitorHub) unsubscribe(collector *monitorCollector, sub *monitorSubscription) {
	sub.cancel()
	h.mu.Lock()
	defer h.mu.Unlock()
	collector.mu.Lock()
	defer collector.mu.Unlock()
	for i, candidate := range collector.subscribers {
		if candidate == sub {
			copy(collector.subscribers[i:], collector.subscribers[i+1:])
			collector.subscribers[len(collector.subscribers)-1] = nil
			collector.subscribers = collector.subscribers[:len(collector.subscribers)-1]
			// Release any cached sample held by a reader that has gone away.
			select {
			case <-sub.updates:
			default:
			}
			break
		}
	}
	if len(collector.subscribers) == 0 {
		if h.collectors[collector.target] == collector {
			delete(h.collectors, collector.target)
		}
		collector.latest, collector.inventory, collector.docker = nil, nil, nil
		collector.stopProbes()
		collector.cancel()
	}
}

// close refuses later subscriptions and cancels every collector. Callers wait
// on wg afterwards for the goroutines subscribe started.
func (h *monitorHub) close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for target, collector := range h.collectors {
		collector.stopProbes()
		collector.cancel()
		collector.mu.Lock()
		for _, sub := range collector.subscribers {
			sub.cancel()
		}
		collector.latest, collector.inventory, collector.docker = nil, nil, nil
		collector.mu.Unlock()
		delete(h.collectors, target)
	}
}

func (h *monitorHub) budget(key any) *monitorBudget {
	value, found := h.budgets.Load(key)
	if !found {
		value, _ = h.budgets.LoadOrStore(key, newMonitorBudget())
	}
	return value.(*monitorBudget)
}

// sweepBudgets drops budgets for targets nobody has sampled for a long time. A
// budget is retired only while its slot is free and its spacing has long
// passed, so dropping it can never let two probes overlap or run early.
func (h *monitorHub) sweepBudgets(now time.Time) {
	h.budgets.Range(func(key, value any) bool {
		budget := value.(*monitorBudget)
		select {
		case budget.slot <- struct{}{}:
		default:
			return true
		}
		if now.Sub(budget.next) > monitorBudgetIdleTTL {
			budget.retired = true
			h.budgets.CompareAndDelete(key, budget)
		}
		<-budget.slot
		return true
	})
}
