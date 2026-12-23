package state

import (
	"net"
	"sync"
	"testing"
	"time"

	controlsession "github.com/zightch/frp/frps/internal/control/session"
	"github.com/zightch/frp/frps/pkg/protocol"
)

func TestDoneLifecycle(t *testing.T) {
	var nilSession *ConcreteSessionState
	if nilSession.DoneCh() != nil {
		t.Fatal("空会话 DoneCh 应返回 nil")
	}
	nilSession.CloseDone()
	if nilSession.IsDone() {
		t.Fatal("空会话不应报告 done")
	}
	if nilSession.SessionID() != 0 {
		t.Fatal("空会话 SessionID 应为 0")
	}

	empty := &ConcreteSessionState{}
	if empty.DoneCh() != nil {
		t.Fatal("未初始化 Done 的会话 DoneCh 应返回 nil")
	}
	if empty.IsDone() {
		t.Fatal("未初始化 Done 的会话不应报告 done")
	}
	empty.CloseDone()

	session := NewConcreteSessionState(42, GroupRuntime{}, ConfigSnapshot{}, 1)
	done := session.DoneCh()
	if done == nil {
		t.Fatal("正常会话 DoneCh 不应为 nil")
	}
	if session.IsDone() {
		t.Fatal("关闭前不应报告 done")
	}

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			session.CloseDone()
		}()
	}
	wg.Wait()

	select {
	case <-done:
	default:
		t.Fatal("CloseDone 后 DoneCh 应已关闭")
	}
	if !session.IsDone() {
		t.Fatal("CloseDone 后 IsDone 应为 true")
	}
	// 再次关闭必须幂等，不得 panic。
	session.CloseDone()
}

func TestNilReceiversReturnSafeValues(t *testing.T) {
	var session *ConcreteSessionState
	if got := session.ControlState(); got.GroupID != 0 || got.SessionID != 0 {
		t.Fatalf("空会话 ControlState 应为零值，got %#v", got)
	}
	if got := session.DesiredGroupRuntime(); got.ID != 0 {
		t.Fatalf("空会话 DesiredGroupRuntime 应为零值，got %#v", got)
	}
	session.SyncControlState(controlsession.SessionState{})
	if event := session.PrepareDesiredGroupUpdate(GroupRuntime{}); event.Snapshot.Version != 0 {
		t.Fatalf("空会话 PrepareDesiredGroupUpdate 应返回零事件，got %#v", event)
	}

	var stream *Stream
	stream.Touch(time.Now())
	stream.Close()
	if got := stream.ObservedConnection(3); got != (ObservedConnection{}) {
		t.Fatalf("空 Stream ObservedConnection 应为零值，got %#v", got)
	}

	var udpSession *UDPSession
	udpSession.Touch(time.Now())
	release := udpSession.BeginTransfer()
	release()
	if got := udpSession.Key(); got != "" {
		t.Fatalf("空 UDPSession Key 应为空，got %q", got)
	}
	if got := udpSession.ObservedConnection(); got != (ObservedConnection{}) {
		t.Fatalf("空 UDPSession ObservedConnection 应为零值，got %#v", got)
	}
}

func TestUDPSessionTransferPinAndEvictionAreExclusive(t *testing.T) {
	session := &UDPSession{}
	release, ok := session.TryBeginTransfer()
	if !ok {
		t.Fatal("live UDP session should allow a transfer")
	}
	if session.TryMarkEvicted() {
		t.Fatal("session with an active transfer must not be evicted")
	}
	release()
	if !session.TryMarkEvicted() {
		t.Fatal("idle UDP session should be markable for eviction")
	}
	if _, ok := session.TryBeginTransfer(); ok {
		t.Fatal("evicted UDP session must reject new transfers")
	}
}

func TestStreamLifecycle(t *testing.T) {
	conn := &recordingConn{
		local:  fakeAddr("127.0.0.1:5555"),
		remote: fakeAddr("198.51.100.10:4444"),
		connID: "stream-conn",
	}
	stream := &Stream{
		ConfigVersion: 7,
		Conn:          conn,
		Tunnel:        protocol.TunnelEntry{TunnelID: 10},
		RemotePort:    2000,
		ClientAddr:    protocol.SockAddr{IP: net.ParseIP("198.51.100.10"), Port: 3000},
		OpenedAtMs:    1234,
	}
	stream.BytesToBackend.Store(111)
	stream.BytesToClient.Store(222)

	now := time.Date(2024, 5, 6, 7, 8, 9, 123000000, time.FixedZone("UTC+8", 8*3600))
	stream.Touch(now)
	if got, want := stream.LastActiveUnixMs.Load(), now.UTC().UnixMilli(); got != want {
		t.Fatalf("Touch 应保存 UTC 毫秒，got %d，want %d", got, want)
	}

	observed := stream.ObservedConnection(5)
	want := ObservedConnection{
		ConnectionID:   5,
		Kind:           ConnectionKindTCP,
		Protocol:       "tcp",
		TunnelID:       10,
		RemotePort:     2000,
		ClientAddr:     "198.51.100.10:3000",
		LocalAddr:      "127.0.0.1:5555",
		OpenedAtMs:     1234,
		LastActiveAtMs: uint64(now.UTC().UnixMilli()),
		BytesToBackend: 111,
		BytesToClient:  222,
	}
	if observed != want {
		t.Fatalf("Stream ObservedConnection 不符：got %#v，want %#v", observed, want)
	}

	stream.LastActiveUnixMs.Store(-1)
	if got := stream.ObservedConnection(5).LastActiveAtMs; got != 0 {
		t.Fatalf("负的 LastActiveUnixMs 应投影为 0，got %d", got)
	}

	stream.Close()
	stream.Close()
	if got := conn.closeCount; got != 1 {
		t.Fatalf("Stream.Close 应幂等，Close 调用次数 got %d", got)
	}

	noConn := &Stream{}
	if got := noConn.ObservedConnection(6).LocalAddr; got != "" {
		t.Fatalf("Conn 为 nil 时 LocalAddr 应为空，got %q", got)
	}
	if netAddrString(nil) != "" {
		t.Fatal("netAddrString(nil) 应为空")
	}
	if netAddrString(&recordingConn{}) != "" {
		t.Fatal("LocalAddr 为 nil 时应返回空")
	}
}

func TestUDPSessionLifecycle(t *testing.T) {
	listener := fakeUDPListener{addr: &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 2001}}
	session := &UDPSession{
		SessionID:   2,
		Tunnel:      protocol.TunnelEntry{TunnelID: 10},
		TunnelID:    10,
		RemotePort:  2001,
		ClientAddr:  protocol.SockAddr{IP: net.ParseIP("198.51.100.11"), Port: 3001},
		Listener:    listener,
		OpenedAtMs:  200,
		IdleTimeout: 1500 * time.Millisecond,
	}
	session.BytesToBackend.Store(33)
	session.BytesToClient.Store(44)

	now := time.Date(2024, 6, 7, 8, 9, 10, 500000000, time.FixedZone("UTC-5", -5*3600))
	session.Touch(now)
	if got, want := session.LastActiveUnixMs.Load(), now.UTC().UnixMilli(); got != want {
		t.Fatalf("Touch 应保存 UTC 毫秒，got %d，want %d", got, want)
	}

	if got := session.ActiveTransfers.Load(); got != 0 {
		t.Fatalf("初始活动传输数应为 0，got %d", got)
	}
	release := session.BeginTransfer()
	if got := session.ActiveTransfers.Load(); got != 1 {
		t.Fatalf("BeginTransfer 后活动传输数应为 1，got %d", got)
	}
	release()
	if got := session.ActiveTransfers.Load(); got != 0 {
		t.Fatalf("释放后活动传输数应回到 0，got %d", got)
	}

	if got, want := session.Key(), "10|2001|198.51.100.11|3001"; got != want {
		t.Fatalf("IPv4 会话 Key 不符：got %q，want %q", got, want)
	}
	ipv6 := &UDPSession{
		TunnelID:   3,
		RemotePort: 2002,
		ClientAddr: protocol.SockAddr{IP: net.ParseIP("2001:db8::1"), Port: 3002},
	}
	if got, want := ipv6.Key(), "3|2002|2001:db8::1|3002"; got != want {
		t.Fatalf("IPv6 会话 Key 不符：got %q，want %q", got, want)
	}

	observed := session.ObservedConnection()
	want := ObservedConnection{
		ConnectionID:   2,
		Kind:           ConnectionKindUDP,
		Protocol:       "udp",
		TunnelID:       10,
		RemotePort:     2001,
		ClientAddr:     "198.51.100.11:3001",
		LocalAddr:      "127.0.0.1:2001",
		OpenedAtMs:     200,
		LastActiveAtMs: uint64(now.UTC().UnixMilli()),
		IdleTimeoutMs:  1500,
		BytesToBackend: 33,
		BytesToClient:  44,
	}
	if observed != want {
		t.Fatalf("UDPSession ObservedConnection 不符：got %#v，want %#v", observed, want)
	}

	noListener := &UDPSession{SessionID: 9}
	if got := noListener.ObservedConnection().LocalAddr; got != "" {
		t.Fatalf("Listener 为 nil 时 LocalAddr 应为空，got %q", got)
	}
	if udpListenerAddrString(nil) != "" {
		t.Fatal("udpListenerAddrString(nil) 应为空")
	}

	session.LastActiveUnixMs.Store(-2)
	if got := session.ObservedConnection().LastActiveAtMs; got != 0 {
		t.Fatalf("负的 LastActiveUnixMs 应投影为 0，got %d", got)
	}
}

func TestAddressHelpers(t *testing.T) {
	if got := SockAddrString(protocol.SockAddr{}); got != "" {
		t.Fatalf("空 IP 应返回空字符串，got %q", got)
	}
	if got, want := SockAddrString(protocol.SockAddr{IP: net.ParseIP("192.0.2.1"), Port: 80}), "192.0.2.1:80"; got != want {
		t.Fatalf("IPv4 SockAddr 不符：got %q，want %q", got, want)
	}
	if got, want := SockAddrString(protocol.SockAddr{IP: net.ParseIP("2001:db8::2"), Port: 443}), "[2001:db8::2]:443"; got != want {
		t.Fatalf("IPv6 SockAddr 不符：got %q，want %q", got, want)
	}

	if got := NonNegativeUnixMilli(-1); got != 0 {
		t.Fatalf("负数应返回 0，got %d", got)
	}
	if got := NonNegativeUnixMilli(0); got != 0 {
		t.Fatalf("0 应返回 0，got %d", got)
	}
	if got := NonNegativeUnixMilli(123); got != 123 {
		t.Fatalf("正数应原样返回，got %d", got)
	}

	if host, port := ListenerAddr(nil); host != "" || port != 0 {
		t.Fatalf("nil 地址应返回空与 0，got (%q,%d)", host, port)
	}
	if host, port := ListenerAddr(fakeAddr("127.0.0.1:8080")); host != "127.0.0.1" || port != 8080 {
		t.Fatalf("合法地址解析不符：got (%q,%d)", host, port)
	}
	if host, port := ListenerAddr(fakeAddr("not-an-addr")); host != "not-an-addr" || port != 0 {
		t.Fatalf("非法地址应回退原始字符串与 0，got (%q,%d)", host, port)
	}
}
