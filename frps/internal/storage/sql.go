package storage

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const defaultObjectID = "default"

// TimestampLayout 是数据库 TEXT / DATETIME(6) 列统一使用的时间格式。
const TimestampLayout = "2006-01-02 15:04:05.000000"

type Row map[string]any

// RowValue 从行中读取指定列。先按 key 精确匹配，未命中时再按大小写不敏感匹配，
// 以兼容 SQLite 与 MySQL 返回列名大小写不一致的情况。
func RowValue(row Row, key string) (any, bool) {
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

// RowString 读取文本列：string 与 []byte 原样返回，time.Time 按 UTC 格式化为
// TimestampLayout，其余类型使用 fmt.Sprint。缺失或 NULL 返回空串。
func RowString(row Row, key string) string {
	value, ok := RowValue(row, key)
	if !ok || value == nil {
		return ""
	}

	switch typed := value.(type) {
	case string:
		return typed
	case []byte:
		return string(typed)
	case time.Time:
		return typed.UTC().Format(TimestampLayout)
	default:
		return fmt.Sprint(typed)
	}
}

// RowTimeString 读取时间列的文本表示：time.Time 按 UTC 格式化为 TimestampLayout；
// string 与 []byte 去除首尾空白后原样返回，不做格式解析或校验。缺失或 NULL 返回空串。
func RowTimeString(row Row, key string) string {
	value, ok := RowValue(row, key)
	if !ok || value == nil {
		return ""
	}

	switch typed := value.(type) {
	case time.Time:
		return typed.UTC().Format(TimestampLayout)
	case string:
		return strings.TrimSpace(typed)
	case []byte:
		return strings.TrimSpace(string(typed))
	default:
		return fmt.Sprint(typed)
	}
}

// RowInt64 读取整数列：支持有符号/无符号整数、bool、float32/float64，以及可解析的
// string 与 []byte（均会去除首尾空白）。缺失或 NULL 返回 0；类型不支持或解析失败返回错误。
func RowInt64(row Row, key string) (int64, error) {
	value, ok := RowValue(row, key)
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
	case float32:
		return int64(typed), nil
	case float64:
		return int64(typed), nil
	case string:
		return strconv.ParseInt(strings.TrimSpace(typed), 10, 64)
	case []byte:
		return strconv.ParseInt(strings.TrimSpace(string(typed)), 10, 64)
	default:
		return 0, fmt.Errorf("unsupported numeric value %T", value)
	}
}

// RowBool 读取布尔列：先按整数解析（非 0 即 true）；失败时按文本解析，接受
// "", "0", "false", "no" 与 "1", "true", "yes"（大小写不敏感）。
func RowBool(row Row, key string) (bool, error) {
	value, err := RowInt64(row, key)
	if err == nil {
		return value != 0, nil
	}

	switch strings.ToLower(strings.TrimSpace(RowString(row, key))) {
	case "", "0", "false", "no":
		return false, nil
	case "1", "true", "yes":
		return true, nil
	default:
		return false, err
	}
}

// ParseTimestamp 解析数据库时间文本，依次尝试 TimestampLayout、RFC3339Nano 与
// "2006-01-02 15:04:05"。空串或无法解析时返回零值，成功结果统一为 UTC。
func ParseTimestamp(value string) time.Time {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}
	}

	for _, layout := range []string{
		TimestampLayout,
		time.RFC3339Nano,
		"2006-01-02 15:04:05",
	} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed.UTC()
		}
	}

	return time.Time{}
}

// RowTime 读取时间列：time.Time 统一转为 UTC；string 与 []byte 交给 ParseTimestamp
// 解析；其余类型先 fmt.Sprint 再解析。缺失、NULL 或无法解析时返回零值。
// 该实现合并了原先散落在各 repository 的同名辅助函数，保留的共同语义为：
// time.Time 不做布局转换、文本允许首尾空白、解析失败返回零值而不报错。
func RowTime(row Row, key string) time.Time {
	value, ok := RowValue(row, key)
	if !ok || value == nil {
		return time.Time{}
	}

	switch typed := value.(type) {
	case time.Time:
		return typed.UTC()
	case string:
		return ParseTimestamp(typed)
	case []byte:
		return ParseTimestamp(string(typed))
	default:
		return ParseTimestamp(fmt.Sprint(typed))
	}
}

type Result struct {
	Columns         []string
	Rows            []Row
	RowsAffected    int64
	LastInsertID    int64
	HasLastInsertID bool
}

type Conn interface {
	QueryContext(ctx context.Context, cmd string, args ...any) (Result, error)
	Query(cmd string, args ...any) (Result, error)
	QueryOneContext(ctx context.Context, cmd string, args ...any) (Row, error)
	QueryOne(cmd string, args ...any) (Row, error)
	ExecContext(ctx context.Context, cmd string, args ...any) (Result, error)
	Exec(cmd string, args ...any) (Result, error)
	ExecuteContext(ctx context.Context, cmd string, args ...any) (Result, error)
	Execute(cmd string, args ...any) (Result, error)
}

type SQL struct {
	objectID string

	mu   sync.RWMutex
	conn *sql.DB
}

type Tx struct {
	parent *SQL

	mu   sync.RWMutex
	conn *sql.Tx
}

type queryRunner interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

type execRunner interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

type queryExecRunner interface {
	queryRunner
	execRunner
}

var (
	sqlInstances   = make(map[string]*SQL)
	sqlInstancesMu sync.Mutex
)

var (
	_ Conn = (*SQL)(nil)
	_ Conn = (*Tx)(nil)
)

func NewSQL(objectID string) *SQL {
	objectID = strings.TrimSpace(objectID)
	if objectID == "" {
		objectID = defaultObjectID
	}

	sqlInstancesMu.Lock()
	defer sqlInstancesMu.Unlock()

	instance, exists := sqlInstances[objectID]
	if !exists {
		instance = &SQL{objectID: objectID}
		sqlInstances[objectID] = instance
	}

	return instance
}

func NewSQLWithConn(objectID string, conn *sql.DB) (*SQL, error) {
	store := NewSQL(objectID)
	if err := store.SetConn(conn); err != nil {
		return nil, err
	}

	return store, nil
}

func (s *SQL) ObjectID() string {
	return s.objectID
}

func (s *SQL) Raw() *sql.DB {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.conn
}

func (s *SQL) SetConn(conn *sql.DB) error {
	if conn == nil {
		return fmt.Errorf("database conn is nil")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.conn != nil && s.conn != conn {
		return fmt.Errorf("database already set")
	}

	s.conn = conn
	return nil
}

func (s *SQL) Ping() error {
	return s.PingContext(context.Background())
}

func (s *SQL) PingContext(ctx context.Context) error {
	ctx = ensureContext(ctx)

	conn, err := s.rawConn()
	if err != nil {
		return err
	}

	return conn.PingContext(ctx)
}

func (s *SQL) Begin() (*Tx, error) {
	return s.BeginTx(context.Background(), nil)
}

func (s *SQL) BeginTx(ctx context.Context, options *sql.TxOptions) (*Tx, error) {
	ctx = ensureContext(ctx)

	conn, err := s.rawConn()
	if err != nil {
		return nil, err
	}

	tx, err := conn.BeginTx(ctx, options)
	if err != nil {
		return nil, err
	}

	return &Tx{
		parent: s,
		conn:   tx,
	}, nil
}

func (s *SQL) WithTx(fn func(*Tx) error) error {
	return s.WithTxContext(context.Background(), nil, fn)
}

func (s *SQL) WithTxContext(ctx context.Context, options *sql.TxOptions, fn func(*Tx) error) error {
	ctx = ensureContext(ctx)

	tx, err := s.BeginTx(ctx, options)
	if err != nil {
		return err
	}

	if err := fn(tx); err != nil {
		if rollbackErr := tx.Rollback(); rollbackErr != nil && rollbackErr != sql.ErrTxDone {
			return fmt.Errorf("rollback transaction: %w (original error: %v)", rollbackErr, err)
		}
		return err
	}

	return tx.Commit()
}

func (s *SQL) Query(cmd string, args ...any) (Result, error) {
	return s.QueryContext(context.Background(), cmd, args...)
}

func (s *SQL) QueryContext(ctx context.Context, cmd string, args ...any) (Result, error) {
	ctx = ensureContext(ctx)

	conn, err := s.rawConn()
	if err != nil {
		return Result{}, err
	}

	return queryContext(ctx, conn, cmd, args...)
}

func (s *SQL) QueryOne(cmd string, args ...any) (Row, error) {
	return s.QueryOneContext(context.Background(), cmd, args...)
}

func (s *SQL) QueryOneContext(ctx context.Context, cmd string, args ...any) (Row, error) {
	ctx = ensureContext(ctx)

	conn, err := s.rawConn()
	if err != nil {
		return nil, err
	}

	return queryOneContext(ctx, conn, cmd, args...)
}

func (s *SQL) Exec(cmd string, args ...any) (Result, error) {
	return s.ExecContext(context.Background(), cmd, args...)
}

func (s *SQL) ExecContext(ctx context.Context, cmd string, args ...any) (Result, error) {
	ctx = ensureContext(ctx)

	conn, err := s.rawConn()
	if err != nil {
		return Result{}, err
	}

	return execContext(ctx, conn, cmd, args...)
}

func (s *SQL) Execute(cmd string, args ...any) (Result, error) {
	return s.ExecuteContext(context.Background(), cmd, args...)
}

func (s *SQL) ExecuteContext(ctx context.Context, cmd string, args ...any) (Result, error) {
	ctx = ensureContext(ctx)

	conn, err := s.rawConn()
	if err != nil {
		return Result{}, err
	}

	return executeContext(ctx, conn, cmd, args...)
}

func (s *SQL) Close() {
	s.mu.Lock()
	conn := s.conn
	s.conn = nil
	s.mu.Unlock()

	if conn != nil {
		_ = conn.Close()
	}
}

func (s *SQL) rawConn() (*sql.DB, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if s.conn == nil {
		return nil, fmt.Errorf("database not open")
	}

	return s.conn, nil
}

func (tx *Tx) Parent() *SQL {
	return tx.parent
}

func (tx *Tx) Raw() *sql.Tx {
	tx.mu.RLock()
	defer tx.mu.RUnlock()

	return tx.conn
}

func (tx *Tx) Query(cmd string, args ...any) (Result, error) {
	return tx.QueryContext(context.Background(), cmd, args...)
}

func (tx *Tx) QueryContext(ctx context.Context, cmd string, args ...any) (Result, error) {
	ctx = ensureContext(ctx)

	conn, err := tx.rawConn()
	if err != nil {
		return Result{}, err
	}

	return queryContext(ctx, conn, cmd, args...)
}

func (tx *Tx) QueryOne(cmd string, args ...any) (Row, error) {
	return tx.QueryOneContext(context.Background(), cmd, args...)
}

func (tx *Tx) QueryOneContext(ctx context.Context, cmd string, args ...any) (Row, error) {
	ctx = ensureContext(ctx)

	conn, err := tx.rawConn()
	if err != nil {
		return nil, err
	}

	return queryOneContext(ctx, conn, cmd, args...)
}

func (tx *Tx) Exec(cmd string, args ...any) (Result, error) {
	return tx.ExecContext(context.Background(), cmd, args...)
}

func (tx *Tx) ExecContext(ctx context.Context, cmd string, args ...any) (Result, error) {
	ctx = ensureContext(ctx)

	conn, err := tx.rawConn()
	if err != nil {
		return Result{}, err
	}

	return execContext(ctx, conn, cmd, args...)
}

func (tx *Tx) Execute(cmd string, args ...any) (Result, error) {
	return tx.ExecuteContext(context.Background(), cmd, args...)
}

func (tx *Tx) ExecuteContext(ctx context.Context, cmd string, args ...any) (Result, error) {
	ctx = ensureContext(ctx)

	conn, err := tx.rawConn()
	if err != nil {
		return Result{}, err
	}

	return executeContext(ctx, conn, cmd, args...)
}

func (tx *Tx) Commit() error {
	tx.mu.Lock()
	conn := tx.conn
	tx.conn = nil
	tx.mu.Unlock()

	if conn == nil {
		return sql.ErrTxDone
	}

	return conn.Commit()
}

func (tx *Tx) Rollback() error {
	tx.mu.Lock()
	conn := tx.conn
	tx.conn = nil
	tx.mu.Unlock()

	if conn == nil {
		return sql.ErrTxDone
	}

	return conn.Rollback()
}

func (tx *Tx) rawConn() (*sql.Tx, error) {
	tx.mu.RLock()
	defer tx.mu.RUnlock()

	if tx.conn == nil {
		return nil, sql.ErrTxDone
	}

	return tx.conn, nil
}

func (r Result) First() (Row, bool) {
	if len(r.Rows) == 0 {
		return nil, false
	}

	return r.Rows[0], true
}

func executeContext(ctx context.Context, conn queryExecRunner, cmd string, args ...any) (Result, error) {
	if statementReturnsRows(cmd) {
		return queryContext(ctx, conn, cmd, args...)
	}

	return execContext(ctx, conn, cmd, args...)
}

func queryContext(ctx context.Context, conn queryRunner, cmd string, args ...any) (Result, error) {
	cmd = strings.TrimSpace(cmd)
	if cmd == "" {
		return Result{}, fmt.Errorf("query is required")
	}

	rows, err := conn.QueryContext(ctx, cmd, args...)
	if err != nil {
		return Result{}, err
	}
	defer rows.Close()

	return readRows(rows)
}

func queryOneContext(ctx context.Context, conn queryRunner, cmd string, args ...any) (Row, error) {
	result, err := queryContext(ctx, conn, cmd, args...)
	if err != nil {
		return nil, err
	}

	row, ok := result.First()
	if !ok {
		return nil, sql.ErrNoRows
	}

	return row, nil
}

func execContext(ctx context.Context, conn execRunner, cmd string, args ...any) (Result, error) {
	cmd = strings.TrimSpace(cmd)
	if cmd == "" {
		return Result{}, fmt.Errorf("query is required")
	}

	result, err := conn.ExecContext(ctx, cmd, args...)
	if err != nil {
		return Result{}, err
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return Result{}, err
	}

	execResult := Result{RowsAffected: rowsAffected}
	if lastInsertID, err := result.LastInsertId(); err == nil {
		execResult.LastInsertID = lastInsertID
		execResult.HasLastInsertID = true
	}

	return execResult, nil
}

func readRows(rows *sql.Rows) (Result, error) {
	columns, err := rows.Columns()
	if err != nil {
		return Result{}, err
	}

	result := Result{
		Columns: append([]string(nil), columns...),
		Rows:    make([]Row, 0),
	}

	for rows.Next() {
		values := make([]any, len(columns))
		valuePointers := make([]any, len(columns))
		for index := range values {
			valuePointers[index] = &values[index]
		}

		if err := rows.Scan(valuePointers...); err != nil {
			return Result{}, err
		}

		row := make(Row, len(columns))
		for index, column := range columns {
			row[column] = normalizeValue(values[index])
		}
		result.Rows = append(result.Rows, row)
	}

	if err := rows.Err(); err != nil {
		return Result{}, err
	}

	return result, nil
}

func normalizeValue(value any) any {
	byteValue, ok := value.([]byte)
	if !ok {
		return value
	}

	copiedValue := append([]byte(nil), byteValue...)
	if utf8.Valid(copiedValue) {
		return string(copiedValue)
	}

	return copiedValue
}

func statementReturnsRows(cmd string) bool {
	switch leadingKeyword(cmd) {
	case "select", "show", "describe", "desc", "explain", "pragma", "with":
		return true
	case "insert", "update", "delete":
		return strings.Contains(strings.ToLower(cmd), " returning ")
	default:
		return false
	}
}

func leadingKeyword(cmd string) string {
	cmd = strings.TrimSpace(cmd)
	for cmd != "" {
		switch {
		case strings.HasPrefix(cmd, "--"):
			nextLine := strings.IndexByte(cmd, '\n')
			if nextLine == -1 {
				return ""
			}
			cmd = strings.TrimSpace(cmd[nextLine+1:])
		case strings.HasPrefix(cmd, "/*"):
			commentEnd := strings.Index(cmd, "*/")
			if commentEnd == -1 {
				return ""
			}
			cmd = strings.TrimSpace(cmd[commentEnd+2:])
		default:
			fields := strings.Fields(cmd)
			if len(fields) == 0 {
				return ""
			}
			return strings.ToLower(fields[0])
		}
	}

	return ""
}

func ensureContext(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}

	return ctx
}
