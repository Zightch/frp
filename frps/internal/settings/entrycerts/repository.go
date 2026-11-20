package entrycerts

import (
	"context"
	"fmt"
	"time"

	"github.com/zightch/frp/frps/internal/storage"
)

func ListUsages(ctx context.Context, conn storage.Conn) ([]Usage, error) {
	if conn == nil {
		return nil, fmt.Errorf("usage connection is nil")
	}

	result, err := conn.QueryContext(
		ctx,
		`
SELECT
	id,
	usage_type,
	asset_id,
	created_at,
	updated_at
FROM certificate_asset_usages
ORDER BY usage_type, asset_id
`,
	)
	if err != nil {
		return nil, fmt.Errorf("list entry certificates: %w", err)
	}

	items := make([]Usage, 0, len(result.Rows))
	for _, row := range result.Rows {
		item, err := decodeUsageRow(row)
		if err != nil {
			return nil, fmt.Errorf("decode entry certificate: %w", err)
		}
		items = append(items, item)
	}
	return items, nil
}

func ListUsagesByType(ctx context.Context, conn storage.Conn, usageType UsageType) ([]Usage, error) {
	if conn == nil {
		return nil, fmt.Errorf("usage connection is nil")
	}

	result, err := conn.QueryContext(
		ctx,
		`
SELECT
	id,
	usage_type,
	asset_id,
	created_at,
	updated_at
FROM certificate_asset_usages
WHERE usage_type = ?
ORDER BY id ASC
`,
		string(usageType),
	)
	if err != nil {
		return nil, fmt.Errorf("list entry certificates: %w", err)
	}

	items := make([]Usage, 0, len(result.Rows))
	for _, row := range result.Rows {
		item, err := decodeUsageRow(row)
		if err != nil {
			return nil, fmt.Errorf("decode entry certificate: %w", err)
		}
		items = append(items, item)
	}
	return items, nil
}

func InsertUsage(ctx context.Context, conn storage.Conn, usageType UsageType, assetID int64, now time.Time) (Usage, error) {
	if conn == nil {
		return Usage{}, fmt.Errorf("usage connection is nil")
	}
	if assetID <= 0 {
		return Usage{}, fmt.Errorf("asset_id must be greater than zero")
	}

	nowText := formatTimestamp(now)
	result, err := conn.ExecContext(
		ctx,
		`
INSERT INTO certificate_asset_usages (
	usage_type,
	asset_id,
	created_at,
	updated_at
) VALUES (?, ?, ?, ?)
`,
		string(usageType),
		assetID,
		nowText,
		nowText,
	)
	if err != nil {
		return Usage{}, fmt.Errorf("insert entry certificate: %w", err)
	}

	return Usage{
		ID:        result.LastInsertID,
		UsageType: usageType,
		AssetID:   assetID,
		CreatedAt: now.UTC(),
		UpdatedAt: now.UTC(),
	}, nil
}

func DeleteUsageByAsset(ctx context.Context, conn storage.Conn, usageType UsageType, assetID int64) (bool, error) {
	if conn == nil {
		return false, fmt.Errorf("usage connection is nil")
	}

	result, err := conn.ExecContext(
		ctx,
		`
DELETE FROM certificate_asset_usages
WHERE usage_type = ? AND asset_id = ?
`,
		string(usageType),
		assetID,
	)
	if err != nil {
		return false, fmt.Errorf("delete entry certificate: %w", err)
	}
	return result.RowsAffected > 0, nil
}

func DeleteUsageByType(ctx context.Context, conn storage.Conn, usageType UsageType) error {
	if conn == nil {
		return fmt.Errorf("usage connection is nil")
	}

	if _, err := conn.ExecContext(
		ctx,
		`DELETE FROM certificate_asset_usages WHERE usage_type = ?`,
		string(usageType),
	); err != nil {
		return fmt.Errorf("delete entry certificate: %w", err)
	}
	return nil
}

func formatTimestamp(value time.Time) string {
	if value.IsZero() {
		value = time.Now().UTC()
	}
	return value.UTC().Format(storage.TimestampLayout)
}

func decodeUsageRow(row storage.Row) (Usage, error) {
	var item Usage
	var err error

	if item.ID, err = storage.RowInt64(row, "id"); err != nil {
		return Usage{}, fmt.Errorf("id: %w", err)
	}
	item.UsageType = NormalizeUsageType(storage.RowString(row, "usage_type"))
	if item.AssetID, err = storage.RowInt64(row, "asset_id"); err != nil {
		return Usage{}, fmt.Errorf("asset_id: %w", err)
	}
	item.CreatedAt = rowTime(row, "created_at")
	item.UpdatedAt = rowTime(row, "updated_at")
	return item, nil
}

func rowTime(row storage.Row, key string) time.Time {
	value, ok := storage.RowValue(row, key)
	if !ok || value == nil {
		return time.Time{}
	}

	switch typed := value.(type) {
	case time.Time:
		return typed.UTC()
	case string:
		return storage.ParseTimestamp(typed)
	case []byte:
		return storage.ParseTimestamp(string(typed))
	default:
		return storage.ParseTimestamp(fmt.Sprint(typed))
	}
}
