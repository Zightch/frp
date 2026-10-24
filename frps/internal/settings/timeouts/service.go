package timeouts

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/zightch/frp/frps/internal/storage"
)

type ServiceOptions struct {
	Now func() time.Time
}

type State struct {
	Values    Values
	Defaults  Values
	Bounds    map[string]Bound
	UpdatedAt time.Time
	Persisted bool
}

type Service struct {
	repo     *repository
	provider *Provider
	now      func() time.Time

	mu sync.Mutex
}

func NewService(store *storage.SQL, options ServiceOptions) (*Service, error) {
	if store == nil {
		return nil, fmt.Errorf("timeout settings store is nil")
	}

	now := options.Now
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}

	service := &Service{
		repo: newRepository(store),
		now:  now,
	}
	values, _, _, err := service.repo.load(context.Background())
	if err != nil {
		return nil, err
	}
	service.provider = NewProvider(values)
	return service, nil
}

func (s *Service) Provider() *Provider {
	if s == nil {
		return nil
	}
	return s.provider
}

func (s *Service) Current(ctx context.Context) (State, error) {
	if s == nil || s.repo == nil {
		return State{}, fmt.Errorf("timeout settings service is nil")
	}

	values, updatedAt, persisted, err := s.repo.load(ctx)
	if err != nil {
		return State{}, err
	}
	return newState(values, updatedAt, persisted), nil
}

func (s *Service) Update(ctx context.Context, values Values) (State, error) {
	if s == nil || s.repo == nil {
		return State{}, fmt.Errorf("timeout settings service is nil")
	}
	if err := values.Validate(); err != nil {
		return State{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	before, updatedAt, persisted, err := s.repo.load(ctx)
	if err != nil {
		return State{}, err
	}
	if before.Equal(values) {
		return newState(before, updatedAt, persisted), nil
	}

	entry, err := s.repo.save(ctx, before, values, s.now())
	if err != nil {
		return State{}, err
	}
	s.provider.Store(values)
	return newState(values, entry.CreatedAt, true), nil
}

func (s *Service) Reset(ctx context.Context) (State, error) {
	return s.Update(ctx, Defaults())
}

func (s *Service) History(ctx context.Context) ([]HistoryEntry, error) {
	if s == nil || s.repo == nil {
		return nil, fmt.Errorf("timeout settings service is nil")
	}
	return s.repo.history(ctx)
}

func (s *Service) HistoryByVersion(ctx context.Context, version int64) (HistoryEntry, error) {
	if s == nil || s.repo == nil {
		return HistoryEntry{}, fmt.Errorf("timeout settings service is nil")
	}
	return s.repo.historyByVersion(ctx, version)
}

func (s *Service) Restore(ctx context.Context, version int64) (State, error) {
	entry, err := s.HistoryByVersion(ctx, version)
	if err != nil {
		return State{}, err
	}
	return s.Update(ctx, entry.Before)
}

func newState(values Values, updatedAt time.Time, persisted bool) State {
	return State{
		Values:    values,
		Defaults:  Defaults(),
		Bounds:    Bounds(),
		UpdatedAt: updatedAt,
		Persisted: persisted,
	}
}
