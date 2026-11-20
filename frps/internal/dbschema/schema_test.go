package dbschema

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	"github.com/zightch/frp/frps/internal/storage"
	_ "github.com/zightch/frp/frps/internal/storage/drivers"
	"github.com/zightch/frp/frps/internal/testdb"
)

// legacySQLiteBootstrap 是改造前手写在 schema.go 中的 SQLite 建表语句，
// 用于验证旧库升级后仍能通过 tableSpec 校验。
const legacySQLiteBootstrap = `
CREATE TABLE IF NOT EXISTS proxy_groups (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	name TEXT NOT NULL UNIQUE,
	client_id TEXT NOT NULL UNIQUE,
	client_secret_hash TEXT NOT NULL,
	effective_ip TEXT NOT NULL,
	enabled INTEGER NOT NULL DEFAULT 1,
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS tunnels (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	group_id INTEGER NOT NULL,
	name TEXT NOT NULL,
	protocol TEXT NOT NULL,
	remote_type TEXT NOT NULL,
	remote_start INTEGER NOT NULL,
	remote_end INTEGER NOT NULL,
	local_host TEXT NOT NULL,
	local_start INTEGER NOT NULL,
	local_end INTEGER NOT NULL,
	enabled INTEGER NOT NULL DEFAULT 1,
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	UNIQUE(group_id, name)
);
CREATE TABLE IF NOT EXISTS rate_policies (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	name TEXT NOT NULL,
	mode TEXT NOT NULL,
	downlink_bps INTEGER NOT NULL,
	uplink_bps INTEGER NOT NULL,
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS uk_rate_policies_name ON rate_policies (name);
CREATE TABLE IF NOT EXISTS rate_policy_bindings (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	rate_policy_id INTEGER NOT NULL,
	tunnel_id INTEGER NOT NULL,
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_rate_policy_bindings_rate_policy_id ON rate_policy_bindings (rate_policy_id);
CREATE UNIQUE INDEX IF NOT EXISTS uk_rate_policy_bindings_tunnel_id ON rate_policy_bindings (tunnel_id);
CREATE TABLE IF NOT EXISTS certificate_assets (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	name TEXT NOT NULL,
	remark TEXT NOT NULL,
	source TEXT NOT NULL,
	asset_type TEXT NOT NULL,
	format_type TEXT NOT NULL,
	crt TEXT NOT NULL,
	crt_hash TEXT NOT NULL,
	key TEXT NOT NULL,
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS uk_certificate_assets_name ON certificate_assets (name);
CREATE INDEX IF NOT EXISTS idx_certificate_assets_crt_hash ON certificate_assets (crt_hash);
CREATE TABLE IF NOT EXISTS certificate_asset_relations (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	child_asset_id INTEGER NOT NULL,
	parent_asset_id INTEGER NOT NULL,
	relation_type TEXT NOT NULL,
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS uk_certificate_asset_relations_child_asset_id ON certificate_asset_relations (child_asset_id);
CREATE INDEX IF NOT EXISTS idx_certificate_asset_relations_parent_asset_id ON certificate_asset_relations (parent_asset_id);
CREATE TABLE IF NOT EXISTS certificate_asset_usages (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	usage_type TEXT NOT NULL,
	asset_id INTEGER NOT NULL,
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS uk_certificate_asset_usages_usage_asset ON certificate_asset_usages (usage_type, asset_id);
CREATE INDEX IF NOT EXISTS idx_certificate_asset_usages_asset_id ON certificate_asset_usages (asset_id);
CREATE TABLE IF NOT EXISTS timeout_settings (
	id INTEGER PRIMARY KEY,
	control_read_ms INTEGER NOT NULL,
	control_write_ms INTEGER NOT NULL,
	control_challenge_ttl_ms INTEGER NOT NULL,
	heartbeat_interval_ms INTEGER NOT NULL,
	tcp_work_acquire_wait_ms INTEGER NOT NULL,
	udp_idle_ms INTEGER NOT NULL,
	udp_idle_sweep_ms INTEGER NOT NULL,
	runtime_scan_poll_ms INTEGER NOT NULL,
	network_snapshot_poll_ms INTEGER NOT NULL,
	cert_validate_interval_ms INTEGER NOT NULL,
	management_reload_ms INTEGER NOT NULL,
	shutdown_ms INTEGER NOT NULL,
	http_read_header_ms INTEGER NOT NULL,
	auth_fail_delay_min_ms INTEGER NOT NULL,
	auth_fail_delay_max_ms INTEGER NOT NULL,
	updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS timeout_settings_history (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	version INTEGER NOT NULL,
	before_json TEXT NOT NULL,
	created_at TEXT NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS uk_timeout_settings_history_version ON timeout_settings_history (version);
CREATE TABLE IF NOT EXISTS capture_records (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	group_id INTEGER NOT NULL,
	group_name TEXT NOT NULL,
	tunnel_id INTEGER NOT NULL,
	tunnel_name TEXT NOT NULL,
	protocol TEXT NOT NULL,
	connection_kind TEXT NOT NULL,
	connection_id INTEGER NOT NULL,
	client_addr TEXT NOT NULL,
	format TEXT NOT NULL,
	status TEXT NOT NULL,
	file_name TEXT NOT NULL,
	packet_count INTEGER NOT NULL DEFAULT 0,
	byte_count INTEGER NOT NULL DEFAULT 0,
	error TEXT NOT NULL DEFAULT '',
	started_at TEXT NOT NULL,
	stopped_at TEXT
)
`

func openSQLiteMemoryStore(t *testing.T) (*storage.SQL, *sql.DB) {
	t.Helper()

	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open sqlite memory database: %v", err)
	}
	// 内存库只在单个连接内可见，限制连接数避免 database/sql 切换到新连接。
	db.SetMaxOpenConns(1)
	t.Cleanup(func() {
		_ = db.Close()
	})

	store, err := storage.NewSQLWithConn(t.Name(), db)
	if err != nil {
		t.Fatalf("create store: %v", err)
	}

	return store, db
}

func TestGeneratedSQLiteSchemaBootstrapsAndValidates(t *testing.T) {
	store, db := openSQLiteMemoryStore(t)
	ctx := context.Background()

	if err := Ensure(ctx, store, "sqlite"); err != nil {
		t.Fatalf("ensure generated sqlite schema: %v", err)
	}

	definition := schemaDefinitions["sqlite"]
	for _, table := range definition.tables {
		state, err := loadTableState(ctx, store, "sqlite", table.name)
		if err != nil {
			t.Fatalf("load table state %s: %v", table.name, err)
		}
		if err := validateTable(table, state); err != nil {
			t.Fatalf("validate generated table %s: %v", table.name, err)
		}
	}

	var tableCount int
	if err := db.QueryRowContext(
		ctx,
		"SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'",
	).Scan(&tableCount); err != nil {
		t.Fatalf("count sqlite tables: %v", err)
	}
	if tableCount != len(definition.tables) {
		t.Fatalf("table count mismatch: got %d want %d", tableCount, len(definition.tables))
	}

	var indexCount int
	if err := db.QueryRowContext(
		ctx,
		"SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name NOT LIKE 'sqlite_%'",
	).Scan(&indexCount); err != nil {
		t.Fatalf("count sqlite indexes: %v", err)
	}
	expectedIndexCount := 0
	for _, table := range definition.tables {
		expectedIndexCount += len(table.indexes)
		for _, index := range table.uniqueIndexes {
			if index.name != "" {
				expectedIndexCount++
			}
		}
	}
	if indexCount != expectedIndexCount {
		t.Fatalf("explicit index count mismatch: got %d want %d", indexCount, expectedIndexCount)
	}
}

func TestGeneratedSQLiteSchemaPreservesDefaults(t *testing.T) {
	store, _ := openSQLiteMemoryStore(t)
	ctx := context.Background()

	if err := Ensure(ctx, store, "sqlite"); err != nil {
		t.Fatalf("ensure generated sqlite schema: %v", err)
	}

	if _, err := store.ExecContext(
		ctx,
		`INSERT INTO proxy_groups (name, client_id, client_secret_hash, effective_ip, created_at, updated_at)
		 VALUES ('group-a', 'client-a', 'hash-a', '127.0.0.1', '2026-01-01', '2026-01-01')`,
	); err != nil {
		t.Fatalf("insert proxy group: %v", err)
	}
	enabled, err := store.QueryOne("SELECT enabled FROM proxy_groups WHERE name = 'group-a'")
	if err != nil {
		t.Fatalf("select proxy group: %v", err)
	}
	if value, err := storage.RowInt64(enabled, "enabled"); err != nil || value != 1 {
		t.Fatalf("unexpected enabled default: value=%v err=%v", value, err)
	}

	if _, err := store.ExecContext(
		ctx,
		`INSERT INTO capture_records (
			group_id, group_name, tunnel_id, tunnel_name, protocol, connection_kind,
			connection_id, client_addr, format, status, file_name, started_at
		) VALUES (1, 'group-a', 1, 'tunnel-a', 'tcp', 'proxy', 1, '127.0.0.1', 'pcap', 'stopped', 'a.pcap', '2026-01-01')`,
	); err != nil {
		t.Fatalf("insert capture record: %v", err)
	}
	record, err := store.QueryOne(
		"SELECT packet_count, byte_count, error FROM capture_records WHERE file_name = 'a.pcap'",
	)
	if err != nil {
		t.Fatalf("select capture record: %v", err)
	}
	packetCount, err := storage.RowInt64(record, "packet_count")
	if err != nil || packetCount != 0 {
		t.Fatalf("unexpected packet_count default: value=%v err=%v", packetCount, err)
	}
	byteCount, err := storage.RowInt64(record, "byte_count")
	if err != nil || byteCount != 0 {
		t.Fatalf("unexpected byte_count default: value=%v err=%v", byteCount, err)
	}
	if value := storage.RowString(record, "error"); value != "" {
		t.Fatalf("unexpected error default: %q", value)
	}
}

func TestGeneratedSQLiteSchemaUpgradesLegacyDatabase(t *testing.T) {
	store, _ := openSQLiteMemoryStore(t)
	ctx := context.Background()

	if _, err := store.ExecContext(ctx, legacySQLiteBootstrap); err != nil {
		t.Fatalf("apply legacy sqlite schema: %v", err)
	}
	if _, err := store.ExecContext(
		ctx,
		`INSERT INTO proxy_groups (name, client_id, client_secret_hash, effective_ip, created_at, updated_at)
		 VALUES ('legacy-group', 'legacy-client', 'legacy-hash', '127.0.0.1', '2025-01-01', '2025-01-01')`,
	); err != nil {
		t.Fatalf("insert legacy row: %v", err)
	}

	if err := Ensure(ctx, store, "sqlite"); err != nil {
		t.Fatalf("ensure schema on legacy database: %v", err)
	}

	row, err := store.QueryOne("SELECT client_secret_hash FROM proxy_groups WHERE name = 'legacy-group'")
	if err != nil {
		t.Fatalf("select legacy row: %v", err)
	}
	if value := storage.RowString(row, "client_secret_hash"); value != "legacy-hash" {
		t.Fatalf("legacy row was not preserved: %q", value)
	}
}

// TestGeneratedMySQLSchemaBootstrapsAndValidates 在真实 MySQL 上执行 tableSpec
// 生成的 DDL，验证建表、幂等重复启动以及 information_schema 回读校验。
func TestGeneratedMySQLSchemaBootstrapsAndValidates(t *testing.T) {
	if testdb.MySQLDSN() == "" {
		t.Skipf("%s is not set; skipping real MySQL integration test", testdb.MySQLDSNEnv)
	}

	store, databaseType := testdb.NewStore(t, t.Name(), "dbschema.sqlite")
	if databaseType != "mysql" {
		t.Fatalf("expected mysql test database, got %q", databaseType)
	}
	ctx := context.Background()

	testdb.ResetTables(t, store, databaseType, testdb.FRPSTableNames...)
	t.Cleanup(func() {
		testdb.ResetTables(t, store, databaseType, testdb.FRPSTableNames...)
	})

	if err := Ensure(ctx, store, "mysql"); err != nil {
		t.Fatalf("ensure generated mysql schema: %v", err)
	}
	// 二次调用模拟进程重复启动，建表与回读校验都必须幂等。
	if err := Ensure(ctx, store, "mysql"); err != nil {
		t.Fatalf("ensure generated mysql schema is not idempotent: %v", err)
	}

	definition := schemaDefinitions["mysql"]
	if len(definition.tables) != len(testdb.FRPSTableNames) {
		t.Fatalf(
			"table spec count mismatch: got %d want %d",
			len(definition.tables),
			len(testdb.FRPSTableNames),
		)
	}

	for _, table := range definition.tables {
		state, err := loadMySQLTableState(ctx, store, table.name)
		if err != nil {
			t.Fatalf("load mysql table state %s: %v", table.name, err)
		}
		if err := validateTable(table, state); err != nil {
			t.Fatalf("validate generated mysql table %s: %v", table.name, err)
		}
	}

	result, err := store.QueryContext(
		ctx,
		`SELECT table_name FROM information_schema.tables
		 WHERE table_schema = DATABASE() AND table_type = 'BASE TABLE'`,
	)
	if err != nil {
		t.Fatalf("list mysql tables: %v", err)
	}

	existing := make(map[string]struct{}, len(result.Rows))
	for _, row := range result.Rows {
		tableName := strings.ToLower(strings.TrimSpace(storage.RowString(row, "table_name")))
		existing[tableName] = struct{}{}
	}
	for _, tableName := range testdb.FRPSTableNames {
		if _, ok := existing[strings.ToLower(tableName)]; !ok {
			t.Fatalf("expected table %s to exist in %s", tableName, databaseType)
		}
	}
}

func TestGeneratedMySQLDDLContainsAllColumnsAndIndexes(t *testing.T) {
	definition := schemaDefinitions["mysql"]
	for _, table := range definition.tables {
		statement, err := createTableSQL("mysql", table)
		if err != nil {
			t.Fatalf("generate mysql table %s: %v", table.name, err)
		}

		if !strings.HasPrefix(statement, "CREATE TABLE IF NOT EXISTS `"+table.name+"` (") {
			t.Fatalf("table %s: unexpected create header: %s", table.name, firstLine(statement))
		}
		if !strings.HasSuffix(statement, ") ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci") {
			t.Fatalf("table %s: unexpected table options", table.name)
		}

		for _, column := range table.columns {
			definitionText := mysqlColumnDefinition(column)
			if !strings.Contains(statement, "    "+definitionText) {
				t.Fatalf("table %s: missing column definition %q", table.name, definitionText)
			}
		}
		if !strings.Contains(statement, "    PRIMARY KEY (`id`)") {
			t.Fatalf("table %s: missing primary key", table.name)
		}
		for _, index := range table.uniqueIndexes {
			expected := "    UNIQUE KEY `" + index.name + "` (" + joinQuotedMySQL(index.columns) + ")"
			if !strings.Contains(statement, expected) {
				t.Fatalf("table %s: missing unique index %q", table.name, expected)
			}
		}
		for _, index := range table.indexes {
			expected := "    KEY `" + index.name + "` (" + joinQuotedMySQL(index.columns) + ")"
			if !strings.Contains(statement, expected) {
				t.Fatalf("table %s: missing index %q", table.name, expected)
			}
		}

		indexStatements, err := createIndexSQL("mysql", table)
		if err != nil {
			t.Fatalf("generate mysql index statements for %s: %v", table.name, err)
		}
		if len(indexStatements) != 0 {
			t.Fatalf("table %s: mysql indexes must be inline, got %d statements", table.name, len(indexStatements))
		}
	}
}

func TestGeneratedMySQLReservedColumnIsQuoted(t *testing.T) {
	var table tableSpec
	for _, candidate := range schemaDefinitions["mysql"].tables {
		if candidate.name == "certificate_assets" {
			table = candidate
			break
		}
	}
	if table.name == "" {
		t.Fatal("certificate_assets table spec not found")
	}

	statement, err := createTableSQL("mysql", table)
	if err != nil {
		t.Fatalf("generate certificate_assets ddl: %v", err)
	}
	if !strings.Contains(statement, "`key` MEDIUMTEXT NOT NULL") {
		t.Fatalf("reserved column key is not backtick quoted: %s", statement)
	}
}

func TestBootstrapStatementsComeFromTableSpecs(t *testing.T) {
	for _, databaseType := range []string{"sqlite", "mysql"} {
		definition := schemaDefinitions[databaseType]
		statements, err := bootstrapStatements(databaseType, definition.tables)
		if err != nil {
			t.Fatalf("generate %s bootstrap statements: %v", databaseType, err)
		}

		expectedTableCount := len(definition.tables)
		tableStatements := 0
		indexStatements := 0
		for _, statement := range statements {
			switch {
			case strings.HasPrefix(statement, "CREATE TABLE IF NOT EXISTS "):
				tableStatements++
			case strings.HasPrefix(statement, "CREATE INDEX ") || strings.HasPrefix(statement, "CREATE UNIQUE INDEX "):
				indexStatements++
			default:
				t.Fatalf("%s: unexpected bootstrap statement: %s", databaseType, firstLine(statement))
			}
		}

		if tableStatements != expectedTableCount {
			t.Fatalf("%s: table statement count mismatch: got %d want %d", databaseType, tableStatements, expectedTableCount)
		}

		expectedIndexStatements := 0
		if databaseType == "sqlite" {
			for _, table := range definition.tables {
				expectedIndexStatements += len(table.indexes)
				for _, index := range table.uniqueIndexes {
					if index.name != "" {
						expectedIndexStatements++
					}
				}
			}
		}
		if indexStatements != expectedIndexStatements {
			t.Fatalf(
				"%s: index statement count mismatch: got %d want %d",
				databaseType,
				indexStatements,
				expectedIndexStatements,
			)
		}
	}
}

func firstLine(value string) string {
	if index := strings.IndexByte(value, '\n'); index >= 0 {
		return value[:index]
	}

	return value
}
