package diagnostics

import (
	"compress/gzip"
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/zightch/frp/frps/pkg/observe"
	"github.com/zightch/frp/frps/pkg/tap"
)

func TestCaptureWritesGzippedPcapAndDeletesFile(t *testing.T) {
	runtime := newFakeRuntime()
	captureDir := t.TempDir()
	service := newTestService(t, runtime, captureDir)
	service.clock = fixedClock{now: time.Unix(1_700_000_000, 0).UTC()}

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

func TestStopStaleCaptureWhenConnectionDisappears(t *testing.T) {
	runtime := newFakeRuntime()
	service := newTestService(t, runtime, t.TempDir())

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

	service.captures.StopStale(t.Context(), map[string]struct{}{})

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
