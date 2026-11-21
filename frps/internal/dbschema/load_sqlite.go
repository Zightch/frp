package dbschema

import (
	"context"
	"fmt"
	"strings"

	"github.com/zightch/frp/frps/internal/storage"
)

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
