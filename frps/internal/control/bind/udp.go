package bind

import (
	"context"
	"net"
)

type UDPListener interface {
	Close() error
	LocalAddr() net.Addr
	ReadFromUDP([]byte) (int, *net.UDPAddr, error)
	WriteToUDP([]byte, *net.UDPAddr) (int, error)
}

func (netListenerFactory) ListenUDP(_ context.Context, bind ListenerBind, addr *net.UDPAddr) (UDPListener, error) {
	network := listenerNetwork("udp", bind.Key.IP)
	if bind.Key.IP == "" && addr != nil {
		network = listenerNetwork("udp", addr.IP.String())
	}
	return net.ListenUDP(network, addr)
}

var _ UDPListener = (*net.UDPConn)(nil)
