package dbschema

import (
	"context"
	"slices"
	"strings"

	"github.com/zightch/frp/frps/internal/storage"
)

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
