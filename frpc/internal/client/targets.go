package client

import (
	"fmt"
	"net"
	"strconv"

	"github.com/zightch/frp/frps/pkg/protocol"
)

// localTarget 一次查出快照中的 tunnel 并解析出本地 TCP 目标地址。
func (s *sessionState) localTarget(open protocol.StreamOpen) (protocol.TunnelEntry, string, error) {
	return s.localTunnelTarget(open.TunnelID, open.RemotePort, protocol.ProtocolTCP)
}

// localUDPTarget 一次查出快照中的 tunnel 并解析出本地 UDP 目标地址。
func (s *sessionState) localUDPTarget(open protocol.UDPOpen) (protocol.TunnelEntry, string, error) {
	return s.localTunnelTarget(open.TunnelID, open.RemotePort, protocol.ProtocolUDP)
}

func (s *sessionState) localTunnelTarget(tunnelID uint32, remotePort uint16, wantProtocol uint8) (protocol.TunnelEntry, string, error) {
	tunnel, ok := s.tunnelByID(tunnelID)
	if !ok {
		return protocol.TunnelEntry{}, "", fmt.Errorf("tunnel %d not found", tunnelID)
	}
	if tunnel.Protocol != wantProtocol {
		return protocol.TunnelEntry{}, "", fmt.Errorf("tunnel %d is not %s", tunnelID, protocolName(wantProtocol))
	}
	if tunnel.TunnelFlags&protocol.TunnelFlagEnabled == 0 {
		return protocol.TunnelEntry{}, "", fmt.Errorf("tunnel %d is disabled", tunnelID)
	}

	localPort, err := localPortForRemote(tunnel, remotePort)
	if err != nil {
		return tunnel, "", err
	}

	// local_host 的合法性由 config.push 校验负责；这里只负责组装目标地址。
	host := tunnel.LocalHost.String()
	return tunnel, net.JoinHostPort(host, strconv.Itoa(int(localPort))), nil
}

func localPortForRemote(tunnel protocol.TunnelEntry, remotePort uint16) (uint16, error) {
	if remotePort < tunnel.RemoteStart || remotePort > tunnel.RemoteEnd {
		return 0, fmt.Errorf("remote port %d is outside tunnel %d", remotePort, tunnel.TunnelID)
	}

	offset := int(remotePort - tunnel.RemoteStart)
	localPort := int(tunnel.LocalStart) + offset
	if localPort > int(tunnel.LocalEnd) {
		return 0, fmt.Errorf("local port mapping is out of range for tunnel %d", tunnel.TunnelID)
	}

	return uint16(localPort), nil
}

func (s *sessionState) tunnelByID(tunnelID uint32) (protocol.TunnelEntry, bool) {
	s.snapshotMu.RLock()
	defer s.snapshotMu.RUnlock()

	for _, tunnel := range s.snapshot.Tunnels {
		if tunnel.TunnelID == tunnelID {
			return tunnel, true
		}
	}
	return protocol.TunnelEntry{}, false
}

func protocolName(value uint8) string {
	switch value {
	case protocol.ProtocolTCP:
		return "tcp"
	case protocol.ProtocolUDP:
		return "udp"
	default:
		return fmt.Sprintf("protocol(%d)", value)
	}
}
