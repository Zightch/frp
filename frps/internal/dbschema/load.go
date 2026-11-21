package dbschema

import (
	"context"
	"fmt"

	"github.com/zightch/frp/frps/internal/storage"
)

func loadTableState(ctx context.Context, store *storage.SQL, databaseType, tableName string) (tableState, error) {
	switch normalizeDatabaseType(databaseType) {
	case "sqlite":
		return loadSQLiteTableState(ctx, store, tableName)
	case "mysql":
		return loadMySQLTableState(ctx, store, tableName)
	default:
		return tableState{}, fmt.Errorf("unsupported database type %q", databaseType)
	}
}
