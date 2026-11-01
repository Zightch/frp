package timeouts

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/zightch/frp/frps/internal/storage"
)

const timestampLayout = "2006-01-02 15:04:05.000000"

var ErrHistoryNotFound = errors.New("timeout settings history version not found")

const selectTimeoutSettingsSQL = `
SELECT
	control_read_ms,
	control_write_ms,
	control_challenge_ttl_ms,
	heartbeat_interval_ms,
	tcp_work_acquire_wait_ms,
	udp_idle_ms,
	udp_idle_sweep_ms,
	runtime_scan_poll_ms,
	network_snapshot_poll_ms,
	cert_validate_interval_ms,
	management_reload_ms,
	shutdown_ms,
	http_read_header_ms,
	auth_fail_delay_min_ms,
	auth_fail_delay_max_ms,
	updated_at
FROM timeout_settings
WHERE id = 1
`

const updateTimeoutSettingsSQL = `
UPDATE timeout_settings
SET
	control_read_ms = ?,
	control_write_ms = ?,
	control_challenge_ttl_ms = ?,
	heartbeat_interval_ms = ?,
	tcp_work_acquire_wait_ms = ?,
	udp_idle_ms = ?,
	udp_idle_sweep_ms = ?,
	runtime_scan_poll_ms = ?,
	network_snapshot_poll_ms = ?,
	cert_validate_interval_ms = ?,
	management_reload_ms = ?,
	shutdown_ms = ?,
	http_read_header_ms = ?,
	auth_fail_delay_min_ms = ?,
	auth_fail_delay_max_ms = ?,
	updated_at = ?
WHERE id = 1
`

const insertTimeoutSettingsSQL = `
INSERT INTO timeout_settings (
	id,
	control_read_ms,
	control_write_ms,
	control_challenge_ttl_ms,
	heartbeat_interval_ms,
	tcp_work_acquire_wait_ms,
	udp_idle_ms,
	udp_idle_sweep_ms,
	runtime_scan_poll_ms,
	network_snapshot_poll_ms,
	cert_validate_interval_ms,
	management_reload_ms,
	shutdown_ms,
	http_read_header_ms,
	auth_fail_delay_min_ms,
	auth_fail_delay_max_ms,
	updated_at
) VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
`

type HistoryEntry struct {
	Version   int64
	Before    Values
	CreatedAt time.Time
}

type repository struct {
	store *storage.SQL
}

func newRepository(store *storage.SQL) *repository {
	return &repository{store: store}
}

func (r *repository) load(ctx context.Context) (Values, time.Time, bool, error) {
	if r == nil || r.store == nil {
		return Values{}, time.Time{}, false, fmt.Errorf("timeout settings store is nil")
	}

	row, err := r.store.QueryOneContext(ctx, selectTimeoutSettingsSQL)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Defaults(), time.Time{}, false, nil
		}
		return Values{}, time.Time{}, false, fmt.Errorf("load timeout settings: %w", err)
	}

	values, err := decodeValuesRow(row)
	if err != nil {
		return Values{}, time.Time{}, false, err
	}
	return values, rowTime(row, "updated_at"), true, nil
}

func (r *repository) save(ctx context.Context, before, after Values, now time.Time) (HistoryEntry, error) {
	if r == nil || r.store == nil {
		return HistoryEntry{}, fmt.Errorf("timeout settings store is nil")
	}

	beforeJSON, err := json.Marshal(before.ToView())
	if err != nil {
		return HistoryEntry{}, fmt.Errorf("encode timeout settings history: %w", err)
	}

	entry := HistoryEntry{
		Before:    before,
		CreatedAt: now.UTC(),
	}
	err = r.store.WithTxContext(ctx, nil, func(tx *storage.Tx) error {
		maxVersion, err := loadMaxHistoryVersion(ctx, tx)
		if err != nil {
			return err
		}

		version := now.UTC().UnixMilli()
		if version <= maxVersion {
			version = maxVersion + 1
		}
		entry.Version = version

		createdAt := formatTimestamp(now)
		if _, err := tx.ExecContext(
			ctx,
			`INSERT INTO timeout_settings_history (version, before_json, created_at) VALUES (?, ?, ?)`,
			version,
			string(beforeJSON),
			createdAt,
		); err != nil {
			return fmt.Errorf("insert timeout settings history: %w", err)
		}

		args := valuesArgs(after, createdAt)
		result, err := tx.ExecContext(ctx, updateTimeoutSettingsSQL, args...)
		if err != nil {
			return fmt.Errorf("update timeout settings: %w", err)
		}
		if result.RowsAffected == 0 {
			if _, err := tx.ExecContext(ctx, insertTimeoutSettingsSQL, args...); err != nil {
				return fmt.Errorf("insert timeout settings: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return HistoryEntry{}, err
	}
	return entry, nil
}

func (r *repository) history(ctx context.Context) ([]HistoryEntry, error) {
	if r == nil || r.store == nil {
		return nil, fmt.Errorf("timeout settings store is nil")
	}

	result, err := r.store.QueryContext(
		ctx,
		`SELECT version, before_json, created_at FROM timeout_settings_history ORDER BY version DESC`,
	)
	if err != nil {
		return nil, fmt.Errorf("list timeout settings history: %w", err)
	}

	entries := make([]HistoryEntry, 0, len(result.Rows))
	for _, row := range result.Rows {
		entry, err := decodeHistoryRow(row)
		if err != nil {
			return nil, err
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

func (r *repository) historyByVersion(ctx context.Context, version int64) (HistoryEntry, error) {
	if r == nil || r.store == nil {
		return HistoryEntry{}, fmt.Errorf("timeout settings store is nil")
	}

	row, err := r.store.QueryOneContext(
		ctx,
		`SELECT version, before_json, created_at FROM timeout_settings_history WHERE version = ?`,
		version,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return HistoryEntry{}, ErrHistoryNotFound
		}
		return HistoryEntry{}, fmt.Errorf("load timeout settings history: %w", err)
	}
	return decodeHistoryRow(row)
}

func loadMaxHistoryVersion(ctx context.Context, tx *storage.Tx) (int64, error) {
	row, err := tx.QueryOneContext(
		ctx,
		`SELECT COALESCE(MAX(version), 0) AS max_version FROM timeout_settings_history`,
	)
	if err != nil {
		return 0, fmt.Errorf("load max timeout settings history version: %w", err)
	}
	return rowInt64(row, "max_version")
}

func valuesArgs(values Values, updatedAt string) []any {
	return []any{
		values.ControlRead.Milliseconds(),
		values.ControlWrite.Milliseconds(),
		values.ControlChallengeTTL.Milliseconds(),
		values.HeartbeatInterval.Milliseconds(),
		values.TCPWorkAcquireWait.Milliseconds(),
		values.UDPIdle.Milliseconds(),
		values.UDPIdleSweep.Milliseconds(),
		values.RuntimeScanPoll.Milliseconds(),
		values.NetworkSnapshotPoll.Milliseconds(),
		values.CertValidatePoll.Milliseconds(),
		values.ManagementReload.Milliseconds(),
		values.Shutdown.Milliseconds(),
		values.HTTPReadHeader.Milliseconds(),
		values.AuthFailDelayMin.Milliseconds(),
		values.AuthFailDelayMax.Milliseconds(),
		updatedAt,
	}
}

func decodeValuesRow(row storage.Row) (Values, error) {
	var view View
	fields := []struct {
		name string
		dest *int64
	}{
		{name: "control_read_ms", dest: &view.ControlReadMS},
		{name: "control_write_ms", dest: &view.ControlWriteMS},
		{name: "control_challenge_ttl_ms", dest: &view.ControlChallengeTTLMS},
		{name: "heartbeat_interval_ms", dest: &view.HeartbeatIntervalMS},
		{name: "tcp_work_acquire_wait_ms", dest: &view.TCPWorkAcquireWaitMS},
		{name: "udp_idle_ms", dest: &view.UDPIdleMS},
		{name: "udp_idle_sweep_ms", dest: &view.UDPIdleSweepMS},
		{name: "runtime_scan_poll_ms", dest: &view.RuntimeScanPollMS},
		{name: "network_snapshot_poll_ms", dest: &view.NetworkSnapshotPollMS},
		{name: "cert_validate_interval_ms", dest: &view.CertValidatePollMS},
		{name: "management_reload_ms", dest: &view.ManagementReloadMS},
		{name: "shutdown_ms", dest: &view.ShutdownMS},
		{name: "http_read_header_ms", dest: &view.HTTPReadHeaderMS},
		{name: "auth_fail_delay_min_ms", dest: &view.AuthFailDelayMinMS},
		{name: "auth_fail_delay_max_ms", dest: &view.AuthFailDelayMaxMS},
	}
	for _, field := range fields {
		value, err := rowInt64(row, field.name)
		if err != nil {
			return Values{}, fmt.Errorf("decode timeout settings %s: %w", field.name, err)
		}
		*field.dest = value
	}
	return view.Values(), nil
}

func decodeHistoryRow(row storage.Row) (HistoryEntry, error) {
	version, err := rowInt64(row, "version")
	if err != nil {
		return HistoryEntry{}, fmt.Errorf("decode timeout settings history version: %w", err)
	}

	var view View
	if err := json.Unmarshal([]byte(rowString(row, "before_json")), &view); err != nil {
		return HistoryEntry{}, fmt.Errorf("decode timeout settings history values: %w", err)
	}
	values := view.Values()
	if err := values.Validate(); err != nil {
		return HistoryEntry{}, fmt.Errorf("validate timeout settings history values: %w", err)
	}

	return HistoryEntry{
		Version:   version,
		Before:    values,
		CreatedAt: rowTime(row, "created_at"),
	}, nil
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
		return typed.UTC().Format(timestampLayout)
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

func formatTimestamp(value time.Time) string {
	return value.UTC().Format(timestampLayout)
}

func parseTimestamp(value string) time.Time {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}
	}

	for _, layout := range []string{
		timestampLayout,
		time.RFC3339Nano,
		"2006-01-02 15:04:05",
	} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed.UTC()
		}
	}
	return time.Time{}
}
