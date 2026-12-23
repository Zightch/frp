package state

import (
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	controlbind "github.com/zightch/frp/frps/internal/control/bind"
	"github.com/zightch/frp/frps/pkg/protocol"
	"github.com/zightch/frp/frps/pkg/tap"
)

type Stream struct {
	ConfigVersion    uint64
	Conn             net.Conn
	Tunnel           protocol.TunnelEntry
	RemotePort       uint16
	ClientAddr       protocol.SockAddr
	OpenedAtMs       uint64
	LastActiveUnixMs atomic.Int64
	BytesToBackend   atomic.Int64
	BytesToClient    atomic.Int64
	Captures         tap.Holder
	CloseOnce        sync.Once
}

type UDPSession struct {
	SessionID        uint32
	Tunnel           protocol.TunnelEntry
	TunnelID         uint32
	RemotePort       uint16
	ClientAddr       protocol.SockAddr
	PublicAddr       *net.UDPAddr
	Listener         controlbind.UDPListener
	OpenedAtMs       uint64
	IdleTimeout      time.Duration
	LastActiveUnixMs atomic.Int64
	ActiveTransfers  atomic.Int32
	OnActivity       func(*UDPSession)
	BytesToBackend   atomic.Int64
	BytesToClient    atomic.Int64
	Captures         tap.Holder
}

func (s *Stream) Touch(now time.Time) {
	if s == nil {
		return
	}
	s.LastActiveUnixMs.Store(now.UTC().UnixMilli())
}

func (s *Stream) Close() {
	if s == nil {
		return
	}
	s.CloseOnce.Do(func() {
		_ = s.Conn.Close()
	})
}

func (s *Stream) ObservedConnection(streamID uint32) ObservedConnection {
	if s == nil {
		return ObservedConnection{}
	}
	return ObservedConnection{
		ConnectionID:   streamID,
		Kind:           ConnectionKindTCP,
		Protocol:       "tcp",
		TunnelID:       s.Tunnel.TunnelID,
		RemotePort:     s.RemotePort,
		ClientAddr:     SockAddrString(s.ClientAddr),
		LocalAddr:      netAddrString(s.Conn),
		OpenedAtMs:     s.OpenedAtMs,
		LastActiveAtMs: NonNegativeUnixMilli(s.LastActiveUnixMs.Load()),
		BytesToBackend: s.BytesToBackend.Load(),
		BytesToClient:  s.BytesToClient.Load(),
	}
}

func (s *UDPSession) Touch(now time.Time) {
	if s == nil {
		return
	}
	s.LastActiveUnixMs.Store(now.UTC().UnixMilli())
	if s.OnActivity != nil {
		s.OnActivity(s)
	}
}

func (s *UDPSession) BeginTransfer() func() {
	release, _ := s.TryBeginTransfer()
	return release
}

// TryBeginTransfer pins the session while a datagram is being processed.
// A negative ActiveTransfers value marks a session selected for eviction.
func (s *UDPSession) TryBeginTransfer() (func(), bool) {
	if s == nil {
		return func() {}, false
	}
	for {
		active := s.ActiveTransfers.Load()
		if active < 0 {
			return func() {}, false
		}
		if s.ActiveTransfers.CompareAndSwap(active, active+1) {
			return func() { s.ActiveTransfers.Add(-1) }, true
		}
	}
}

func (s *UDPSession) TryMarkEvicted() bool {
	return s != nil && s.ActiveTransfers.CompareAndSwap(0, -1)
}

func (s *UDPSession) Key() string {
	if s == nil {
		return ""
	}
	ip := s.ClientAddr.IP
	if ip4 := ip.To4(); ip4 != nil {
		ip = ip4
	} else {
		ip = ip.To16()
	}
	return strconv.FormatUint(uint64(s.TunnelID), 10) +
		"|" + strconv.FormatUint(uint64(s.RemotePort), 10) +
		"|" + ip.String() +
		"|" + strconv.FormatUint(uint64(s.ClientAddr.Port), 10)
}

func (s *UDPSession) ObservedConnection() ObservedConnection {
	if s == nil {
		return ObservedConnection{}
	}
	return ObservedConnection{
		ConnectionID:   s.SessionID,
		Kind:           ConnectionKindUDP,
		Protocol:       "udp",
		TunnelID:       s.TunnelID,
		RemotePort:     s.RemotePort,
		ClientAddr:     SockAddrString(s.ClientAddr),
		LocalAddr:      udpListenerAddrString(s.Listener),
		OpenedAtMs:     s.OpenedAtMs,
		LastActiveAtMs: NonNegativeUnixMilli(s.LastActiveUnixMs.Load()),
		IdleTimeoutMs:  uint32(s.IdleTimeout / time.Millisecond),
		BytesToBackend: s.BytesToBackend.Load(),
		BytesToClient:  s.BytesToClient.Load(),
	}
}

func netAddrString(conn net.Conn) string {
	if conn == nil || conn.LocalAddr() == nil {
		return ""
	}
	return conn.LocalAddr().String()
}

func udpListenerAddrString(listener interface{ LocalAddr() net.Addr }) string {
	if listener == nil || listener.LocalAddr() == nil {
		return ""
	}
	return listener.LocalAddr().String()
}

func SockAddrString(addr protocol.SockAddr) string {
	if addr.IP == nil {
		return ""
	}
	return net.JoinHostPort(addr.IP.String(), strconv.Itoa(int(addr.Port)))
}

func NonNegativeUnixMilli(ms int64) uint64 {
	if ms < 0 {
		return 0
	}
	return uint64(ms)
}
