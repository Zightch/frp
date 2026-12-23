package diagnostics

import (
	"context"
	"testing"
	"time"

	"github.com/zightch/frp/frps/internal/clock"
	"github.com/zightch/frp/frps/internal/dbschema"
	"github.com/zightch/frp/frps/internal/system/stats"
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
	samples []stats.Stats
	index   int
}

func (f *fakeStats) Collect() (stats.Stats, error) {
	if len(f.samples) == 0 {
		return stats.Stats{}, nil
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

	store, dbType := testdb.NewIsolatedStore(t, "frps", "frps.db")
	if err := dbschema.Ensure(context.Background(), store, dbType); err != nil {
		t.Fatalf("ensure schema: %v", err)
	}
	return NewService(Options{
		Runtime:    runtime,
		Store:      store,
		CaptureDir: captureDir,
	})
}

func TestServiceRepeatedStartAndShutdown(t *testing.T) {
	service := newTestService(t, newFakeRuntime(), t.TempDir())
	manual := clock.NewManual(time.Now())
	service.clock, service.scheduler, service.stats = manual, manual, &fakeStats{}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	for range 2 {
		if err := service.Start(ctx); err != nil {
			t.Fatal(err)
		}
	}
	manual.Advance(sampleInterval)
	if got := len(service.SystemView().History); got != 2 {
		t.Fatalf("expected one initial and one scheduled sample, got %d", got)
	}
	for range 2 {
		if err := service.Shutdown(ctx); err != nil {
			t.Fatal(err)
		}
	}
	manual.Advance(sampleInterval)
	if got := len(service.SystemView().History); got != 2 {
		t.Fatalf("sampling continued after shutdown, got %d samples", got)
	}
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

	sample := service.runtimeSample()
	rate := sample.connections[connectionKey(1, "tcp_stream", 5)].rate
	groupRate := sample.groups[1]
	tunnelRate := sample.tunnels[tunnelKey{groupID: 1, tunnelID: 7}]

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
		service.applyHostSample(stats.Stats{
			CapturedAt:       base.Add(time.Duration(index) * time.Second),
			CPUPercent:       float64(index),
			MemoryUsedBytes:  512,
			MemoryTotalBytes: 1024,
			Interfaces: []stats.InterfaceStats{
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

func TestConnectionTargetAddr(t *testing.T) {
	tests := []struct {
		name       string
		target     tunnelTarget
		remotePort uint16
		want       string
	}{
		{
			name:       "单端口 TCP 命中远端起点",
			target:     tunnelTarget{host: "127.0.0.1", localStart: 8080, remoteStart: 20000},
			remotePort: 20000,
			want:       "127.0.0.1:8080",
		},
		{
			name:       "单端口 UDP 命中远端起点",
			target:     tunnelTarget{host: "127.0.0.1", localStart: 5300, remoteStart: 22000},
			remotePort: 22000,
			want:       "127.0.0.1:5300",
		},
		{
			name:       "range 端口命中远端起点",
			target:     tunnelTarget{host: "10.0.0.5", localStart: 9000, remoteStart: 21000},
			remotePort: 21000,
			want:       "10.0.0.5:9000",
		},
		{
			name:       "range 端口换算到本地中间端口",
			target:     tunnelTarget{host: "10.0.0.5", localStart: 9000, remoteStart: 21000},
			remotePort: 21004,
			want:       "10.0.0.5:9004",
		},
		{
			name:       "range 端口命中远端终点",
			target:     tunnelTarget{host: "10.0.0.5", localStart: 9000, remoteStart: 21000},
			remotePort: 21009,
			want:       "10.0.0.5:9009",
		},
		{
			name:       "远端端口低于起点回落到本地起点",
			target:     tunnelTarget{host: "10.0.0.5", localStart: 9000, remoteStart: 21000},
			remotePort: 19999,
			want:       "10.0.0.5:9000",
		},
		{
			name:       "overflow falls back to local start",
			target:     tunnelTarget{host: "127.0.0.1", localStart: 65535, remoteStart: 20000},
			remotePort: 20001,
			want:       "127.0.0.1:65535",
		},
		{
			name:       "IPv6 主机按方括号拼接",
			target:     tunnelTarget{host: "::1", localStart: 8080, remoteStart: 20000},
			remotePort: 20000,
			want:       "[::1]:8080",
		},
	}

	for _, tc := range tests {
		if got := connectionTargetAddr(tc.target, tc.remotePort); got != tc.want {
			t.Fatalf("用例 %q: target_addr = %q，期望 %q", tc.name, got, tc.want)
		}
	}
}

func TestConnectionsResolvesTargetAddrForTCPAndUDP(t *testing.T) {
	runtime := newFakeRuntime()
	service := newTestService(t, runtime, t.TempDir())

	if _, err := service.store.ExecContext(context.Background(),
		`INSERT INTO proxy_groups (id, name, client_id, client_secret_hash, effective_ip, enabled, created_at, updated_at)
		 VALUES (1, 'group-a', 'cid', 'hash', '127.0.0.1', 1, '2026-01-01 00:00:00.000000', '2026-01-01 00:00:00.000000')`,
	); err != nil {
		t.Fatalf("insert group: %v", err)
	}
	if _, err := service.store.ExecContext(context.Background(),
		`INSERT INTO tunnels (id, group_id, name, protocol, remote_type, remote_start, remote_end, local_host, local_start, local_end, enabled, created_at, updated_at) VALUES
		 (7, 1, 'tcp-single', 'tcp', 'single', 20000, 20000, '127.0.0.1', 8080, 8080, 1, '2026-01-01 00:00:00.000000', '2026-01-01 00:00:00.000000'),
		 (8, 1, 'tcp-range', 'tcp', 'range', 21000, 21009, '127.0.0.1', 9000, 9009, 1, '2026-01-01 00:00:00.000000', '2026-01-01 00:00:00.000000'),
		 (9, 1, 'udp-single', 'udp', 'single', 22000, 22000, '127.0.0.1', 5300, 5300, 1, '2026-01-01 00:00:00.000000', '2026-01-01 00:00:00.000000')`,
	); err != nil {
		t.Fatalf("insert tunnels: %v", err)
	}

	service.applyRuntimeSample(observe.RuntimeConnectionObservedState{
		Connections: []observe.ConnectionObservedState{
			{GroupID: 1, ConnectionID: 5, Kind: "tcp_stream", TunnelID: 7, RemotePort: 20000},
			{GroupID: 1, ConnectionID: 6, Kind: "tcp_stream", TunnelID: 8, RemotePort: 21004},
			{GroupID: 1, ConnectionID: 7, Kind: "udp_session", TunnelID: 9, RemotePort: 22000},
		},
	}, time.Unix(1_700_000_000, 0).UTC())

	view, err := service.Connections(context.Background(), 1)
	if err != nil {
		t.Fatalf("list connections: %v", err)
	}
	if len(view.Connections) != 3 {
		t.Fatalf("unexpected connection count: %d", len(view.Connections))
	}

	targets := make(map[string]string, len(view.Connections))
	for _, connection := range view.Connections {
		targets[connection.Key] = connection.TargetAddr
	}

	want := map[string]string{
		connectionKey(1, "tcp_stream", 5):  "127.0.0.1:8080",
		connectionKey(1, "tcp_stream", 6):  "127.0.0.1:9004",
		connectionKey(1, "udp_session", 7): "127.0.0.1:5300",
	}
	for key, wantAddr := range want {
		if targets[key] != wantAddr {
			t.Fatalf("连接 %s 的 target_addr = %q，期望 %q", key, targets[key], wantAddr)
		}
	}
}

func TestRuntimeSampleResetsRateOnConnectionReplacement(t *testing.T) {
	service := NewService(Options{})
	now := time.Unix(1700000000, 0)
	for i, c := range []observe.ConnectionObservedState{
		{SessionID: 1, OpenedAtMs: 10},
		{SessionID: 2, OpenedAtMs: 10},
		{SessionID: 2, OpenedAtMs: 11},
	} {
		c.Kind, c.GroupID, c.TunnelID, c.ConnectionID = "tcp_stream", 1, 7, 5
		c.BytesToBackend = int64(i+1) * 1000
		c.BytesToClient = int64(i+1) * 2000
		sample := service.applyRuntimeSample(observe.RuntimeConnectionObservedState{Connections: []observe.ConnectionObservedState{c}}, now.Add(time.Duration(i)*time.Second))
		if sample.total.count != 1 || sample.total.directionRate != (directionRate{}) {
			t.Fatalf("sample %d carried over old traffic: %+v", i, sample.total)
		}
	}
}
