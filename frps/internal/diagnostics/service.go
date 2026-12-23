package diagnostics

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/zightch/frp/frps/internal/clock"
	"github.com/zightch/frp/frps/internal/storage"
	"github.com/zightch/frp/frps/internal/system/stats"
	"github.com/zightch/frp/frps/pkg/observe"
	"github.com/zightch/frp/frps/pkg/tap"
)

// Runtime is the read and control surface the diagnostics service needs from
// the control plane.
type Runtime interface {
	ConnectionRuntimeState() observe.RuntimeConnectionObservedState
	CloseConnection(groupID int64, kind string, connectionID uint32) error
	AttachCapture(groupID int64, kind string, connectionID uint32, sink tap.Sink) error
	DetachCapture(groupID int64, kind string, connectionID uint32, sink tap.Sink) error
}

// Options configures the diagnostics service.
type Options struct {
	Runtime    Runtime
	Store      *storage.SQL
	CaptureDir string
	Clock      clock.Clock
	Scheduler  clock.Scheduler
	Stats      stats.StatsCollector
	Logger     *slog.Logger
}

// Service samples host metrics and connection counters once per second and
// owns capture tasks.
type Service struct {
	runtime   Runtime
	store     *storage.SQL
	stats     stats.StatsCollector
	clock     clock.Clock
	scheduler clock.Scheduler
	logger    *slog.Logger
	captures  *captureManager

	mu sync.RWMutex

	host       stats.Stats
	hostValid  bool
	ifaceRates map[string]directionRate
	history    []Sample

	sample runtimeSample

	lifecycle sync.Mutex
	cancel    context.CancelFunc
	task      clock.Task
}

// NewService builds the diagnostics service.
func NewService(options Options) *Service {
	if options.Clock == nil {
		options.Clock = clock.NewRealClock()
	}
	if options.Scheduler == nil {
		options.Scheduler = clock.NewRealScheduler()
	}
	if options.Stats == nil {
		options.Stats = stats.NewStatsCollector()
	}
	if options.Logger == nil {
		options.Logger = slog.Default()
	}
	if strings.TrimSpace(options.CaptureDir) == "" {
		options.CaptureDir = "./capture"
	}

	service := &Service{
		runtime:   options.Runtime,
		store:     options.Store,
		stats:     options.Stats,
		clock:     options.Clock,
		scheduler: options.Scheduler,
		logger:    options.Logger,
	}
	service.captures = newCaptureManager(options.CaptureDir, options.Store, options.Runtime, options.Clock, options.Logger)
	return service
}

// Start samples once, marks leftover capture records interrupted and starts the
// one second sampling loop.
func (s *Service) Start(parent context.Context) error {
	if s == nil {
		return nil
	}
	if parent == nil {
		parent = context.Background()
	}

	s.lifecycle.Lock()
	defer s.lifecycle.Unlock()
	if s.task != nil {
		return nil
	}

	if err := os.MkdirAll(s.captures.dir, 0o755); err != nil {
		return fmt.Errorf("create capture directory: %w", err)
	}
	if err := markInterruptedCaptures(parent, s.store, s.clock.Now().UTC()); err != nil {
		return err
	}

	s.sampleOnce(parent)

	ctx, cancel := context.WithCancel(parent)
	s.cancel = cancel
	s.task = s.scheduler.Every(ctx, "diagnostics.sample", sampleInterval, func(ctx context.Context, _ time.Time) {
		s.sampleOnce(ctx)
	})
	return nil
}

// Shutdown stops sampling and finalizes active captures.
func (s *Service) Shutdown(ctx context.Context) error {
	if s == nil {
		return nil
	}

	s.lifecycle.Lock()
	defer s.lifecycle.Unlock()
	if s.task != nil {
		s.cancel()
		select {
		case <-ctx.Done():
			s.captures.StopAll(context.Background())
			return ctx.Err()
		case <-s.task.Done():
			s.task, s.cancel = nil, nil
		}
	}
	s.captures.StopAll(ctx)
	return nil
}

// SystemView returns the current host sample and the two minute history.
func (s *Service) SystemView() SystemView {
	s.mu.RLock()
	defer s.mu.RUnlock()

	view := SystemView{
		CPUPercent:       s.host.CPUPercent,
		MemoryUsedBytes:  s.host.MemoryUsedBytes,
		MemoryTotalBytes: s.host.MemoryTotalBytes,
		MemoryPercent:    memoryPercent(s.host.MemoryUsedBytes, s.host.MemoryTotalBytes),
		FrpsToBackendBPS: s.sample.total.toBackend,
		FrpsToClientBPS:  s.sample.total.toClient,
		History:          append([]Sample(nil), s.history...),
		Interfaces:       make([]InterfaceRate, 0, len(s.host.Interfaces)),
	}
	if !s.host.CapturedAt.IsZero() {
		view.SampledAtMs = uint64(s.host.CapturedAt.UnixMilli())
	}
	for _, iface := range s.host.Interfaces {
		rate := s.ifaceRates[iface.Name]
		view.Interfaces = append(view.Interfaces, InterfaceRate{
			Name:    iface.Name,
			RxBPS:   rate.toBackend,
			TxBPS:   rate.toClient,
			RxBytes: iface.RxBytes,
			TxBytes: iface.TxBytes,
		})
		view.NetworkRxBPS += rate.toBackend
		view.NetworkTxBPS += rate.toClient
	}
	sort.Slice(view.Interfaces, func(i, j int) bool {
		return view.Interfaces[i].Name < view.Interfaces[j].Name
	})
	return view
}
