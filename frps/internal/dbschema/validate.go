package dbschema

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/zightch/frp/frps/internal/storage"
)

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

func Ensure(ctx context.Context, store *storage.SQL, databaseType string) error {
	databaseType = normalizeDatabaseType(databaseType)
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

func uniqueIndexSignature(columns []string) string {
	normalized := make([]string, 0, len(columns))
	for _, column := range columns {
		normalized = append(normalized, strings.ToLower(strings.TrimSpace(column)))
	}
	return strings.Join(normalized, ",")
}
