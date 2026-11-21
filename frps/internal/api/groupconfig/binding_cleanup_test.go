package groupconfig_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/zightch/frp/frps/internal/api/groupconfig"
	apiratepolicy "github.com/zightch/frp/frps/internal/api/ratepolicy"
	"github.com/zightch/frp/frps/internal/dbschema"
	"github.com/zightch/frp/frps/internal/storage"
	"github.com/zightch/frp/frps/internal/testdb"
)

var errInjectedCleanup = errors.New("injected rate policy binding cleanup failure")

func TestDeleteTunnelAndProxyGroupCleanBindingsThroughRatePolicyService(t *testing.T) {
	store := newBindingCleanupStore(t)
	service := groupconfig.NewService(groupconfig.Options{
		Store:          store,
		BindingCleaner: apiratepolicy.NewService(apiratepolicy.Options{Store: store}),
	})
	ctx := context.Background()

	seedProxyGroup(t, store, 1, "group-a")
	seedProxyGroup(t, store, 2, "group-b")
	seedTunnel(t, store, 11, 1, "tunnel-a1")
	seedTunnel(t, store, 12, 1, "tunnel-a2")
	seedTunnel(t, store, 21, 2, "tunnel-b1")
	seedRatePolicy(t, store, 101, "policy-a")
	seedRatePolicy(t, store, 102, "policy-b")
	seedBinding(t, store, 101, 11)
	seedBinding(t, store, 101, 12)
	seedBinding(t, store, 102, 21)

	if err := service.DeleteTunnel(ctx, 11); err != nil {
		t.Fatalf("delete tunnel: %v", err)
	}
	if got := countBindingsByTunnel(t, store, 11); got != 0 {
		t.Fatalf("expected deleted tunnel bindings to be cleaned up, got %d", got)
	}
	if got := countBindingsByTunnel(t, store, 12); got != 1 {
		t.Fatalf("expected sibling tunnel binding to remain, got %d", got)
	}
	if got := countBindingsByTunnel(t, store, 21); got != 1 {
		t.Fatalf("expected other group binding to remain, got %d", got)
	}
	if got := countRows(t, store, `SELECT COUNT(1) AS count FROM tunnels WHERE id = ?`, 11); got != 0 {
		t.Fatalf("expected tunnel to be deleted, got %d rows", got)
	}

	if err := service.DeleteProxyGroup(ctx, 1); err != nil {
		t.Fatalf("delete proxy group: %v", err)
	}
	if got := countBindingsByTunnel(t, store, 12); got != 0 {
		t.Fatalf("expected proxy group tunnel bindings to be cleaned up, got %d", got)
	}
	if got := countBindingsByTunnel(t, store, 21); got != 1 {
		t.Fatalf("expected other group binding to remain, got %d", got)
	}
	if got := countRows(t, store, `SELECT COUNT(1) AS count FROM tunnels WHERE group_id = ?`, 1); got != 0 {
		t.Fatalf("expected proxy group tunnels to be deleted, got %d rows", got)
	}
	if got := countRows(t, store, `SELECT COUNT(1) AS count FROM proxy_groups WHERE id = ?`, 1); got != 0 {
		t.Fatalf("expected proxy group to be deleted, got %d rows", got)
	}
}

func TestDeleteRollsBackWhenBindingCleanerFails(t *testing.T) {
	ctx := context.Background()

	t.Run("tunnel", func(t *testing.T) {
		store := newBindingCleanupStore(t)
		service := groupconfig.NewService(groupconfig.Options{
			Store:          store,
			BindingCleaner: &failAfterCleanup{inner: apiratepolicy.NewService(apiratepolicy.Options{Store: store})},
		})

		seedProxyGroup(t, store, 1, "group-a")
		seedTunnel(t, store, 11, 1, "tunnel-a1")
		seedRatePolicy(t, store, 101, "policy-a")
		seedBinding(t, store, 101, 11)

		err := service.DeleteTunnel(ctx, 11)
		if !errors.Is(err, errInjectedCleanup) {
			t.Fatalf("expected injected cleanup failure, got %v", err)
		}
		if got := countRows(t, store, `SELECT COUNT(1) AS count FROM tunnels WHERE id = ?`, 11); got != 1 {
			t.Fatalf("expected tunnel delete to roll back, got %d rows", got)
		}
		if got := countBindingsByTunnel(t, store, 11); got != 1 {
			t.Fatalf("expected binding cleanup to roll back, got %d rows", got)
		}
	})

	t.Run("proxy_group", func(t *testing.T) {
		store := newBindingCleanupStore(t)
		service := groupconfig.NewService(groupconfig.Options{
			Store:          store,
			BindingCleaner: &failAfterCleanup{inner: apiratepolicy.NewService(apiratepolicy.Options{Store: store})},
		})

		seedProxyGroup(t, store, 1, "group-a")
		seedTunnel(t, store, 11, 1, "tunnel-a1")
		seedRatePolicy(t, store, 101, "policy-a")
		seedBinding(t, store, 101, 11)

		err := service.DeleteProxyGroup(ctx, 1)
		if !errors.Is(err, errInjectedCleanup) {
			t.Fatalf("expected injected cleanup failure, got %v", err)
		}
		if got := countRows(t, store, `SELECT COUNT(1) AS count FROM proxy_groups WHERE id = ?`, 1); got != 1 {
			t.Fatalf("expected proxy group delete to roll back, got %d rows", got)
		}
		if got := countRows(t, store, `SELECT COUNT(1) AS count FROM tunnels WHERE id = ?`, 11); got != 1 {
			t.Fatalf("expected tunnel delete to roll back, got %d rows", got)
		}
		if got := countBindingsByTunnel(t, store, 11); got != 1 {
			t.Fatalf("expected binding cleanup to roll back, got %d rows", got)
		}
	})
}

// failAfterCleanup 先删除绑定再返回错误，用于验证删除事务整体回滚。
type failAfterCleanup struct {
	inner groupconfig.BindingCleaner
}

func (c *failAfterCleanup) DeleteBindingsByTunnelIDs(ctx context.Context, tx *storage.Tx, tunnelIDs []int64) error {
	if err := c.inner.DeleteBindingsByTunnelIDs(ctx, tx, tunnelIDs); err != nil {
		return err
	}
	return errInjectedCleanup
}

func (c *failAfterCleanup) DeleteBindingsByGroupID(ctx context.Context, tx *storage.Tx, groupID int64) error {
	if err := c.inner.DeleteBindingsByGroupID(ctx, tx, groupID); err != nil {
		return err
	}
	return errInjectedCleanup
}

func newBindingCleanupStore(t *testing.T) *storage.SQL {
	t.Helper()

	store, dbType := testdb.NewStore(t, t.Name(), "groupconfig.sqlite")
	testdb.ResetTables(t, store, dbType, testdb.FRPSTableNames...)
	t.Cleanup(func() {
		testdb.ResetTables(t, store, dbType, testdb.FRPSTableNames...)
	})
	if err := dbschema.Ensure(context.Background(), store, dbType); err != nil {
		t.Fatalf("bootstrap groupconfig test schema: %v", err)
	}
	return store
}

func seedProxyGroup(t *testing.T, store *storage.SQL, id int64, name string) {
	t.Helper()

	now := time.Now().UTC().Format(storage.TimestampLayout)
	if _, err := store.Exec(
		`INSERT INTO proxy_groups (id, name, client_id, client_secret_hash, effective_ip, enabled, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		id,
		name,
		fmt.Sprintf("client-%d", id),
		fmt.Sprintf("hash-%d", id),
		"127.0.0.1",
		1,
		now,
		now,
	); err != nil {
		t.Fatalf("seed proxy group: %v", err)
	}
}

func seedTunnel(t *testing.T, store *storage.SQL, id, groupID int64, name string) {
	t.Helper()

	now := time.Now().UTC().Format(storage.TimestampLayout)
	remotePort := 20000 + id
	if _, err := store.Exec(
		`INSERT INTO tunnels (id, group_id, name, protocol, remote_type, remote_start, remote_end, local_host, local_start, local_end, enabled, created_at, updated_at) VALUES (?, ?, ?, 'tcp', 'single', ?, ?, '127.0.0.1', ?, ?, 1, ?, ?)`,
		id,
		groupID,
		name,
		remotePort,
		remotePort,
		remotePort,
		remotePort,
		now,
		now,
	); err != nil {
		t.Fatalf("seed tunnel: %v", err)
	}
}

func seedRatePolicy(t *testing.T, store *storage.SQL, id int64, name string) {
	t.Helper()

	now := time.Now().UTC().Format(storage.TimestampLayout)
	if _, err := store.Exec(
		`INSERT INTO rate_policies (id, name, mode, downlink_bps, uplink_bps, created_at, updated_at) VALUES (?, ?, 'independent', 1000000, 1000000, ?, ?)`,
		id,
		name,
		now,
		now,
	); err != nil {
		t.Fatalf("seed rate policy: %v", err)
	}
}

func seedBinding(t *testing.T, store *storage.SQL, policyID, tunnelID int64) {
	t.Helper()

	now := time.Now().UTC().Format(storage.TimestampLayout)
	if _, err := store.Exec(
		`INSERT INTO rate_policy_bindings (rate_policy_id, tunnel_id, created_at, updated_at) VALUES (?, ?, ?, ?)`,
		policyID,
		tunnelID,
		now,
		now,
	); err != nil {
		t.Fatalf("seed rate policy binding: %v", err)
	}
}

func countBindingsByTunnel(t *testing.T, store *storage.SQL, tunnelID int64) int64 {
	t.Helper()

	checker := apiratepolicy.NewService(apiratepolicy.Options{Store: store})
	bound, err := checker.HasTunnelBindings(context.Background(), store, tunnelID)
	if err != nil {
		t.Fatalf("check tunnel rate policy bindings: %v", err)
	}
	if bound {
		return 1
	}
	return 0
}

func countRows(t *testing.T, store *storage.SQL, query string, args ...any) int64 {
	t.Helper()

	row, err := store.QueryOne(query, args...)
	if err != nil {
		t.Fatalf("query count: %v", err)
	}
	count, err := storage.RowInt64(row, "count")
	if err != nil {
		t.Fatalf("decode count: %v", err)
	}
	return count
}
