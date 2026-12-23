package repo

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/zightch/frp/frps/internal/settings/udplimits"
	"github.com/zightch/frp/frps/internal/storage"
	"github.com/zightch/frp/frps/pkg/protocol"
)

func (r *SQLRepository) LoadGroupRuntimeByID(ctx context.Context, groupID int64) (GroupRuntime, error) {
	return r.loadGroupRuntime(
		ctx,
		`
SELECT
	id,
	name,
	client_secret_hash,
	effective_ip,
	enabled,
	updated_at
FROM proxy_groups
WHERE id = ?
`,
		groupID,
	)
}

func (r *SQLRepository) ListGroupRuntimes(ctx context.Context) ([]GroupRuntime, error) {
	if r == nil || r.store == nil {
		return nil, fmt.Errorf("repository store is nil")
	}

	result, err := r.store.QueryContext(
		ctx,
		`
SELECT
	id,
	name,
	client_secret_hash,
	effective_ip,
	enabled,
	updated_at
FROM proxy_groups
ORDER BY id
`,
	)
	if err != nil {
		return nil, fmt.Errorf("list proxy groups: %w", err)
	}

	groups := make([]GroupRuntime, 0, len(result.Rows))
	for _, row := range result.Rows {
		group, err := r.decodeGroupRuntimeRow(ctx, row)
		if err != nil {
			return nil, err
		}
		groups = append(groups, group)
	}
	return groups, nil
}

func (r *SQLRepository) loadGroupRuntime(ctx context.Context, query string, arg any) (GroupRuntime, error) {
	if r == nil || r.store == nil {
		return GroupRuntime{}, fmt.Errorf("repository store is nil")
	}

	row, err := r.store.QueryOneContext(ctx, query, arg)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return GroupRuntime{}, ErrGroupNotFound
		}
		return GroupRuntime{}, fmt.Errorf("load proxy group: %w", err)
	}

	return r.decodeGroupRuntimeRow(ctx, row)
}

func (r *SQLRepository) decodeGroupRuntimeRow(ctx context.Context, row storage.Row) (GroupRuntime, error) {
	group := GroupRuntime{
		Name: strings.TrimSpace(storage.RowString(row, "name")),
	}

	var err error
	if group.ID, err = storage.RowInt64(row, "id"); err != nil {
		return GroupRuntime{}, fmt.Errorf("decode group id: %w", err)
	}
	if group.Enabled, err = storage.RowBool(row, "enabled"); err != nil {
		return GroupRuntime{}, fmt.Errorf("decode group enabled: %w", err)
	}
	group.EffectiveIP = decodeStoredEffectiveIP(storage.RowString(row, "effective_ip"))
	if group.ClientSecretHash, err = decodeHex32(storage.RowString(row, "client_secret_hash")); err != nil {
		return GroupRuntime{}, fmt.Errorf("decode group client secret hash: %w", err)
	}

	groupUpdatedAt := storage.RowTime(row, "updated_at")
	tunnels, latestUpdatedAt, err := r.loadTunnels(ctx, group.ID)
	if err != nil {
		return GroupRuntime{}, err
	}

	generatedAt := latestTime(groupUpdatedAt, latestUpdatedAt)
	if generatedAt.IsZero() {
		generatedAt = time.Now().UTC()
	}

	group.Snapshot = ConfigSnapshot{
		Version:       configVersion(generatedAt),
		GeneratedAtMs: unixMillis(generatedAt),
		Tunnels:       tunnels,
	}
	return group, nil
}

func (r *SQLRepository) loadTunnels(ctx context.Context, groupID int64) ([]protocol.TunnelEntry, time.Time, error) {
	result, err := r.store.QueryContext(
		ctx,
		`
SELECT
	t.id,
	t.name,
	t.protocol,
	ul.max_sessions,
	t.remote_type,
	t.remote_start,
	t.remote_end,
	t.local_host,
	t.local_start,
	t.local_end,
	t.enabled,
	t.updated_at,
	rpb.rate_policy_id AS rate_policy_id,
	rpb.updated_at AS rate_policy_binding_updated_at,
	rp.mode AS rate_policy_mode,
	rp.downlink_bps AS rate_policy_downlink_bps,
	rp.uplink_bps AS rate_policy_uplink_bps,
	rp.updated_at AS rate_policy_updated_at
FROM tunnels t
LEFT JOIN udp_session_limits ul ON ul.id = t.id
LEFT JOIN rate_policy_bindings rpb ON rpb.tunnel_id = t.id
LEFT JOIN rate_policies rp ON rp.id = rpb.rate_policy_id
WHERE t.group_id = ?
ORDER BY t.id
`,
		groupID,
	)
	if err != nil {
		return nil, time.Time{}, fmt.Errorf("load group tunnels: %w", err)
	}

	tunnels := make([]protocol.TunnelEntry, 0, len(result.Rows))
	var latestUpdatedAt time.Time
	for _, row := range result.Rows {
		tunnel, err := r.decodeTunnelRow(row)
		if err != nil {
			return nil, time.Time{}, fmt.Errorf("decode group tunnel: %w", err)
		}
		tunnels = append(tunnels, tunnel)
		tunnelUpdatedAt := storage.RowTime(row, "updated_at")
		latestUpdatedAt = latestTime(latestUpdatedAt, tunnelUpdatedAt)
		latestUpdatedAt = latestTime(latestUpdatedAt, storage.RowTime(row, "rate_policy_binding_updated_at"))
		latestUpdatedAt = latestTime(latestUpdatedAt, storage.RowTime(row, "rate_policy_updated_at"))
	}

	return tunnels, latestUpdatedAt, nil
}

func (r *SQLRepository) decodeTunnelRow(row storage.Row) (protocol.TunnelEntry, error) {
	var tunnel protocol.TunnelEntry

	id, err := storage.RowInt64(row, "id")
	if err != nil {
		return tunnel, fmt.Errorf("id: %w", err)
	}
	if id <= 0 || id > 1<<32-1 {
		return tunnel, fmt.Errorf("id %d is out of wire range", id)
	}

	remoteStart, err := storage.RowInt64(row, "remote_start")
	if err != nil {
		return tunnel, fmt.Errorf("remote_start: %w", err)
	}
	remoteEnd, err := storage.RowInt64(row, "remote_end")
	if err != nil {
		return tunnel, fmt.Errorf("remote_end: %w", err)
	}
	localStart, err := storage.RowInt64(row, "local_start")
	if err != nil {
		return tunnel, fmt.Errorf("local_start: %w", err)
	}
	localEnd, err := storage.RowInt64(row, "local_end")
	if err != nil {
		return tunnel, fmt.Errorf("local_end: %w", err)
	}
	enabled, err := storage.RowBool(row, "enabled")
	if err != nil {
		return tunnel, fmt.Errorf("enabled: %w", err)
	}

	proto, err := decodeTunnelProtocol(storage.RowString(row, "protocol"))
	if err != nil {
		return tunnel, err
	}
	flags, err := decodeTunnelFlags(
		strings.TrimSpace(storage.RowString(row, "remote_type")),
		enabled,
		remoteStart,
		remoteEnd,
		localStart,
		localEnd,
	)
	if err != nil {
		return tunnel, err
	}
	host, err := protocol.ParseHost(storage.RowString(row, "local_host"))
	if err != nil {
		return tunnel, fmt.Errorf("local_host: %w", err)
	}

	ratePolicy, err := decodeTunnelRatePolicyRow(row)
	if err != nil {
		return tunnel, fmt.Errorf("rate policy: %w", err)
	}

	revisionUpdatedAt := latestTime(storage.RowTime(row, "updated_at"), storage.RowTime(row, "rate_policy_binding_updated_at"))
	revisionUpdatedAt = latestTime(revisionUpdatedAt, storage.RowTime(row, "rate_policy_updated_at"))

	tunnel = protocol.TunnelEntry{
		TunnelName:  strings.TrimSpace(storage.RowString(row, "name")),
		TunnelID:    uint32(id),
		Protocol:    proto,
		TunnelFlags: flags,
		RemoteStart: uint16(remoteStart),
		RemoteEnd:   uint16(remoteEnd),
		LocalHost:   host,
		LocalStart:  uint16(localStart),
		LocalEnd:    uint16(localEnd),
		Revision:    configVersion(revisionUpdatedAt),
		RatePolicy:  ratePolicy,
	}

	if proto == protocol.ProtocolUDP {
		if tunnel.MaxUDPSessions, err = udplimits.Tunnel(row); err != nil {
			return tunnel, err
		}
	}
	return tunnel, nil
}

func decodeTunnelRatePolicyRow(row storage.Row) (protocol.TunnelRatePolicy, error) {
	var policy protocol.TunnelRatePolicy

	policyID, err := storage.RowInt64(row, "rate_policy_id")
	if err != nil {
		return policy, fmt.Errorf("rate_policy_id: %w", err)
	}
	if policyID == 0 {
		return policy, nil
	}
	if policyID < 0 || policyID > 1<<32-1 {
		return policy, fmt.Errorf("rate_policy_id %d is out of wire range", policyID)
	}

	mode, err := decodeTunnelRatePolicyMode(storage.RowString(row, "rate_policy_mode"))
	if err != nil {
		return policy, fmt.Errorf("rate_policy_mode: %w", err)
	}
	downlinkBPS, err := storage.RowInt64(row, "rate_policy_downlink_bps")
	if err != nil {
		return policy, fmt.Errorf("rate_policy_downlink_bps: %w", err)
	}
	uplinkBPS, err := storage.RowInt64(row, "rate_policy_uplink_bps")
	if err != nil {
		return policy, fmt.Errorf("rate_policy_uplink_bps: %w", err)
	}
	if downlinkBPS <= 0 || uplinkBPS <= 0 {
		return policy, fmt.Errorf("bound rate policy must have positive downlink and uplink bps")
	}

	policy = protocol.TunnelRatePolicy{
		PolicyID:    uint32(policyID),
		Mode:        mode,
		DownlinkBPS: uint64(downlinkBPS),
		UplinkBPS:   uint64(uplinkBPS),
	}
	return policy, nil
}
