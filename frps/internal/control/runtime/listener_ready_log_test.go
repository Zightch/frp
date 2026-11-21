package runtime

import (
	"net"
	"reflect"
	"testing"

	controllistener "github.com/zightch/frp/frps/internal/control/runtime/listener"
	"github.com/zightch/frp/frps/pkg/protocol"
)

type recordingLogger struct {
	infos []recordedLog
}

type recordedLog struct {
	msg  string
	args []any
}

func (l *recordingLogger) Info(msg string, args ...any) {
	l.infos = append(l.infos, recordedLog{msg: msg, args: append([]any(nil), args...)})
}

func (l *recordingLogger) Warn(string, ...any) {}

type stubAddr string

func (a stubAddr) Network() string { return "tcp" }
func (a stubAddr) String() string  { return string(a) }

type stubTCPListener struct {
	addr stubAddr
}

func (l stubTCPListener) Accept() (net.Conn, error) { return nil, net.ErrClosed }
func (l stubTCPListener) Close() error              { return nil }
func (l stubTCPListener) Addr() net.Addr            { return l.addr }

type stubUDPListener struct {
	addr stubAddr
}

func (l stubUDPListener) ReadFromUDP([]byte) (int, *net.UDPAddr, error) {
	return 0, nil, net.ErrClosed
}
func (l stubUDPListener) WriteToUDP([]byte, *net.UDPAddr) (int, error) { return 0, net.ErrClosed }
func (l stubUDPListener) Close() error                                 { return nil }
func (l stubUDPListener) LocalAddr() net.Addr                          { return l.addr }

func TestLogTCPTunnelListenersReadyKeepsSinglePortDetail(t *testing.T) {
	logger := &recordingLogger{}
	tunnel := protocol.TunnelEntry{TunnelID: 3, RemoteStart: 8443, RemoteEnd: 8443}
	logTCPTunnelListenersReady(logger, []controllistener.TCPTunnelListener{
		{Tunnel: tunnel, RemotePort: 8443, Listener: stubTCPListener{addr: "0.0.0.0:8443"}},
		{Tunnel: tunnel, RemotePort: 8443, Listener: stubTCPListener{addr: "[::]:8443"}},
	})

	if len(logger.infos) != 2 {
		t.Fatalf("expected 2 single-port logs, got %d", len(logger.infos))
	}
	assertLogArgs(t, logger.infos[0], "tcp tunnel listener ready", map[string]any{
		"tunnel_id":   uint32(3),
		"remote_port": uint16(8443),
		"addr":        "0.0.0.0:8443",
	})
	assertLogArgs(t, logger.infos[1], "tcp tunnel listener ready", map[string]any{
		"tunnel_id":   uint32(3),
		"remote_port": uint16(8443),
		"addr":        "[::]:8443",
	})
}

func TestLogTCPTunnelListenersReadySummarizesRange(t *testing.T) {
	logger := &recordingLogger{}
	tunnel := protocol.TunnelEntry{TunnelID: 5, RemoteStart: 10000, RemoteEnd: 10002}
	logTCPTunnelListenersReady(logger, []controllistener.TCPTunnelListener{
		{Tunnel: tunnel, RemotePort: 10000, Listener: stubTCPListener{addr: "0.0.0.0:10000"}},
		{Tunnel: tunnel, RemotePort: 10000, Listener: stubTCPListener{addr: "[::]:10000"}},
		{Tunnel: tunnel, RemotePort: 10001, Listener: stubTCPListener{addr: "0.0.0.0:10001"}},
		{Tunnel: tunnel, RemotePort: 10001, Listener: stubTCPListener{addr: "[::]:10001"}},
		{Tunnel: tunnel, RemotePort: 10002, Listener: stubTCPListener{addr: "0.0.0.0:10002"}},
		{Tunnel: tunnel, RemotePort: 10002, Listener: stubTCPListener{addr: "[::]:10002"}},
	})

	if len(logger.infos) != 1 {
		t.Fatalf("expected 1 summarized range log, got %d", len(logger.infos))
	}
	assertLogArgs(t, logger.infos[0], "tcp tunnel listener ready", map[string]any{
		"tunnel_id":         uint32(5),
		"remote_port_start": uint16(10000),
		"remote_port_end":   uint16(10002),
		"listener_count":    6,
		"addr":              "0.0.0.0:10000-10002,[::]:10000-10002",
	})
}

func TestLogUDPTunnelListenersReadySummarizesRange(t *testing.T) {
	logger := &recordingLogger{}
	tunnel := protocol.TunnelEntry{TunnelID: 6, RemoteStart: 10000, RemoteEnd: 10001}
	logUDPTunnelListenersReady(logger, []controllistener.UDPTunnelListener{
		{Tunnel: tunnel, RemotePort: 10000, Listener: stubUDPListener{addr: "0.0.0.0:10000"}},
		{Tunnel: tunnel, RemotePort: 10001, Listener: stubUDPListener{addr: "0.0.0.0:10001"}},
	})

	if len(logger.infos) != 1 {
		t.Fatalf("expected 1 summarized range log, got %d", len(logger.infos))
	}
	assertLogArgs(t, logger.infos[0], "udp tunnel listener ready", map[string]any{
		"tunnel_id":         uint32(6),
		"remote_port_start": uint16(10000),
		"remote_port_end":   uint16(10001),
		"listener_count":    2,
		"addr":              "0.0.0.0:10000-10001",
	})
}

func TestFormatListenerAddrSummary(t *testing.T) {
	got := formatListenerAddrSummary([]string{"0.0.0.0", "::"}, 10000, 11999)
	want := "0.0.0.0:10000-11999,[::]:10000-11999"
	if got != want {
		t.Fatalf("formatListenerAddrSummary() = %q, want %q", got, want)
	}
}

func assertLogArgs(t *testing.T, entry recordedLog, wantMsg string, want map[string]any) {
	t.Helper()
	if entry.msg != wantMsg {
		t.Fatalf("log msg = %q, want %q", entry.msg, wantMsg)
	}
	if len(entry.args)%2 != 0 {
		t.Fatalf("log args length must be even, got %d", len(entry.args))
	}
	got := make(map[string]any, len(entry.args)/2)
	for i := 0; i < len(entry.args); i += 2 {
		key, ok := entry.args[i].(string)
		if !ok {
			t.Fatalf("log arg key at %d is %T, want string", i, entry.args[i])
		}
		got[key] = entry.args[i+1]
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("log args = %#v, want %#v", got, want)
	}
}
