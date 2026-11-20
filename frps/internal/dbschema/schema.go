package dbschema

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/zightch/frp/frps/internal/storage"
)

type schemaDefinition struct {
	tables []tableSpec
}

type tableSpec struct {
	name          string
	columns       []columnSpec
	indexes       []indexSpec
	uniqueIndexes []indexSpec
}

type columnSpec struct {
	name          string
	columnType    string
	nullable      bool
	primaryKey    bool
	autoIncrement bool
	// defaultValue 是直接写入 DDL 的默认值字面量（例如 1、0、''）；空字符串表示没有默认值。
	defaultValue string
}

type indexSpec struct {
	// name 为空时表示 SQLite 表定义内的匿名 UNIQUE 约束，索引名由 SQLite 自动生成。
	// MySQL 的索引必须显式命名。
	name    string
	columns []string
}

// unnamedIndex 构造 SQLite 内联 UNIQUE 约束，保持与历史表结构一致。
func unnamedIndex(columns ...string) indexSpec {
	return indexSpec{columns: columns}
}

// namedIndex 构造带显式名称的索引。
func namedIndex(name string, columns ...string) indexSpec {
	return indexSpec{name: name, columns: columns}
}

type tableState struct {
	columns       map[string]columnState
	indexes       [][]string
	uniqueIndexes [][]string
}

type columnState struct {
	columnType    string
	nullable      bool
	primaryKey    bool
	autoIncrement bool
}

var schemaDefinitions = map[string]schemaDefinition{
	"sqlite": {
		tables: []tableSpec{
			{
				name: "proxy_groups",
				columns: []columnSpec{
					{name: "id", columnType: "integer", nullable: false, primaryKey: true},
					{name: "name", columnType: "text", nullable: false},
					{name: "client_id", columnType: "text", nullable: false},
					{name: "client_secret_hash", columnType: "text", nullable: false},
					{name: "effective_ip", columnType: "text", nullable: false},
					{name: "enabled", columnType: "integer", nullable: false, defaultValue: "1"},
					{name: "created_at", columnType: "text", nullable: false},
					{name: "updated_at", columnType: "text", nullable: false},
				},
				uniqueIndexes: []indexSpec{
					unnamedIndex("name"),
					unnamedIndex("client_id"),
				},
			},
			{
				name: "tunnels",
				columns: []columnSpec{
					{name: "id", columnType: "integer", nullable: false, primaryKey: true},
					{name: "group_id", columnType: "integer", nullable: false},
					{name: "name", columnType: "text", nullable: false},
					{name: "protocol", columnType: "text", nullable: false},
					{name: "remote_type", columnType: "text", nullable: false},
					{name: "remote_start", columnType: "integer", nullable: false},
					{name: "remote_end", columnType: "integer", nullable: false},
					{name: "local_host", columnType: "text", nullable: false},
					{name: "local_start", columnType: "integer", nullable: false},
					{name: "local_end", columnType: "integer", nullable: false},
					{name: "enabled", columnType: "integer", nullable: false, defaultValue: "1"},
					{name: "created_at", columnType: "text", nullable: false},
					{name: "updated_at", columnType: "text", nullable: false},
				},
				uniqueIndexes: []indexSpec{
					unnamedIndex("group_id", "name"),
				},
			},
			{
				name: "rate_policies",
				columns: []columnSpec{
					{name: "id", columnType: "integer", nullable: false, primaryKey: true},
					{name: "name", columnType: "text", nullable: false},
					{name: "mode", columnType: "text", nullable: false},
					{name: "downlink_bps", columnType: "integer", nullable: false},
					{name: "uplink_bps", columnType: "integer", nullable: false},
					{name: "created_at", columnType: "text", nullable: false},
					{name: "updated_at", columnType: "text", nullable: false},
				},
				uniqueIndexes: []indexSpec{
					namedIndex("uk_rate_policies_name", "name"),
				},
			},
			{
				name: "rate_policy_bindings",
				columns: []columnSpec{
					{name: "id", columnType: "integer", nullable: false, primaryKey: true},
					{name: "rate_policy_id", columnType: "integer", nullable: false},
					{name: "tunnel_id", columnType: "integer", nullable: false},
					{name: "created_at", columnType: "text", nullable: false},
					{name: "updated_at", columnType: "text", nullable: false},
				},
				indexes: []indexSpec{
					namedIndex("idx_rate_policy_bindings_rate_policy_id", "rate_policy_id"),
				},
				uniqueIndexes: []indexSpec{
					namedIndex("uk_rate_policy_bindings_tunnel_id", "tunnel_id"),
				},
			},
			{
				name: "certificate_assets",
				columns: []columnSpec{
					{name: "id", columnType: "integer", nullable: false, primaryKey: true},
					{name: "name", columnType: "text", nullable: false},
					{name: "remark", columnType: "text", nullable: false},
					{name: "source", columnType: "text", nullable: false},
					{name: "asset_type", columnType: "text", nullable: false},
					{name: "format_type", columnType: "text", nullable: false},
					{name: "crt", columnType: "text", nullable: false},
					{name: "crt_hash", columnType: "text", nullable: false},
					{name: "key", columnType: "text", nullable: false},
					{name: "created_at", columnType: "text", nullable: false},
					{name: "updated_at", columnType: "text", nullable: false},
				},
				indexes: []indexSpec{
					namedIndex("idx_certificate_assets_crt_hash", "crt_hash"),
				},
				uniqueIndexes: []indexSpec{
					namedIndex("uk_certificate_assets_name", "name"),
				},
			},
			{
				name: "certificate_asset_relations",
				columns: []columnSpec{
					{name: "id", columnType: "integer", nullable: false, primaryKey: true},
					{name: "child_asset_id", columnType: "integer", nullable: false},
					{name: "parent_asset_id", columnType: "integer", nullable: false},
					{name: "relation_type", columnType: "text", nullable: false},
					{name: "created_at", columnType: "text", nullable: false},
					{name: "updated_at", columnType: "text", nullable: false},
				},
				indexes: []indexSpec{
					namedIndex("idx_certificate_asset_relations_parent_asset_id", "parent_asset_id"),
				},
				uniqueIndexes: []indexSpec{
					namedIndex("uk_certificate_asset_relations_child_asset_id", "child_asset_id"),
				},
			},
			{
				name: "certificate_asset_usages",
				columns: []columnSpec{
					{name: "id", columnType: "integer", nullable: false, primaryKey: true},
					{name: "usage_type", columnType: "text", nullable: false},
					{name: "asset_id", columnType: "integer", nullable: false},
					{name: "created_at", columnType: "text", nullable: false},
					{name: "updated_at", columnType: "text", nullable: false},
				},
				indexes: []indexSpec{
					namedIndex("idx_certificate_asset_usages_asset_id", "asset_id"),
				},
				uniqueIndexes: []indexSpec{
					namedIndex("uk_certificate_asset_usages_usage_asset", "usage_type", "asset_id"),
				},
			},
			{
				name: "timeout_settings",
				columns: []columnSpec{
					{name: "id", columnType: "integer", nullable: false, primaryKey: true},
					{name: "control_read_ms", columnType: "integer", nullable: false},
					{name: "control_write_ms", columnType: "integer", nullable: false},
					{name: "control_challenge_ttl_ms", columnType: "integer", nullable: false},
					{name: "heartbeat_interval_ms", columnType: "integer", nullable: false},
					{name: "tcp_work_acquire_wait_ms", columnType: "integer", nullable: false},
					{name: "udp_idle_ms", columnType: "integer", nullable: false},
					{name: "udp_idle_sweep_ms", columnType: "integer", nullable: false},
					{name: "runtime_scan_poll_ms", columnType: "integer", nullable: false},
					{name: "network_snapshot_poll_ms", columnType: "integer", nullable: false},
					{name: "cert_validate_interval_ms", columnType: "integer", nullable: false},
					{name: "management_reload_ms", columnType: "integer", nullable: false},
					{name: "shutdown_ms", columnType: "integer", nullable: false},
					{name: "http_read_header_ms", columnType: "integer", nullable: false},
					{name: "auth_fail_delay_min_ms", columnType: "integer", nullable: false},
					{name: "auth_fail_delay_max_ms", columnType: "integer", nullable: false},
					{name: "updated_at", columnType: "text", nullable: false},
				},
			},
			{
				name: "timeout_settings_history",
				columns: []columnSpec{
					{name: "id", columnType: "integer", nullable: false, primaryKey: true},
					{name: "version", columnType: "integer", nullable: false},
					{name: "before_json", columnType: "text", nullable: false},
					{name: "created_at", columnType: "text", nullable: false},
				},
				uniqueIndexes: []indexSpec{
					namedIndex("uk_timeout_settings_history_version", "version"),
				},
			},
			{
				name: "capture_records",
				columns: []columnSpec{
					{name: "id", columnType: "integer", nullable: false, primaryKey: true},
					{name: "group_id", columnType: "integer", nullable: false},
					{name: "group_name", columnType: "text", nullable: false},
					{name: "tunnel_id", columnType: "integer", nullable: false},
					{name: "tunnel_name", columnType: "text", nullable: false},
					{name: "protocol", columnType: "text", nullable: false},
					{name: "connection_kind", columnType: "text", nullable: false},
					{name: "connection_id", columnType: "integer", nullable: false},
					{name: "client_addr", columnType: "text", nullable: false},
					{name: "format", columnType: "text", nullable: false},
					{name: "status", columnType: "text", nullable: false},
					{name: "file_name", columnType: "text", nullable: false},
					{name: "packet_count", columnType: "integer", nullable: false, defaultValue: "0"},
					{name: "byte_count", columnType: "integer", nullable: false, defaultValue: "0"},
					{name: "error", columnType: "text", nullable: false, defaultValue: "''"},
					{name: "started_at", columnType: "text", nullable: false},
					{name: "stopped_at", columnType: "text", nullable: true},
				},
			},
		},
	},
	"mysql": {
		tables: []tableSpec{
			{
				name: "proxy_groups",
				columns: []columnSpec{
					{name: "id", columnType: "bigint", nullable: false, primaryKey: true, autoIncrement: true},
					{name: "name", columnType: "varchar(128)", nullable: false},
					{name: "client_id", columnType: "char(32)", nullable: false},
					{name: "client_secret_hash", columnType: "char(64)", nullable: false},
					{name: "effective_ip", columnType: "varchar(45)", nullable: false},
					{name: "enabled", columnType: "tinyint(1)", nullable: false, defaultValue: "1"},
					{name: "created_at", columnType: "datetime(6)", nullable: false},
					{name: "updated_at", columnType: "datetime(6)", nullable: false},
				},
				uniqueIndexes: []indexSpec{
					namedIndex("uk_proxy_groups_name", "name"),
					namedIndex("uk_proxy_groups_client_id", "client_id"),
				},
			},
			{
				name: "tunnels",
				columns: []columnSpec{
					{name: "id", columnType: "bigint", nullable: false, primaryKey: true, autoIncrement: true},
					{name: "group_id", columnType: "bigint", nullable: false},
					{name: "name", columnType: "varchar(128)", nullable: false},
					{name: "protocol", columnType: "varchar(16)", nullable: false},
					{name: "remote_type", columnType: "varchar(16)", nullable: false},
					{name: "remote_start", columnType: "bigint", nullable: false},
					{name: "remote_end", columnType: "bigint", nullable: false},
					{name: "local_host", columnType: "varchar(255)", nullable: false},
					{name: "local_start", columnType: "bigint", nullable: false},
					{name: "local_end", columnType: "bigint", nullable: false},
					{name: "enabled", columnType: "tinyint(1)", nullable: false, defaultValue: "1"},
					{name: "created_at", columnType: "datetime(6)", nullable: false},
					{name: "updated_at", columnType: "datetime(6)", nullable: false},
				},
				uniqueIndexes: []indexSpec{
					namedIndex("uk_tunnels_group_name", "group_id", "name"),
				},
			},
			{
				name: "rate_policies",
				columns: []columnSpec{
					{name: "id", columnType: "bigint", nullable: false, primaryKey: true, autoIncrement: true},
					{name: "name", columnType: "varchar(128)", nullable: false},
					{name: "mode", columnType: "varchar(32)", nullable: false},
					{name: "downlink_bps", columnType: "bigint", nullable: false},
					{name: "uplink_bps", columnType: "bigint", nullable: false},
					{name: "created_at", columnType: "datetime(6)", nullable: false},
					{name: "updated_at", columnType: "datetime(6)", nullable: false},
				},
				uniqueIndexes: []indexSpec{
					namedIndex("uk_rate_policies_name", "name"),
				},
			},
			{
				name: "rate_policy_bindings",
				columns: []columnSpec{
					{name: "id", columnType: "bigint", nullable: false, primaryKey: true, autoIncrement: true},
					{name: "rate_policy_id", columnType: "bigint", nullable: false},
					{name: "tunnel_id", columnType: "bigint", nullable: false},
					{name: "created_at", columnType: "datetime(6)", nullable: false},
					{name: "updated_at", columnType: "datetime(6)", nullable: false},
				},
				indexes: []indexSpec{
					namedIndex("idx_rate_policy_bindings_rate_policy_id", "rate_policy_id"),
				},
				uniqueIndexes: []indexSpec{
					namedIndex("uk_rate_policy_bindings_tunnel_id", "tunnel_id"),
				},
			},
			{
				name: "certificate_assets",
				columns: []columnSpec{
					{name: "id", columnType: "bigint", nullable: false, primaryKey: true, autoIncrement: true},
					{name: "name", columnType: "varchar(128)", nullable: false},
					{name: "remark", columnType: "text", nullable: false},
					{name: "source", columnType: "varchar(16)", nullable: false},
					{name: "asset_type", columnType: "varchar(16)", nullable: false},
					{name: "format_type", columnType: "varchar(16)", nullable: false},
					{name: "crt", columnType: "mediumtext", nullable: false},
					{name: "crt_hash", columnType: "char(64)", nullable: false},
					{name: "key", columnType: "mediumtext", nullable: false},
					{name: "created_at", columnType: "datetime(6)", nullable: false},
					{name: "updated_at", columnType: "datetime(6)", nullable: false},
				},
				indexes: []indexSpec{
					namedIndex("idx_certificate_assets_crt_hash", "crt_hash"),
				},
				uniqueIndexes: []indexSpec{
					namedIndex("uk_certificate_assets_name", "name"),
				},
			},
			{
				name: "certificate_asset_relations",
				columns: []columnSpec{
					{name: "id", columnType: "bigint", nullable: false, primaryKey: true, autoIncrement: true},
					{name: "child_asset_id", columnType: "bigint", nullable: false},
					{name: "parent_asset_id", columnType: "bigint", nullable: false},
					{name: "relation_type", columnType: "varchar(16)", nullable: false},
					{name: "created_at", columnType: "datetime(6)", nullable: false},
					{name: "updated_at", columnType: "datetime(6)", nullable: false},
				},
				indexes: []indexSpec{
					namedIndex("idx_certificate_asset_relations_parent_asset_id", "parent_asset_id"),
				},
				uniqueIndexes: []indexSpec{
					namedIndex("uk_certificate_asset_relations_child_asset_id", "child_asset_id"),
				},
			},
			{
				name: "certificate_asset_usages",
				columns: []columnSpec{
					{name: "id", columnType: "bigint", nullable: false, primaryKey: true, autoIncrement: true},
					{name: "usage_type", columnType: "varchar(64)", nullable: false},
					{name: "asset_id", columnType: "bigint", nullable: false},
					{name: "created_at", columnType: "datetime(6)", nullable: false},
					{name: "updated_at", columnType: "datetime(6)", nullable: false},
				},
				indexes: []indexSpec{
					namedIndex("idx_certificate_asset_usages_asset_id", "asset_id"),
				},
				uniqueIndexes: []indexSpec{
					namedIndex("uk_certificate_asset_usages_usage_asset", "usage_type", "asset_id"),
				},
			},
			{
				name: "timeout_settings",
				columns: []columnSpec{
					{name: "id", columnType: "bigint", nullable: false, primaryKey: true},
					{name: "control_read_ms", columnType: "bigint", nullable: false},
					{name: "control_write_ms", columnType: "bigint", nullable: false},
					{name: "control_challenge_ttl_ms", columnType: "bigint", nullable: false},
					{name: "heartbeat_interval_ms", columnType: "bigint", nullable: false},
					{name: "tcp_work_acquire_wait_ms", columnType: "bigint", nullable: false},
					{name: "udp_idle_ms", columnType: "bigint", nullable: false},
					{name: "udp_idle_sweep_ms", columnType: "bigint", nullable: false},
					{name: "runtime_scan_poll_ms", columnType: "bigint", nullable: false},
					{name: "network_snapshot_poll_ms", columnType: "bigint", nullable: false},
					{name: "cert_validate_interval_ms", columnType: "bigint", nullable: false},
					{name: "management_reload_ms", columnType: "bigint", nullable: false},
					{name: "shutdown_ms", columnType: "bigint", nullable: false},
					{name: "http_read_header_ms", columnType: "bigint", nullable: false},
					{name: "auth_fail_delay_min_ms", columnType: "bigint", nullable: false},
					{name: "auth_fail_delay_max_ms", columnType: "bigint", nullable: false},
					{name: "updated_at", columnType: "datetime(6)", nullable: false},
				},
			},
			{
				name: "timeout_settings_history",
				columns: []columnSpec{
					{name: "id", columnType: "bigint", nullable: false, primaryKey: true, autoIncrement: true},
					{name: "version", columnType: "bigint", nullable: false},
					{name: "before_json", columnType: "text", nullable: false},
					{name: "created_at", columnType: "datetime(6)", nullable: false},
				},
				uniqueIndexes: []indexSpec{
					namedIndex("uk_timeout_settings_history_version", "version"),
				},
			},
			{
				name: "capture_records",
				columns: []columnSpec{
					{name: "id", columnType: "bigint", nullable: false, primaryKey: true, autoIncrement: true},
					{name: "group_id", columnType: "bigint", nullable: false},
					{name: "group_name", columnType: "varchar(128)", nullable: false},
					{name: "tunnel_id", columnType: "bigint", nullable: false},
					{name: "tunnel_name", columnType: "varchar(128)", nullable: false},
					{name: "protocol", columnType: "varchar(16)", nullable: false},
					{name: "connection_kind", columnType: "varchar(16)", nullable: false},
					{name: "connection_id", columnType: "bigint", nullable: false},
					{name: "client_addr", columnType: "varchar(128)", nullable: false},
					{name: "format", columnType: "varchar(16)", nullable: false},
					{name: "status", columnType: "varchar(16)", nullable: false},
					{name: "file_name", columnType: "varchar(255)", nullable: false},
					{name: "packet_count", columnType: "bigint", nullable: false, defaultValue: "0"},
					{name: "byte_count", columnType: "bigint", nullable: false, defaultValue: "0"},
					{name: "error", columnType: "text", nullable: false},
					{name: "started_at", columnType: "datetime(6)", nullable: false},
					{name: "stopped_at", columnType: "datetime(6)", nullable: true},
				},
			},
		},
	},
}

// bootstrapStatements 以 tableSpec 为唯一事实来源，按数据库类型生成建表与索引语句。
func bootstrapStatements(databaseType string, tables []tableSpec) ([]string, error) {
	statements := make([]string, 0, len(tables)*3)
	for _, table := range tables {
		createStatement, err := createTableSQL(databaseType, table)
		if err != nil {
			return nil, err
		}
		statements = append(statements, createStatement)

		indexStatements, err := createIndexSQL(databaseType, table)
		if err != nil {
			return nil, err
		}
		statements = append(statements, indexStatements...)
	}

	return statements, nil
}

// createTableSQL 生成 CREATE TABLE IF NOT EXISTS 语句。
func createTableSQL(databaseType string, table tableSpec) (string, error) {
	switch strings.ToLower(strings.TrimSpace(databaseType)) {
	case "sqlite":
		return createSQLiteTableSQL(table)
	case "mysql":
		return createMySQLTableSQL(table)
	default:
		return "", fmt.Errorf("unsupported database type %q", databaseType)
	}
}

// createIndexSQL 生成独立的索引语句。MySQL 的索引内联在 CREATE TABLE 中，避免重复启动时创建索引失败。
func createIndexSQL(databaseType string, table tableSpec) ([]string, error) {
	switch strings.ToLower(strings.TrimSpace(databaseType)) {
	case "sqlite":
		return createSQLiteIndexSQL(table)
	case "mysql":
		return nil, nil
	default:
		return nil, fmt.Errorf("unsupported database type %q", databaseType)
	}
}

func createSQLiteTableSQL(table tableSpec) (string, error) {
	if err := validateTableSpec(table); err != nil {
		return "", err
	}

	lines := make([]string, 0, len(table.columns)+len(table.uniqueIndexes))
	for _, column := range table.columns {
		lines = append(lines, "    "+sqliteColumnDefinition(column))
	}
	for _, index := range table.uniqueIndexes {
		// 空名称表示内联 UNIQUE 约束，保持与历史 SQLite 表结构一致；命名索引单独生成。
		if index.name != "" {
			continue
		}
		lines = append(lines, "    UNIQUE ("+joinQuotedSQLite(index.columns)+")")
	}

	return fmt.Sprintf(
		"CREATE TABLE IF NOT EXISTS %s (\n%s\n)",
		sqliteIdentifier(table.name),
		strings.Join(lines, ",\n"),
	), nil
}

func sqliteColumnDefinition(column columnSpec) string {
	parts := []string{
		sqliteIdentifier(column.name),
		strings.ToUpper(strings.TrimSpace(column.columnType)),
	}
	if column.primaryKey {
		parts = append(parts, "PRIMARY KEY")
		if column.autoIncrement {
			parts = append(parts, "AUTOINCREMENT")
		}
	} else if !column.nullable {
		parts = append(parts, "NOT NULL")
	}
	if column.defaultValue != "" {
		parts = append(parts, "DEFAULT", column.defaultValue)
	}

	return strings.Join(parts, " ")
}

func createSQLiteIndexSQL(table tableSpec) ([]string, error) {
	statements := make([]string, 0, len(table.uniqueIndexes)+len(table.indexes))
	for _, index := range table.uniqueIndexes {
		if index.name == "" {
			continue
		}
		statement, err := sqliteIndexStatement(table.name, index, true)
		if err != nil {
			return nil, err
		}
		statements = append(statements, statement)
	}
	for _, index := range table.indexes {
		if index.name == "" {
			return nil, fmt.Errorf("table %s: non-unique index requires a name", table.name)
		}
		statement, err := sqliteIndexStatement(table.name, index, false)
		if err != nil {
			return nil, err
		}
		statements = append(statements, statement)
	}

	return statements, nil
}

func sqliteIndexStatement(tableName string, index indexSpec, unique bool) (string, error) {
	if len(index.columns) == 0 {
		return "", fmt.Errorf("table %s: index %s has no columns", tableName, index.name)
	}
	kind := "INDEX"
	if unique {
		kind = "UNIQUE INDEX"
	}

	return fmt.Sprintf(
		"CREATE %s IF NOT EXISTS %s ON %s (%s)",
		kind,
		sqliteIdentifier(index.name),
		sqliteIdentifier(tableName),
		joinQuotedSQLite(index.columns),
	), nil
}

func createMySQLTableSQL(table tableSpec) (string, error) {
	if err := validateTableSpec(table); err != nil {
		return "", err
	}

	lines := make([]string, 0, len(table.columns)+len(table.uniqueIndexes)+len(table.indexes)+1)
	primaryKeys := make([]string, 0, 1)
	for _, column := range table.columns {
		lines = append(lines, "    "+mysqlColumnDefinition(column))
		if column.primaryKey {
			primaryKeys = append(primaryKeys, column.name)
		}
	}

	lines = append(lines, "    PRIMARY KEY ("+joinQuotedMySQL(primaryKeys)+")")
	for _, index := range table.uniqueIndexes {
		if index.name == "" {
			return "", fmt.Errorf("table %s: MySQL unique index requires a name", table.name)
		}
		lines = append(lines, "    UNIQUE KEY "+mysqlIdentifier(index.name)+" ("+joinQuotedMySQL(index.columns)+")")
	}
	for _, index := range table.indexes {
		if index.name == "" {
			return "", fmt.Errorf("table %s: MySQL index requires a name", table.name)
		}
		lines = append(lines, "    KEY "+mysqlIdentifier(index.name)+" ("+joinQuotedMySQL(index.columns)+")")
	}

	return fmt.Sprintf(
		"CREATE TABLE IF NOT EXISTS %s (\n%s\n) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci",
		mysqlIdentifier(table.name),
		strings.Join(lines, ",\n"),
	), nil
}

func mysqlColumnDefinition(column columnSpec) string {
	parts := []string{
		mysqlIdentifier(column.name),
		strings.ToUpper(strings.TrimSpace(column.columnType)),
	}
	if column.nullable {
		parts = append(parts, "NULL")
	} else {
		parts = append(parts, "NOT NULL")
	}
	if column.defaultValue != "" {
		parts = append(parts, "DEFAULT", column.defaultValue)
	}
	if column.autoIncrement {
		parts = append(parts, "AUTO_INCREMENT")
	}

	return strings.Join(parts, " ")
}

func validateTableSpec(table tableSpec) error {
	if strings.TrimSpace(table.name) == "" {
		return fmt.Errorf("table name is empty")
	}

	primaryKeys := 0
	for _, column := range table.columns {
		if strings.TrimSpace(column.name) == "" {
			return fmt.Errorf("table %s has a column without a name", table.name)
		}
		if strings.TrimSpace(column.columnType) == "" {
			return fmt.Errorf("table %s column %s has no type", table.name, column.name)
		}
		if column.primaryKey {
			if column.nullable {
				return fmt.Errorf("table %s: primary key column %s cannot be nullable", table.name, column.name)
			}
			primaryKeys++
		}
		if column.autoIncrement && !column.primaryKey {
			return fmt.Errorf("table %s: auto increment column %s must be a primary key", table.name, column.name)
		}
	}
	if primaryKeys != 1 {
		return fmt.Errorf("table %s: expected exactly one primary key column, got %d", table.name, primaryKeys)
	}

	for _, index := range table.uniqueIndexes {
		if len(index.columns) == 0 {
			return fmt.Errorf("table %s: unique index %s has no columns", table.name, index.name)
		}
	}
	for _, index := range table.indexes {
		if len(index.columns) == 0 {
			return fmt.Errorf("table %s: index %s has no columns", table.name, index.name)
		}
	}

	return nil
}

func joinQuotedSQLite(columns []string) string {
	quoted := make([]string, 0, len(columns))
	for _, column := range columns {
		quoted = append(quoted, sqliteIdentifier(column))
	}

	return strings.Join(quoted, ", ")
}

func joinQuotedMySQL(columns []string) string {
	quoted := make([]string, 0, len(columns))
	for _, column := range columns {
		quoted = append(quoted, mysqlIdentifier(column))
	}

	return strings.Join(quoted, ", ")
}

func Ensure(ctx context.Context, store *storage.SQL, databaseType string) error {
	databaseType = strings.ToLower(strings.TrimSpace(databaseType))
	definition, ok := schemaDefinitions[databaseType]
	if !ok {
		return fmt.Errorf("unsupported database type %q", databaseType)
	}

	statements, err := bootstrapStatements(databaseType, definition.tables)
	if err != nil {
		return fmt.Errorf("build bootstrap statements: %w", err)
	}
	for _, statement := range statements {
		if _, err := store.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("bootstrap required tables: %w", err)
		}
	}

	if err := validateSchemaDefinition(ctx, store, databaseType, definition); err != nil {
		return fmt.Errorf(
			"database schema validation failed; development stage does not support schema compatibility or migration: %w",
			err,
		)
	}

	return nil
}

func validateSchemaDefinition(ctx context.Context, store *storage.SQL, databaseType string, definition schemaDefinition) error {
	for _, table := range definition.tables {
		state, err := loadTableState(ctx, store, databaseType, table.name)
		if err != nil {
			return fmt.Errorf("load schema for table %s: %w", table.name, err)
		}

		if err := validateTable(table, state); err != nil {
			return fmt.Errorf("table %s: %w", table.name, err)
		}
	}

	return nil
}

func validateTable(expected tableSpec, actual tableState) error {
	if len(actual.columns) == 0 {
		return fmt.Errorf("table is missing")
	}

	if len(actual.columns) != len(expected.columns) {
		return fmt.Errorf("column count mismatch: got %d want %d", len(actual.columns), len(expected.columns))
	}

	for _, column := range expected.columns {
		actualColumn, ok := actual.columns[column.name]
		if !ok {
			return fmt.Errorf("missing column %s", column.name)
		}

		if actualColumn.columnType != column.columnType {
			return fmt.Errorf(
				"column %s type mismatch: got %s want %s",
				column.name,
				actualColumn.columnType,
				column.columnType,
			)
		}

		if actualColumn.nullable != column.nullable {
			return fmt.Errorf(
				"column %s nullability mismatch: got %t want %t",
				column.name,
				actualColumn.nullable,
				column.nullable,
			)
		}

		if actualColumn.primaryKey != column.primaryKey {
			return fmt.Errorf(
				"column %s primary key mismatch: got %t want %t",
				column.name,
				actualColumn.primaryKey,
				column.primaryKey,
			)
		}

		if column.autoIncrement && !actualColumn.autoIncrement {
			return fmt.Errorf("column %s must be auto increment", column.name)
		}
	}

	expectedUnique := make([]string, 0, len(expected.uniqueIndexes))
	for _, index := range expected.uniqueIndexes {
		expectedUnique = append(expectedUnique, uniqueIndexSignature(index.columns))
	}
	slices.Sort(expectedUnique)

	expectedIndexes := make([]string, 0, len(expected.indexes))
	for _, index := range expected.indexes {
		expectedIndexes = append(expectedIndexes, uniqueIndexSignature(index.columns))
	}
	slices.Sort(expectedIndexes)

	actualUnique := make([]string, 0, len(actual.uniqueIndexes))
	for _, columns := range actual.uniqueIndexes {
		actualUnique = append(actualUnique, uniqueIndexSignature(columns))
	}
	slices.Sort(actualUnique)

	actualIndexes := make([]string, 0, len(actual.indexes))
	for _, columns := range actual.indexes {
		actualIndexes = append(actualIndexes, uniqueIndexSignature(columns))
	}
	slices.Sort(actualIndexes)

	if !slices.Equal(actualUnique, expectedUnique) {
		return fmt.Errorf("unique index mismatch: got %v want %v", actualUnique, expectedUnique)
	}
	if !slices.Equal(actualIndexes, expectedIndexes) {
		return fmt.Errorf("index mismatch: got %v want %v", actualIndexes, expectedIndexes)
	}

	return nil
}

func loadTableState(ctx context.Context, store *storage.SQL, databaseType, tableName string) (tableState, error) {
	switch strings.ToLower(strings.TrimSpace(databaseType)) {
	case "sqlite":
		return loadSQLiteTableState(ctx, store, tableName)
	case "mysql":
		return loadMySQLTableState(ctx, store, tableName)
	default:
		return tableState{}, fmt.Errorf("unsupported database type %q", databaseType)
	}
}

func loadSQLiteTableState(ctx context.Context, store *storage.SQL, tableName string) (tableState, error) {
	result, err := store.QueryContext(
		ctx,
		fmt.Sprintf("PRAGMA table_info(%s)", sqliteIdentifier(tableName)),
	)
	if err != nil {
		return tableState{}, err
	}
	if len(result.Rows) == 0 {
		return tableState{}, nil
	}

	state := tableState{columns: make(map[string]columnState, len(result.Rows))}
	for _, row := range result.Rows {
		columnName := strings.ToLower(strings.TrimSpace(storage.RowString(row, "name")))
		columnType := strings.ToLower(strings.TrimSpace(storage.RowString(row, "type")))
		primaryKey, err := storage.RowBool(row, "pk")
		if err != nil {
			return tableState{}, fmt.Errorf("column %s primary key metadata: %w", columnName, err)
		}

		nullable := true
		notNull, err := storage.RowBool(row, "notnull")
		if err != nil {
			return tableState{}, fmt.Errorf("column %s nullability metadata: %w", columnName, err)
		}
		if notNull || primaryKey {
			nullable = false
		}

		state.columns[columnName] = columnState{
			columnType: columnType,
			nullable:   nullable,
			primaryKey: primaryKey,
		}
	}

	indexes, err := store.QueryContext(
		ctx,
		fmt.Sprintf("PRAGMA index_list(%s)", sqliteIdentifier(tableName)),
	)
	if err != nil {
		return tableState{}, err
	}

	for _, row := range indexes.Rows {
		unique, err := storage.RowBool(row, "unique")
		if err != nil {
			continue
		}

		if strings.EqualFold(storage.RowString(row, "origin"), "pk") {
			continue
		}

		indexName := storage.RowString(row, "name")
		indexColumns, err := store.QueryContext(
			ctx,
			fmt.Sprintf("PRAGMA index_info(%s)", sqliteIdentifier(indexName)),
		)
		if err != nil {
			return tableState{}, err
		}

		columns := make([]string, 0, len(indexColumns.Rows))
		for _, indexRow := range indexColumns.Rows {
			columns = append(columns, strings.ToLower(strings.TrimSpace(storage.RowString(indexRow, "name"))))
		}

		if len(columns) > 0 {
			if unique {
				state.uniqueIndexes = append(state.uniqueIndexes, columns)
			} else {
				state.indexes = append(state.indexes, columns)
			}
		}
	}

	return state, nil
}

func loadMySQLTableState(ctx context.Context, store *storage.SQL, tableName string) (tableState, error) {
	columns, err := store.QueryContext(
		ctx,
		`
SELECT
	COLUMN_NAME,
	COLUMN_TYPE,
	IS_NULLABLE,
	COLUMN_KEY,
	EXTRA
FROM information_schema.columns
WHERE table_schema = DATABASE() AND table_name = ?
ORDER BY ORDINAL_POSITION
`,
		tableName,
	)
	if err != nil {
		return tableState{}, err
	}
	if len(columns.Rows) == 0 {
		return tableState{}, nil
	}

	state := tableState{columns: make(map[string]columnState, len(columns.Rows))}
	for _, row := range columns.Rows {
		columnName := strings.ToLower(strings.TrimSpace(storage.RowString(row, "COLUMN_NAME")))
		columnType := strings.ToLower(strings.TrimSpace(storage.RowString(row, "COLUMN_TYPE")))
		nullable := !strings.EqualFold(storage.RowString(row, "IS_NULLABLE"), "NO")
		primaryKey := strings.EqualFold(storage.RowString(row, "COLUMN_KEY"), "PRI")
		autoIncrement := strings.Contains(strings.ToLower(storage.RowString(row, "EXTRA")), "auto_increment")

		state.columns[columnName] = columnState{
			columnType:    columnType,
			nullable:      nullable,
			primaryKey:    primaryKey,
			autoIncrement: autoIncrement,
		}
	}

	indexes, err := store.QueryContext(
		ctx,
		`
SELECT
	INDEX_NAME,
	NON_UNIQUE,
	SEQ_IN_INDEX,
	COLUMN_NAME
FROM information_schema.statistics
WHERE table_schema = DATABASE() AND table_name = ?
ORDER BY INDEX_NAME, SEQ_IN_INDEX
`,
		tableName,
	)
	if err != nil {
		return tableState{}, err
	}

	indexMap := make(map[string][]string)
	indexUnique := make(map[string]bool)
	for _, row := range indexes.Rows {
		if strings.EqualFold(storage.RowString(row, "INDEX_NAME"), "PRIMARY") {
			continue
		}

		nonUnique, err := storage.RowBool(row, "NON_UNIQUE")
		if err != nil {
			continue
		}

		indexName := storage.RowString(row, "INDEX_NAME")
		indexMap[indexName] = append(
			indexMap[indexName],
			strings.ToLower(strings.TrimSpace(storage.RowString(row, "COLUMN_NAME"))),
		)
		indexUnique[indexName] = !nonUnique
	}

	indexNames := make([]string, 0, len(indexMap))
	for indexName := range indexMap {
		indexNames = append(indexNames, indexName)
	}
	slices.Sort(indexNames)

	for _, indexName := range indexNames {
		if indexUnique[indexName] {
			state.uniqueIndexes = append(state.uniqueIndexes, indexMap[indexName])
		} else {
			state.indexes = append(state.indexes, indexMap[indexName])
		}
	}

	return state, nil
}

func uniqueIndexSignature(columns []string) string {
	normalized := make([]string, 0, len(columns))
	for _, column := range columns {
		normalized = append(normalized, strings.ToLower(strings.TrimSpace(column)))
	}
	return strings.Join(normalized, ",")
}

func sqliteIdentifier(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

func mysqlIdentifier(name string) string {
	return "`" + strings.ReplaceAll(name, "`", "``") + "`"
}
