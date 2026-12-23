package protocol

import (
	"net"
	"slices"
	"strings"
)

type AuthBegin struct {
	ClientID       [16]byte
	ClientVersion  string
	Hostname       string
	OS             uint8
	Arch           uint8
	CapabilityBits uint32
}

type TransportClientHello struct {
	ClientID       [16]byte
	CapabilityBits uint32
}

type TCPWorkHello struct {
	SessionID uint64
}

type TCPWorkRegister struct {
	WorkSecret [32]byte
}

type TCPWorkReady struct{}

type AuthChallenge struct {
	Salt        [16]byte
	ExpiresInMs uint32
	Token       []byte
}

type AuthFinish struct {
	Token []byte
	Proof [64]byte
}

type ServerHello struct {
	HeartbeatIntervalMs uint32
	SessionID           uint64
	CapabilityBits      uint32
	ServerVersion       string
	TCPWorkPoolSize     uint16
	TCPWorkSecret       [32]byte
}

type ConfigPush struct {
	ConfigVersion uint64
	GeneratedAtMs uint64
	Tunnels       []TunnelEntry
}

type TunnelRatePolicy struct {
	PolicyID    uint32
	Mode        uint8
	DownlinkBPS uint64
	UplinkBPS   uint64
}

type TunnelEntry struct {
	TunnelName     string
	TunnelID       uint32
	Protocol       uint8
	TunnelFlags    uint8
	RemoteStart    uint16
	RemoteEnd      uint16
	LocalHost      Host
	LocalStart     uint16
	LocalEnd       uint16
	Revision       uint64
	RatePolicy     TunnelRatePolicy
	MaxUDPSessions uint32 // frps only, omitted from config.push
}

type ConfigAck struct {
	ConfigVersion uint64
	AppliedAtMs   uint64
	Status        uint8
	ErrorCode     uint16
	Message       string
}

type HeartbeatPing struct {
	ClientUnixMs           uint64
	ActiveStreams          uint32
	ActiveUDPSessions      uint32
	LastAckedConfigVersion uint64
}

type HeartbeatPong struct {
	ClientUnixMs uint64
	ServerUnixMs uint64
}

type StreamOpen struct {
	TunnelID   uint32
	RemotePort uint16
	ClientAddr SockAddr
	OpenedAtMs uint64
}

type StreamOpened struct {
	Status    uint8
	ErrorCode uint16
	Message   string
}

type StreamClose struct {
	Reason uint16
}

type UDPOpen struct {
	TunnelID      uint32
	RemotePort    uint16
	ClientAddr    SockAddr
	IdleTimeoutMs uint32
}

type UDPClose struct {
	ReasonCode uint16
	Initiator  uint8
	Message    string
}

type ErrorBody struct {
	ErrorCode uint16
	Retryable bool
	Message   string
}

type SockAddr struct {
	IP   net.IP
	Port uint16
}

type Host struct {
	Type uint8
	IP   net.IP
	Name string
}

func (h Host) Clone() Host {
	h.IP = slices.Clone(h.IP)
	return h
}

func (h Host) Equal(other Host) bool {
	if h.Type != other.Type || h.Name != other.Name {
		return false
	}
	switch h.Type {
	case HostTypeIPv4, HostTypeIPv6:
		return h.IP.Equal(other.IP)
	default:
		return true
	}
}

func ParseHost(value string) (Host, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return Host{}, NewError(ErrorCodeProtocolBadBody, "host is required")
	}

	if ip := net.ParseIP(value); ip != nil {
		if ip4 := ip.To4(); ip4 != nil {
			return Host{Type: HostTypeIPv4, IP: append(net.IP(nil), ip4...)}, nil
		}
		ip16 := ip.To16()
		if ip16 == nil {
			return Host{}, NewError(ErrorCodeProtocolBadBody, "invalid IP host %q", value)
		}
		return Host{Type: HostTypeIPv6, IP: append(net.IP(nil), ip16...)}, nil
	}

	return Host{Type: HostTypeDNS, Name: value}, nil
}

func (h Host) String() string {
	switch h.Type {
	case HostTypeIPv4, HostTypeIPv6:
		return h.IP.String()
	case HostTypeDNS:
		return h.Name
	default:
		return ""
	}
}
