package diagnostics

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/zightch/frp/frps/internal/control/runtime/state"
	"github.com/zightch/frp/frps/internal/storage"
)

// Groups lists every configured group with its live login state.
func (s *Service) Groups(ctx context.Context) ([]GroupView, error) {
	rows, err := s.store.QueryContext(ctx, `SELECT id, name, enabled FROM proxy_groups ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list proxy groups: %w", err)
	}

	sample := s.runtimeSample()
	groups := make([]GroupView, 0, len(rows.Rows))
	for _, row := range rows.Rows {
		groupID, err := storage.RowInt64(row, "id")
		if err != nil {
			return nil, fmt.Errorf("decode group id: %w", err)
		}
		group := GroupView{
			GroupID: groupID,
			Name:    storage.RowString(row, "name"),
		}
		group.Enabled, _ = rowBool(row, "enabled")

		if session, ok := sample.sessions[groupID]; ok {
			group.Online = true
			group.SessionID = session.SessionID
			group.ConnectedAtMs = session.ConnectedAtMs
			group.RemoteAddr = session.RemoteAddr
			group.EffectiveIP = session.EffectiveIP
			group.TunnelCount = session.TunnelCount
		}
		rate := sample.groups[groupID]
		group.ConnectionCount = rate.count
		group.ToBackendBPS = rate.toBackend
		group.ToClientBPS = rate.toClient
		groups = append(groups, group)
	}
	return groups, nil
}

// Connections returns the tunnel and connection table of one group.
func (s *Service) Connections(ctx context.Context, groupID int64) (GroupConnectionsView, error) {
	if groupID <= 0 {
		return GroupConnectionsView{}, fmt.Errorf("group id must be greater than zero")
	}

	groupRow, err := s.store.QueryOneContext(ctx, `SELECT name FROM proxy_groups WHERE id = ?`, groupID)
	if err != nil {
		return GroupConnectionsView{}, fmt.Errorf("load proxy group: %w", err)
	}
	view := GroupConnectionsView{
		GroupID: groupID,
		Name:    storage.RowString(groupRow, "name"),
	}

	tunnelRows, err := s.store.QueryContext(
		ctx,
		`SELECT id, name, protocol, remote_start, remote_end, local_host, local_start FROM tunnels WHERE group_id = ? ORDER BY id`,
		groupID,
	)
	if err != nil {
		return GroupConnectionsView{}, fmt.Errorf("list group tunnels: %w", err)
	}

	sample := s.runtimeSample()
	_, view.Online = sample.sessions[groupID]
	type targetInfo struct {
		name   string
		target tunnelTarget
	}
	targets := make(map[uint32]targetInfo, len(tunnelRows.Rows))
	for _, row := range tunnelRows.Rows {
		tunnelID, err := rowUint32(row, "id")
		if err != nil {
			return GroupConnectionsView{}, fmt.Errorf("decode tunnel id: %w", err)
		}
		remoteStart, err := rowUint32(row, "remote_start")
		if err != nil {
			return GroupConnectionsView{}, fmt.Errorf("decode tunnel remote_start: %w", err)
		}
		remoteEnd, err := rowUint32(row, "remote_end")
		if err != nil {
			return GroupConnectionsView{}, fmt.Errorf("decode tunnel remote_end: %w", err)
		}
		localStart, err := rowUint32(row, "local_start")
		if err != nil {
			return GroupConnectionsView{}, fmt.Errorf("decode tunnel local_start: %w", err)
		}
		name := storage.RowString(row, "name")
		targets[tunnelID] = targetInfo{name: name, target: tunnelTarget{
			host: storage.RowString(row, "local_host"), localStart: uint16(localStart), remoteStart: uint16(remoteStart),
		}}
		rate := sample.tunnels[tunnelKey{groupID: groupID, tunnelID: tunnelID}]
		view.Tunnels = append(view.Tunnels, TunnelThroughput{
			TunnelID:        tunnelID,
			ConnectionCount: rate.count,
			ToBackendBPS:    rate.toBackend,
			ToClientBPS:     rate.toClient,
			Name:            name,
			Protocol:        storage.RowString(row, "protocol"),
			RemoteStart:     uint16(remoteStart),
			RemoteEnd:       uint16(remoteEnd),
		})
	}

	for key, entry := range sample.connections {
		connection := entry.connection
		if connection.GroupID != groupID {
			continue
		}
		rate := entry.rate
		info, ok := targets[connection.TunnelID]
		target := ""
		if ok {
			target = connectionTargetAddr(info.target, connection.RemotePort)
		}
		view.Connections = append(view.Connections, ConnectionView{
			Key:            key,
			Kind:           connection.Kind,
			ConnectionID:   connection.ConnectionID,
			TunnelID:       connection.TunnelID,
			TunnelName:     info.name,
			TargetAddr:     target,
			ClientAddr:     connection.ClientAddr,
			OpenedAtMs:     connection.OpenedAtMs,
			LastActiveAtMs: connection.LastActiveAtMs,
			ToBackendBPS:   rate.toBackend,
			ToClientBPS:    rate.toClient,
			BytesToBackend: connection.BytesToBackend,
			BytesToClient:  connection.BytesToClient,
		})
	}
	sort.Slice(view.Connections, func(i, j int) bool {
		a, b := view.Connections[i], view.Connections[j]
		if a.TunnelID != b.TunnelID {
			return a.TunnelID < b.TunnelID
		}
		if a.ConnectionID != b.ConnectionID {
			return a.ConnectionID < b.ConnectionID
		}
		return a.Kind < b.Kind
	})

	return view, nil
}

// CloseConnection force-closes one live connection.
func (s *Service) CloseConnection(groupID int64, kind string, connectionID uint32) error {
	if err := validateConnectionKey(groupID, kind, connectionID); err != nil {
		return err
	}
	return s.runtime.CloseConnection(groupID, kind, connectionID)
}

func connectionKey(groupID int64, kind string, connectionID uint32) string {
	return strconv.FormatInt(groupID, 10) + "-" + kind + "-" + strconv.FormatUint(uint64(connectionID), 10)
}

// ParseConnectionKey splits a connection key produced by the diagnostics read
// model. It is the only place that accepts the key format.
func ParseConnectionKey(value string) (groupID int64, kind string, connectionID uint32, err error) {
	parts := strings.Split(value, "-")
	if len(parts) != 3 {
		return 0, "", 0, fmt.Errorf("connection key must be groupId-kind-connectionId")
	}
	groupID, err = strconv.ParseInt(parts[0], 10, 64)
	if err != nil || groupID <= 0 {
		return 0, "", 0, fmt.Errorf("connection key group id is invalid")
	}
	kind = parts[1]
	if err := validateConnectionKind(kind); err != nil {
		return 0, "", 0, err
	}
	parsed, err := strconv.ParseUint(parts[2], 10, 32)
	if err != nil || parsed == 0 {
		return 0, "", 0, fmt.Errorf("connection key connection id is invalid")
	}
	return groupID, kind, uint32(parsed), nil
}

func validateConnectionKey(groupID int64, kind string, connectionID uint32) error {
	if groupID <= 0 {
		return fmt.Errorf("group id must be greater than zero")
	}
	if err := validateConnectionKind(kind); err != nil {
		return err
	}
	if connectionID == 0 {
		return fmt.Errorf("connection id must be greater than zero")
	}
	return nil
}

func validateConnectionKind(kind string) error {
	switch kind {
	case state.ConnectionKindTCP, state.ConnectionKindUDP:
		return nil
	default:
		return fmt.Errorf("unsupported connection kind %q", kind)
	}
}

func rowBool(row storage.Row, key string) (bool, error) {
	value, ok := row[key]
	if !ok || value == nil {
		return false, nil
	}
	switch typed := value.(type) {
	case bool:
		return typed, nil
	case int64:
		return typed != 0, nil
	case int:
		return typed != 0, nil
	case []byte:
		return strings.TrimSpace(string(typed)) != "0" && strings.TrimSpace(string(typed)) != "", nil
	case string:
		trimmed := strings.TrimSpace(typed)
		return trimmed != "0" && trimmed != "", nil
	default:
		return false, fmt.Errorf("unsupported bool value %T", value)
	}
}
