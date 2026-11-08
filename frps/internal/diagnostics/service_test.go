package diagnostics

import (
	"context"
	"testing"
	"time"

	"github.com/zightch/frp/frps/internal/dbschema"
	"github.com/zightch/frp/frps/internal/system"
	"github.com/zightch/frp/frps/internal/testdb"
	"github.com/zightch/frp/frps/pkg/observe"
	"github.com/zightch/frp/frps/pkg/tap"
)

type fakeRuntime struct {
	state  observe.RuntimeConnectionObservedState
	sinks  map[string][]tap.Sink
	closed map[string]bool
}

func newFakeRuntime() *fakeRuntime {
	return &fakeRuntime{
		sinks:  make(map[string][]tap.Sink),
		closed: make(map[string]bool),
	}
}

func (r *fakeRuntime) ConnectionRuntimeState() observe.RuntimeConnectionObservedState {
	return r.state
}

func (r *fakeRuntime) CloseConnection(groupID int64, kind string, connectionID uint32) error {
	r.closed[connectionKey(groupID, kind, connectionID)] = true
	return nil
}

func (r *fakeRuntime) AttachCapture(groupID int64, kind string, connectionID uint32, sink tap.Sink) error {
	key := connectionKey(groupID, kind, connectionID)
	r.sinks[key] = append(r.sinks[key], sink)
	return nil
}

func (r *fakeRuntime) DetachCapture(groupID int64, kind string, connectionID uint32, sink tap.Sink) error {
	key := connectionKey(groupID, kind, connectionID)
	sinks := r.sinks[key]
	kept := make([]tap.Sink, 0, len(sinks))
	for _, item := range sinks {
		if item != sink {
			kept = append(kept, item)
		}
	}
	r.sinks[key] = kept
	return nil
}

func (r *fakeRuntime) lastSink(groupID int64, kind string, connectionID uint32) tap.Sink {
	sinks := r.sinks[connectionKey(groupID, kind, connectionID)]
	if len(sinks) == 0 {
		return nil
	}
	return sinks[len(sinks)-1]
}

type fakeStats struct {
	samples []system.Stats
	index   int
}

func (f *fakeStats) Collect() (system.Stats, error) {
	if len(f.samples) == 0 {
		return system.Stats{}, nil
	}
	if f.index >= len(f.samples) {
		return f.samples[len(f.samples)-1], nil
	}
	sample := f.samples[f.index]
	f.index++
	return sample, nil
}

func newTestService(t *testing.T, runtime Runtime, captureDir string) *Service {
	t.Helper()

	store, dbType := testdb.NewStore(t, "frps", "frps.db")
	if err := dbschema.Ensure(context.Background(), store, dbType); err != nil {
		t.Fatalf("ensure schema: %v", err)
	}
	return NewService(Options{
		Runtime:    runtime,
		Store:      store,
		CaptureDir: captureDir,
	})
}

func TestApplyRuntimeSampleComputesPerConnectionAndGroupRates(t *testing.T) {
	runtime := newFakeRuntime()
	service := newTestService(t, runtime, t.TempDir())

	now := time.Unix(1_700_000_000, 0).UTC()
	service.applyRuntimeSample(observe.RuntimeConnectionObservedState{
		Connections: []observe.ConnectionObservedState{
			{GroupID: 1, SessionID: 10, ConnectionID: 5, Kind: "tcp_stream", TunnelID: 7, BytesToBackend: 1000, BytesToClient: 500},
		},
	}, now)

	service.applyRuntimeSample(observe.RuntimeConnectionObservedState{
		Connections: []observe.ConnectionObservedState{
			{GroupID: 1, SessionID: 10, ConnectionID: 5, Kind: "tcp_stream", TunnelID: 7, BytesToBackend: 3000, BytesToClient: 500},
		},
	}, now.Add(time.Second))

	service.mu.RLock()
	rate := service.rates[connectionKey(1, "tcp_stream", 5)]
	groupRate := service.groupRates[1]
	tunnelRate := service.tunnelRates[tunnelKey{groupID: 1, tunnelID: 7}]
	service.mu.RUnlock()

	if rate.toBackend != 2000 {
		t.Fatalf("unexpected connection rate: %f", rate.toBackend)
	}
	if rate.toClient != 0 {
		t.Fatalf("unexpected client rate: %f", rate.toClient)
	}
	if groupRate.toBackend != 2000 || tunnelRate.toBackend != 2000 {
		t.Fatalf("unexpected aggregates: group=%#v tunnel=%#v", groupRate, tunnelRate)
	}
}

func TestApplyHostSampleKeepsTwoMinuteHistory(t *testing.T) {
	runtime := newFakeRuntime()
	service := newTestService(t, runtime, t.TempDir())

	base := time.Unix(1_700_000_000, 0).UTC()
	for index := 0; index < 130; index++ {
		service.applyHostSample(system.Stats{
			CapturedAt:       base.Add(time.Duration(index) * time.Second),
			CPUPercent:       float64(index),
			MemoryUsedBytes:  512,
			MemoryTotalBytes: 1024,
			Interfaces: []system.InterfaceStats{
				{Name: "eth0", RxBytes: int64(index) * 1000, TxBytes: int64(index) * 500},
			},
		})
	}

	view := service.SystemView()
	if len(view.History) != historyPoints {
		t.Fatalf("unexpected history length: %d", len(view.History))
	}
	if view.History[len(view.History)-1].AtMs != uint64(base.Add(129*time.Second).UnixMilli()) {
		t.Fatalf("unexpected last history point: %#v", view.History[len(view.History)-1])
	}
	if view.MemoryPercent != 50 {
		t.Fatalf("unexpected memory percent: %f", view.MemoryPercent)
	}
	if len(view.Interfaces) != 1 || view.Interfaces[0].RxBPS != 1000 {
		t.Fatalf("unexpected interface rates: %#v", view.Interfaces)
	}
}

func TestGroupsMergesStoredGroupsWithLiveSessions(t *testing.T) {
	runtime := newFakeRuntime()
	service := newTestService(t, runtime, t.TempDir())

	if _, err := service.store.ExecContext(context.Background(),
		`INSERT INTO proxy_groups (id, name, client_id, client_secret_hash, effective_ip, enabled, created_at, updated_at)
		 VALUES (1, 'group-a', 'cid', 'hash', '127.0.0.1', 1, '2026-01-01 00:00:00.000000', '2026-01-01 00:00:00.000000')`,
	); err != nil {
		t.Fatalf("insert group: %v", err)
	}

	service.applyRuntimeSample(observe.RuntimeConnectionObservedState{
		Sessions: []observe.RuntimeSessionObservedState{
			{GroupID: 1, GroupName: "group-a", SessionID: 10, ConnectedAtMs: 1000, RemoteAddr: "203.0.113.5:7000", EffectiveIP: "127.0.0.1", TunnelCount: 2},
		},
		Connections: []observe.ConnectionObservedState{
			{GroupID: 1, SessionID: 10, ConnectionID: 5, Kind: "tcp_stream", TunnelID: 7},
		},
	}, time.Unix(1_700_000_000, 0).UTC())

	groups, err := service.Groups(context.Background())
	if err != nil {
		t.Fatalf("list groups: %v", err)
	}
	if len(groups) != 1 {
		t.Fatalf("unexpected group count: %d", len(groups))
	}
	group := groups[0]
	if !group.Online || group.SessionID != 10 || group.TunnelCount != 2 || group.ConnectionCount != 1 {
		t.Fatalf("unexpected group view: %#v", group)
	}
	if group.RemoteAddr != "203.0.113.5:7000" {
		t.Fatalf("unexpected remote addr: %q", group.RemoteAddr)
	}
}

func TestParseConnectionKey(t *testing.T) {
	groupID, kind, connectionID, err := ParseConnectionKey("3-tcp_stream-12")
	if err != nil {
		t.Fatalf("parse key: %v", err)
	}
	if groupID != 3 || kind != "tcp_stream" || connectionID != 12 {
		t.Fatalf("unexpected key parts: %d %s %d", groupID, kind, connectionID)
	}
	for _, invalid := range []string{"", "3", "x-tcp_stream-1", "3-unknown-1", "3-tcp_stream-0", "3-tcp_stream-a"} {
		if _, _, _, err := ParseConnectionKey(invalid); err == nil {
			t.Fatalf("expected %q to be rejected", invalid)
		}
	}
}
