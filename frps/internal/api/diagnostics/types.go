package diagnostics

import (
	"time"

	"github.com/zightch/frp/frps/internal/diagnostics"
)

type sampleView struct {
	AtMs             uint64  `json:"at_ms"`
	CPUPercent       float64 `json:"cpu_percent"`
	MemoryPercent    float64 `json:"memory_percent"`
	NetworkRxBPS     float64 `json:"network_rx_bps"`
	NetworkTxBPS     float64 `json:"network_tx_bps"`
	FrpsToBackendBPS float64 `json:"frps_to_backend_bps"`
	FrpsToClientBPS  float64 `json:"frps_to_client_bps"`
}

type interfaceView struct {
	Name    string  `json:"name"`
	RxBPS   float64 `json:"rx_bps"`
	TxBPS   float64 `json:"tx_bps"`
	RxBytes int64   `json:"rx_bytes"`
	TxBytes int64   `json:"tx_bytes"`
}

type systemView struct {
	SampledAtMs      uint64          `json:"sampled_at_ms"`
	CPUPercent       float64         `json:"cpu_percent"`
	MemoryUsedBytes  int64           `json:"memory_used_bytes"`
	MemoryTotalBytes int64           `json:"memory_total_bytes"`
	MemoryPercent    float64         `json:"memory_percent"`
	NetworkRxBPS     float64         `json:"network_rx_bps"`
	NetworkTxBPS     float64         `json:"network_tx_bps"`
	FrpsToBackendBPS float64         `json:"frps_to_backend_bps"`
	FrpsToClientBPS  float64         `json:"frps_to_client_bps"`
	Interfaces       []interfaceView `json:"interfaces"`
	History          []sampleView    `json:"history"`
}

type groupView struct {
	GroupID         int64   `json:"group_id"`
	Name            string  `json:"name"`
	Enabled         bool    `json:"enabled"`
	Online          bool    `json:"online"`
	SessionID       uint64  `json:"session_id"`
	ConnectedAtMs   uint64  `json:"connected_at_ms"`
	RemoteAddr      string  `json:"remote_addr"`
	EffectiveIP     string  `json:"effective_ip"`
	TunnelCount     int     `json:"tunnel_count"`
	ConnectionCount int     `json:"connection_count"`
	ToBackendBPS    float64 `json:"to_backend_bps"`
	ToClientBPS     float64 `json:"to_client_bps"`
}

type tunnelView struct {
	TunnelID        uint32  `json:"tunnel_id"`
	Name            string  `json:"name"`
	Protocol        string  `json:"protocol"`
	RemoteStart     uint16  `json:"remote_start"`
	RemoteEnd       uint16  `json:"remote_end"`
	ConnectionCount int     `json:"connection_count"`
	ToBackendBPS    float64 `json:"to_backend_bps"`
	ToClientBPS     float64 `json:"to_client_bps"`
}

type connectionView struct {
	Key            string  `json:"key"`
	Kind           string  `json:"kind"`
	ConnectionID   uint32  `json:"connection_id"`
	TunnelID       uint32  `json:"tunnel_id"`
	TunnelName     string  `json:"tunnel_name"`
	TargetAddr     string  `json:"target_addr"`
	ClientAddr     string  `json:"client_addr"`
	OpenedAtMs     uint64  `json:"opened_at_ms"`
	LastActiveAtMs uint64  `json:"last_active_at_ms"`
	DurationMs     uint64  `json:"duration_ms"`
	ToBackendBPS   float64 `json:"to_backend_bps"`
	ToClientBPS    float64 `json:"to_client_bps"`
	BytesToBackend int64   `json:"bytes_to_backend"`
	BytesToClient  int64   `json:"bytes_to_client"`
}

type groupConnectionsView struct {
	GroupID     int64            `json:"group_id"`
	Name        string           `json:"name"`
	Online      bool             `json:"online"`
	Tunnels     []tunnelView     `json:"tunnels"`
	Connections []connectionView `json:"connections"`
}

type captureView struct {
	ID             int64  `json:"id"`
	GroupID        int64  `json:"group_id"`
	GroupName      string `json:"group_name"`
	TunnelID       uint32 `json:"tunnel_id"`
	TunnelName     string `json:"tunnel_name"`
	Protocol       string `json:"protocol"`
	ConnectionKind string `json:"connection_kind"`
	ConnectionID   uint32 `json:"connection_id"`
	ClientAddr     string `json:"client_addr"`
	Format         string `json:"format"`
	Status         string `json:"status"`
	FileName       string `json:"file_name"`
	PacketCount    int64  `json:"packet_count"`
	ByteCount      int64  `json:"byte_count"`
	Error          string `json:"error"`
	StartedAtMs    uint64 `json:"started_at_ms"`
	StoppedAtMs    uint64 `json:"stopped_at_ms"`
}

func newSystemView(view diagnostics.SystemView) systemView {
	interfaces := make([]interfaceView, 0, len(view.Interfaces))
	for _, item := range view.Interfaces {
		interfaces = append(interfaces, interfaceView{
			Name:    item.Name,
			RxBPS:   item.RxBPS,
			TxBPS:   item.TxBPS,
			RxBytes: item.RxBytes,
			TxBytes: item.TxBytes,
		})
	}
	history := make([]sampleView, 0, len(view.History))
	for _, item := range view.History {
		history = append(history, newSampleView(item))
	}
	return systemView{
		SampledAtMs:      view.SampledAtMs,
		CPUPercent:       view.CPUPercent,
		MemoryUsedBytes:  view.MemoryUsedBytes,
		MemoryTotalBytes: view.MemoryTotalBytes,
		MemoryPercent:    view.MemoryPercent,
		NetworkRxBPS:     view.NetworkRxBPS,
		NetworkTxBPS:     view.NetworkTxBPS,
		FrpsToBackendBPS: view.FrpsToBackendBPS,
		FrpsToClientBPS:  view.FrpsToClientBPS,
		Interfaces:       interfaces,
		History:          history,
	}
}

func newSampleView(item diagnostics.Sample) sampleView {
	return sampleView{
		AtMs:             item.AtMs,
		CPUPercent:       item.CPUPercent,
		MemoryPercent:    item.MemoryPercent,
		NetworkRxBPS:     item.NetworkRxBPS,
		NetworkTxBPS:     item.NetworkTxBPS,
		FrpsToBackendBPS: item.FrpsToBackendBPS,
		FrpsToClientBPS:  item.FrpsToClientBPS,
	}
}

func newGroupView(item diagnostics.GroupView) groupView {
	return groupView{
		GroupID:         item.GroupID,
		Name:            item.Name,
		Enabled:         item.Enabled,
		Online:          item.Online,
		SessionID:       item.SessionID,
		ConnectedAtMs:   item.ConnectedAtMs,
		RemoteAddr:      item.RemoteAddr,
		EffectiveIP:     item.EffectiveIP,
		TunnelCount:     item.TunnelCount,
		ConnectionCount: item.ConnectionCount,
		ToBackendBPS:    item.ToBackendBPS,
		ToClientBPS:     item.ToClientBPS,
	}
}

func newGroupConnectionsView(item diagnostics.GroupConnectionsView) groupConnectionsView {
	tunnels := make([]tunnelView, 0, len(item.Tunnels))
	for _, tunnel := range item.Tunnels {
		tunnels = append(tunnels, tunnelView{
			TunnelID:        tunnel.TunnelID,
			Name:            tunnel.Name,
			Protocol:        tunnel.Protocol,
			RemoteStart:     tunnel.RemoteStart,
			RemoteEnd:       tunnel.RemoteEnd,
			ConnectionCount: tunnel.ConnectionCount,
			ToBackendBPS:    tunnel.ToBackendBPS,
			ToClientBPS:     tunnel.ToClientBPS,
		})
	}

	now := uint64(time.Now().UTC().UnixMilli())
	connections := make([]connectionView, 0, len(item.Connections))
	for _, connection := range item.Connections {
		duration := uint64(0)
		if connection.OpenedAtMs > 0 && now > connection.OpenedAtMs {
			duration = now - connection.OpenedAtMs
		}
		connections = append(connections, connectionView{
			Key:            connection.Key,
			Kind:           connection.Kind,
			ConnectionID:   connection.ConnectionID,
			TunnelID:       connection.TunnelID,
			TunnelName:     connection.TunnelName,
			TargetAddr:     connection.TargetAddr,
			ClientAddr:     connection.ClientAddr,
			OpenedAtMs:     connection.OpenedAtMs,
			LastActiveAtMs: connection.LastActiveAtMs,
			DurationMs:     duration,
			ToBackendBPS:   connection.ToBackendBPS,
			ToClientBPS:    connection.ToClientBPS,
			BytesToBackend: connection.BytesToBackend,
			BytesToClient:  connection.BytesToClient,
		})
	}

	return groupConnectionsView{
		GroupID:     item.GroupID,
		Name:        item.Name,
		Online:      item.Online,
		Tunnels:     tunnels,
		Connections: connections,
	}
}

func newCaptureView(item diagnostics.CaptureRecord) captureView {
	return captureView{
		ID:             item.ID,
		GroupID:        item.GroupID,
		GroupName:      item.GroupName,
		TunnelID:       item.TunnelID,
		TunnelName:     item.TunnelName,
		Protocol:       item.Protocol,
		ConnectionKind: item.ConnectionKind,
		ConnectionID:   item.ConnectionID,
		ClientAddr:     item.ClientAddr,
		Format:         item.Format,
		Status:         item.Status,
		FileName:       item.FileName,
		PacketCount:    item.PacketCount,
		ByteCount:      item.ByteCount,
		Error:          item.Error,
		StartedAtMs:    item.StartedAtMs,
		StoppedAtMs:    item.StoppedAtMs,
	}
}
