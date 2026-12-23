package diagnostics

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"os"
	"strings"
	"time"

	"github.com/zightch/frp/frps/internal/control/runtime/state"
	"github.com/zightch/frp/frps/internal/storage"
	"github.com/zightch/frp/frps/pkg/tap"
)

// StartCapture starts one pcap capture on a live connection.
func (s *Service) StartCapture(ctx context.Context, groupID int64, kind string, connectionID uint32) (CaptureRecord, error) {
	if err := validateConnectionKey(groupID, kind, connectionID); err != nil {
		return CaptureRecord{}, err
	}

	key := connectionKey(groupID, kind, connectionID)
	connection := s.runtimeSample().connections[key].connection
	if connection == nil {
		return CaptureRecord{}, fmt.Errorf("connection is not active")
	}

	clientAddr, err := netip.ParseAddrPort(connection.ClientAddr)
	if err != nil {
		return CaptureRecord{}, fmt.Errorf("connection client address %q is invalid", connection.ClientAddr)
	}
	clientAddr = netip.AddrPortFrom(clientAddr.Addr().Unmap(), clientAddr.Port())

	tunnel, err := s.loadCaptureTunnel(ctx, groupID, connection.TunnelID, kind)
	if err != nil {
		return CaptureRecord{}, err
	}
	serverPort := targetPort(tunnel.localStart, tunnel.remoteStart, connection.RemotePort)
	serverAddr := captureBackendAddr(ctx, clientAddr, tunnel.localHost, serverPort)

	flow := tap.Flow{
		Client:  clientAddr,
		Server:  serverAddr,
		IPProto: tap.IPProtoTCP,
	}
	if kind == state.ConnectionKindUDP {
		flow.IPProto = tap.IPProtoUDP
	}

	return s.captures.Start(ctx, CaptureRecord{
		GroupID:        groupID,
		GroupName:      tunnel.groupName,
		TunnelID:       connection.TunnelID,
		TunnelName:     tunnel.tunnelName,
		Protocol:       tunnel.protocol,
		ConnectionKind: kind,
		ConnectionID:   connectionID,
		ClientAddr:     connection.ClientAddr,
	}, flow, generation(connection))
}

// StopCapture finalizes one active capture.
func (s *Service) StopCapture(ctx context.Context, id int64) (CaptureRecord, error) {
	if id <= 0 {
		return CaptureRecord{}, fmt.Errorf("capture id must be greater than zero")
	}
	return s.captures.Stop(ctx, id)
}

// Captures lists stored capture records with live counters for active tasks.
func (s *Service) Captures(ctx context.Context) ([]CaptureRecord, error) {
	records, err := listCaptureRecords(ctx, s.store)
	if err != nil {
		return nil, err
	}
	for index := range records {
		if live, ok := s.captures.ActiveRecord(records[index].ID); ok {
			records[index].PacketCount = live.PacketCount
			records[index].ByteCount = live.ByteCount
		}
	}
	return records, nil
}

// OpenCapture returns one finished capture together with its file handle.
func (s *Service) OpenCapture(ctx context.Context, id int64) (CaptureRecord, *os.File, error) {
	record, err := getCaptureRecord(ctx, s.store, id)
	if err != nil {
		return CaptureRecord{}, nil, err
	}
	if record.Status == CaptureStatusActive {
		return CaptureRecord{}, nil, fmt.Errorf("capture is still running")
	}
	if record.FileName == "" {
		return CaptureRecord{}, nil, fmt.Errorf("capture has no file")
	}

	file, err := os.Open(s.captures.FilePath(record))
	if err != nil {
		return CaptureRecord{}, nil, fmt.Errorf("open capture file: %w", err)
	}
	return record, file, nil
}

// DeleteCapture stops the capture if needed and removes its record and file.
func (s *Service) DeleteCapture(ctx context.Context, id int64) error {
	if id <= 0 {
		return fmt.Errorf("capture id must be greater than zero")
	}
	return s.captures.Delete(ctx, id)
}

type captureTunnel struct {
	groupName   string
	tunnelName  string
	protocol    string
	localHost   string
	localStart  uint16
	remoteStart uint16
}

func (s *Service) loadCaptureTunnel(ctx context.Context, groupID int64, tunnelID uint32, kind string) (captureTunnel, error) {
	groupRow, err := s.store.QueryOneContext(ctx, `SELECT name FROM proxy_groups WHERE id = ?`, groupID)
	if err != nil {
		return captureTunnel{}, fmt.Errorf("load proxy group: %w", err)
	}
	tunnelRow, err := s.store.QueryOneContext(
		ctx,
		`SELECT name, protocol, local_host, local_start, remote_start FROM tunnels WHERE id = ? AND group_id = ?`,
		int64(tunnelID),
		groupID,
	)
	if err != nil {
		return captureTunnel{}, fmt.Errorf("load tunnel: %w", err)
	}
	localStart, err := rowUint32(tunnelRow, "local_start")
	if err != nil {
		return captureTunnel{}, fmt.Errorf("decode tunnel local_start: %w", err)
	}
	remoteStart, err := rowUint32(tunnelRow, "remote_start")
	if err != nil {
		return captureTunnel{}, fmt.Errorf("decode tunnel remote_start: %w", err)
	}
	protocol := storage.RowString(tunnelRow, "protocol")
	if kind == state.ConnectionKindUDP {
		protocol = "udp"
	}
	return captureTunnel{
		groupName:   storage.RowString(groupRow, "name"),
		tunnelName:  storage.RowString(tunnelRow, "name"),
		protocol:    protocol,
		localHost:   storage.RowString(tunnelRow, "local_host"),
		localStart:  uint16(localStart),
		remoteStart: uint16(remoteStart),
	}, nil
}

// captureBackendAddr resolves the tunnel backend endpoint used as the server
// side of the synthesized pcap flow. The pcap writer requires both endpoints to
// share one address family, so a backend that resolves to another family falls
// back to an unspecified address of the client's family while keeping the port.
func captureBackendAddr(ctx context.Context, client netip.AddrPort, host string, port uint16) netip.AddrPort {
	if port == 0 {
		port = 1
	}
	wildcard := wildcardAddr(client.Addr().Is4())
	host = strings.TrimSpace(host)
	if host == "" {
		return netip.AddrPortFrom(wildcard, port)
	}

	if addr, err := netip.ParseAddr(host); err == nil {
		addr = addr.Unmap()
		if !addr.IsUnspecified() && addr.Is4() == client.Addr().Is4() {
			return netip.AddrPortFrom(addr, port)
		}
		return netip.AddrPortFrom(wildcard, port)
	}

	lookupCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupNetIP(lookupCtx, "ip", host)
	if err != nil {
		return netip.AddrPortFrom(wildcard, port)
	}
	for _, addr := range addrs {
		addr = addr.Unmap()
		if !addr.IsUnspecified() && addr.Is4() == client.Addr().Is4() {
			return netip.AddrPortFrom(addr, port)
		}
	}
	return netip.AddrPortFrom(wildcard, port)
}

func wildcardAddr(is4 bool) netip.Addr {
	if is4 {
		return netip.AddrFrom4([4]byte{})
	}
	return netip.IPv6Unspecified()
}
