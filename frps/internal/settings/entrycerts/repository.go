package entrycerts

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/zightch/frp/frps/internal/storage"
)

const schemaTimestampLayout = "2006-01-02 15:04:05.000000"

func ListUsagesWithConn(ctx context.Context, conn storage.Conn) ([]Usage, error) {
	if conn == nil {
		return nil, fmt.Errorf("usage connection is nil")
	}

	result, err := conn.QueryContext(
		ctx,
		`
SELECT
	id,
	target_type,
	usage_type,
	target_id,
	asset_id,
	enabled,
	created_at,
	updated_at
FROM certificate_asset_usages
ORDER BY target_type, target_id, usage_type, asset_id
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

func ListUsagesByTarget(ctx context.Context, conn storage.Conn, targetType TargetType, targetID int64) ([]Usage, error) {
	if conn == nil {
		return nil, fmt.Errorf("usage connection is nil")
	}

	result, err := conn.QueryContext(
		ctx,
		`
SELECT
	id,
	target_type,
	usage_type,
	target_id,
	asset_id,
	enabled,
	created_at,
	updated_at
FROM certificate_asset_usages
WHERE target_type = ? AND target_id = ?
ORDER BY usage_type, asset_id
`,
		string(targetType),
		targetID,
	)
	if err != nil {
		return nil, fmt.Errorf("list certificate bindings: %w", err)
	}

	items := make([]Usage, 0, len(result.Rows))
	for _, row := range result.Rows {
		item, err := decodeUsageRow(row)
		if err != nil {
			return nil, fmt.Errorf("decode certificate binding: %w", err)
		}
		items = append(items, item)
	}
	return items, nil
}

func ListUsagesByTargetAndType(ctx context.Context, conn storage.Conn, targetType TargetType, targetID int64, usageType UsageType) ([]Usage, error) {
	if conn == nil {
		return nil, fmt.Errorf("usage connection is nil")
	}

	result, err := conn.QueryContext(
		ctx,
		`
SELECT
	id,
	target_type,
	usage_type,
	target_id,
	asset_id,
	enabled,
	created_at,
	updated_at
FROM certificate_asset_usages
WHERE target_type = ? AND target_id = ? AND usage_type = ?
ORDER BY asset_id
`,
		string(targetType),
		targetID,
		string(usageType),
	)
	if err != nil {
		return nil, fmt.Errorf("list certificate bindings by usage: %w", err)
	}

	items := make([]Usage, 0, len(result.Rows))
	for _, row := range result.Rows {
		item, err := decodeUsageRow(row)
		if err != nil {
			return nil, fmt.Errorf("decode certificate binding: %w", err)
		}
		items = append(items, item)
	}
	return items, nil
}

func ListGlobalUsagesByType(ctx context.Context, conn storage.Conn, usageType UsageType) ([]Usage, error) {
	if conn == nil {
		return nil, fmt.Errorf("usage connection is nil")
	}

	result, err := conn.QueryContext(
		ctx,
		`
SELECT
	id,
	target_type,
	usage_type,
	target_id,
	asset_id,
	enabled,
	created_at,
	updated_at
FROM certificate_asset_usages
WHERE target_type = ? AND usage_type = ? AND target_id = ?
ORDER BY id ASC
`,
		string(TargetTypeGlobal),
		string(usageType),
		globalTargetID,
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

func InsertGlobalUsage(ctx context.Context, conn storage.Conn, usageType UsageType, assetID int64, now time.Time) (Usage, error) {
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
	target_type,
	usage_type,
	target_id,
	asset_id,
	enabled,
	created_at,
	updated_at
) VALUES (?, ?, ?, ?, ?, ?, ?)
`,
		string(TargetTypeGlobal),
		string(usageType),
		globalTargetID,
		assetID,
		1,
		nowText,
		nowText,
	)
	if err != nil {
		return Usage{}, fmt.Errorf("insert entry certificate: %w", err)
	}

	return Usage{
		ID:         result.LastInsertID,
		TargetType: TargetTypeGlobal,
		UsageType:  usageType,
		TargetID:   globalTargetID,
		AssetID:    assetID,
		Enabled:    true,
		CreatedAt:  now.UTC(),
		UpdatedAt:  now.UTC(),
	}, nil
}

func DeleteGlobalUsageByAsset(ctx context.Context, conn storage.Conn, usageType UsageType, assetID int64) (bool, error) {
	if conn == nil {
		return false, fmt.Errorf("usage connection is nil")
	}

	result, err := conn.ExecContext(
		ctx,
		`
DELETE FROM certificate_asset_usages
WHERE target_type = ? AND usage_type = ? AND target_id = ? AND asset_id = ?
`,
		string(TargetTypeGlobal),
		string(usageType),
		globalTargetID,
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
		`DELETE FROM certificate_asset_usages WHERE target_type = ? AND usage_type = ? AND target_id = ?`,
		string(TargetTypeGlobal),
		string(usageType),
		globalTargetID,
	); err != nil {
		return fmt.Errorf("delete entry certificate: %w", err)
	}
	return nil
}

func ReplaceTargetUsages(ctx context.Context, conn storage.Conn, targetType TargetType, targetID int64, usageType UsageType, assetIDs []int64, enabled bool, now time.Time) error {
	if conn == nil {
		return fmt.Errorf("usage connection is nil")
	}

	if targetType == "" {
		return fmt.Errorf("target_type is required")
	}
	if targetID < 0 {
		return fmt.Errorf("target_id must be greater than or equal to zero")
	}

	nowText := formatTimestamp(now)
	seen := make(map[int64]struct{}, len(assetIDs))
	filtered := make([]int64, 0, len(assetIDs))
	for _, assetID := range assetIDs {
		if assetID <= 0 {
			return fmt.Errorf("asset_id must be greater than zero")
		}
		if _, ok := seen[assetID]; ok {
			continue
		}
		seen[assetID] = struct{}{}
		filtered = append(filtered, assetID)
	}

	if _, err := conn.ExecContext(
		ctx,
		`
DELETE FROM certificate_asset_usages
WHERE target_type = ? AND target_id = ? AND usage_type = ?
`,
		string(targetType),
		targetID,
		string(usageType),
	); err != nil {
		return fmt.Errorf("delete certificate bindings: %w", err)
	}

	for _, assetID := range filtered {
		if _, err := conn.ExecContext(
			ctx,
			`
INSERT INTO certificate_asset_usages (
	target_type,
	usage_type,
	target_id,
	asset_id,
	enabled,
	created_at,
	updated_at
) VALUES (?, ?, ?, ?, ?, ?, ?)
`,
			string(targetType),
			string(usageType),
			targetID,
			assetID,
			boolToInt(enabled),
			nowText,
			nowText,
		); err != nil {
			return fmt.Errorf("insert certificate binding: %w", err)
		}
	}

	return nil
}

func formatTimestamp(value time.Time) string {
	if value.IsZero() {
		value = time.Now().UTC()
	}
	return value.UTC().Format(schemaTimestampLayout)
}

func decodeUsageRow(row storage.Row) (Usage, error) {
	var item Usage
	var err error

	if item.ID, err = rowInt64(row, "id"); err != nil {
		return Usage{}, fmt.Errorf("id: %w", err)
	}
	item.TargetType = NormalizeTargetType(rowString(row, "target_type"))
	item.UsageType = NormalizeUsageType(rowString(row, "usage_type"))
	if item.TargetID, err = rowInt64(row, "target_id"); err != nil {
		return Usage{}, fmt.Errorf("target_id: %w", err)
	}
	if item.AssetID, err = rowInt64(row, "asset_id"); err != nil {
		return Usage{}, fmt.Errorf("asset_id: %w", err)
	}
	if item.Enabled, err = rowBool(row, "enabled"); err != nil {
		return Usage{}, fmt.Errorf("enabled: %w", err)
	}
	item.CreatedAt = rowTime(row, "created_at")
	item.UpdatedAt = rowTime(row, "updated_at")
	return item, nil
}

func rowString(row storage.Row, key string) string {
	value, ok := rowValue(row, key)
	if !ok || value == nil {
		return ""
	}

	switch typed := value.(type) {
	case string:
		return typed
	case []byte:
		return string(typed)
	case time.Time:
		return typed.UTC().Format(schemaTimestampLayout)
	default:
		return fmt.Sprint(typed)
	}
}

func rowInt64(row storage.Row, key string) (int64, error) {
	value, ok := rowValue(row, key)
	if !ok || value == nil {
		return 0, nil
	}

	switch typed := value.(type) {
	case int:
		return int64(typed), nil
	case int8:
		return int64(typed), nil
	case int16:
		return int64(typed), nil
	case int32:
		return int64(typed), nil
	case int64:
		return typed, nil
	case uint:
		return int64(typed), nil
	case uint8:
		return int64(typed), nil
	case uint16:
		return int64(typed), nil
	case uint32:
		return int64(typed), nil
	case uint64:
		return int64(typed), nil
	case bool:
		if typed {
			return 1, nil
		}
		return 0, nil
	case string:
		return strconv.ParseInt(strings.TrimSpace(typed), 10, 64)
	case []byte:
		return strconv.ParseInt(strings.TrimSpace(string(typed)), 10, 64)
	default:
		return 0, fmt.Errorf("unsupported numeric value %T", value)
	}
}

func rowBool(row storage.Row, key string) (bool, error) {
	value, err := rowInt64(row, key)
	if err == nil {
		return value != 0, nil
	}

	switch strings.ToLower(strings.TrimSpace(rowString(row, key))) {
	case "", "0", "false", "no":
		return false, nil
	case "1", "true", "yes":
		return true, nil
	default:
		return false, err
	}
}

func rowTime(row storage.Row, key string) time.Time {
	value, ok := rowValue(row, key)
	if !ok || value == nil {
		return time.Time{}
	}

	switch typed := value.(type) {
	case time.Time:
		return typed.UTC()
	case string:
		return parseTimestamp(typed)
	case []byte:
		return parseTimestamp(string(typed))
	default:
		return parseTimestamp(fmt.Sprint(typed))
	}
}

func parseTimestamp(value string) time.Time {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}
	}

	for _, layout := range []string{
		schemaTimestampLayout,
		time.RFC3339Nano,
		"2006-01-02 15:04:05",
	} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed.UTC()
		}
	}
	return time.Time{}
}

func rowValue(row storage.Row, key string) (any, bool) {
	if value, ok := row[key]; ok {
		return value, true
	}
	for candidateKey, candidateValue := range row {
		if strings.EqualFold(candidateKey, key) {
			return candidateValue, true
		}
	}
	return nil, false
}

func boolToInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
