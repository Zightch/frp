package wiring

import (
	"context"
	"sync"

	controlrepo "github.com/zightch/frp/frps/internal/control/repo"
	"github.com/zightch/frp/frps/internal/system/network"
)

type stubRepository struct {
	group controlrepo.GroupRuntime
	err   error
}

func (r stubRepository) LoadGroupRuntimeByClientID(_ context.Context, _ [16]byte) (controlrepo.GroupRuntime, error) {
	if r.err != nil {
		return controlrepo.GroupRuntime{}, r.err
	}
	return r.group, nil
}

func (r stubRepository) LoadGroupRuntimeByID(_ context.Context, _ int64) (controlrepo.GroupRuntime, error) {
	if r.err != nil {
		return controlrepo.GroupRuntime{}, r.err
	}
	return r.group, nil
}

func (r stubRepository) ListGroupRuntimes(_ context.Context) ([]controlrepo.GroupRuntime, error) {
	if r.err != nil {
		return nil, r.err
	}
	return []controlrepo.GroupRuntime{r.group}, nil
}

type mutableRepository struct {
	group   controlrepo.GroupRuntime
	loadErr error
}

func (r *mutableRepository) LoadGroupRuntimeByClientID(_ context.Context, _ [16]byte) (controlrepo.GroupRuntime, error) {
	if r.loadErr != nil {
		return controlrepo.GroupRuntime{}, r.loadErr
	}
	return r.group, nil
}

func (r *mutableRepository) LoadGroupRuntimeByID(_ context.Context, _ int64) (controlrepo.GroupRuntime, error) {
	if r.loadErr != nil {
		return controlrepo.GroupRuntime{}, r.loadErr
	}
	return r.group, nil
}

func (r *mutableRepository) ListGroupRuntimes(_ context.Context) ([]controlrepo.GroupRuntime, error) {
	if r.loadErr != nil {
		return nil, r.loadErr
	}
	return []controlrepo.GroupRuntime{r.group}, nil
}

type blockingRepository struct {
	group           controlrepo.GroupRuntime
	loadErr         error
	loadByIDStarted chan struct{}
	allowLoadByID   chan struct{}
	loadAllStarted  chan struct{}
	allowLoadAll    chan struct{}
}

func (r *blockingRepository) LoadGroupRuntimeByClientID(_ context.Context, _ [16]byte) (controlrepo.GroupRuntime, error) {
	if r.loadErr != nil {
		return controlrepo.GroupRuntime{}, r.loadErr
	}
	return r.group, nil
}

func (r *blockingRepository) LoadGroupRuntimeByID(ctx context.Context, _ int64) (controlrepo.GroupRuntime, error) {
	if r.loadErr != nil {
		return controlrepo.GroupRuntime{}, r.loadErr
	}
	if r.loadByIDStarted != nil {
		select {
		case r.loadByIDStarted <- struct{}{}:
		default:
		}
	}
	if r.allowLoadByID != nil {
		select {
		case <-r.allowLoadByID:
		case <-ctx.Done():
			return controlrepo.GroupRuntime{}, ctx.Err()
		}
	}
	return r.group, nil
}

func (r *blockingRepository) ListGroupRuntimes(ctx context.Context) ([]controlrepo.GroupRuntime, error) {
	if r.loadErr != nil {
		return nil, r.loadErr
	}
	if r.loadAllStarted != nil {
		select {
		case r.loadAllStarted <- struct{}{}:
		default:
		}
	}
	if r.allowLoadAll != nil {
		select {
		case <-r.allowLoadAll:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return []controlrepo.GroupRuntime{r.group}, nil
}

type staticSnapshotReader struct {
	snapshot network.Snapshot
}

func (r staticSnapshotReader) Current() network.Snapshot {
	return r.snapshot
}

type mutableSnapshotReader struct {
	mu       sync.RWMutex
	snapshot network.Snapshot
}

func (r *mutableSnapshotReader) Current() network.Snapshot {
	if r == nil {
		return network.Snapshot{}
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.snapshot
}

func (r *mutableSnapshotReader) setSnapshot(snapshot network.Snapshot) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.snapshot = snapshot
}
