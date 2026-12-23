package diagnostics

import (
	"context"
	"time"

	"github.com/zightch/frp/frps/internal/system/stats"
	"github.com/zightch/frp/frps/pkg/observe"
)

const (
	sampleInterval = time.Second
	historyPoints  = 120
)

// A reconnect can reuse the public connection key before the next sample.
type connectionGeneration struct {
	sessionID  uint64
	openedAtMs uint64
	tunnelID   uint32
}

func generation(c *observe.ConnectionObservedState) connectionGeneration {
	return connectionGeneration{sessionID: c.SessionID, openedAtMs: c.OpenedAtMs, tunnelID: c.TunnelID}
}

type connectionSample struct {
	connection *observe.ConnectionObservedState
	rate       directionRate
}

type aggregate struct {
	count int
	directionRate
}

func (a aggregate) add(rate directionRate) aggregate {
	a.count++
	a.toBackend += rate.toBackend
	a.toClient += rate.toClient
	return a
}

// A sample is immutable after publication. Readers use one generation for
// connection details, session state and all throughput totals.
type runtimeSample struct {
	at          time.Time
	connections map[string]connectionSample
	sessions    map[int64]observe.RuntimeSessionObservedState
	groups      map[int64]aggregate
	tunnels     map[tunnelKey]aggregate
	total       aggregate
}

func (s *Service) runtimeSample() runtimeSample {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.sample
}

type directionRate struct {
	toBackend float64
	toClient  float64
}

type tunnelKey struct {
	groupID  int64
	tunnelID uint32
}

func (s *Service) sampleOnce(ctx context.Context) {
	now := s.clock.Now().UTC()

	sample := s.applyRuntimeSample(s.runtime.ConnectionRuntimeState(), now)

	host, err := s.stats.Collect()
	if err != nil {
		s.logger.Warn("collect host stats failed", "error", err)
	} else {
		s.applyHostSample(host)
	}

	s.captures.StopStale(ctx, sample.connections)
}

func (s *Service) applyHostSample(host stats.Stats) {
	s.mu.Lock()
	defer s.mu.Unlock()

	elapsed := sampleInterval.Seconds()
	if s.hostValid {
		elapsed = host.CapturedAt.Sub(s.host.CapturedAt).Seconds()
	}
	if elapsed <= 0 {
		elapsed = sampleInterval.Seconds()
	}

	ifaces := make(map[string]directionRate, len(host.Interfaces))
	for _, iface := range host.Interfaces {
		rate := directionRate{}
		if s.hostValid {
			for _, previous := range s.host.Interfaces {
				if previous.Name != iface.Name {
					continue
				}
				rate.toBackend = bytesPerSecond(iface.RxBytes-previous.RxBytes, elapsed)
				rate.toClient = bytesPerSecond(iface.TxBytes-previous.TxBytes, elapsed)
				break
			}
		}
		ifaces[iface.Name] = rate
	}

	s.host = host
	s.hostValid = true
	s.ifaceRates = ifaces

	var rxRate, txRate float64
	for _, rate := range ifaces {
		rxRate += rate.toBackend
		txRate += rate.toClient
	}

	sample := Sample{
		AtMs:             uint64(host.CapturedAt.UnixMilli()),
		CPUPercent:       host.CPUPercent,
		MemoryPercent:    memoryPercent(host.MemoryUsedBytes, host.MemoryTotalBytes),
		NetworkRxBPS:     rxRate,
		NetworkTxBPS:     txRate,
		FrpsToBackendBPS: s.sample.total.toBackend,
		FrpsToClientBPS:  s.sample.total.toClient,
	}
	s.history = append(s.history, sample)
	if len(s.history) > historyPoints {
		s.history = append([]Sample(nil), s.history[len(s.history)-historyPoints:]...)
	}
}

func (s *Service) applyRuntimeSample(state observe.RuntimeConnectionObservedState, now time.Time) runtimeSample {
	previous := s.runtimeSample()
	elapsed := now.Sub(previous.at).Seconds()
	if previous.at.IsZero() || elapsed <= 0 {
		elapsed = sampleInterval.Seconds()
	}

	next := runtimeSample{
		at:          now,
		connections: make(map[string]connectionSample, len(state.Connections)),
		sessions:    make(map[int64]observe.RuntimeSessionObservedState, len(state.Sessions)),
		groups:      make(map[int64]aggregate),
		tunnels:     make(map[tunnelKey]aggregate),
	}
	for _, session := range state.Sessions {
		next.sessions[session.GroupID] = session
	}
	for i := range state.Connections {
		c := &state.Connections[i]
		key := connectionKey(c.GroupID, c.Kind, c.ConnectionID)
		rate := directionRate{}
		if old := previous.connections[key].connection; old != nil && generation(old) == generation(c) {
			rate.toBackend = bytesPerSecond(c.BytesToBackend-old.BytesToBackend, elapsed)
			rate.toClient = bytesPerSecond(c.BytesToClient-old.BytesToClient, elapsed)
		}
		next.connections[key] = connectionSample{connection: c, rate: rate}
		next.groups[c.GroupID] = next.groups[c.GroupID].add(rate)
		tunnel := tunnelKey{groupID: c.GroupID, tunnelID: c.TunnelID}
		next.tunnels[tunnel] = next.tunnels[tunnel].add(rate)
		next.total = next.total.add(rate)
	}
	s.mu.Lock()
	s.sample = next
	s.mu.Unlock()
	return next
}

func bytesPerSecond(delta int64, seconds float64) float64 {
	if delta <= 0 || seconds <= 0 {
		return 0
	}
	return float64(delta) / seconds
}

func memoryPercent(used, total int64) float64 {
	if total <= 0 {
		return 0
	}
	return float64(used) * 100 / float64(total)
}
