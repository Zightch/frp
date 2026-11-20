package timeouts

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/zightch/frp/frps/internal/storage"
)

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
	return storage.RowInt64(row, "max_version")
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
		value, err := storage.RowInt64(row, field.name)
		if err != nil {
			return Values{}, fmt.Errorf("decode timeout settings %s: %w", field.name, err)
		}
		*field.dest = value
	}
	return view.Values(), nil
}

func decodeHistoryRow(row storage.Row) (HistoryEntry, error) {
	version, err := storage.RowInt64(row, "version")
	if err != nil {
		return HistoryEntry{}, fmt.Errorf("decode timeout settings history version: %w", err)
	}

	var view View
	if err := json.Unmarshal([]byte(storage.RowString(row, "before_json")), &view); err != nil {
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

func formatTimestamp(value time.Time) string {
	return value.UTC().Format(storage.TimestampLayout)
}
