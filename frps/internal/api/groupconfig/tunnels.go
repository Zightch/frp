package groupconfig

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/zightch/frp/frps/internal/api/httpx"
	"github.com/zightch/frp/frps/internal/settings/udplimits"
	"github.com/zightch/frp/frps/internal/storage"
	"github.com/zightch/frp/frps/pkg/protocol"
)

func (s *Service) ListTunnels(ctx context.Context) ([]TunnelView, error) {
	items, err := s.loadTunnelsWithGroupState(ctx, s.store)
	if err != nil {
		return nil, err
	}
	return s.withTunnelStatuses(items), nil
}

func (s *Service) CreateTunnel(ctx context.Context, payload TunnelRequest) (TunnelView, error) {
	normalized, err := normalizeTunnel(payload)
	if err != nil {
		return TunnelView{}, err
	}

	var createdID int64
	err = s.store.WithTxContext(ctx, nil, func(tx *storage.Tx) error {
		if _, err := s.loadProxyGroupByID(ctx, tx, normalized.GroupID); err != nil {
			return err
		}

		now := schemaTimestamp()
		result, err := tx.ExecContext(
			ctx,
			`
INSERT INTO tunnels (
	group_id,
	name,
	protocol,
	remote_type,
	remote_start,
	remote_end,
	local_host,
	local_start,
	local_end,
	enabled,
	created_at,
	updated_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
`,
			normalized.GroupID,
			normalized.Name,
			normalized.Protocol,
			normalized.RemoteType,
			normalized.RemoteStart,
			normalized.RemoteEnd,
			normalized.LocalHost,
			normalized.LocalStart,
			normalized.LocalEnd,
			boolToInt(normalized.Enabled),
			now,
			now,
		)
		if err != nil {
			return wrapUniqueConstraintError(err, "tunnel name already exists in the selected proxy group")
		}

		createdID = result.LastInsertID
		return udplimits.SaveTunnel(ctx, tx, createdID, normalized.Protocol == "udp", payload.MaxUDPSessions)
	})
	if err != nil {
		return TunnelView{}, err
	}

	item, err := s.loadTunnelByIDWithStatus(ctx, createdID)
	if err != nil {
		return TunnelView{}, err
	}

	httpx.RefreshGroups(s.refresher, item.GroupID)
	return item, nil
}

func (s *Service) UpdateTunnel(ctx context.Context, id int64, payload TunnelRequest) (TunnelView, error) {
	normalized, err := normalizeTunnel(payload)
	if err != nil {
		return TunnelView{}, err
	}

	var (
		item        TunnelView
		previousGID int64
	)
	err = s.store.WithTxContext(ctx, nil, func(tx *storage.Tx) error {
		row, err := tx.QueryOneContext(ctx, "SELECT group_id FROM tunnels WHERE id = ?", id)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return &httpx.Error{Status: 404, Message: "tunnel not found"}
			}
			return fmt.Errorf("load tunnel before update: %w", err)
		}
		previousGID, err = storage.RowInt64(row, "group_id")
		if err != nil {
			return fmt.Errorf("decode tunnel group_id: %w", err)
		}

		if _, err := s.loadProxyGroupByID(ctx, tx, normalized.GroupID); err != nil {
			return err
		}
		if err := s.ensureRatePolicyBindingCompatibleWithTunnelUpdate(ctx, tx, id, normalized); err != nil {
			return err
		}

		result, err := tx.ExecContext(
			ctx,
			`
UPDATE tunnels
SET
	group_id = ?,
	name = ?,
	protocol = ?,
	remote_type = ?,
	remote_start = ?,
	remote_end = ?,
	local_host = ?,
	local_start = ?,
	local_end = ?,
	enabled = ?,
	updated_at = ?
WHERE id = ?
`,
			normalized.GroupID,
			normalized.Name,
			normalized.Protocol,
			normalized.RemoteType,
			normalized.RemoteStart,
			normalized.RemoteEnd,
			normalized.LocalHost,
			normalized.LocalStart,
			normalized.LocalEnd,
			boolToInt(normalized.Enabled),
			schemaTimestamp(),
			id,
		)
		if err != nil {
			return wrapUniqueConstraintError(err, "tunnel name already exists in the selected proxy group")
		}
		if result.RowsAffected == 0 {
			return &httpx.Error{Status: 404, Message: "tunnel not found"}
		}
		return udplimits.SaveTunnel(ctx, tx, id, normalized.Protocol == "udp", payload.MaxUDPSessions)
	})
	if err != nil {
		return TunnelView{}, err
	}

	item, err = s.loadTunnelByIDWithStatus(ctx, id)
	if err != nil {
		return TunnelView{}, err
	}

	httpx.RefreshGroups(s.refresher, previousGID, item.GroupID)
	return item, nil
}

func (s *Service) DeleteTunnel(ctx context.Context, id int64) error {
	var groupID int64
	err := s.store.WithTxContext(ctx, nil, func(tx *storage.Tx) error {
		row, err := tx.QueryOneContext(ctx, "SELECT group_id FROM tunnels WHERE id = ?", id)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return &httpx.Error{Status: 404, Message: "tunnel not found"}
			}
			return fmt.Errorf("load tunnel before delete: %w", err)
		}
		groupID, err = storage.RowInt64(row, "group_id")
		if err != nil {
			return fmt.Errorf("decode tunnel group_id: %w", err)
		}

		if s.bindingCleaner == nil {
			return fmt.Errorf("rate policy binding cleaner is unavailable")
		}
		if err := s.bindingCleaner.DeleteBindingsByTunnelIDs(ctx, tx, []int64{id}); err != nil {
			return fmt.Errorf("delete tunnel rate policy bindings: %w", err)
		}

		if err := udplimits.SaveTunnel(ctx, tx, id, false, nil); err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, "DELETE FROM tunnels WHERE id = ?", id)
		if err != nil {
			return fmt.Errorf("delete tunnel: %w", err)
		}
		if result.RowsAffected == 0 {
			return &httpx.Error{Status: 404, Message: "tunnel not found"}
		}
		return nil
	})
	if err != nil {
		return err
	}

	httpx.RefreshGroups(s.refresher, groupID)
	return nil
}

func (s *Service) loadTunnelByIDWithStatus(ctx context.Context, id int64) (TunnelView, error) {
	items, err := s.loadTunnelsWithGroupState(ctx, s.store)
	if err != nil {
		return TunnelView{}, err
	}
	items = s.withTunnelStatuses(items)
	for _, item := range items {
		if item.ID == id {
			return item, nil
		}
	}
	return TunnelView{}, &httpx.Error{Status: 404, Message: "tunnel not found"}
}

func (s *Service) loadTunnelsWithGroupState(ctx context.Context, conn storage.Conn) ([]TunnelView, error) {
	result, err := conn.QueryContext(
		ctx,
		`
SELECT
	t.id,
	t.group_id,
	COALESCE(g.name, '') AS group_name,
	COALESCE(g.effective_ip, '') AS group_effective_ip,
	COALESCE(g.enabled, 0) AS group_enabled,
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
	t.created_at,
	t.updated_at
FROM tunnels AS t
LEFT JOIN udp_session_limits AS ul ON ul.id = t.id
LEFT JOIN proxy_groups AS g ON g.id = t.group_id
ORDER BY t.id
`,
	)
	if err != nil {
		return nil, fmt.Errorf("list tunnels: %w", err)
	}

	items := make([]TunnelView, 0, len(result.Rows))
	for _, row := range result.Rows {
		item, err := decodeTunnelRow(row)
		if err != nil {
			return nil, fmt.Errorf("decode tunnel: %w", err)
		}
		items = append(items, item)
	}
	return items, nil
}

func normalizeTunnel(payload TunnelRequest) (normalizedTunnel, error) {
	item := normalizedTunnel{
		GroupID:     payload.GroupID,
		Name:        strings.TrimSpace(payload.Name),
		Protocol:    strings.ToLower(strings.TrimSpace(payload.Protocol)),
		RemoteType:  strings.ToLower(strings.TrimSpace(payload.RemoteType)),
		RemoteStart: payload.RemoteStart,
		RemoteEnd:   payload.RemoteEnd,
		LocalHost:   strings.TrimSpace(payload.LocalHost),
		LocalStart:  payload.LocalStart,
		LocalEnd:    payload.LocalEnd,
		Enabled:     true,
	}
	if payload.Enabled != nil {
		item.Enabled = *payload.Enabled
	}
	if item.GroupID <= 0 {
		return normalizedTunnel{}, &httpx.Error{Status: 400, Message: "group_id must be greater than zero"}
	}
	if item.Name == "" {
		return normalizedTunnel{}, &httpx.Error{Status: 400, Message: "name is required"}
	}
	switch item.Protocol {
	case "tcp", "udp":
	default:
		return normalizedTunnel{}, &httpx.Error{Status: 400, Message: "protocol must be tcp or udp"}
	}
	if payload.MaxUDPSessions != nil {
		if item.Protocol != "udp" {
			return normalizedTunnel{}, &httpx.Error{Status: 400, Message: "max_udp_sessions only applies to UDP tunnels"}
		}
		if *payload.MaxUDPSessions == 0 {
			return normalizedTunnel{}, &httpx.Error{Status: 400, Message: udplimits.ErrInvalid.Error()}
		}
	}
	switch item.RemoteType {
	case "single", "range":
	default:
		return normalizedTunnel{}, &httpx.Error{Status: 400, Message: "remote_type must be single or range"}
	}
	if _, err := protocol.ParseHost(item.LocalHost); err != nil {
		return normalizedTunnel{}, &httpx.Error{Status: 400, Message: "local_host is invalid"}
	}
	if !protocol.ValidTunnelPort(item.RemoteStart) || !protocol.ValidTunnelPort(item.RemoteEnd) || !protocol.ValidTunnelPort(item.LocalStart) || !protocol.ValidTunnelPort(item.LocalEnd) {
		return normalizedTunnel{}, &httpx.Error{Status: 400, Message: "ports must be between 1 and 65535"}
	}
	if item.RemoteEnd < item.RemoteStart || item.LocalEnd < item.LocalStart {
		return normalizedTunnel{}, &httpx.Error{Status: 400, Message: "port range end must be greater than or equal to start"}
	}
	if item.RemoteType == "single" && (item.RemoteStart != item.RemoteEnd || item.LocalStart != item.LocalEnd) {
		return normalizedTunnel{}, &httpx.Error{Status: 400, Message: "single tunnel must use identical start and end ports"}
	}
	if item.RemoteType == "range" && (item.RemoteEnd-item.RemoteStart) != (item.LocalEnd-item.LocalStart) {
		return normalizedTunnel{}, &httpx.Error{Status: 400, Message: "remote and local port ranges must be aligned"}
	}
	return item, nil
}

func (s *Service) withTunnelStatuses(items []TunnelView) []TunnelView {
	runtimeIssues := map[int64]string(nil)
	if s != nil && s.runtime != nil {
		runtimeIssues = s.runtime.TunnelRuntimeIssues()
	}

	for index := range items {
		item := &items[index]
		switch {
		case !item.GroupEnabled || !item.Enabled:
			item.Status = TunnelStatusDisabled
			item.StatusReason = ""
		case strings.TrimSpace(runtimeIssues[item.ID]) != "":
			item.Status = TunnelStatusAbnormal
			item.StatusReason = strings.TrimSpace(runtimeIssues[item.ID])
		default:
			item.Status = TunnelStatusEnabled
			item.StatusReason = ""
		}
	}

	return items
}

func wrapUniqueConstraintError(err error, message string) error {
	if err == nil {
		return nil
	}
	if httpx.IsUniqueConstraintError(err) {
		return &httpx.Error{Status: 409, Message: message}
	}
	return err
}

func (s *Service) ensureRatePolicyBindingCompatibleWithTunnelUpdate(
	ctx context.Context,
	conn storage.Conn,
	tunnelID int64,
	normalized normalizedTunnel,
) error {
	if strings.TrimSpace(normalized.RemoteType) == "single" {
		return nil
	}

	if s.bindingChecker == nil {
		return fmt.Errorf("rate policy binding checker is unavailable")
	}
	hasBindings, err := s.bindingChecker.HasTunnelBindings(ctx, conn, tunnelID)
	if err != nil {
		return err
	}
	if hasBindings {
		return &httpx.Error{
			Status:  409,
			Message: "tunnel must be unbound from rate policy before changing to range",
		}
	}
	return nil
}
