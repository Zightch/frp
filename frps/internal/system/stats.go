package system

import (
	"sync"
	"time"
)

// Stats is one host-level sample: CPU busy share, memory usage and cumulative
// byte counters for every network interface.
type Stats struct {
	CapturedAt       time.Time
	CPUPercent       float64
	MemoryUsedBytes  int64
	MemoryTotalBytes int64
	Interfaces       []InterfaceStats
}

// InterfaceStats is one network interface with cumulative byte counters.
type InterfaceStats struct {
	Name    string
	RxBytes int64
	TxBytes int64
}

// StatsCollector reads host metrics. Implementations keep the previous CPU
// sample so CPUPercent can be derived from two reads.
type StatsCollector interface {
	Collect() (Stats, error)
}

// NewStatsCollector builds the platform collector.
func NewStatsCollector() StatsCollector {
	return newPlatformStatsCollector()
}

// cpuTimes is one snapshot of /proc/stat style CPU counters.
type cpuTimes struct {
	idle  uint64
	total uint64
}

func cpuPercent(previous, current cpuTimes) float64 {
	if current.total <= previous.total {
		return 0
	}
	totalDelta := current.total - previous.total
	if totalDelta == 0 {
		return 0
	}
	idleDelta := current.idle - previous.idle
	if idleDelta > totalDelta {
		idleDelta = totalDelta
	}
	return float64(totalDelta-idleDelta) * 100 / float64(totalDelta)
}

type cpuTracker struct {
	mu       sync.Mutex
	previous cpuTimes
	valid    bool
}

func (t *cpuTracker) percent(next cpuTimes) float64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	previous := t.previous
	valid := t.valid
	t.previous = next
	t.valid = true
	if !valid {
		return 0
	}
	return cpuPercent(previous, next)
}
