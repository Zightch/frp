package runtime

import (
	"sync"
	"time"

	"github.com/zightch/frp/frps/pkg/protocol"
)

// maxTunnelRetryDelay caps how long a failed tunnel waits before the next
// listener recovery attempt.
const maxTunnelRetryDelay = time.Minute

// TunnelRetryTracker spaces repeated listener recovery attempts for tunnels
// that are enabled but not listening.
type TunnelRetryTracker struct {
	mu      sync.Mutex
	entries map[uint32]retryEntry
}

type retryEntry struct {
	version  uint64
	attempts uint32
	nextAt   time.Time
}

// NewTunnelRetryTracker creates an empty retry tracker.
func NewTunnelRetryTracker() *TunnelRetryTracker {
	return &TunnelRetryTracker{entries: make(map[uint32]retryEntry)}
}

// Select returns the tunnels whose next recovery attempt is due. A tunnel
// whose config version changed is always due and starts a new backoff cycle.
// Every returned tunnel is charged one attempt.
func (t *TunnelRetryTracker) Select(tunnels []protocol.TunnelEntry, version uint64, now time.Time, base time.Duration) []protocol.TunnelEntry {
	if t == nil || len(tunnels) == 0 {
		return nil
	}
	if base <= 0 {
		base = time.Second
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	selected := make([]protocol.TunnelEntry, 0, len(tunnels))
	for _, tunnel := range tunnels {
		entry, ok := t.entries[tunnel.TunnelID]
		if !ok || entry.version != version {
			entry = retryEntry{version: version}
		} else if now.Before(entry.nextAt) {
			continue
		}
		entry.attempts++
		entry.nextAt = now.Add(retryDelay(base, entry.attempts))
		t.entries[tunnel.TunnelID] = entry
		selected = append(selected, tunnel)
	}
	return selected
}

// Retain drops tracker state for tunnels that are no longer waiting for a
// listener, for example because the listener started or the tunnel was
// disabled or removed.
func (t *TunnelRetryTracker) Retain(tunnels []protocol.TunnelEntry) {
	if t == nil {
		return
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	kept := make(map[uint32]retryEntry, len(tunnels))
	for _, tunnel := range tunnels {
		if entry, ok := t.entries[tunnel.TunnelID]; ok {
			kept[tunnel.TunnelID] = entry
		}
	}
	t.entries = kept
}

// Forget clears tracker state for the given tunnels so their next attempt is
// immediately due.
func (t *TunnelRetryTracker) Forget(tunnels []protocol.TunnelEntry) {
	if t == nil {
		return
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	for _, tunnel := range tunnels {
		delete(t.entries, tunnel.TunnelID)
	}
}

func retryDelay(base time.Duration, attempts uint32) time.Duration {
	delay := base
	for step := uint32(1); step < attempts && delay < maxTunnelRetryDelay; step++ {
		delay *= 2
	}
	if delay > maxTunnelRetryDelay {
		return maxTunnelRetryDelay
	}
	return delay
}
