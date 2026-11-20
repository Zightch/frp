package state

import (
	"io"
	"net"
	"strconv"
	"sync/atomic"
	"time"

	controlsession "github.com/zightch/frp/frps/internal/control/session"
	"github.com/zightch/frp/frps/pkg/protocol"
)

// testTCPEntry 构造一个启用状态的 TCP 隧道快照项。
func testTCPEntry(id uint32, remoteStart, remoteEnd uint16) protocol.TunnelEntry {
	return protocol.TunnelEntry{
		TunnelName:  "tcp-" + strconv.FormatUint(uint64(id), 10),
		TunnelID:    id,
		Protocol:    protocol.ProtocolTCP,
		TunnelFlags: protocol.TunnelFlagEnabled,
		RemoteStart: remoteStart,
		RemoteEnd:   remoteEnd,
		LocalHost:   protocol.Host{Type: protocol.HostTypeIPv4, IP: net.ParseIP("127.0.0.1").To4()},
		LocalStart:  remoteStart,
		LocalEnd:    remoteEnd,
	}
}

// testUDPEntry 构造一个启用状态的 UDP 隧道快照项。
func testUDPEntry(id uint32, remoteStart, remoteEnd uint16) protocol.TunnelEntry {
	entry := testTCPEntry(id, remoteStart, remoteEnd)
	entry.TunnelName = "udp-" + strconv.FormatUint(uint64(id), 10)
	entry.Protocol = protocol.ProtocolUDP
	return entry
}

// testDisabledEntry 构造一个禁用状态的隧道快照项。
func testDisabledEntry(id uint32, port uint16) protocol.TunnelEntry {
	entry := testTCPEntry(id, port, port)
	entry.TunnelFlags = 0
	return entry
}

func testDesiredTunnel(id uint32, proto string, enabled bool, remoteStart, remoteEnd uint16) controlsession.DesiredTunnelRuntime {
	return controlsession.DesiredTunnelRuntime{
		TunnelID:    id,
		TunnelName:  proto + "-" + strconv.FormatUint(uint64(id), 10),
		Protocol:    proto,
		Enabled:     enabled,
		RemoteStart: remoteStart,
		RemoteEnd:   remoteEnd,
		LocalHost:   protocol.Host{Type: protocol.HostTypeIPv4, IP: net.ParseIP("127.0.0.1").To4()},
		LocalStart:  remoteStart,
		LocalEnd:    remoteEnd,
	}
}

func testDesiredRuntime(version, generatedAtMs uint64, effectiveIP string, tunnels ...controlsession.DesiredTunnelRuntime) controlsession.DesiredRuntimeSnapshot {
	return controlsession.DesiredRuntimeSnapshot{
		Version:       version,
		GeneratedAtMs: generatedAtMs,
		EffectiveIP:   effectiveIP,
		Tunnels:       tunnels,
	}
}

func testGroup(id int64, effectiveIP string, snapshot ConfigSnapshot) GroupRuntime {
	return GroupRuntime{
		ID:          id,
		Name:        "group-" + strconv.FormatInt(id, 10),
		Enabled:     true,
		EffectiveIP: effectiveIP,
		Snapshot:    snapshot,
	}
}

// recordingConn 是 Observation 相关测试使用的 net.Conn 替身。
type recordingConn struct {
	local      net.Addr
	remote     net.Addr
	connID     string
	closeCount int32
}

func (c *recordingConn) Read([]byte) (int, error)         { return 0, io.EOF }
func (c *recordingConn) Write(p []byte) (int, error)      { return len(p), nil }
func (c *recordingConn) Close() error                     { atomic.AddInt32(&c.closeCount, 1); return nil }
func (c *recordingConn) LocalAddr() net.Addr              { return c.local }
func (c *recordingConn) RemoteAddr() net.Addr             { return c.remote }
func (c *recordingConn) SetDeadline(time.Time) error      { return nil }
func (c *recordingConn) SetReadDeadline(time.Time) error  { return nil }
func (c *recordingConn) SetWriteDeadline(time.Time) error { return nil }
func (c *recordingConn) TransportConnID() string          { return c.connID }
