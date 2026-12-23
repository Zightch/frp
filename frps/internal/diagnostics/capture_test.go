package diagnostics

import (
	"compress/gzip"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/zightch/frp/frps/pkg/observe"
	"github.com/zightch/frp/frps/pkg/tap"
)

func seedCaptureTunnel(t *testing.T, service *Service) {
	t.Helper()
	if _, err := service.store.ExecContext(t.Context(),
		`INSERT INTO proxy_groups (id, name, client_id, client_secret_hash, effective_ip, enabled, created_at, updated_at)
		 VALUES (1, 'group-a', 'cid', 'hash', '127.0.0.1', 1, '2026-01-01 00:00:00.000000', '2026-01-01 00:00:00.000000')`,
	); err != nil {
		t.Fatalf("insert group: %v", err)
	}
	if _, err := service.store.ExecContext(t.Context(),
		`INSERT INTO tunnels (id, group_id, name, protocol, remote_type, remote_start, remote_end, local_host, local_start, local_end, enabled, created_at, updated_at)
		 VALUES (7, 1, 'web', 'tcp', 'single', 20000, 20000, '127.0.0.1', 8080, 8080, 1, '2026-01-01 00:00:00.000000', '2026-01-01 00:00:00.000000')`,
	); err != nil {
		t.Fatalf("insert tunnel: %v", err)
	}

}

func TestCaptureWritesGzippedPcapAndDeletesFile(t *testing.T) {
	runtime := newFakeRuntime()
	captureDir := t.TempDir()
	service := newTestService(t, runtime, captureDir)
	service.clock = fixedClock{now: time.Unix(1_700_000_000, 0).UTC()}

	seedCaptureTunnel(t, service)

	service.applyRuntimeSample(observe.RuntimeConnectionObservedState{
		Sessions: []observe.RuntimeSessionObservedState{{GroupID: 1, SessionID: 10}},
		Connections: []observe.ConnectionObservedState{{
			GroupID:      1,
			SessionID:    10,
			ConnectionID: 5,
			Kind:         "tcp_stream",
			Protocol:     "tcp",
			TunnelID:     7,
			RemotePort:   20000,
			ClientAddr:   "203.0.113.5:45678",
			LocalAddr:    "192.0.2.10:20000",
		}},
	}, time.Unix(1_700_000_000, 0).UTC())

	record, err := service.StartCapture(t.Context(), 1, "tcp_stream", 5)
	if err != nil {
		t.Fatalf("start capture: %v", err)
	}
	if record.Status != CaptureStatusActive || record.FileName == "" {
		t.Fatalf("unexpected capture record: %#v", record)
	}

	sink := runtime.lastSink(1, "tcp_stream", 5)
	if sink == nil {
		t.Fatal("expected sink to be attached")
	}
	sink.Write(tap.ToBackend, []byte("hello"))
	sink.Write(tap.ToClient, []byte("world"))

	stopped, err := service.StopCapture(t.Context(), record.ID)
	if err != nil {
		t.Fatalf("stop capture: %v", err)
	}
	if stopped.Status != CaptureStatusStopped {
		t.Fatalf("unexpected capture status: %q", stopped.Status)
	}
	if stopped.PacketCount != 2 {
		t.Fatalf("unexpected packet count: %d", stopped.PacketCount)
	}
	if stopped.ByteCount <= 0 {
		t.Fatalf("expected file byte count, got %d", stopped.ByteCount)
	}

	packets := readGzippedPcap(t, filepath.Join(captureDir, stopped.FileName))
	if len(packets) != 2 {
		t.Fatalf("unexpected pcap packet count: %d", len(packets))
	}
	if got := string(packets[0][40:]); got != "hello" {
		t.Fatalf("unexpected first payload: %q", got)
	}
	if got := string(packets[1][40:]); got != "world" {
		t.Fatalf("unexpected second payload: %q", got)
	}

	first := packets[0]
	if got := netip.AddrFrom4([4]byte{first[12], first[13], first[14], first[15]}); got.String() != "203.0.113.5" {
		t.Fatalf("unexpected first source address: %s", got)
	}
	if got := netip.AddrFrom4([4]byte{first[16], first[17], first[18], first[19]}); got.String() != "127.0.0.1" {
		t.Fatalf("unexpected first destination address: %s", got)
	}
	if got := binary.BigEndian.Uint16(first[20:]); got != 45678 {
		t.Fatalf("unexpected first source port: %d", got)
	}
	if got := binary.BigEndian.Uint16(first[22:]); got != 8080 {
		t.Fatalf("unexpected first destination port: %d", got)
	}

	second := packets[1]
	if got := netip.AddrFrom4([4]byte{second[12], second[13], second[14], second[15]}); got.String() != "127.0.0.1" {
		t.Fatalf("unexpected second source address: %s", got)
	}
	if got := binary.BigEndian.Uint16(second[20:]); got != 8080 {
		t.Fatalf("unexpected second source port: %d", got)
	}
	if got := binary.BigEndian.Uint16(second[22:]); got != 45678 {
		t.Fatalf("unexpected second destination port: %d", got)
	}

	records, err := service.Captures(t.Context())
	if err != nil {
		t.Fatalf("list captures: %v", err)
	}
	if len(records) != 1 || records[0].ID != record.ID {
		t.Fatalf("unexpected capture list: %#v", records)
	}

	if err := service.DeleteCapture(t.Context(), record.ID); err != nil {
		t.Fatalf("delete capture: %v", err)
	}
	if _, err := os.Stat(filepath.Join(captureDir, stopped.FileName)); !os.IsNotExist(err) {
		t.Fatalf("expected capture file to be removed, got %v", err)
	}
	records, err = service.Captures(t.Context())
	if err != nil {
		t.Fatalf("list captures after delete: %v", err)
	}
	if len(records) != 0 {
		t.Fatalf("expected no capture records, got %d", len(records))
	}
}

func TestCaptureRejectsDuplicateConnectionCapture(t *testing.T) {
	runtime := newFakeRuntime()
	service := newTestService(t, runtime, t.TempDir())
	service.clock = fixedClock{now: time.Unix(1_700_000_000, 0).UTC()}

	seedCaptureTunnel(t, service)

	service.applyRuntimeSample(observe.RuntimeConnectionObservedState{
		Connections: []observe.ConnectionObservedState{
			{
				GroupID:      1,
				SessionID:    10,
				ConnectionID: 5,
				Kind:         "tcp_stream",
				Protocol:     "tcp",
				TunnelID:     7,
				RemotePort:   20000,
				ClientAddr:   "203.0.113.5:45678",
				LocalAddr:    "192.0.2.10:20000",
			},
			{
				GroupID:      1,
				SessionID:    10,
				ConnectionID: 6,
				Kind:         "tcp_stream",
				Protocol:     "tcp",
				TunnelID:     7,
				RemotePort:   20000,
				ClientAddr:   "203.0.113.6:45679",
				LocalAddr:    "192.0.2.10:20000",
			},
		},
	}, time.Unix(1_700_000_000, 0).UTC())

	first, err := service.StartCapture(t.Context(), 1, "tcp_stream", 5)
	if err != nil {
		t.Fatalf("start first capture: %v", err)
	}

	_, err = service.StartCapture(t.Context(), 1, "tcp_stream", 5)
	if !errors.Is(err, errCaptureExists) {
		t.Fatalf("expected duplicate capture error, got %v", err)
	}
	if err.Error() != "抓包任务已存在，请直接去抓包页查看" {
		t.Fatalf("unexpected duplicate capture message: %q", err.Error())
	}

	if _, err := service.StartCapture(t.Context(), 1, "tcp_stream", 6); err != nil {
		t.Fatalf("start capture on another connection: %v", err)
	}

	if _, err := service.StopCapture(t.Context(), first.ID); err != nil {
		t.Fatalf("stop first capture: %v", err)
	}

	if _, err := service.StartCapture(t.Context(), 1, "tcp_stream", 5); err != nil {
		t.Fatalf("restart capture after stop: %v", err)
	}

	service.captures.StopAll(t.Context())
}
func TestStopStaleCaptureWhenConnectionDisappears(t *testing.T) {
	runtime := newFakeRuntime()
	service := newTestService(t, runtime, t.TempDir())

	seedCaptureTunnel(t, service)

	service.applyRuntimeSample(observe.RuntimeConnectionObservedState{
		Connections: []observe.ConnectionObservedState{{
			GroupID: 1, SessionID: 10, ConnectionID: 5, Kind: "tcp_stream", TunnelID: 7,
			ClientAddr: "203.0.113.5:45678", LocalAddr: "192.0.2.10:20000",
		}},
	}, time.Unix(1_700_000_000, 0).UTC())

	record, err := service.StartCapture(t.Context(), 1, "tcp_stream", 5)
	if err != nil {
		t.Fatalf("start capture: %v", err)
	}

	service.captures.StopStale(t.Context(), nil)

	records, err := service.Captures(t.Context())
	if err != nil {
		t.Fatalf("list captures: %v", err)
	}
	if len(records) != 1 || records[0].Status != CaptureStatusStopped {
		t.Fatalf("expected stale capture to stop: %#v", records)
	}
	if records[0].ID != record.ID {
		t.Fatalf("unexpected capture id: %d", records[0].ID)
	}
	if _, err := os.Stat(filepath.Join(service.captures.dir, records[0].FileName)); err != nil {
		t.Fatalf("expected capture file to remain: %v", err)
	}
}

type fixedClock struct {
	now time.Time
}

func (c fixedClock) Now() time.Time {
	return c.now
}

func TestCaptureTargetPort(t *testing.T) {
	cases := []struct {
		name        string
		localStart  uint16
		remoteStart uint16
		remotePort  uint16
		want        uint16
	}{
		{name: "single", localStart: 8080, remoteStart: 20000, remotePort: 20000, want: 8080},
		{name: "range offset", localStart: 8080, remoteStart: 20000, remotePort: 20003, want: 8083},
		{name: "below range", localStart: 8080, remoteStart: 20000, remotePort: 19999, want: 8080},
		{name: "overflow", localStart: 65530, remoteStart: 20000, remotePort: 20010, want: 65530},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := targetPort(test.localStart, test.remoteStart, test.remotePort); got != test.want {
				t.Fatalf("targetPort() = %d, want %d", got, test.want)
			}
		})
	}
}

func TestCaptureBackendAddr(t *testing.T) {
	client := netip.MustParseAddrPort("203.0.113.5:45678")

	if got := captureBackendAddr(t.Context(), client, "127.0.0.1", 8080); got.String() != "127.0.0.1:8080" {
		t.Fatalf("unexpected literal backend address: %s", got)
	}
	if got := captureBackendAddr(t.Context(), client, "::1", 8080); got.String() != "0.0.0.0:8080" {
		t.Fatalf("unexpected family mismatch fallback: %s", got)
	}
	if got := captureBackendAddr(t.Context(), client, "", 8080); got.String() != "0.0.0.0:8080" {
		t.Fatalf("unexpected empty host fallback: %s", got)
	}
}

func readGzippedPcap(t *testing.T, path string) [][]byte {
	t.Helper()

	file, err := os.Open(path)
	if err != nil {
		t.Fatalf("open capture: %v", err)
	}
	defer file.Close()

	reader, err := gzip.NewReader(file)
	if err != nil {
		t.Fatalf("open gzip reader: %v", err)
	}
	defer reader.Close()

	data, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("read capture: %v", err)
	}
	if len(data) < 24 {
		t.Fatalf("pcap too short: %d", len(data))
	}
	if got := binary.LittleEndian.Uint32(data[0:]); got != 0xa1b2c3d4 {
		t.Fatalf("unexpected pcap magic: %#x", got)
	}

	packets := make([][]byte, 0)
	data = data[24:]
	for len(data) > 0 {
		if len(data) < 16 {
			t.Fatalf("truncated record header")
		}
		length := int(binary.LittleEndian.Uint32(data[8:]))
		data = data[16:]
		if len(data) < length {
			t.Fatalf("truncated record: %d < %d", len(data), length)
		}
		packets = append(packets, data[:length])
		data = data[length:]
	}
	return packets
}

type cancelOnAttach struct {
	*fakeRuntime
	cancel context.CancelFunc
}

func (r cancelOnAttach) AttachCapture(groupID int64, kind string, id uint32, sink tap.Sink) error {
	err := r.fakeRuntime.AttachCapture(groupID, kind, id, sink)
	r.cancel()
	return err
}

func TestCaptureCanceledAfterAttachRollsBack(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	runtime := cancelOnAttach{newFakeRuntime(), cancel}
	dir := t.TempDir()
	service := newTestService(t, runtime, dir)
	seedCaptureTunnel(t, service)
	service.applyRuntimeSample(observe.RuntimeConnectionObservedState{
		Connections: []observe.ConnectionObservedState{{
			GroupID: 1, SessionID: 10, ConnectionID: 5, Kind: "tcp_stream", TunnelID: 7,
			ClientAddr: "203.0.113.5:45678", RemotePort: 20000,
		}},
	}, time.Now())
	if _, err := service.StartCapture(ctx, 1, "tcp_stream", 5); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
	if runtime.lastSink(1, "tcp_stream", 5) != nil {
		t.Fatal("sink still attached")
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
		t.Fatalf("files=%v err=%v", files, err)
	}
	records, err := service.Captures(t.Context())
	if err != nil || len(records) != 1 || records[0].Status != CaptureStatusFailed || records[0].FileName != "" {
		t.Fatalf("records=%+v err=%v", records, err)
	}
}

func TestCaptureEndsWhenSessionReusesConnectionKey(t *testing.T) {
	runtime := newFakeRuntime()
	service := newTestService(t, runtime, t.TempDir())
	seedCaptureTunnel(t, service)
	service.stats = &fakeStats{}
	defer service.captures.StopAll(context.Background())
	c := observe.ConnectionObservedState{
		GroupID: 1, SessionID: 10, ConnectionID: 5, Kind: "tcp_stream", TunnelID: 7,
		ClientAddr: "203.0.113.5:45678", RemotePort: 20000,
	}
	runtime.state.Connections = []observe.ConnectionObservedState{c}
	service.sampleOnce(t.Context())
	record, err := service.StartCapture(t.Context(), 1, c.Kind, 5)
	if err != nil {
		t.Fatal(err)
	}
	service.sampleOnce(t.Context())
	if _, ok := service.captures.ActiveRecord(record.ID); !ok {
		t.Fatal("live capture stopped early")
	}
	c.SessionID++
	runtime.state.Connections = []observe.ConnectionObservedState{c}
	service.sampleOnce(t.Context())
	stored, err := getCaptureRecord(t.Context(), service.store, record.ID)
	if err != nil || stored.Status != CaptureStatusStopped || runtime.lastSink(1, c.Kind, 5) != nil {
		t.Fatalf("replacement kept old capture active: status=%q err=%v", stored.Status, err)
	}
}
