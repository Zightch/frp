package timeouts

import (
	"context"
	"testing"
	"time"

	"github.com/zightch/frp/frps/internal/dbschema"
	"github.com/zightch/frp/frps/internal/storage"
	"github.com/zightch/frp/frps/internal/testdb"
)

func newTimeoutTestStore(t *testing.T) *storage.SQL {
	t.Helper()

	store, dbType := testdb.NewStore(t, t.Name(), "timeouts.sqlite")
	testdb.ResetTables(t, store, dbType, testdb.FRPSTableNames...)
	t.Cleanup(func() {
		testdb.ResetTables(t, store, dbType, testdb.FRPSTableNames...)
	})
	if err := dbschema.Ensure(context.Background(), store, dbType); err != nil {
		t.Fatalf("bootstrap timeout test schema: %v", err)
	}
	return store
}

func TestServiceStartsFromDefaults(t *testing.T) {
	store := newTimeoutTestStore(t)
	service, err := NewService(store, ServiceOptions{})
	if err != nil {
		t.Fatalf("create service: %v", err)
	}

	state, err := service.Current(context.Background())
	if err != nil {
		t.Fatalf("load current settings: %v", err)
	}
	if !state.Values.Equal(Defaults()) {
		t.Fatalf("unexpected values: got %+v want %+v", state.Values, Defaults())
	}
	if state.Persisted {
		t.Fatal("expected current settings to be unpersisted")
	}
	if !service.Provider().Current().Equal(Defaults()) {
		t.Fatalf("unexpected provider values: %+v", service.Provider().Current())
	}
}

func TestServiceUpdateWritesHistoryAndSwapsProvider(t *testing.T) {
	store := newTimeoutTestStore(t)
	now := time.Date(2026, 10, 24, 12, 0, 0, 0, time.UTC)
	service, err := NewService(store, ServiceOptions{Now: func() time.Time { return now }})
	if err != nil {
		t.Fatalf("create service: %v", err)
	}

	updated := Defaults()
	updated.ControlRead = 6 * time.Second
	updated.TCPWorkAcquireWait = 300 * time.Millisecond
	updated.AuthFailDelayMax = 6 * time.Second

	state, err := service.Update(context.Background(), updated)
	if err != nil {
		t.Fatalf("update settings: %v", err)
	}
	if !state.Values.Equal(updated) {
		t.Fatalf("unexpected state values: got %+v want %+v", state.Values, updated)
	}
	if !state.Persisted {
		t.Fatal("expected updated settings to be persisted")
	}
	if !service.Provider().Current().Equal(updated) {
		t.Fatalf("provider was not updated: %+v", service.Provider().Current())
	}

	current, err := service.Current(context.Background())
	if err != nil {
		t.Fatalf("reload current settings: %v", err)
	}
	if !current.Values.Equal(updated) {
		t.Fatalf("database was not updated: got %+v want %+v", current.Values, updated)
	}

	history, err := service.History(context.Background())
	if err != nil {
		t.Fatalf("load history: %v", err)
	}
	if len(history) != 1 {
		t.Fatalf("unexpected history length: got %d want 1", len(history))
	}
	if !history[0].Before.Equal(Defaults()) {
		t.Fatalf("unexpected history before values: %+v", history[0].Before)
	}
	if history[0].Version != now.UnixMilli() {
		t.Fatalf("unexpected history version: got %d want %d", history[0].Version, now.UnixMilli())
	}
	if !history[0].CreatedAt.Equal(now) {
		t.Fatalf("unexpected history created at: got %s want %s", history[0].CreatedAt, now)
	}
}

func TestServiceNoopUpdateDoesNotWriteHistory(t *testing.T) {
	store := newTimeoutTestStore(t)
	service, err := NewService(store, ServiceOptions{})
	if err != nil {
		t.Fatalf("create service: %v", err)
	}

	state, err := service.Update(context.Background(), Defaults())
	if err != nil {
		t.Fatalf("update default settings: %v", err)
	}
	if state.Persisted {
		t.Fatal("expected default settings to stay unpersisted")
	}

	history, err := service.History(context.Background())
	if err != nil {
		t.Fatalf("load history: %v", err)
	}
	if len(history) != 0 {
		t.Fatalf("unexpected history length: got %d want 0", len(history))
	}
}

func TestServiceResetAndRestore(t *testing.T) {
	store := newTimeoutTestStore(t)
	now := time.Date(2026, 10, 24, 12, 0, 0, 0, time.UTC)
	service, err := NewService(store, ServiceOptions{Now: func() time.Time {
		now = now.Add(time.Second)
		return now
	}})
	if err != nil {
		t.Fatalf("create service: %v", err)
	}

	first := Defaults()
	first.ControlRead = 6 * time.Second
	if _, err := service.Update(context.Background(), first); err != nil {
		t.Fatalf("first update: %v", err)
	}

	second := first
	second.ControlRead = 7 * time.Second
	if _, err := service.Update(context.Background(), second); err != nil {
		t.Fatalf("second update: %v", err)
	}

	history, err := service.History(context.Background())
	if err != nil {
		t.Fatalf("load history after updates: %v", err)
	}
	if len(history) != 2 {
		t.Fatalf("unexpected history length after updates: got %d want 2", len(history))
	}
	secondVersion := history[0].Version

	state, err := service.Reset(context.Background())
	if err != nil {
		t.Fatalf("reset settings: %v", err)
	}
	if !state.Values.Equal(Defaults()) {
		t.Fatalf("reset did not restore defaults: %+v", state.Values)
	}
	if !service.Provider().Current().Equal(Defaults()) {
		t.Fatalf("reset did not update provider: %+v", service.Provider().Current())
	}

	history, err = service.History(context.Background())
	if err != nil {
		t.Fatalf("load history after reset: %v", err)
	}
	if len(history) != 3 {
		t.Fatalf("unexpected history length after reset: got %d want 3", len(history))
	}
	if !history[0].Before.Equal(second) {
		t.Fatalf("unexpected history before reset: %+v", history[0].Before)
	}

	state, err = service.Restore(context.Background(), secondVersion)
	if err != nil {
		t.Fatalf("restore settings: %v", err)
	}
	if !state.Values.Equal(first) {
		t.Fatalf("restore did not apply historical before values: %+v", state.Values)
	}
	if !service.Provider().Current().Equal(first) {
		t.Fatalf("restore did not update provider: %+v", service.Provider().Current())
	}

	history, err = service.History(context.Background())
	if err != nil {
		t.Fatalf("load history after restore: %v", err)
	}
	if len(history) != 4 {
		t.Fatalf("unexpected history length after restore: got %d want 4", len(history))
	}
	if !history[0].Before.Equal(Defaults()) {
		t.Fatalf("unexpected history before restore: %+v", history[0].Before)
	}
}

func TestServiceVersionIncreasesWhenClockDoesNotAdvance(t *testing.T) {
	store := newTimeoutTestStore(t)
	now := time.Date(2026, 10, 24, 12, 0, 0, 0, time.UTC)
	service, err := NewService(store, ServiceOptions{Now: func() time.Time { return now }})
	if err != nil {
		t.Fatalf("create service: %v", err)
	}

	first := Defaults()
	first.ControlRead = 6 * time.Second
	if _, err := service.Update(context.Background(), first); err != nil {
		t.Fatalf("first update: %v", err)
	}

	second := first
	second.ControlRead = 7 * time.Second
	if _, err := service.Update(context.Background(), second); err != nil {
		t.Fatalf("second update: %v", err)
	}

	history, err := service.History(context.Background())
	if err != nil {
		t.Fatalf("load history: %v", err)
	}
	if len(history) != 2 {
		t.Fatalf("unexpected history length: got %d want 2", len(history))
	}
	if history[0].Version != history[1].Version+1 {
		t.Fatalf("history versions are not monotonic: %d then %d", history[1].Version, history[0].Version)
	}
}

func TestServiceRejectsInvalidValuesWithoutSideEffects(t *testing.T) {
	store := newTimeoutTestStore(t)
	service, err := NewService(store, ServiceOptions{})
	if err != nil {
		t.Fatalf("create service: %v", err)
	}

	invalid := Defaults()
	invalid.ControlRead = time.Millisecond
	if _, err := service.Update(context.Background(), invalid); err == nil {
		t.Fatal("expected invalid values to be rejected")
	}

	history, err := service.History(context.Background())
	if err != nil {
		t.Fatalf("load history: %v", err)
	}
	if len(history) != 0 {
		t.Fatalf("unexpected history length: got %d want 0", len(history))
	}
	if !service.Provider().Current().Equal(Defaults()) {
		t.Fatalf("provider changed after invalid update: %+v", service.Provider().Current())
	}
}

func TestServiceRestoreMissingHistory(t *testing.T) {
	store := newTimeoutTestStore(t)
	service, err := NewService(store, ServiceOptions{})
	if err != nil {
		t.Fatalf("create service: %v", err)
	}

	if _, err := service.Restore(context.Background(), 123); err == nil {
		t.Fatal("expected missing history version to fail")
	}
}
