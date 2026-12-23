package udplimits

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/zightch/frp/frps/internal/storage"
)

const (
	DefaultGlobal = 16384
	DefaultTunnel = 4096
)

var ErrInvalid = errors.New("max_udp_sessions must be a positive 32-bit unsigned integer")

// Publish the new global limit only after the transaction commits.
type Service struct {
	store   *storage.SQL
	mu      sync.Mutex
	current atomic.Uint32
}

func New(ctx context.Context, store *storage.SQL) (*Service, error) {
	s := &Service{store: store}
	row, err := store.QueryOneContext(ctx, "SELECT max_sessions FROM udp_session_limits WHERE id = 0")
	if errors.Is(err, sql.ErrNoRows) {
		s.current.Store(DefaultGlobal)
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load global UDP session limit: %w", err)
	}
	value, err := decode(row)
	if err != nil {
		return nil, err
	}
	s.current.Store(value)
	return s, nil
}

func (s *Service) Current() uint32 {
	if s == nil {
		return DefaultGlobal
	}
	return s.current.Load()
}

func (s *Service) Update(ctx context.Context, value uint32) error {
	if value == 0 {
		return ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if value == s.Current() {
		return nil
	}
	err := s.store.WithTxContext(ctx, nil, func(tx *storage.Tx) error {
		return replace(ctx, tx, 0, value)
	})
	if err == nil {
		s.current.Store(value)
	}
	return err
}

// SaveTunnel runs inside the tunnel transaction. Preserve overrides on edits by older clients.
func SaveTunnel(ctx context.Context, tx *storage.Tx, id int64, udp bool, value *uint32) error {
	if id <= 0 {
		return fmt.Errorf("invalid tunnel id %d", id)
	}
	if !udp {
		return replace(ctx, tx, id, 0)
	}
	if value == nil {
		return nil
	}
	if *value == 0 {
		return ErrInvalid
	}
	return replace(ctx, tx, id, *value)
}

func replace(ctx context.Context, tx *storage.Tx, id int64, value uint32) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM udp_session_limits WHERE id = ?", id); err != nil {
		return err
	}
	if value == 0 {
		return nil
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO udp_session_limits (id, max_sessions) VALUES (?, ?)", id, value)
	return err
}

func Tunnel(row storage.Row) (uint32, error) {
	if v, ok := storage.RowValue(row, "max_sessions"); !ok || v == nil {
		return DefaultTunnel, nil
	}
	return decode(row)
}

func decode(row storage.Row) (uint32, error) {
	n, err := storage.RowInt64(row, "max_sessions")
	if err != nil || n < 1 || n > 1<<32-1 {
		return 0, ErrInvalid
	}
	return uint32(n), nil
}
