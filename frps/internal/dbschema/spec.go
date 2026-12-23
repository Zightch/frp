package dbschema

// schemaDefinition 描述某个数据库方言下实际使用的表定义与建表选项。
// tables 由唯一一份 logicalTables 投影而来，避免方言间重复维护列、索引与约束。
type schemaDefinition struct {
	tables []tableSpec
	// tableOptions 是方言特有的建表尾部选项（例如 MySQL 的 ENGINE/CHARSET/COLLATE）。
	tableOptions string
}

// tableSpec 是投影后的方言表定义，供 DDL 生成与回读校验使用。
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

// logicalColumnSpec 是 SQLite 与 MySQL 共享的唯一列定义。
// 列名、可空、主键与默认值只写一次；sqliteType/mysqlType 仅用于方言类型映射。
type logicalColumnSpec struct {
	name       string
	sqliteType string
	mysqlType  string
	nullable   bool
	primaryKey bool
	// autoIncrement 只在 MySQL 的 id 列启用；SQLite 的 INTEGER PRIMARY KEY
	// 本身即自增，不需要显式字段。
	mysqlAutoIncrement bool
	// defaultValue 是两个方言共享的默认值字面量；空字符串表示没有默认值。
	defaultValue string
	// mysqlDefault 只在 MySQL 的默认值与共享值不同时设置。
	// 非 nil 时以指针指向的字面量为准，指向空字符串表示 MySQL 没有默认值。
	mysqlDefault *string
}

// logicalIndexSpec 是 SQLite 与 MySQL 共享的唯一索引定义。
// columns 只写一次；name 为空表示 SQLite 使用表内匿名 UNIQUE 约束，
// 此时 mysqlName 提供 MySQL 必需的显式索引名。
type logicalIndexSpec struct {
	name      string
	mysqlName string
	columns   []string
}

// logicalTableSpec 是 SQLite 与 MySQL 共享的唯一表定义。
type logicalTableSpec struct {
	name          string
	columns       []logicalColumnSpec
	indexes       []logicalIndexSpec
	uniqueIndexes []logicalIndexSpec
}

// namedIndex 构造两个方言同名的显式索引。
func namedIndex(name string, columns ...string) logicalIndexSpec {
	return logicalIndexSpec{name: name, columns: columns}
}

// inlineSQLiteUniqueIndex 构造 SQLite 表内匿名 UNIQUE 约束，
// 同时为 MySQL 提供必需的显式索引名，保持与历史表结构一致。
func inlineSQLiteUniqueIndex(mysqlName string, columns ...string) logicalIndexSpec {
	return logicalIndexSpec{mysqlName: mysqlName, columns: columns}
}

// stringPtr 返回字符串指针，用于表达方言默认值覆盖为空字符串（无默认值）。
func stringPtr(value string) *string {
	return &value
}

const mysqlTableOptions = " ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci"

// logicalTables 是全部 10 张表的唯一事实来源。
var logicalTables = []logicalTableSpec{
	{
		name: "proxy_groups",
		columns: []logicalColumnSpec{
			{name: "id", sqliteType: "integer", mysqlType: "bigint", primaryKey: true, mysqlAutoIncrement: true},
			{name: "name", sqliteType: "text", mysqlType: "varchar(128)"},
			{name: "client_id", sqliteType: "text", mysqlType: "char(32)"},
			{name: "client_secret_hash", sqliteType: "text", mysqlType: "char(64)"},
			{name: "effective_ip", sqliteType: "text", mysqlType: "varchar(45)"},
			{name: "enabled", sqliteType: "integer", mysqlType: "tinyint(1)", defaultValue: "1"},
			{name: "created_at", sqliteType: "text", mysqlType: "datetime(6)"},
			{name: "updated_at", sqliteType: "text", mysqlType: "datetime(6)"},
		},
		uniqueIndexes: []logicalIndexSpec{
			inlineSQLiteUniqueIndex("uk_proxy_groups_name", "name"),
			inlineSQLiteUniqueIndex("uk_proxy_groups_client_id", "client_id"),
		},
	},
	{
		name: "tunnels",
		columns: []logicalColumnSpec{
			{name: "id", sqliteType: "integer", mysqlType: "bigint", primaryKey: true, mysqlAutoIncrement: true},
			{name: "group_id", sqliteType: "integer", mysqlType: "bigint"},
			{name: "name", sqliteType: "text", mysqlType: "varchar(128)"},
			{name: "protocol", sqliteType: "text", mysqlType: "varchar(16)"},
			{name: "remote_type", sqliteType: "text", mysqlType: "varchar(16)"},
			{name: "remote_start", sqliteType: "integer", mysqlType: "bigint"},
			{name: "remote_end", sqliteType: "integer", mysqlType: "bigint"},
			{name: "local_host", sqliteType: "text", mysqlType: "varchar(255)"},
			{name: "local_start", sqliteType: "integer", mysqlType: "bigint"},
			{name: "local_end", sqliteType: "integer", mysqlType: "bigint"},
			{name: "enabled", sqliteType: "integer", mysqlType: "tinyint(1)", defaultValue: "1"},
			{name: "created_at", sqliteType: "text", mysqlType: "datetime(6)"},
			{name: "updated_at", sqliteType: "text", mysqlType: "datetime(6)"},
		},
		uniqueIndexes: []logicalIndexSpec{
			inlineSQLiteUniqueIndex("uk_tunnels_group_name", "group_id", "name"),
		},
	},
	{
		name: "udp_session_limits",
		columns: []logicalColumnSpec{
			// id 0 stores the global limit. Positive IDs match tunnels.id.
			{name: "id", sqliteType: "integer", mysqlType: "bigint", primaryKey: true},
			{name: "max_sessions", sqliteType: "integer", mysqlType: "bigint"},
		},
	},
	{
		name: "rate_policies",
		columns: []logicalColumnSpec{
			{name: "id", sqliteType: "integer", mysqlType: "bigint", primaryKey: true, mysqlAutoIncrement: true},
			{name: "name", sqliteType: "text", mysqlType: "varchar(128)"},
			{name: "mode", sqliteType: "text", mysqlType: "varchar(32)"},
			{name: "downlink_bps", sqliteType: "integer", mysqlType: "bigint"},
			{name: "uplink_bps", sqliteType: "integer", mysqlType: "bigint"},
			{name: "created_at", sqliteType: "text", mysqlType: "datetime(6)"},
			{name: "updated_at", sqliteType: "text", mysqlType: "datetime(6)"},
		},
		uniqueIndexes: []logicalIndexSpec{
			namedIndex("uk_rate_policies_name", "name"),
		},
	},
	{
		name: "rate_policy_bindings",
		columns: []logicalColumnSpec{
			{name: "id", sqliteType: "integer", mysqlType: "bigint", primaryKey: true, mysqlAutoIncrement: true},
			{name: "rate_policy_id", sqliteType: "integer", mysqlType: "bigint"},
			{name: "tunnel_id", sqliteType: "integer", mysqlType: "bigint"},
			{name: "created_at", sqliteType: "text", mysqlType: "datetime(6)"},
			{name: "updated_at", sqliteType: "text", mysqlType: "datetime(6)"},
		},
		indexes: []logicalIndexSpec{
			namedIndex("idx_rate_policy_bindings_rate_policy_id", "rate_policy_id"),
		},
		uniqueIndexes: []logicalIndexSpec{
			namedIndex("uk_rate_policy_bindings_tunnel_id", "tunnel_id"),
		},
	},
	{
		name: "certificate_assets",
		columns: []logicalColumnSpec{
			{name: "id", sqliteType: "integer", mysqlType: "bigint", primaryKey: true, mysqlAutoIncrement: true},
			{name: "name", sqliteType: "text", mysqlType: "varchar(128)"},
			{name: "remark", sqliteType: "text", mysqlType: "text"},
			{name: "source", sqliteType: "text", mysqlType: "varchar(16)"},
			{name: "asset_type", sqliteType: "text", mysqlType: "varchar(16)"},
			{name: "format_type", sqliteType: "text", mysqlType: "varchar(16)"},
			{name: "crt", sqliteType: "text", mysqlType: "mediumtext"},
			{name: "crt_hash", sqliteType: "text", mysqlType: "char(64)"},
			{name: "key", sqliteType: "text", mysqlType: "mediumtext"},
			{name: "created_at", sqliteType: "text", mysqlType: "datetime(6)"},
			{name: "updated_at", sqliteType: "text", mysqlType: "datetime(6)"},
		},
		indexes: []logicalIndexSpec{
			namedIndex("idx_certificate_assets_crt_hash", "crt_hash"),
		},
		uniqueIndexes: []logicalIndexSpec{
			namedIndex("uk_certificate_assets_name", "name"),
		},
	},
	{
		name: "certificate_asset_relations",
		columns: []logicalColumnSpec{
			{name: "id", sqliteType: "integer", mysqlType: "bigint", primaryKey: true, mysqlAutoIncrement: true},
			{name: "child_asset_id", sqliteType: "integer", mysqlType: "bigint"},
			{name: "parent_asset_id", sqliteType: "integer", mysqlType: "bigint"},
			{name: "relation_type", sqliteType: "text", mysqlType: "varchar(16)"},
			{name: "created_at", sqliteType: "text", mysqlType: "datetime(6)"},
			{name: "updated_at", sqliteType: "text", mysqlType: "datetime(6)"},
		},
		indexes: []logicalIndexSpec{
			namedIndex("idx_certificate_asset_relations_parent_asset_id", "parent_asset_id"),
		},
		uniqueIndexes: []logicalIndexSpec{
			namedIndex("uk_certificate_asset_relations_child_asset_id", "child_asset_id"),
		},
	},
	{
		name: "certificate_asset_usages",
		columns: []logicalColumnSpec{
			{name: "id", sqliteType: "integer", mysqlType: "bigint", primaryKey: true, mysqlAutoIncrement: true},
			{name: "usage_type", sqliteType: "text", mysqlType: "varchar(64)"},
			{name: "asset_id", sqliteType: "integer", mysqlType: "bigint"},
			{name: "created_at", sqliteType: "text", mysqlType: "datetime(6)"},
			{name: "updated_at", sqliteType: "text", mysqlType: "datetime(6)"},
		},
		indexes: []logicalIndexSpec{
			namedIndex("idx_certificate_asset_usages_asset_id", "asset_id"),
		},
		uniqueIndexes: []logicalIndexSpec{
			namedIndex("uk_certificate_asset_usages_usage_asset", "usage_type", "asset_id"),
		},
	},
	{
		name: "timeout_settings",
		columns: []logicalColumnSpec{
			{name: "id", sqliteType: "integer", mysqlType: "bigint", primaryKey: true},
			{name: "control_read_ms", sqliteType: "integer", mysqlType: "bigint"},
			{name: "control_write_ms", sqliteType: "integer", mysqlType: "bigint"},
			{name: "control_challenge_ttl_ms", sqliteType: "integer", mysqlType: "bigint"},
			{name: "heartbeat_interval_ms", sqliteType: "integer", mysqlType: "bigint"},
			{name: "tcp_work_acquire_wait_ms", sqliteType: "integer", mysqlType: "bigint"},
			{name: "udp_idle_ms", sqliteType: "integer", mysqlType: "bigint"},
			{name: "udp_idle_sweep_ms", sqliteType: "integer", mysqlType: "bigint"},
			{name: "runtime_scan_poll_ms", sqliteType: "integer", mysqlType: "bigint"},
			{name: "network_snapshot_poll_ms", sqliteType: "integer", mysqlType: "bigint"},
			{name: "cert_validate_interval_ms", sqliteType: "integer", mysqlType: "bigint"},
			{name: "management_reload_ms", sqliteType: "integer", mysqlType: "bigint"},
			{name: "shutdown_ms", sqliteType: "integer", mysqlType: "bigint"},
			{name: "http_read_header_ms", sqliteType: "integer", mysqlType: "bigint"},
			{name: "auth_fail_delay_min_ms", sqliteType: "integer", mysqlType: "bigint"},
			{name: "auth_fail_delay_max_ms", sqliteType: "integer", mysqlType: "bigint"},
			{name: "updated_at", sqliteType: "text", mysqlType: "datetime(6)"},
		},
	},
	{
		name: "timeout_settings_history",
		columns: []logicalColumnSpec{
			{name: "id", sqliteType: "integer", mysqlType: "bigint", primaryKey: true, mysqlAutoIncrement: true},
			{name: "version", sqliteType: "integer", mysqlType: "bigint"},
			{name: "before_json", sqliteType: "text", mysqlType: "text"},
			{name: "created_at", sqliteType: "text", mysqlType: "datetime(6)"},
		},
		uniqueIndexes: []logicalIndexSpec{
			namedIndex("uk_timeout_settings_history_version", "version"),
		},
	},
	{
		name: "capture_records",
		columns: []logicalColumnSpec{
			{name: "id", sqliteType: "integer", mysqlType: "bigint", primaryKey: true, mysqlAutoIncrement: true},
			{name: "group_id", sqliteType: "integer", mysqlType: "bigint"},
			{name: "group_name", sqliteType: "text", mysqlType: "varchar(128)"},
			{name: "tunnel_id", sqliteType: "integer", mysqlType: "bigint"},
			{name: "tunnel_name", sqliteType: "text", mysqlType: "varchar(128)"},
			{name: "protocol", sqliteType: "text", mysqlType: "varchar(16)"},
			{name: "connection_kind", sqliteType: "text", mysqlType: "varchar(16)"},
			{name: "connection_id", sqliteType: "integer", mysqlType: "bigint"},
			{name: "client_addr", sqliteType: "text", mysqlType: "varchar(128)"},
			{name: "format", sqliteType: "text", mysqlType: "varchar(16)"},
			{name: "status", sqliteType: "text", mysqlType: "varchar(16)"},
			{name: "file_name", sqliteType: "text", mysqlType: "varchar(255)"},
			{name: "packet_count", sqliteType: "integer", mysqlType: "bigint", defaultValue: "0"},
			{name: "byte_count", sqliteType: "integer", mysqlType: "bigint", defaultValue: "0"},
			// MySQL 的 TEXT 列不能写 DEFAULT ''，因此该列只在 SQLite 侧保留默认值。
			{name: "error", sqliteType: "text", mysqlType: "text", defaultValue: "''", mysqlDefault: stringPtr("")},
			{name: "started_at", sqliteType: "text", mysqlType: "datetime(6)"},
			{name: "stopped_at", sqliteType: "text", mysqlType: "datetime(6)", nullable: true},
		},
	},
}

// schemaDefinitions 把同一份 logicalTables 投影为各方言实际使用的表定义，
// 只额外携带方言特有的选项，避免维护两份完整表结构。
var schemaDefinitions = map[string]schemaDefinition{
	"sqlite": {
		tables: resolveTables("sqlite", logicalTables),
	},
	"mysql": {
		tables:       resolveTables("mysql", logicalTables),
		tableOptions: mysqlTableOptions,
	},
}

// resolveTables 按方言投影表定义。
func resolveTables(databaseType string, tables []logicalTableSpec) []tableSpec {
	resolved := make([]tableSpec, 0, len(tables))
	for _, table := range tables {
		resolved = append(resolved, resolveTable(databaseType, table))
	}

	return resolved
}

func resolveTable(databaseType string, table logicalTableSpec) tableSpec {
	columns := make([]columnSpec, 0, len(table.columns))
	for _, column := range table.columns {
		columns = append(columns, column.resolve(databaseType))
	}

	return tableSpec{
		name:          table.name,
		columns:       columns,
		indexes:       resolveIndexes(databaseType, table.indexes),
		uniqueIndexes: resolveIndexes(databaseType, table.uniqueIndexes),
	}
}

func (column logicalColumnSpec) resolve(databaseType string) columnSpec {
	resolved := columnSpec{
		name:         column.name,
		nullable:     column.nullable,
		primaryKey:   column.primaryKey,
		defaultValue: column.defaultValue,
	}

	switch databaseType {
	case "sqlite":
		resolved.columnType = column.sqliteType
	case "mysql":
		resolved.columnType = column.mysqlType
		resolved.autoIncrement = column.mysqlAutoIncrement
		if column.mysqlDefault != nil {
			resolved.defaultValue = *column.mysqlDefault
		}
	}

	return resolved
}

func resolveIndexes(databaseType string, indexes []logicalIndexSpec) []indexSpec {
	resolved := make([]indexSpec, 0, len(indexes))
	for _, index := range indexes {
		name := index.name
		// SQLite 保留空名称以生成表内匿名 UNIQUE；MySQL 必须使用显式名称。
		if databaseType == "mysql" && name == "" {
			name = index.mysqlName
		}
		resolved = append(resolved, indexSpec{
			name:    name,
			columns: append([]string(nil), index.columns...),
		})
	}

	return resolved
}
