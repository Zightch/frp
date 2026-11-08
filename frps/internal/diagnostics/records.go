package diagnostics

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/zightch/frp/frps/internal/storage"
)

const (
	CaptureStatusActive      = "active"
	CaptureStatusStopped     = "stopped"
	CaptureStatusInterrupted = "interrupted"
	CaptureStatusFailed      = "failed"

	captureFormatPcap = "pcap"
	schemaTimestamp   = "2006-01-02 15:04:05.000000"
)

func insertCaptureRecord(ctx context.Context, store *storage.SQL, record CaptureRecord) (int64, error) {
	result, err := store.ExecContext(
		ctx,
		`
INSERT INTO capture_records (
	group_id, group_name, tunnel_id, tunnel_name, protocol, connection_kind, connection_id,
	client_addr, format, status, file_name, packet_count, byte_count, error, started_at, stopped_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
`,
		record.GroupID,
		record.GroupName,
		int64(record.TunnelID),
		record.TunnelName,
		record.Protocol,
		record.ConnectionKind,
		int64(record.ConnectionID),
		record.ClientAddr,
		record.Format,
		record.Status,
		record.FileName,
		record.PacketCount,
		record.ByteCount,
		record.Error,
		formatTimestamp(record.StartedAtMs),
		nullableTimestamp(record.StoppedAtMs),
	)
	if err != nil {
		return 0, fmt.Errorf("insert capture record: %w", err)
	}
	return result.LastInsertID, nil
}

func updateCaptureFileName(ctx context.Context, store *storage.SQL, id int64, fileName string) error {
	if _, err := store.ExecContext(
		ctx,
		`UPDATE capture_records SET file_name = ? WHERE id = ?`,
		fileName,
		id,
	); err != nil {
		return fmt.Errorf("update capture file name: %w", err)
	}
	return nil
}

func updateCaptureResult(ctx context.Context, store *storage.SQL, record CaptureRecord) error {
	if _, err := store.ExecContext(
		ctx,
		`
UPDATE capture_records
SET status = ?, packet_count = ?, byte_count = ?, error = ?, stopped_at = ?
WHERE id = ?
`,
		record.Status,
		record.PacketCount,
		record.ByteCount,
		record.Error,
		formatTimestamp(record.StoppedAtMs),
		record.ID,
	); err != nil {
		return fmt.Errorf("update capture record: %w", err)
	}
	return nil
}

func markInterruptedCaptures(ctx context.Context, store *storage.SQL, now time.Time) error {
	if _, err := store.ExecContext(
		ctx,
		`
UPDATE capture_records
SET status = ?, error = ?, stopped_at = ?
WHERE status = ?
`,
		CaptureStatusInterrupted,
		"frps restarted before the capture stopped",
		now.UTC().Format(schemaTimestamp),
		CaptureStatusActive,
	); err != nil {
		return fmt.Errorf("mark interrupted captures: %w", err)
	}
	return nil
}

func listCaptureRecords(ctx context.Context, store *storage.SQL) ([]CaptureRecord, error) {
	result, err := store.QueryContext(
		ctx,
		`
SELECT
	id, group_id, group_name, tunnel_id, tunnel_name, protocol, connection_kind, connection_id,
	client_addr, format, status, file_name, packet_count, byte_count, error, started_at, stopped_at
FROM capture_records
ORDER BY id DESC
`,
	)
	if err != nil {
		return nil, fmt.Errorf("list capture records: %w", err)
	}

	records := make([]CaptureRecord, 0, len(result.Rows))
	for _, row := range result.Rows {
		record, err := decodeCaptureRecord(row)
		if err != nil {
			return nil, err
		}
		records = append(records, record)
	}
	return records, nil
}

func getCaptureRecord(ctx context.Context, store *storage.SQL, id int64) (CaptureRecord, error) {
	row, err := store.QueryOneContext(
		ctx,
		`
SELECT
	id, group_id, group_name, tunnel_id, tunnel_name, protocol, connection_kind, connection_id,
	client_addr, format, status, file_name, packet_count, byte_count, error, started_at, stopped_at
FROM capture_records
WHERE id = ?
`,
		id,
	)
	if err != nil {
		return CaptureRecord{}, fmt.Errorf("load capture record: %w", err)
	}
	return decodeCaptureRecord(row)
}

func deleteCaptureRecord(ctx context.Context, store *storage.SQL, id int64) error {
	if _, err := store.ExecContext(ctx, `DELETE FROM capture_records WHERE id = ?`, id); err != nil {
		return fmt.Errorf("delete capture record: %w", err)
	}
	return nil
}

func decodeCaptureRecord(row storage.Row) (CaptureRecord, error) {
	var record CaptureRecord
	var err error
	if record.ID, err = rowInt64(row, "id"); err != nil {
		return record, fmt.Errorf("capture id: %w", err)
	}
	if record.GroupID, err = rowInt64(row, "group_id"); err != nil {
		return record, fmt.Errorf("capture group_id: %w", err)
	}
	if record.TunnelID, err = rowUint32(row, "tunnel_id"); err != nil {
		return record, fmt.Errorf("capture tunnel_id: %w", err)
	}
	if record.ConnectionID, err = rowUint32(row, "connection_id"); err != nil {
		return record, fmt.Errorf("capture connection_id: %w", err)
	}
	if record.PacketCount, err = rowInt64(row, "packet_count"); err != nil {
		return record, fmt.Errorf("capture packet_count: %w", err)
	}
	if record.ByteCount, err = rowInt64(row, "byte_count"); err != nil {
		return record, fmt.Errorf("capture byte_count: %w", err)
	}

	record.GroupName = rowString(row, "group_name")
	record.TunnelName = rowString(row, "tunnel_name")
	record.Protocol = rowString(row, "protocol")
	record.ConnectionKind = rowString(row, "connection_kind")
	record.ClientAddr = rowString(row, "client_addr")
	record.Format = rowString(row, "format")
	record.Status = rowString(row, "status")
	record.FileName = rowString(row, "file_name")
	record.Error = rowString(row, "error")
	record.StartedAtMs = rowMillis(row, "started_at")
	record.StoppedAtMs = rowMillis(row, "stopped_at")
	return record, nil
}

func formatTimestamp(ms uint64) string {
	if ms == 0 {
		return ""
	}
	return time.UnixMilli(int64(ms)).UTC().Format(schemaTimestamp)
}

func nullableTimestamp(ms uint64) any {
	if ms == 0 {
		return nil
	}
	return formatTimestamp(ms)
}

func rowMillis(row storage.Row, key string) uint64 {
	value, ok := row[key]
	if !ok || value == nil {
		return 0
	}
	switch typed := value.(type) {
	case time.Time:
		if typed.IsZero() {
			return 0
		}
		return uint64(typed.UTC().UnixMilli())
	case string:
		return parseMillis(typed)
	case []byte:
		return parseMillis(string(typed))
	default:
		return parseMillis(fmt.Sprint(typed))
	}
}

func parseMillis(value string) uint64 {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	for _, layout := range []string{schemaTimestamp, time.RFC3339Nano, "2006-01-02 15:04:05"} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return uint64(parsed.UTC().UnixMilli())
		}
	}
	return 0
}

func rowString(row storage.Row, key string) string {
	value, ok := row[key]
	if !ok || value == nil {
		return ""
	}
	switch typed := value.(type) {
	case string:
		return typed
	case []byte:
		return string(typed)
	case time.Time:
		return typed.UTC().Format(schemaTimestamp)
	default:
		return fmt.Sprint(typed)
	}
}

func rowInt64(row storage.Row, key string) (int64, error) {
	value, ok := row[key]
	if !ok || value == nil {
		return 0, nil
	}
	switch typed := value.(type) {
	case int:
		return int64(typed), nil
	case int32:
		return int64(typed), nil
	case int64:
		return typed, nil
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

func rowUint32(row storage.Row, key string) (uint32, error) {
	value, err := rowInt64(row, key)
	if err != nil {
		return 0, err
	}
	if value < 0 || value > 1<<32-1 {
		return 0, fmt.Errorf("value %d is out of uint32 range", value)
	}
	return uint32(value), nil
}
