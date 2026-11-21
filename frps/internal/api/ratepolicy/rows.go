package ratepolicy

import (
	"time"

	"github.com/zightch/frp/frps/internal/api/httpx"
	"github.com/zightch/frp/frps/internal/storage"
)

func decodeRatePolicyRow(row storage.Row) (RatePolicyView, error) {
	var item RatePolicyView
	var err error

	if item.ID, err = storage.RowInt64(row, "id"); err != nil {
		return RatePolicyView{}, err
	}
	if item.DownlinkBPS, err = storage.RowInt64(row, "downlink_bps"); err != nil {
		return RatePolicyView{}, err
	}
	if item.UplinkBPS, err = storage.RowInt64(row, "uplink_bps"); err != nil {
		return RatePolicyView{}, err
	}
	if item.BindingCount, err = storage.RowInt64(row, "binding_count"); err != nil {
		return RatePolicyView{}, err
	}

	item.Name = storage.RowString(row, "name")
	item.Mode = storage.RowString(row, "mode")
	item.CreatedAt = storage.RowString(row, "created_at")
	item.UpdatedAt = storage.RowString(row, "updated_at")
	return item, nil
}

func decodeRatePolicyBindingRow(row storage.Row) (RatePolicyBindingView, error) {
	var item RatePolicyBindingView
	var err error

	if item.ID, err = storage.RowInt64(row, "id"); err != nil {
		return RatePolicyBindingView{}, err
	}
	if item.RatePolicyID, err = storage.RowInt64(row, "rate_policy_id"); err != nil {
		return RatePolicyBindingView{}, err
	}
	if item.TunnelID, err = storage.RowInt64(row, "tunnel_id"); err != nil {
		return RatePolicyBindingView{}, err
	}
	if item.GroupID, err = storage.RowInt64(row, "group_id"); err != nil {
		return RatePolicyBindingView{}, err
	}
	if item.RemoteStart, err = storage.RowInt64(row, "remote_start"); err != nil {
		return RatePolicyBindingView{}, err
	}
	if item.RemoteEnd, err = storage.RowInt64(row, "remote_end"); err != nil {
		return RatePolicyBindingView{}, err
	}

	item.GroupName = storage.RowString(row, "group_name")
	item.TunnelName = storage.RowString(row, "tunnel_name")
	item.Protocol = storage.RowString(row, "protocol")
	item.RemoteType = storage.RowString(row, "remote_type")
	item.CreatedAt = storage.RowString(row, "created_at")
	item.UpdatedAt = storage.RowString(row, "updated_at")
	return item, nil
}

func schemaTimestamp() string {
	return time.Now().UTC().Format(storage.TimestampLayout)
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
