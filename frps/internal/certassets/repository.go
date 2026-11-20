package certassets

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/zightch/frp/frps/internal/storage"
)

type Repository interface {
	ListAssets(ctx context.Context) ([]Asset, error)
}

type SQLRepository struct {
	store *storage.SQL
}

func NewRepository(store *storage.SQL) *SQLRepository {
	return &SQLRepository{store: store}
}

func (r *SQLRepository) ListAssets(ctx context.Context) ([]Asset, error) {
	if r == nil || r.store == nil {
		return nil, fmt.Errorf("repository store is nil")
	}

	return ListAssetsWithConn(ctx, r.store)
}

func ListAssetsWithConn(ctx context.Context, conn storage.Conn) ([]Asset, error) {
	if conn == nil {
		return nil, fmt.Errorf("asset connection is nil")
	}

	result, err := conn.QueryContext(
		ctx,
		buildAssetSelectQuery("ORDER BY a.id"),
	)
	if err != nil {
		return nil, fmt.Errorf("list certificate assets: %w", err)
	}

	assets := make([]Asset, 0, len(result.Rows))
	for _, row := range result.Rows {
		asset, err := decodeAssetRow(row)
		if err != nil {
			return nil, fmt.Errorf("decode certificate asset: %w", err)
		}
		assets = append(assets, asset)
	}
	return assets, nil
}

func LoadAssetByID(ctx context.Context, conn storage.Conn, id int64) (Asset, error) {
	if conn == nil {
		return Asset{}, fmt.Errorf("asset connection is nil")
	}

	row, err := conn.QueryOneContext(ctx, buildAssetSelectQuery("WHERE a.id = ?"), id)
	if err != nil {
		if err == sql.ErrNoRows {
			return Asset{}, err
		}
		return Asset{}, fmt.Errorf("load certificate asset: %w", err)
	}

	asset, err := decodeAssetRow(row)
	if err != nil {
		return Asset{}, fmt.Errorf("decode certificate asset: %w", err)
	}
	return asset, nil
}

func ListAssetsByCRTHash(ctx context.Context, conn storage.Conn, crtHash string) ([]Asset, error) {
	if conn == nil {
		return nil, fmt.Errorf("asset connection is nil")
	}

	crtHash = strings.ToLower(strings.TrimSpace(crtHash))
	if crtHash == "" {
		return nil, nil
	}

	result, err := conn.QueryContext(
		ctx,
		buildAssetSelectQuery("WHERE a.crt_hash = ? ORDER BY a.id"),
		crtHash,
	)
	if err != nil {
		return nil, fmt.Errorf("list certificate assets by crt_hash: %w", err)
	}

	assets := make([]Asset, 0, len(result.Rows))
	for _, row := range result.Rows {
		asset, err := decodeAssetRow(row)
		if err != nil {
			return nil, fmt.Errorf("decode certificate asset: %w", err)
		}
		assets = append(assets, asset)
	}
	return assets, nil
}

func InsertAsset(ctx context.Context, conn storage.Conn, asset Asset) (int64, error) {
	if conn == nil {
		return 0, fmt.Errorf("asset connection is nil")
	}

	result, err := conn.ExecContext(
		ctx,
		`
INSERT INTO certificate_assets (
	name,
	remark,
	source,
	asset_type,
	format_type,
	crt,
	crt_hash,
	`+"`key`"+`,
	created_at,
	updated_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
`,
		asset.Name,
		asset.Remark,
		string(asset.Source),
		string(asset.AssetType),
		string(asset.FormatType),
		asset.CRT,
		asset.CRTHash,
		asset.Key,
		formatTimestamp(asset.CreatedAt),
		formatTimestamp(asset.UpdatedAt),
	)
	if err != nil {
		return 0, fmt.Errorf("insert certificate asset: %w", err)
	}
	return result.LastInsertID, nil
}

func UpdateAssetMetadata(ctx context.Context, conn storage.Conn, id int64, name string, remark string, updatedAt time.Time) error {
	if conn == nil {
		return fmt.Errorf("asset connection is nil")
	}

	result, err := conn.ExecContext(
		ctx,
		`
UPDATE certificate_assets
SET name = ?, remark = ?, updated_at = ?
WHERE id = ?
`,
		name,
		remark,
		formatTimestamp(updatedAt),
		id,
	)
	if err != nil {
		return fmt.Errorf("update certificate asset metadata: %w", err)
	}
	if result.RowsAffected == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func DeleteAssetsByID(ctx context.Context, conn storage.Conn, ids []int64) error {
	if conn == nil {
		return fmt.Errorf("asset connection is nil")
	}
	if len(ids) == 0 {
		return nil
	}

	placeholders := make([]string, 0, len(ids))
	args := make([]any, 0, len(ids))
	for _, id := range ids {
		placeholders = append(placeholders, "?")
		args = append(args, id)
	}

	if _, err := conn.ExecContext(
		ctx,
		fmt.Sprintf(
			"DELETE FROM certificate_asset_relations WHERE child_asset_id IN (%s) OR parent_asset_id IN (%s)",
			strings.Join(placeholders, ", "),
			strings.Join(placeholders, ", "),
		),
		append(args, args...)...,
	); err != nil {
		return fmt.Errorf("delete certificate asset relations: %w", err)
	}

	if _, err := conn.ExecContext(
		ctx,
		fmt.Sprintf("DELETE FROM certificate_assets WHERE id IN (%s)", strings.Join(placeholders, ", ")),
		args...,
	); err != nil {
		return fmt.Errorf("delete certificate assets: %w", err)
	}
	return nil
}

func buildAssetSelectQuery(suffix string) string {
	suffix = strings.TrimSpace(suffix)
	if suffix != "" {
		suffix = "\n" + suffix
	}
	return `
SELECT
	a.id,
	a.name,
	a.remark,
	a.source,
	a.asset_type,
	a.format_type,
	a.crt,
	a.crt_hash,
	a.` + "`key`" + `,
	r.parent_asset_id AS issuer_asset_id,
	a.created_at,
	a.updated_at
FROM certificate_assets a
LEFT JOIN certificate_asset_relations r
	ON r.child_asset_id = a.id
	AND r.relation_type = '` + string(RelationTypeIssuedBy) + `'` + suffix
}

func nullableInt64(value *int64) any {
	if value == nil {
		return nil
	}
	return *value
}

func InsertRelation(ctx context.Context, conn storage.Conn, relation Relation) (int64, error) {
	if conn == nil {
		return 0, fmt.Errorf("relation connection is nil")
	}

	result, err := conn.ExecContext(
		ctx,
		`
INSERT INTO certificate_asset_relations (
	child_asset_id,
	parent_asset_id,
	relation_type,
	created_at,
	updated_at
) VALUES (?, ?, ?, ?, ?)
`,
		relation.ChildAssetID,
		relation.ParentAssetID,
		string(relation.RelationType),
		formatTimestamp(relation.CreatedAt),
		formatTimestamp(relation.UpdatedAt),
	)
	if err != nil {
		return 0, fmt.Errorf("insert certificate asset relation: %w", err)
	}
	return result.LastInsertID, nil
}

func formatTimestamp(value time.Time) string {
	if value.IsZero() {
		value = time.Now().UTC()
	}
	return value.UTC().Format(storage.TimestampLayout)
}

func decodeAssetRow(row storage.Row) (Asset, error) {
	var asset Asset

	id, err := storage.RowInt64(row, "id")
	if err != nil {
		return Asset{}, fmt.Errorf("id: %w", err)
	}

	asset.ID = id
	asset.Name = strings.TrimSpace(storage.RowString(row, "name"))
	asset.Remark = storage.RowString(row, "remark")
	asset.Source = Source(strings.ToLower(strings.TrimSpace(storage.RowString(row, "source"))))
	asset.AssetType = AssetType(strings.ToLower(strings.TrimSpace(storage.RowString(row, "asset_type"))))
	asset.FormatType = FormatType(strings.ToLower(strings.TrimSpace(storage.RowString(row, "format_type"))))
	asset.CRT = storage.RowString(row, "crt")
	asset.CRTHash = strings.ToLower(strings.TrimSpace(storage.RowString(row, "crt_hash")))
	asset.Key = storage.RowString(row, "key")
	asset.CreatedAt = rowTime(row, "created_at")
	asset.UpdatedAt = rowTime(row, "updated_at")

	issuerAssetID, err := rowNullableInt64(row, "issuer_asset_id")
	if err != nil {
		return Asset{}, fmt.Errorf("issuer_asset_id: %w", err)
	}
	asset.IssuerAssetID = issuerAssetID

	return asset, nil
}

func rowNullableInt64(row storage.Row, key string) (*int64, error) {
	value, ok := storage.RowValue(row, key)
	if !ok || value == nil {
		return nil, nil
	}

	switch typed := value.(type) {
	case string:
		if strings.TrimSpace(typed) == "" {
			return nil, nil
		}
	case []byte:
		if strings.TrimSpace(string(typed)) == "" {
			return nil, nil
		}
	}

	number, err := storage.RowInt64(row, key)
	if err != nil {
		return nil, err
	}
	return &number, nil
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
