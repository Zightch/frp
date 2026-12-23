package groupconfig

import (
	"fmt"
	"time"

	"github.com/zightch/frp/frps/internal/settings/udplimits"
	"github.com/zightch/frp/frps/internal/storage"
	"github.com/zightch/frp/frps/internal/system"
)

func decodeProxyGroupRow(row storage.Row) (ProxyGroupView, error) {
	var item ProxyGroupView
	var err error

	if item.ID, err = storage.RowInt64(row, "id"); err != nil {
		return item, fmt.Errorf("id: %w", err)
	}
	if item.Enabled, err = storage.RowBool(row, "enabled"); err != nil {
		return item, fmt.Errorf("enabled: %w", err)
	}
	if item.EffectiveIP, err = system.NormalizeListenIP(storage.RowString(row, "effective_ip")); err != nil {
		return item, fmt.Errorf("effective_ip: %w", err)
	}
	item.Name = storage.RowString(row, "name")
	item.ClientID = storage.RowString(row, "client_id")
	item.CreatedAt = storage.RowTimeString(row, "created_at")
	item.UpdatedAt = storage.RowTimeString(row, "updated_at")
	return item, nil
}

func decodeTunnelRow(row storage.Row) (TunnelView, error) {
	var item TunnelView
	var err error

	if item.ID, err = storage.RowInt64(row, "id"); err != nil {
		return item, fmt.Errorf("id: %w", err)
	}
	if item.GroupID, err = storage.RowInt64(row, "group_id"); err != nil {
		return item, fmt.Errorf("group_id: %w", err)
	}
	if item.RemoteStart, err = storage.RowInt64(row, "remote_start"); err != nil {
		return item, fmt.Errorf("remote_start: %w", err)
	}
	if item.RemoteEnd, err = storage.RowInt64(row, "remote_end"); err != nil {
		return item, fmt.Errorf("remote_end: %w", err)
	}
	if item.LocalStart, err = storage.RowInt64(row, "local_start"); err != nil {
		return item, fmt.Errorf("local_start: %w", err)
	}
	if item.LocalEnd, err = storage.RowInt64(row, "local_end"); err != nil {
		return item, fmt.Errorf("local_end: %w", err)
	}
	if item.Enabled, err = storage.RowBool(row, "enabled"); err != nil {
		return item, fmt.Errorf("enabled: %w", err)
	}
	if item.GroupEnabled, err = storage.RowBool(row, "group_enabled"); err != nil {
		return item, fmt.Errorf("group_enabled: %w", err)
	}

	item.GroupName = storage.RowString(row, "group_name")
	item.GroupEffectiveIP = storage.RowString(row, "group_effective_ip")
	item.Name = storage.RowString(row, "name")
	item.Protocol = storage.RowString(row, "protocol")
	if item.Protocol == "udp" {
		if item.MaxUDPSessions, err = udplimits.Tunnel(row); err != nil {
			return item, err
		}
	}
	item.RemoteType = storage.RowString(row, "remote_type")
	item.LocalHost = storage.RowString(row, "local_host")
	item.CreatedAt = storage.RowTimeString(row, "created_at")
	item.UpdatedAt = storage.RowTimeString(row, "updated_at")
	return item, nil
}

func schemaTimestamp() string {
	return time.Now().UTC().Format(storage.TimestampLayout)
}

func boolToInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
