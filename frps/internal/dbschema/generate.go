package dbschema

import (
	"fmt"
	"strings"
)

// normalizeDatabaseType 统一数据库类型的大小写与空白。
func normalizeDatabaseType(databaseType string) string {
	return strings.ToLower(strings.TrimSpace(databaseType))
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
	databaseType = normalizeDatabaseType(databaseType)
	definition, ok := schemaDefinitions[databaseType]
	if !ok {
		return "", fmt.Errorf("unsupported database type %q", databaseType)
	}

	switch databaseType {
	case "sqlite":
		return createSQLiteTableSQL(table)
	case "mysql":
		return createMySQLTableSQL(table, definition.tableOptions)
	default:
		return "", fmt.Errorf("unsupported database type %q", databaseType)
	}
}

// createIndexSQL 生成独立的索引语句。MySQL 的索引内联在 CREATE TABLE 中，避免重复启动时创建索引失败。
func createIndexSQL(databaseType string, table tableSpec) ([]string, error) {
	switch normalizeDatabaseType(databaseType) {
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

func createMySQLTableSQL(table tableSpec, tableOptions string) (string, error) {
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
		"CREATE TABLE IF NOT EXISTS %s (\n%s\n)%s",
		mysqlIdentifier(table.name),
		strings.Join(lines, ",\n"),
		tableOptions,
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

func sqliteIdentifier(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

func mysqlIdentifier(name string) string {
	return "`" + strings.ReplaceAll(name, "`", "``") + "`"
}
