//go:build testhooks

package wiring

import (
	"context"
	"net"
	"sync"
	"testing"
	"time"

	controlbind "github.com/zightch/frp/frps/internal/control/bind"
	"github.com/zightch/frp/frps/internal/control/bind/bindtest"
	controlrepo "github.com/zightch/frp/frps/internal/control/repo"
	networkinfo "github.com/zightch/frp/frps/internal/system/network"
	"github.com/zightch/frp/frps/pkg/protocol"
	sharedtestsupport "github.com/zightch/frp/frps/pkg/testsupport"
)

func localIPv4Snapshot(addrs ...string) networkinfo.Snapshot {
	snapshot := networkinfo.Snapshot{
		AvailableIPs: make([]networkinfo.IPAddress, 0, len(addrs)),
	}
	for _, addr := range addrs {
		snapshot.AvailableIPs = append(snapshot.AvailableIPs, networkinfo.IPAddress{
			Addr:   addr,
			Family: networkinfo.FamilyIPv4,
		})
	}
	return snapshot
}

func observeServerAndListeners(server *Server, listenerFactory *bindtest.ScriptedListenerFactory) sharedtestsupport.ObservedState {
	observed := sharedtestsupport.ObservedState{
		Server: server.ObserveState(),
	}
	if listenerFactory != nil {
		listenerState := listenerFactory.ObserveState()
		observed.Listeners = &listenerState
	}
	return observed
}

func waitForObservedState(
	t *testing.T,
	server *Server,
	listenerFactory *bindtest.ScriptedListenerFactory,
	predicate func(sharedtestsupport.ObservedState) bool,
) sharedtestsupport.ObservedState {
	t.Helper()

	deadline := time.Now().Add(2 * time.Second)
	for {
		observed := observeServerAndListeners(server, listenerFactory)
		if predicate(observed) {
			return observed
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for observed state: %#v", observed)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func findObservedSession(state sharedtestsupport.ServerObservedState, groupID int64) *sharedtestsupport.SessionObservedState {
	for index := range state.Sessions {
		if state.Sessions[index].GroupID == groupID {
			return &state.Sessions[index]
		}
	}
	return nil
}

func findObservedTunnel(state sharedtestsupport.ServerObservedState, groupID int64, tunnelID uint32) *sharedtestsupport.TunnelObservedState {
	for index := range state.Tunnels {
		if state.Tunnels[index].GroupID == groupID && state.Tunnels[index].TunnelID == tunnelID {
			return &state.Tunnels[index]
		}
	}
	return nil
}

func requireObservedTunnel(t *testing.T, state sharedtestsupport.ServerObservedState, groupID int64, tunnelID uint32) sharedtestsupport.TunnelObservedState {
	t.Helper()

	tunnel := findObservedTunnel(state, groupID, tunnelID)
	if tunnel == nil {
		t.Fatalf("observed tunnel for group %d tunnel %d not found: %#v", groupID, tunnelID, state.Tunnels)
	}
	return *tunnel
}

func handleCountForPort(state sharedtestsupport.ObservedState, key controlbind.ListenKey) int {
	if state.Listeners == nil {
		return 0
	}
	for _, handle := range state.Listeners.Handles {
		if handle.Protocol == key.Protocol && handle.IP == key.IP && handle.Port == key.Port {
			return handle.Count
		}
	}
	return 0
}

func listenerWorldHasCall(state sharedtestsupport.ObservedState, key controlbind.ListenKey, kind controlbind.BindKind) bool {
	if state.Listeners == nil {
		return false
	}
	for _, call := range state.Listeners.Calls {
		if call.Protocol == key.Protocol && call.IP == key.IP && call.Port == key.Port && call.Kind == string(kind) && call.Op == "listen_tcp" {
			return true
		}
	}
	return false
}

func observedListenerPort(state sharedtestsupport.ServerObservedState, groupID int64, tunnelID uint32) uint16 {
	for _, listener := range state.Listeners {
		if listener.GroupID == groupID && listener.TunnelID == tunnelID {
			return listener.Port
		}
	}
	return 0
}

func assertHeartbeatStillWorks(t *testing.T, clientConn net.Conn) {
	t.Helper()

	pingBody, err := protocol.MarshalHeartbeatPing(protocol.HeartbeatPing{
		ClientUnixMs: uint64(time.Now().UTC().UnixMilli()),
	})
	if err != nil {
		t.Fatalf("marshal heartbeat.ping: %v", err)
	}
	writeMessage(t, clientConn, protocol.Frame{
		Type:      protocol.TypeHeartbeatPing,
		RequestID: 3,
		Body:      pingBody,
	})
	pongFrame := readMessage(t, clientConn)
	if pongFrame.Type != protocol.TypeHeartbeatPong || pongFrame.RequestID != 3 {
		t.Fatalf("unexpected heartbeat.pong: %#v", pongFrame)
	}
}

type scriptedRuntimeRepository struct {
	mu          sync.RWMutex
	group       controlrepo.GroupRuntime
	loadErr     error
	listStarted chan struct{}
	allowList   chan struct{}
}

func (r *scriptedRuntimeRepository) LoadGroupRuntimeByClientID(_ context.Context, _ [16]byte) (controlrepo.GroupRuntime, error) {
	if r.loadErr != nil {
		return controlrepo.GroupRuntime{}, r.loadErr
	}
	return r.currentGroup(), nil
}

func (r *scriptedRuntimeRepository) LoadGroupRuntimeByID(_ context.Context, _ int64) (controlrepo.GroupRuntime, error) {
	if r.loadErr != nil {
		return controlrepo.GroupRuntime{}, r.loadErr
	}
	return r.currentGroup(), nil
}

func (r *scriptedRuntimeRepository) ListGroupRuntimes(ctx context.Context) ([]controlrepo.GroupRuntime, error) {
	if r.loadErr != nil {
		return nil, r.loadErr
	}

	group := r.currentGroup()
	if r.listStarted != nil {
		select {
		case r.listStarted <- struct{}{}:
		default:
		}
	}
	if r.allowList != nil {
		select {
		case <-r.allowList:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return []controlrepo.GroupRuntime{group}, nil
}

func (r *scriptedRuntimeRepository) SetGroup(group controlrepo.GroupRuntime) {
	if r == nil {
		return
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.group = cloneGroupRuntimeForTest(group)
}

func (r *scriptedRuntimeRepository) ReleaseList() {
	if r == nil || r.allowList == nil {
		return
	}

	select {
	case <-r.allowList:
	default:
		close(r.allowList)
	}
}

func (r *scriptedRuntimeRepository) currentGroup() controlrepo.GroupRuntime {
	if r == nil {
		return controlrepo.GroupRuntime{}
	}

	r.mu.RLock()
	defer r.mu.RUnlock()
	return cloneGroupRuntimeForTest(r.group)
}

func cloneGroupRuntimeForTest(group controlrepo.GroupRuntime) controlrepo.GroupRuntime {
	group.Snapshot = cloneConfigSnapshotForTest(group.Snapshot)
	return group
}

func cloneConfigSnapshotForTest(snapshot controlrepo.ConfigSnapshot) controlrepo.ConfigSnapshot {
	if len(snapshot.Tunnels) == 0 {
		snapshot.Tunnels = nil
		return snapshot
	}

	cloned := make([]protocol.TunnelEntry, len(snapshot.Tunnels))
	for index, tunnel := range snapshot.Tunnels {
		cloned[index] = tunnel
		cloned[index].LocalHost = cloneHostForTest(tunnel.LocalHost)
	}
	snapshot.Tunnels = cloned
	return snapshot
}

func cloneHostForTest(host protocol.Host) protocol.Host {
	if host.IP != nil {
		host.IP = append(net.IP(nil), host.IP...)
	}
	return host
}

func scenarioGroup(tokenHash [32]byte, snapshot controlrepo.ConfigSnapshot) controlrepo.GroupRuntime {
	return controlrepo.GroupRuntime{
		ID:               1,
		Name:             "group-a",
		Enabled:          true,
		EffectiveIP:      "127.0.0.1",
		ClientSecretHash: tokenHash,
		Snapshot:         snapshot,
	}
}

func scenarioTCPSnapshot(host protocol.Host, version uint64, port uint16) controlrepo.ConfigSnapshot {
	return controlrepo.ConfigSnapshot{
		Version:       version,
		GeneratedAtMs: version * 100,
		Tunnels: []protocol.TunnelEntry{
			{
				TunnelID:    7,
				Protocol:    protocol.ProtocolTCP,
				TunnelFlags: protocol.TunnelFlagEnabled,
				RemoteStart: port,
				RemoteEnd:   port,
				LocalHost:   host,
				LocalStart:  2200,
				LocalEnd:    2200,
			},
		},
	}
}
