package diagnostics

import (
	"context"
	"fmt"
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
	// The sink is already detached. Bound the final database write independently
	// of the HTTP client so cancellation cannot leave an active record behind.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()

	if _, err := store.ExecContext(
		ctx,
		`
UPDATE capture_records
SET status = ?, file_name = ?, packet_count = ?, byte_count = ?, error = ?, stopped_at = ?
WHERE id = ?
`,
		record.Status,
		record.FileName,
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
		now.UTC().Format(storage.TimestampLayout),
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
	if record.ID, err = storage.RowInt64(row, "id"); err != nil {
		return record, fmt.Errorf("capture id: %w", err)
	}
	if record.GroupID, err = storage.RowInt64(row, "group_id"); err != nil {
		return record, fmt.Errorf("capture group_id: %w", err)
	}
	if record.TunnelID, err = rowUint32(row, "tunnel_id"); err != nil {
		return record, fmt.Errorf("capture tunnel_id: %w", err)
	}
	if record.ConnectionID, err = rowUint32(row, "connection_id"); err != nil {
		return record, fmt.Errorf("capture connection_id: %w", err)
	}
	if record.PacketCount, err = storage.RowInt64(row, "packet_count"); err != nil {
		return record, fmt.Errorf("capture packet_count: %w", err)
	}
	if record.ByteCount, err = storage.RowInt64(row, "byte_count"); err != nil {
		return record, fmt.Errorf("capture byte_count: %w", err)
	}

	record.GroupName = storage.RowString(row, "group_name")
	record.TunnelName = storage.RowString(row, "tunnel_name")
	record.Protocol = storage.RowString(row, "protocol")
	record.ConnectionKind = storage.RowString(row, "connection_kind")
	record.ClientAddr = storage.RowString(row, "client_addr")
	record.Format = storage.RowString(row, "format")
	record.Status = storage.RowString(row, "status")
	record.FileName = storage.RowString(row, "file_name")
	record.Error = storage.RowString(row, "error")
	record.StartedAtMs = rowMillis(row, "started_at")
	record.StoppedAtMs = rowMillis(row, "stopped_at")
	return record, nil
}

func formatTimestamp(ms uint64) string {
	if ms == 0 {
		return ""
	}
	return time.UnixMilli(int64(ms)).UTC().Format(storage.TimestampLayout)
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
	for _, layout := range []string{storage.TimestampLayout, time.RFC3339Nano, "2006-01-02 15:04:05"} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return uint64(parsed.UTC().UnixMilli())
		}
	}
	return 0
}

func rowUint32(row storage.Row, key string) (uint32, error) {
	value, err := storage.RowInt64(row, key)
	if err != nil {
		return 0, err
	}
	if value < 0 || value > 1<<32-1 {
		return 0, fmt.Errorf("value %d is out of uint32 range", value)
	}
	return uint32(value), nil
}
