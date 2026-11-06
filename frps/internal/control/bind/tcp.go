package bind

import (
	"context"
	"net"
	"strconv"
)

type ListenKey struct {
	Protocol string
	IP       string
	Port     uint16
}

type BindKind string

const (
	BindKindRuntimeStart BindKind = "runtime_start"
)

type ListenerBind struct {
	GroupID       int64
	TunnelID      uint32
	ConfigVersion uint64
	Kind          BindKind
	Key           ListenKey
}

type ListenerFactory interface {
	ListenTCP(ctx context.Context, bind ListenerBind) (net.Listener, error)
	ResolveUDP(ctx context.Context, bind ListenerBind) (*net.UDPAddr, error)
	ListenUDP(ctx context.Context, bind ListenerBind, addr *net.UDPAddr) (UDPListener, error)
}

type netListenerFactory struct{}

func NewNetListenerFactory() ListenerFactory {
	return netListenerFactory{}
}

func (netListenerFactory) ListenTCP(_ context.Context, bind ListenerBind) (net.Listener, error) {
	addr := net.JoinHostPort(bind.Key.IP, strconv.Itoa(int(bind.Key.Port)))
	return net.Listen(listenerNetwork("tcp", bind.Key.IP), addr)
}

func (netListenerFactory) ResolveUDP(_ context.Context, bind ListenerBind) (*net.UDPAddr, error) {
	addr := net.JoinHostPort(bind.Key.IP, strconv.Itoa(int(bind.Key.Port)))
	return net.ResolveUDPAddr(listenerNetwork("udp", bind.Key.IP), addr)
}

// listenerNetwork selects an explicit address-family network. In particular,
// tcp6/udp6 make the IPv6 wildcard socket IPv6-only, so it can coexist with
// the separate tcp4/udp4 wildcard socket used by an "any" binding.
func listenerNetwork(protocol, ip string) string {
	parsed := net.ParseIP(ip)
	if parsed == nil {
		return protocol
	}
	if parsed.To4() != nil {
		return protocol + "4"
	}
	if parsed.To16() != nil {
		return protocol + "6"
	}
	return protocol
}
