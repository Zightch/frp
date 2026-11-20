package runtime

import (
	"net"
	"sync"
	"testing"

	"github.com/zightch/frp/frps/pkg/protocol"
)

// mustHost 解析测试用的主机地址，失败时直接终止用例。
func mustHost(t *testing.T, value string) protocol.Host {
	t.Helper()
	host, err := protocol.ParseHost(value)
	if err != nil {
		t.Fatalf("解析主机 %q 失败: %v", value, err)
	}
	return host
}

// enabledTunnel 构造一条已启用、绑定 127.0.0.1 的隧道。
func enabledTunnel(t *testing.T, id uint32, protocolValue uint8, remoteStart, remoteEnd uint16) protocol.TunnelEntry {
	t.Helper()
	return protocol.TunnelEntry{
		TunnelName:  "tunnel",
		TunnelID:    id,
		Protocol:    protocolValue,
		TunnelFlags: protocol.TunnelFlagEnabled,
		RemoteStart: remoteStart,
		RemoteEnd:   remoteEnd,
		LocalHost:   mustHost(t, "127.0.0.1"),
		LocalStart:  remoteStart,
		LocalEnd:    remoteEnd,
	}
}

// disabledTunnel 构造一条未启用的隧道。
func disabledTunnel(t *testing.T, id uint32, protocolValue uint8, remoteStart, remoteEnd uint16) protocol.TunnelEntry {
	tunnel := enabledTunnel(t, id, protocolValue, remoteStart, remoteEnd)
	tunnel.TunnelFlags &^= protocol.TunnelFlagEnabled
	return tunnel
}

// fakeAddr 是测试用的 net.Addr。
type fakeAddr string

func (a fakeAddr) Network() string { return "tcp" }
func (a fakeAddr) String() string  { return string(a) }

// fakeTCPListener 记录 Close 是否被调用。
type fakeTCPListener struct {
	addr   net.Addr
	mu     sync.Mutex
	closed bool
}

func newFakeTCPListener(addr string) *fakeTCPListener {
	return &fakeTCPListener{addr: fakeAddr(addr)}
}

func (l *fakeTCPListener) Accept() (net.Conn, error) { return nil, net.ErrClosed }
func (l *fakeTCPListener) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.closed = true
	return nil
}
func (l *fakeTCPListener) Addr() net.Addr { return l.addr }
func (l *fakeTCPListener) isClosed() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.closed
}

// fakeUDPListener 记录 Close 是否被调用。
type fakeUDPListener struct {
	addr   net.Addr
	mu     sync.Mutex
	closed bool
}

func newFakeUDPListener(addr string) *fakeUDPListener {
	return &fakeUDPListener{addr: fakeAddr(addr)}
}

func (l *fakeUDPListener) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.closed = true
	return nil
}
func (l *fakeUDPListener) LocalAddr() net.Addr { return l.addr }
func (l *fakeUDPListener) ReadFromUDP([]byte) (int, *net.UDPAddr, error) {
	return 0, nil, net.ErrClosed
}
func (l *fakeUDPListener) WriteToUDP([]byte, *net.UDPAddr) (int, error) {
	return 0, net.ErrClosed
}
func (l *fakeUDPListener) isClosed() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.closed
}
