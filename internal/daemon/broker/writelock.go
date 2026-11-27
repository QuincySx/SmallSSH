package broker

import (
	"context"
	"sync"

	"sshclient/internal/core/vault"
)

// hostWriteLocks serializes remote path checks with the mutation they guard,
// one SSH server at a time. A slow upload or Compose update on one server no
// longer stalls every other server, and a waiter leaves as soon as its
// operation is cancelled, revoked or the broker closes.
type hostWriteLocks struct {
	mu    sync.Mutex
	locks map[string]*hostWriteLock
}

// refs counts holders and waiters; the entry is dropped when it reaches zero,
// so the map only ever holds servers with work in flight.
type hostWriteLock struct {
	slot chan struct{}
	refs int
}

// hostWriteKey names the remote filesystem rather than the saved profile: two
// profiles, or two accounts, on the same machine share one lock. The host key
// identifies that machine; the profile ID is only a fallback.
func hostWriteKey(p vault.Profile) string {
	if p.Fingerprint != "" {
		return "fingerprint:" + p.Fingerprint
	}
	return "profile:" + p.ID
}

func (h *hostWriteLocks) acquire(ctx context.Context, key string) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	h.mu.Lock()
	if h.locks == nil {
		h.locks = make(map[string]*hostWriteLock)
	}
	lock := h.locks[key]
	if lock == nil {
		lock = &hostWriteLock{slot: make(chan struct{}, 1)}
		h.locks[key] = lock
	}
	lock.refs++
	h.mu.Unlock()
	select {
	case lock.slot <- struct{}{}:
	case <-ctx.Done():
		h.release(key, lock)
		return nil, ctx.Err()
	}
	return sync.OnceFunc(func() {
		<-lock.slot
		h.release(key, lock)
	}), nil
}

func (h *hostWriteLocks) release(key string, lock *hostWriteLock) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if lock.refs--; lock.refs == 0 && h.locks[key] == lock {
		delete(h.locks, key)
	}
}
