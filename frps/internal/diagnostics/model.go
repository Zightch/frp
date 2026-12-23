package diagnostics

import (
	"net"
	"strconv"
)

// Sample is one point in the two minute history shown by the system tab.
type Sample struct {
	AtMs             uint64
	CPUPercent       float64
	MemoryPercent    float64
	NetworkRxBPS     float64
	NetworkTxBPS     float64
	FrpsToBackendBPS float64
	FrpsToClientBPS  float64
}

// InterfaceRate is one network interface with its current throughput.
type InterfaceRate struct {
	Name    string
	RxBPS   float64
	TxBPS   float64
	RxBytes int64
	TxBytes int64
}

// SystemView is the whole system status payload: current values, per-interface
// throughput and the history ring.
type SystemView struct {
	SampledAtMs      uint64
	CPUPercent       float64
	MemoryUsedBytes  int64
	MemoryTotalBytes int64
	MemoryPercent    float64
	NetworkRxBPS     float64
	NetworkTxBPS     float64
	FrpsToBackendBPS float64
	FrpsToClientBPS  float64
	Interfaces       []InterfaceRate
	History          []Sample
}

// GroupView is one proxy group with its live login state and bandwidth.
type GroupView struct {
	GroupID         int64
	Name            string
	Enabled         bool
	Online          bool
	SessionID       uint64
	ConnectedAtMs   uint64
	RemoteAddr      string
	EffectiveIP     string
	TunnelCount     int
	ConnectionCount int
	ToBackendBPS    float64
	ToClientBPS     float64
}

// TunnelThroughput aggregates the live connections of one tunnel.
type TunnelThroughput struct {
	TunnelID        uint32
	Name            string
	Protocol        string
	RemoteStart     uint16
	RemoteEnd       uint16
	ConnectionCount int
	ToBackendBPS    float64
	ToClientBPS     float64
}

// ConnectionView is one live proxied connection.
type ConnectionView struct {
	Key            string
	Kind           string
	ConnectionID   uint32
	TunnelID       uint32
	TunnelName     string
	TargetAddr     string
	ClientAddr     string
	OpenedAtMs     uint64
	LastActiveAtMs uint64
	ToBackendBPS   float64
	ToClientBPS    float64
	BytesToBackend int64
	BytesToClient  int64
}

// tunnelTarget is the local dial target of one tunnel. Range tunnels map the
// public port offset onto the local port range.
type tunnelTarget struct {
	host        string
	localStart  uint16
	remoteStart uint16
}

func connectionTargetAddr(target tunnelTarget, remotePort uint16) string {
	port := targetPort(target.localStart, target.remoteStart, remotePort)
	return net.JoinHostPort(target.host, strconv.Itoa(int(port)))
}

// GroupConnectionsView is the connection tab payload for one group.
type GroupConnectionsView struct {
	GroupID     int64
	Name        string
	Online      bool
	Tunnels     []TunnelThroughput
	Connections []ConnectionView
}

// CaptureRecord is one stored capture task. Files live under the capture
// directory and are removed together with the record.
type CaptureRecord struct {
	ID             int64
	GroupID        int64
	GroupName      string
	TunnelID       uint32
	TunnelName     string
	Protocol       string
	ConnectionKind string
	ConnectionID   uint32
	ClientAddr     string
	Format         string
	Status         string
	FileName       string
	PacketCount    int64
	ByteCount      int64
	Error          string
	StartedAtMs    uint64
	StoppedAtMs    uint64
}

func targetPort(localStart, remoteStart, remotePort uint16) uint16 {
	if remotePort < remoteStart {
		return localStart
	}
	port := uint32(localStart) + uint32(remotePort-remoteStart)
	if port > 65535 {
		return localStart
	}
	return uint16(port)
}
