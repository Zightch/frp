package state

import (
	"net"
	"sort"
	"testing"
	"time"

	controlbind "github.com/zightch/frp/frps/internal/control/bind"
	"github.com/zightch/frp/frps/pkg/protocol"
)

func testRuntimeSession(t *testing.T, version uint64, tunnels ...protocol.TunnelEntry) *ConcreteSessionState {
	t.Helper()
	snapshot := ConfigSnapshot{Version: version, GeneratedAtMs: version * 100, Tunnels: tunnels}
	group := testGroup(7, "127.0.0.1", snapshot)
	return NewConcreteSessionState(42, group, snapshot, 1)
}

func TestObserveRuntimeListeners(t *testing.T) {
	if got := ObserveRuntimeListeners(nil, nil); len(got) != 0 {
		t.Fatalf("空监听器应返回空列表，got %#v", got)
	}

	tcp := map[uint32][]net.Listener{
		2: {fakeListener{addr: fakeAddr("127.0.0.1:1002")}},
		1: {
			fakeListener{addr: fakeAddr("0.0.0.0:1001")},
			fakeListener{addr: fakeAddr("[::]:1001")},
		},
	}
	udp := map[uint32][]controlbind.UDPListener{
		2: {fakeUDPListener{addr: &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 2002}}},
		1: {fakeUDPListener{addr: &net.UDPAddr{IP: net.ParseIP("0.0.0.0"), Port: 2001}}},
	}

	got := ObserveRuntimeListeners(tcp, udp)
	sort.Slice(got, func(i, j int) bool {
		if got[i].TunnelID != got[j].TunnelID {
			return got[i].TunnelID < got[j].TunnelID
		}
		if got[i].Protocol != got[j].Protocol {
			return got[i].Protocol < got[j].Protocol
		}
		if got[i].BindIP != got[j].BindIP {
			return got[i].BindIP < got[j].BindIP
		}
		return got[i].Port < got[j].Port
	})

	want := []ObservedListener{
		{TunnelID: 1, Protocol: "tcp", BindIP: "0.0.0.0", Port: 1001},
		{TunnelID: 1, Protocol: "tcp", BindIP: "::", Port: 1001},
		{TunnelID: 1, Protocol: "udp", BindIP: "0.0.0.0", Port: 2001},
		{TunnelID: 2, Protocol: "tcp", BindIP: "127.0.0.1", Port: 1002},
		{TunnelID: 2, Protocol: "udp", BindIP: "127.0.0.1", Port: 2002},
	}
	if len(got) != len(want) {
		t.Fatalf("监听器数量不符：got %d，want %d（%#v）", len(got), len(want), got)
	}
	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("第 %d 个监听器不符：got %#v，want %#v", index, got[index], want[index])
		}
	}
}

func TestObserveRuntimeConnectionsSortsAndFilters(t *testing.T) {
	if got := observeRuntimeConnections(nil, nil); len(got) != 0 {
		t.Fatalf("空运行时连接应返回空列表，got %#v", got)
	}

	streams := map[uint32]*Stream{
		5: {Tunnel: protocol.TunnelEntry{TunnelID: 20}, RemotePort: 2000},
		3: {Tunnel: protocol.TunnelEntry{TunnelID: 10}, RemotePort: 1000},
		6: {Tunnel: protocol.TunnelEntry{TunnelID: 10}, RemotePort: 1001},
		7: nil,
	}
	udpSessions := map[uint32]*UDPSession{
		4: {SessionID: 4, TunnelID: 10, RemotePort: 3000},
		2: {SessionID: 2, TunnelID: 30, RemotePort: 4000},
		8: nil,
	}

	got := observeRuntimeConnections(streams, udpSessions)
	want := []struct {
		kind       string
		tunnelID   uint32
		connection uint32
	}{
		{ConnectionKindTCP, 10, 3},
		{ConnectionKindTCP, 10, 6},
		{ConnectionKindTCP, 20, 5},
		{ConnectionKindUDP, 10, 4},
		{ConnectionKindUDP, 30, 2},
	}
	if len(got) != len(want) {
		t.Fatalf("连接数量不符：got %d，want %d（%#v）", len(got), len(want), got)
	}
	for index := range want {
		connection := got[index]
		if connection.Kind != want[index].kind || connection.TunnelID != want[index].tunnelID || connection.ConnectionID != want[index].connection {
			t.Fatalf("第 %d 个连接排序不符：got %#v，want %#v", index, connection, want[index])
		}
	}
}

func TestResetRuntimeGenerationIfIdle(t *testing.T) {
	session := testRuntimeSession(t, 7, testTCPEntry(10, 2000, 2000))
	session.Runtime.Listeners.Started = true
	session.Runtime.Generation = 9
	session.Runtime.AttachedConfigVersion = 9

	session.ResetRuntimeGenerationIfIdle()
	if session.Runtime.Listeners.Started || session.Runtime.Generation != 0 || session.Runtime.AttachedConfigVersion != 0 {
		t.Fatalf("无监听器时应重置运行时纪元：%#v", session.Runtime.Listeners)
	}

	if _, attached := session.AttachTunnelListeners(7, 10, []net.Listener{fakeListener{addr: fakeAddr("127.0.0.1:2000")}}, nil); !attached {
		t.Fatal("期望监听器附着成功")
	}
	if session.Runtime.AttachedConfigVersion != 7 {
		t.Fatalf("挂载后应记录配置版本：got %d", session.Runtime.AttachedConfigVersion)
	}
	session.ResetRuntimeGenerationIfIdle()
	if !session.Runtime.Listeners.Started || session.Runtime.Generation != 7 || session.Runtime.AttachedConfigVersion != 7 {
		t.Fatalf("有监听器时不应重置：started=%v generation=%d attached=%d", session.Runtime.Listeners.Started, session.Runtime.Generation, session.Runtime.AttachedConfigVersion)
	}
}

func TestAttachTunnelListenersGuardsAndCleanupFlag(t *testing.T) {
	session := testRuntimeSession(t, 7, testTCPEntry(10, 2000, 2000))
	tcp := func(addr string) net.Listener { return fakeListener{addr: fakeAddr(addr)} }
	udp := func(port int) controlbind.UDPListener {
		return fakeUDPListener{addr: &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: port}}
	}

	if _, attached := session.AttachTunnelListeners(6, 10, []net.Listener{tcp("127.0.0.1:1")}, nil); attached {
		t.Fatal("配置版本不匹配时不应附着监听器")
	}
	if startCleanup, attached := session.AttachTunnelListeners(7, 10, nil, nil); !attached || startCleanup {
		t.Fatalf("空监听器应被视为已处理且不启动清理：attached=%v cleanup=%v", attached, startCleanup)
	}
	if session.Runtime.Listeners.Started || session.Runtime.Generation != 0 || session.Runtime.AttachedConfigVersion != 0 {
		t.Fatalf("空监听器不应改变运行时状态：%#v", session.Runtime.Listeners)
	}

	startCleanup, attached := session.AttachTunnelListeners(7, 10, []net.Listener{tcp("127.0.0.1:2000")}, []controlbind.UDPListener{udp(2000)})
	if !attached || !startCleanup {
		t.Fatalf("首次 UDP 附着应启动清理：attached=%v cleanup=%v", attached, startCleanup)
	}
	if !session.Runtime.Listeners.Started || session.Runtime.Generation != 7 || session.Runtime.AttachedConfigVersion != 7 {
		t.Fatalf("附着后运行时状态不符：%#v", session.Runtime.Listeners)
	}

	if _, attached := session.AttachTunnelListeners(7, 10, []net.Listener{tcp("127.0.0.1:2000")}, nil); attached {
		t.Fatal("同一隧道重复附着应被拒绝")
	}
	if _, attached := session.AttachTunnelListeners(8, 11, []net.Listener{tcp("127.0.0.1:2001")}, nil); attached {
		t.Fatal("运行时纪元不匹配时应拒绝附着")
	}

	if startCleanup, attached := session.AttachTunnelListeners(7, 11, nil, []controlbind.UDPListener{udp(2001)}); !attached || startCleanup {
		t.Fatalf("清理已启动后不应重复启动：attached=%v cleanup=%v", attached, startCleanup)
	}

	session.FreezeTunnelRuntime()
	if session.Runtime.Generation != 0 || session.Runtime.AttachedConfigVersion != 0 {
		t.Fatalf("冻结后应清空配置版本：generation=%d attached=%d", session.Runtime.Generation, session.Runtime.AttachedConfigVersion)
	}
	if _, attached := session.AttachTunnelListeners(7, 12, []net.Listener{tcp("127.0.0.1:2002")}, nil); attached {
		t.Fatal("冻结后不应附着监听器")
	}
}

func TestPublicStreamAndRuntimeIO(t *testing.T) {
	session := testRuntimeSession(t, 7, testTCPEntry(10, 2000, 2000))
	stream := &Stream{
		ConfigVersion: 7,
		Conn:          &recordingConn{},
		Tunnel:        protocol.TunnelEntry{TunnelID: 10},
		Ready:         make(chan error, 1),
	}

	if session.AddPublicStream(1, stream, 7) {
		t.Fatal("监听器未启动时不应接受公共流")
	}
	if session.CanServeRuntimeIO(7) {
		t.Fatal("监听器未启动时不应允许运行时 IO")
	}
	if _, attached := session.AttachTunnelListeners(7, 10, []net.Listener{fakeListener{addr: fakeAddr("127.0.0.1:2000")}}, nil); !attached {
		t.Fatal("期望监听器附着成功")
	}

	if session.AddPublicStream(1, stream, 6) {
		t.Fatal("配置版本不匹配时不应接受公共流")
	}
	if !session.AddPublicStream(1, stream, 7) {
		t.Fatal("版本匹配时应接受公共流")
	}
	if got := session.PublicStream(1); got != stream {
		t.Fatalf("PublicStream 返回不符：got %#v", got)
	}
	if !session.CanServeRuntimeIO(7) || session.CanServeRuntimeIO(6) {
		t.Fatal("CanServeRuntimeIO 版本判断不符")
	}
	if !session.LockRuntimeIOWrite(7) {
		t.Fatal("版本匹配时应能获取运行时 IO 写锁")
	}
	session.UnlockRuntimeIOWrite()

	if session.LockRuntimeIOWrite(6) {
		t.Fatal("版本不匹配时不应获取运行时 IO 写锁")
	}
	// 失败路径必须释放已获取的锁，否则后续写锁会阻塞。
	locked := make(chan bool, 1)
	go func() {
		ok := session.LockRuntimeIOWrite(7)
		if ok {
			session.UnlockRuntimeIOWrite()
		}
		locked <- ok
	}()
	select {
	case ok := <-locked:
		if !ok {
			t.Fatal("失败路径后应能重新获取运行时 IO 写锁")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("失败路径未释放运行时 IO 写锁，后续获取被阻塞")
	}

	if session.ClosePublicStream(99) {
		t.Fatal("关闭不存在的流应返回 false")
	}
	if !session.ClosePublicStream(1) {
		t.Fatal("关闭存在的流应返回 true")
	}
	select {
	case err := <-stream.Ready:
		if err != net.ErrClosed {
			t.Fatalf("关闭公共流应投递 net.ErrClosed，got %v", err)
		}
	default:
		t.Fatal("关闭公共流后 Ready 应收到错误")
	}
	if session.PublicStream(1) != nil {
		t.Fatal("关闭后流应从映射中移除")
	}
	if session.ClosePublicStream(1) {
		t.Fatal("重复关闭应返回 false")
	}
	if got := stream.Conn.(*recordingConn).closeCount; got != 1 {
		t.Fatalf("关闭流应只关闭底层连接一次，got %d", got)
	}

	session.FreezeTunnelRuntime()
	if session.AddPublicStream(2, stream, 7) {
		t.Fatal("冻结后不应接受公共流")
	}
}

func TestUDPBindingLifecycle(t *testing.T) {
	t.Run("未启动监听器时拒绝绑定", func(t *testing.T) {
		session := testRuntimeSession(t, 7, testUDPEntry(10, 2000, 2000))
		udpSession := &UDPSession{SessionID: 1, TunnelID: 10, RemotePort: 2000, ClientAddr: protocol.SockAddr{IP: net.ParseIP("198.51.100.1"), Port: 3000}}
		if bound, created := session.BindPublicUDPSession(udpSession, 7); created || bound != nil {
			t.Fatalf("未启动监听器时不应绑定：bound=%#v created=%v", bound, created)
		}
	})

	session := testRuntimeSession(t, 7, testUDPEntry(10, 2000, 2000))
	udpListener := fakeUDPListener{addr: &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 2000}}
	if _, attached := session.AttachTunnelListeners(7, 10, nil, []controlbind.UDPListener{udpListener}); !attached {
		t.Fatal("期望 UDP 监听器附着成功")
	}

	first := &UDPSession{
		SessionID:  1,
		TunnelID:   10,
		RemotePort: 2000,
		ClientAddr: protocol.SockAddr{IP: net.ParseIP("198.51.100.1"), Port: 3000},
		Listener:   udpListener,
	}
	if bound, created := session.BindPublicUDPSession(first, 7); !created || bound != first {
		t.Fatalf("首次绑定应成功：bound=%#v created=%v", bound, created)
	}
	if got := session.PublicUDPSession(1); got != first {
		t.Fatalf("PublicUDPSession 返回不符：%#v", got)
	}

	sameKey := &UDPSession{
		SessionID:  2,
		TunnelID:   10,
		RemotePort: 2000,
		ClientAddr: protocol.SockAddr{IP: net.ParseIP("198.51.100.1"), Port: 3000},
	}
	if bound, created := session.BindPublicUDPSession(sameKey, 7); created || bound != first {
		t.Fatalf("同 key 的会话应复用既有会话：bound=%#v created=%v", bound, created)
	}

	sameID := &UDPSession{
		SessionID:  1,
		TunnelID:   10,
		RemotePort: 2001,
		ClientAddr: protocol.SockAddr{IP: net.ParseIP("198.51.100.1"), Port: 3000},
	}
	if bound, created := session.BindPublicUDPSession(sameID, 7); created || bound != first {
		t.Fatalf("同 SessionID 的会话应复用既有会话：bound=%#v created=%v", bound, created)
	}

	badVersion := &UDPSession{SessionID: 3, TunnelID: 10, RemotePort: 2002}
	if _, created := session.BindPublicUDPSession(badVersion, 6); created {
		t.Fatal("配置版本不匹配时不应绑定")
	}

	if session.ClosePublicUDPSession(99) {
		t.Fatal("关闭不存在的 UDP 会话应返回 false")
	}
	if !session.ClosePublicUDPSession(1) {
		t.Fatal("关闭存在的 UDP 会话应返回 true")
	}
	if session.PublicUDPSession(1) != nil {
		t.Fatal("关闭后 UDP 会话应从映射中移除")
	}

	// 残留 key 指向已不存在的会话时应被清理并允许重新绑定。
	session.Runtime.UDP.Keys[first.Key()] = 99
	if bound, created := session.BindPublicUDPSession(first, 7); !created || bound != first {
		t.Fatalf("残留 key 应被清理并允许重新绑定：bound=%#v created=%v", bound, created)
	}

	session.FreezeTunnelRuntime()
	if _, created := session.BindPublicUDPSession(&UDPSession{SessionID: 5, TunnelID: 10, RemotePort: 2003}, 7); created {
		t.Fatal("冻结后不应绑定 UDP 会话")
	}
}

func TestTakeIdlePublicUDPSessions(t *testing.T) {
	session := testRuntimeSession(t, 7, testUDPEntry(10, 2000, 2000))
	udpListener := fakeUDPListener{addr: &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 2000}}
	if _, attached := session.AttachTunnelListeners(7, 10, nil, []controlbind.UDPListener{udpListener}); !attached {
		t.Fatal("期望 UDP 监听器附着成功")
	}

	now := time.UnixMilli(1_000_000)
	bind := func(id uint32, port uint16, lastActive time.Time, idle time.Duration) *UDPSession {
		udpSession := &UDPSession{
			SessionID:   id,
			TunnelID:    10,
			RemotePort:  port,
			ClientAddr:  protocol.SockAddr{IP: net.ParseIP("198.51.100.1"), Port: 3000 + port},
			Listener:    udpListener,
			IdleTimeout: idle,
		}
		if !lastActive.IsZero() {
			udpSession.Touch(lastActive)
		}
		bound, created := session.BindPublicUDPSession(udpSession, 7)
		if !created || bound != udpSession {
			t.Fatalf("测试会话 %d 绑定失败", id)
		}
		return udpSession
	}

	active := bind(10, 2010, now.Add(-10*time.Second), time.Second)
	release := active.BeginTransfer()
	defer release()
	bind(11, 2011, time.Time{}, time.Second)                     // 从未活动
	bind(12, 2012, now.Add(10*time.Second), time.Second)         // 时间在未来
	bind(13, 2013, now.Add(-100*time.Millisecond), time.Second)  // 尚未超时
	idle := bind(14, 2014, now.Add(-2*time.Second), time.Second) // 应被回收

	reclaimed := session.TakeIdlePublicUDPSessions(now)
	if len(reclaimed) != 1 || reclaimed[0] != idle {
		t.Fatalf("应只回收已空闲会话 14，got %#v", reclaimed)
	}
	if session.PublicUDPSession(14) != nil {
		t.Fatal("已回收会话应从映射中移除")
	}
	if session.PublicUDPSession(10) == nil || session.PublicUDPSession(11) == nil ||
		session.PublicUDPSession(12) == nil || session.PublicUDPSession(13) == nil {
		t.Fatal("不应回收活跃、未活动、未来或未超时的会话")
	}
}

func TestFreezeDrainsRuntimeAndFlags(t *testing.T) {
	session := testRuntimeSession(t, 7, testTCPEntry(10, 2000, 2000), testUDPEntry(11, 2001, 2001))
	tcpListener := fakeListener{addr: fakeAddr("127.0.0.1:2000")}
	udpListener := fakeUDPListener{addr: &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 2001}}
	if _, attached := session.AttachTunnelListeners(7, 10, []net.Listener{tcpListener}, []controlbind.UDPListener{udpListener}); !attached {
		t.Fatal("期望监听器附着成功")
	}

	stream := &Stream{ConfigVersion: 7, Tunnel: protocol.TunnelEntry{TunnelID: 10}, Ready: make(chan error, 1)}
	if !session.AddPublicStream(1, stream, 7) {
		t.Fatal("期望公共流添加成功")
	}
	udpSession := &UDPSession{SessionID: 2, TunnelID: 10, RemotePort: 2000, ClientAddr: protocol.SockAddr{IP: net.ParseIP("198.51.100.1"), Port: 3000}, Listener: udpListener}
	if _, created := session.BindPublicUDPSession(udpSession, 7); !created {
		t.Fatal("期望 UDP 会话绑定成功")
	}

	if !session.HasActiveRuntimeListeners() || !session.CanStartTunnelRuntime() {
		t.Fatal("冻结前应报告活跃监听器且允许启动")
	}
	if ids := session.ActiveRuntimeTunnelIDs(); len(ids) != 1 {
		t.Fatalf("冻结前活跃隧道 ID 不符：%#v", ids)
	}

	tcpListeners, udpListeners, streams, udpSessions := session.FreezeTunnelRuntime()
	if len(tcpListeners) != 1 || len(udpListeners) != 1 || len(streams) != 1 || len(udpSessions) != 1 {
		t.Fatalf("冻结排空数量不符：tcp=%d udp=%d streams=%d udpSessions=%d", len(tcpListeners), len(udpListeners), len(streams), len(udpSessions))
	}
	if !session.Runtime.Frozen || session.Runtime.Listeners.Started || session.Runtime.Generation != 0 {
		t.Fatalf("冻结后运行时标志不符：%#v", session.Runtime)
	}
	if len(session.Runtime.Streams) != 0 || len(session.Runtime.UDP.Sessions) != 0 || len(session.Runtime.UDP.Keys) != 0 {
		t.Fatalf("冻结后运行时映射应清空：streams=%d sessions=%d keys=%d", len(session.Runtime.Streams), len(session.Runtime.UDP.Sessions), len(session.Runtime.UDP.Keys))
	}
	if session.ActiveRuntimeTunnelIDs() != nil {
		t.Fatal("冻结后 ActiveRuntimeTunnelIDs 应返回 nil")
	}
	if session.HasActiveRuntimeListeners() || session.CanStartTunnelRuntime() {
		t.Fatal("冻结后不应报告活跃监听器或允许启动")
	}

	session.AllowTunnelRuntimeStart()
	if !session.CanStartTunnelRuntime() {
		t.Fatal("允许启动后 CanStartTunnelRuntime 应为 true")
	}
	if session.ActiveRuntimeTunnelIDs() != nil {
		t.Fatal("排空后不应残留活跃隧道")
	}
}

func TestHasRuntimeListenersLocked(t *testing.T) {
	session := testRuntimeSession(t, 7)
	if session.HasRuntimeListenersLocked() {
		t.Fatal("空映射应返回 false")
	}
	session.Runtime.Listeners.TCP[1] = []net.Listener{}
	if session.HasRuntimeListenersLocked() {
		t.Fatal("空 TCP 监听器切片应返回 false")
	}
	session.Runtime.Listeners.TCP[1] = []net.Listener{fakeListener{addr: fakeAddr("127.0.0.1:1")}}
	if !session.HasRuntimeListenersLocked() {
		t.Fatal("非空 TCP 监听器应返回 true")
	}
	delete(session.Runtime.Listeners.TCP, 1)
	session.Runtime.Listeners.UDP[2] = []controlbind.UDPListener{}
	if session.HasRuntimeListenersLocked() {
		t.Fatal("空 UDP 监听器切片应返回 false")
	}
	session.Runtime.Listeners.UDP[2] = []controlbind.UDPListener{fakeUDPListener{addr: &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 2}}}
	if !session.HasRuntimeListenersLocked() {
		t.Fatal("非空 UDP 监听器应返回 true")
	}
}

func TestAttachTunnelListenersFallsBackToGroupVersion(t *testing.T) {
	session := NewConcreteSessionState(42, GroupRuntime{}, ConfigSnapshot{}, 1)
	session.Runtime.Generation = 5
	if _, attached := session.AttachTunnelListeners(7, 10, []net.Listener{fakeListener{addr: fakeAddr("127.0.0.1:2000")}}, nil); attached {
		t.Fatal("DesiredGroup 版本为零时回退 Group，但运行时纪元不匹配应拒绝附着")
	}

	session.Runtime.Generation = 0
	if _, attached := session.AttachTunnelListeners(7, 10, []net.Listener{fakeListener{addr: fakeAddr("127.0.0.1:2000")}}, nil); !attached {
		t.Fatal("DesiredGroup 版本为零且运行时纪要为 0 时应附着成功")
	}
	if session.Runtime.Generation != 7 {
		t.Fatalf("附着成功后应记录配置版本，got %d", session.Runtime.Generation)
	}
}

func TestActiveRuntimeTunnelIDsSkipsEmptyListenerSlices(t *testing.T) {
	session := testRuntimeSession(t, 7)
	session.Runtime.Listeners.TCP[1] = []net.Listener{}
	session.Runtime.Listeners.UDP[2] = []controlbind.UDPListener{}
	if ids := session.ActiveRuntimeTunnelIDs(); ids != nil {
		t.Fatalf("空监听器切片不应产生活跃隧道，got %#v", ids)
	}
}

func TestRuntimeAccessors(t *testing.T) {
	session := testRuntimeSession(t, 7, testTCPEntry(10, 2000, 2000))

	if got := session.CurrentGroupID(); got != 7 {
		t.Fatalf("CurrentGroupID 不符：got %d", got)
	}
	if got := session.CurrentGroup(); got.Name != "group-7" {
		t.Fatalf("CurrentGroup 不符：%#v", got)
	}
	group, snapshot := session.CurrentGroupAndSnapshot()
	if group.ID != 7 || snapshot.Version != 7 {
		t.Fatalf("CurrentGroupAndSnapshot 不符：group=%#v snapshot=%#v", group, snapshot)
	}
	if got := session.CurrentSnapshot(); got.Version != 7 {
		t.Fatalf("CurrentSnapshot 不符：%#v", got)
	}
	if got := session.LastAckedConfigVersion(); got != 0 {
		t.Fatalf("未确认配置时 LastAckedConfigVersion 应为 0，got %d", got)
	}
	if session.HasPendingConfig() {
		t.Fatal("初始会话不应存在 pending")
	}
	if requestID, version := session.ConfigAckState(); requestID != 0 || version != 7 {
		t.Fatalf("无 pending 时 ConfigAckState 应返回 Group 版本：got (%d,%d)", requestID, version)
	}
}
