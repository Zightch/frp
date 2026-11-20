package diagnostics

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/zightch/frp/frps/internal/clock"
	"github.com/zightch/frp/frps/internal/control/runtime/state"
	"github.com/zightch/frp/frps/internal/storage"
	"github.com/zightch/frp/frps/internal/system/stats"
	"github.com/zightch/frp/frps/pkg/observe"
	"github.com/zightch/frp/frps/pkg/tap"
)

const (
	sampleInterval = time.Second
	historyPoints  = 120
)

// Runtime is the read and control surface the diagnostics service needs from
// the control plane.
type Runtime interface {
	ConnectionRuntimeState() observe.RuntimeConnectionObservedState
	CloseConnection(groupID int64, kind string, connectionID uint32) error
	AttachCapture(groupID int64, kind string, connectionID uint32, sink tap.Sink) error
	DetachCapture(groupID int64, kind string, connectionID uint32, sink tap.Sink) error
}

// Options configures the diagnostics service.
type Options struct {
	Runtime    Runtime
	Store      *storage.SQL
	CaptureDir string
	Clock      clock.Clock
	Scheduler  clock.Scheduler
	Stats      stats.StatsCollector
	Logger     *slog.Logger
}

type counters struct {
	toBackend int64
	toClient  int64
}

type directionRate struct {
	toBackend float64
	toClient  float64
}

type tunnelKey struct {
	groupID  int64
	tunnelID uint32
}

// Service samples host metrics and connection counters once per second and
// owns capture tasks.
type Service struct {
	runtime   Runtime
	store     *storage.SQL
	stats     stats.StatsCollector
	clock     clock.Clock
	scheduler clock.Scheduler
	logger    *slog.Logger
	captures  *captureManager

	mu sync.RWMutex

	host       stats.Stats
	hostValid  bool
	ifaceRates map[string]directionRate
	history    []Sample

	runtimeState observe.RuntimeConnectionObservedState
	runtimeAt    time.Time
	rates        map[string]directionRate
	groupRates   map[int64]directionRate
	tunnelRates  map[tunnelKey]directionRate
	frpsRate     directionRate
	prevCounters map[string]counters

	started bool
	cancel  context.CancelFunc
	wg      sync.WaitGroup
}

// NewService builds the diagnostics service.
func NewService(options Options) *Service {
	if options.Clock == nil {
		options.Clock = clock.NewRealClock()
	}
	if options.Scheduler == nil {
		options.Scheduler = clock.NewRealScheduler()
	}
	if options.Stats == nil {
		options.Stats = stats.NewStatsCollector()
	}
	if options.Logger == nil {
		options.Logger = slog.Default()
	}
	if strings.TrimSpace(options.CaptureDir) == "" {
		options.CaptureDir = "./capture"
	}

	service := &Service{
		runtime:      options.Runtime,
		store:        options.Store,
		stats:        options.Stats,
		clock:        options.Clock,
		scheduler:    options.Scheduler,
		logger:       options.Logger,
		ifaceRates:   make(map[string]directionRate),
		rates:        make(map[string]directionRate),
		groupRates:   make(map[int64]directionRate),
		tunnelRates:  make(map[tunnelKey]directionRate),
		prevCounters: make(map[string]counters),
	}
	service.captures = newCaptureManager(options.CaptureDir, options.Store, options.Runtime, options.Clock, options.Logger)
	return service
}

// Start samples once, marks leftover capture records interrupted and starts the
// one second sampling loop.
func (s *Service) Start(parent context.Context) error {
	if s == nil {
		return nil
	}
	if parent == nil {
		parent = context.Background()
	}

	if err := os.MkdirAll(s.captures.dir, 0o755); err != nil {
		return fmt.Errorf("create capture directory: %w", err)
	}
	if err := markInterruptedCaptures(parent, s.store, s.clock.Now().UTC()); err != nil {
		return err
	}

	s.sampleOnce(parent)

	ctx, cancel := context.WithCancel(parent)
	s.mu.Lock()
	s.started = true
	s.cancel = cancel
	s.mu.Unlock()

	task := s.scheduler.EveryDynamic(ctx, "diagnostics.sample", func() time.Duration {
		return sampleInterval
	}, func(ctx context.Context, _ time.Time) {
		s.sampleOnce(ctx)
	})
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		<-task.Done()
	}()
	return nil
}

// Shutdown stops sampling and finalizes active captures.
func (s *Service) Shutdown(ctx context.Context) error {
	if s == nil {
		return nil
	}

	s.mu.Lock()
	cancel := s.cancel
	started := s.started
	s.cancel = nil
	s.started = false
	s.mu.Unlock()

	if started && cancel != nil {
		cancel()
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		s.wg.Wait()
	}()

	select {
	case <-ctx.Done():
		s.captures.StopAll(context.Background())
		return ctx.Err()
	case <-done:
		s.captures.StopAll(ctx)
		return nil
	}
}

// SystemView returns the current host sample and the two minute history.
func (s *Service) SystemView() SystemView {
	s.mu.RLock()
	defer s.mu.RUnlock()

	view := SystemView{
		CPUPercent:       s.host.CPUPercent,
		MemoryUsedBytes:  s.host.MemoryUsedBytes,
		MemoryTotalBytes: s.host.MemoryTotalBytes,
		MemoryPercent:    memoryPercent(s.host.MemoryUsedBytes, s.host.MemoryTotalBytes),
		FrpsToBackendBPS: s.frpsRate.toBackend,
		FrpsToClientBPS:  s.frpsRate.toClient,
		History:          append([]Sample(nil), s.history...),
		Interfaces:       make([]InterfaceRate, 0, len(s.host.Interfaces)),
	}
	if !s.host.CapturedAt.IsZero() {
		view.SampledAtMs = uint64(s.host.CapturedAt.UnixMilli())
	}
	for _, iface := range s.host.Interfaces {
		rate := s.ifaceRates[iface.Name]
		view.Interfaces = append(view.Interfaces, InterfaceRate{
			Name:    iface.Name,
			RxBPS:   rate.toBackend,
			TxBPS:   rate.toClient,
			RxBytes: iface.RxBytes,
			TxBytes: iface.TxBytes,
		})
		view.NetworkRxBPS += rate.toBackend
		view.NetworkTxBPS += rate.toClient
	}
	sort.Slice(view.Interfaces, func(i, j int) bool {
		return view.Interfaces[i].Name < view.Interfaces[j].Name
	})
	return view
}

// Groups lists every configured group with its live login state.
func (s *Service) Groups(ctx context.Context) ([]GroupView, error) {
	rows, err := s.store.QueryContext(ctx, `SELECT id, name, enabled FROM proxy_groups ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list proxy groups: %w", err)
	}

	s.mu.RLock()
	sessions := make(map[int64]observe.RuntimeSessionObservedState, len(s.runtimeState.Sessions))
	for _, session := range s.runtimeState.Sessions {
		sessions[session.GroupID] = session
	}
	groupRates := make(map[int64]directionRate, len(s.groupRates))
	for groupID, rate := range s.groupRates {
		groupRates[groupID] = rate
	}
	connectionCounts := make(map[int64]int, len(s.runtimeState.Connections))
	for _, connection := range s.runtimeState.Connections {
		connectionCounts[connection.GroupID]++
	}
	s.mu.RUnlock()

	groups := make([]GroupView, 0, len(rows.Rows))
	for _, row := range rows.Rows {
		groupID, err := storage.RowInt64(row, "id")
		if err != nil {
			return nil, fmt.Errorf("decode group id: %w", err)
		}
		group := GroupView{
			GroupID: groupID,
			Name:    storage.RowString(row, "name"),
		}
		group.Enabled, _ = rowBool(row, "enabled")

		if session, ok := sessions[groupID]; ok {
			group.Online = true
			group.SessionID = session.SessionID
			group.ConnectedAtMs = session.ConnectedAtMs
			group.RemoteAddr = session.RemoteAddr
			group.EffectiveIP = session.EffectiveIP
			group.TunnelCount = session.TunnelCount
		}
		group.ConnectionCount = connectionCounts[groupID]
		rate := groupRates[groupID]
		group.ToBackendBPS = rate.toBackend
		group.ToClientBPS = rate.toClient
		groups = append(groups, group)
	}
	return groups, nil
}

// Connections returns the tunnel and connection table of one group.
func (s *Service) Connections(ctx context.Context, groupID int64) (GroupConnectionsView, error) {
	if groupID <= 0 {
		return GroupConnectionsView{}, fmt.Errorf("group id must be greater than zero")
	}

	groupRow, err := s.store.QueryOneContext(ctx, `SELECT name FROM proxy_groups WHERE id = ?`, groupID)
	if err != nil {
		return GroupConnectionsView{}, fmt.Errorf("load proxy group: %w", err)
	}
	view := GroupConnectionsView{
		GroupID: groupID,
		Name:    storage.RowString(groupRow, "name"),
	}

	tunnelRows, err := s.store.QueryContext(
		ctx,
		`SELECT id, name, protocol, remote_start, remote_end, local_host, local_start FROM tunnels WHERE group_id = ? ORDER BY id`,
		groupID,
	)
	if err != nil {
		return GroupConnectionsView{}, fmt.Errorf("list group tunnels: %w", err)
	}

	tunnelNames := make(map[uint32]string, len(tunnelRows.Rows))
	tunnelTargets := make(map[uint32]tunnelTarget, len(tunnelRows.Rows))
	tunnelIndex := make(map[uint32]int, len(tunnelRows.Rows))
	for _, row := range tunnelRows.Rows {
		tunnelID, err := rowUint32(row, "id")
		if err != nil {
			return GroupConnectionsView{}, fmt.Errorf("decode tunnel id: %w", err)
		}
		remoteStart, err := rowUint32(row, "remote_start")
		if err != nil {
			return GroupConnectionsView{}, fmt.Errorf("decode tunnel remote_start: %w", err)
		}
		remoteEnd, err := rowUint32(row, "remote_end")
		if err != nil {
			return GroupConnectionsView{}, fmt.Errorf("decode tunnel remote_end: %w", err)
		}
		localStart, err := rowUint32(row, "local_start")
		if err != nil {
			return GroupConnectionsView{}, fmt.Errorf("decode tunnel local_start: %w", err)
		}
		name := storage.RowString(row, "name")
		tunnelNames[tunnelID] = name
		tunnelTargets[tunnelID] = tunnelTarget{
			host:        storage.RowString(row, "local_host"),
			localStart:  uint16(localStart),
			remoteStart: uint16(remoteStart),
		}
		tunnelIndex[tunnelID] = len(view.Tunnels)
		view.Tunnels = append(view.Tunnels, TunnelThroughput{
			TunnelID:    tunnelID,
			Name:        name,
			Protocol:    storage.RowString(row, "protocol"),
			RemoteStart: uint16(remoteStart),
			RemoteEnd:   uint16(remoteEnd),
		})
	}

	s.mu.RLock()
	connections := make([]observe.ConnectionObservedState, 0)
	for _, connection := range s.runtimeState.Connections {
		if connection.GroupID == groupID {
			connections = append(connections, connection)
		}
	}
	rates := make(map[string]directionRate, len(connections))
	for _, connection := range connections {
		rates[connectionKey(connection.GroupID, connection.Kind, connection.ConnectionID)] = s.rates[connectionKey(connection.GroupID, connection.Kind, connection.ConnectionID)]
	}
	sessions := s.runtimeState.Sessions
	s.mu.RUnlock()

	for _, session := range sessions {
		if session.GroupID == groupID {
			view.Online = true
		}
	}

	sort.Slice(connections, func(i, j int) bool {
		if connections[i].TunnelID == connections[j].TunnelID {
			return connections[i].ConnectionID < connections[j].ConnectionID
		}
		return connections[i].TunnelID < connections[j].TunnelID
	})

	for _, connection := range connections {
		key := connectionKey(connection.GroupID, connection.Kind, connection.ConnectionID)
		rate := rates[key]
		target := ""
		if tunnelTarget, ok := tunnelTargets[connection.TunnelID]; ok {
			target = connectionTargetAddr(tunnelTarget, connection.RemotePort)
		}
		view.Connections = append(view.Connections, ConnectionView{
			Key:            key,
			Kind:           connection.Kind,
			ConnectionID:   connection.ConnectionID,
			TunnelID:       connection.TunnelID,
			TunnelName:     tunnelNames[connection.TunnelID],
			TargetAddr:     target,
			ClientAddr:     connection.ClientAddr,
			OpenedAtMs:     connection.OpenedAtMs,
			LastActiveAtMs: connection.LastActiveAtMs,
			ToBackendBPS:   rate.toBackend,
			ToClientBPS:    rate.toClient,
			BytesToBackend: connection.BytesToBackend,
			BytesToClient:  connection.BytesToClient,
		})

		if index, ok := tunnelIndex[connection.TunnelID]; ok {
			view.Tunnels[index].ConnectionCount++
			view.Tunnels[index].ToBackendBPS += rate.toBackend
			view.Tunnels[index].ToClientBPS += rate.toClient
		}
	}

	return view, nil
}

// CloseConnection force-closes one live connection.
func (s *Service) CloseConnection(groupID int64, kind string, connectionID uint32) error {
	if err := validateConnectionKey(groupID, kind, connectionID); err != nil {
		return err
	}
	return s.runtime.CloseConnection(groupID, kind, connectionID)
}

// StartCapture starts one pcap capture on a live connection.
func (s *Service) StartCapture(ctx context.Context, groupID int64, kind string, connectionID uint32) (CaptureRecord, error) {
	if err := validateConnectionKey(groupID, kind, connectionID); err != nil {
		return CaptureRecord{}, err
	}

	connection, ok := s.lookupConnection(groupID, kind, connectionID)
	if !ok {
		return CaptureRecord{}, fmt.Errorf("connection is not active")
	}

	clientAddr, err := netip.ParseAddrPort(connection.ClientAddr)
	if err != nil {
		return CaptureRecord{}, fmt.Errorf("connection client address %q is invalid", connection.ClientAddr)
	}
	clientAddr = netip.AddrPortFrom(clientAddr.Addr().Unmap(), clientAddr.Port())

	tunnel, err := s.loadCaptureTunnel(ctx, groupID, connection.TunnelID, kind)
	if err != nil {
		return CaptureRecord{}, err
	}
	serverPort := captureTargetPort(tunnel.localStart, tunnel.remoteStart, connection.RemotePort)
	serverAddr := captureBackendAddr(ctx, clientAddr, tunnel.localHost, serverPort)

	flow := tap.Flow{
		Client:  clientAddr,
		Server:  serverAddr,
		IPProto: tap.IPProtoTCP,
	}
	if kind == state.ConnectionKindUDP {
		flow.IPProto = tap.IPProtoUDP
	}

	return s.captures.Start(ctx, captureTarget{
		record: CaptureRecord{
			GroupID:        groupID,
			GroupName:      tunnel.groupName,
			TunnelID:       connection.TunnelID,
			TunnelName:     tunnel.tunnelName,
			Protocol:       tunnel.protocol,
			ConnectionKind: kind,
			ConnectionID:   connectionID,
			ClientAddr:     connection.ClientAddr,
		},
		key:          connectionKey(groupID, kind, connectionID),
		groupID:      groupID,
		kind:         kind,
		connectionID: connectionID,
		flow:         flow,
	})
}

// StopCapture finalizes one active capture.
func (s *Service) StopCapture(ctx context.Context, id int64) (CaptureRecord, error) {
	if id <= 0 {
		return CaptureRecord{}, fmt.Errorf("capture id must be greater than zero")
	}
	return s.captures.Stop(ctx, id)
}

// Captures lists stored capture records with live counters for active tasks.
func (s *Service) Captures(ctx context.Context) ([]CaptureRecord, error) {
	records, err := listCaptureRecords(ctx, s.store)
	if err != nil {
		return nil, err
	}
	for index := range records {
		if live, ok := s.captures.ActiveRecord(records[index].ID); ok {
			records[index].PacketCount = live.PacketCount
			records[index].ByteCount = live.ByteCount
		}
	}
	return records, nil
}

// OpenCapture returns one finished capture together with its file handle.
func (s *Service) OpenCapture(ctx context.Context, id int64) (CaptureRecord, *os.File, error) {
	record, err := getCaptureRecord(ctx, s.store, id)
	if err != nil {
		return CaptureRecord{}, nil, err
	}
	if record.Status == CaptureStatusActive {
		return CaptureRecord{}, nil, fmt.Errorf("capture is still running")
	}
	if record.FileName == "" {
		return CaptureRecord{}, nil, fmt.Errorf("capture has no file")
	}

	file, err := os.Open(s.captures.FilePath(record))
	if err != nil {
		return CaptureRecord{}, nil, fmt.Errorf("open capture file: %w", err)
	}
	return record, file, nil
}

// DeleteCapture stops the capture if needed and removes its record and file.
func (s *Service) DeleteCapture(ctx context.Context, id int64) error {
	if id <= 0 {
		return fmt.Errorf("capture id must be greater than zero")
	}
	return s.captures.Delete(ctx, id)
}

func (s *Service) lookupConnection(groupID int64, kind string, connectionID uint32) (observe.ConnectionObservedState, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, connection := range s.runtimeState.Connections {
		if connection.GroupID == groupID && connection.Kind == kind && connection.ConnectionID == connectionID {
			return connection, true
		}
	}
	return observe.ConnectionObservedState{}, false
}

type captureTunnel struct {
	groupName   string
	tunnelName  string
	protocol    string
	localHost   string
	localStart  uint16
	remoteStart uint16
}

func (s *Service) loadCaptureTunnel(ctx context.Context, groupID int64, tunnelID uint32, kind string) (captureTunnel, error) {
	groupRow, err := s.store.QueryOneContext(ctx, `SELECT name FROM proxy_groups WHERE id = ?`, groupID)
	if err != nil {
		return captureTunnel{}, fmt.Errorf("load proxy group: %w", err)
	}
	tunnelRow, err := s.store.QueryOneContext(
		ctx,
		`SELECT name, protocol, local_host, local_start, remote_start FROM tunnels WHERE id = ? AND group_id = ?`,
		int64(tunnelID),
		groupID,
	)
	if err != nil {
		return captureTunnel{}, fmt.Errorf("load tunnel: %w", err)
	}
	localStart, err := rowUint32(tunnelRow, "local_start")
	if err != nil {
		return captureTunnel{}, fmt.Errorf("decode tunnel local_start: %w", err)
	}
	remoteStart, err := rowUint32(tunnelRow, "remote_start")
	if err != nil {
		return captureTunnel{}, fmt.Errorf("decode tunnel remote_start: %w", err)
	}
	protocol := storage.RowString(tunnelRow, "protocol")
	if kind == state.ConnectionKindUDP {
		protocol = "udp"
	}
	return captureTunnel{
		groupName:   storage.RowString(groupRow, "name"),
		tunnelName:  storage.RowString(tunnelRow, "name"),
		protocol:    protocol,
		localHost:   storage.RowString(tunnelRow, "local_host"),
		localStart:  uint16(localStart),
		remoteStart: uint16(remoteStart),
	}, nil
}

func (s *Service) sampleOnce(ctx context.Context) {
	now := s.clock.Now().UTC()

	state := s.runtime.ConnectionRuntimeState()
	s.applyRuntimeSample(state, now)

	host, err := s.stats.Collect()
	if err != nil {
		s.logger.Warn("collect host stats failed", "error", err)
	} else {
		s.applyHostSample(host)
	}

	alive := make(map[string]struct{}, len(state.Connections))
	for _, connection := range state.Connections {
		alive[connectionKey(connection.GroupID, connection.Kind, connection.ConnectionID)] = struct{}{}
	}
	s.captures.StopStale(ctx, alive)
}

func (s *Service) applyHostSample(host stats.Stats) {
	s.mu.Lock()
	defer s.mu.Unlock()

	elapsed := sampleInterval.Seconds()
	if s.hostValid {
		elapsed = host.CapturedAt.Sub(s.host.CapturedAt).Seconds()
	}
	if elapsed <= 0 {
		elapsed = sampleInterval.Seconds()
	}

	ifaces := make(map[string]directionRate, len(host.Interfaces))
	for _, iface := range host.Interfaces {
		rate := directionRate{}
		if s.hostValid {
			for _, previous := range s.host.Interfaces {
				if previous.Name != iface.Name {
					continue
				}
				rate.toBackend = bytesPerSecond(iface.RxBytes-previous.RxBytes, elapsed)
				rate.toClient = bytesPerSecond(iface.TxBytes-previous.TxBytes, elapsed)
				break
			}
		}
		ifaces[iface.Name] = rate
	}

	s.host = host
	s.hostValid = true
	s.ifaceRates = ifaces

	var rxRate, txRate float64
	for _, rate := range ifaces {
		rxRate += rate.toBackend
		txRate += rate.toClient
	}

	sample := Sample{
		AtMs:             uint64(host.CapturedAt.UnixMilli()),
		CPUPercent:       host.CPUPercent,
		MemoryPercent:    memoryPercent(host.MemoryUsedBytes, host.MemoryTotalBytes),
		NetworkRxBPS:     rxRate,
		NetworkTxBPS:     txRate,
		FrpsToBackendBPS: s.frpsRate.toBackend,
		FrpsToClientBPS:  s.frpsRate.toClient,
	}
	s.history = append(s.history, sample)
	if len(s.history) > historyPoints {
		s.history = append([]Sample(nil), s.history[len(s.history)-historyPoints:]...)
	}
}

func (s *Service) applyRuntimeSample(state observe.RuntimeConnectionObservedState, now time.Time) {
	elapsed := sampleInterval.Seconds()
	if !s.runtimeAt.IsZero() {
		if seconds := now.Sub(s.runtimeAt).Seconds(); seconds > 0 {
			elapsed = seconds
		}
	}

	nextCounters := make(map[string]counters, len(state.Connections))
	nextRates := make(map[string]directionRate, len(state.Connections))
	groupRates := make(map[int64]directionRate)
	tunnelRates := make(map[tunnelKey]directionRate)
	total := directionRate{}

	for _, connection := range state.Connections {
		key := connectionKey(connection.GroupID, connection.Kind, connection.ConnectionID)
		current := counters{toBackend: connection.BytesToBackend, toClient: connection.BytesToClient}
		rate := directionRate{}
		if previous, ok := s.prevCounters[key]; ok {
			rate.toBackend = bytesPerSecond(current.toBackend-previous.toBackend, elapsed)
			rate.toClient = bytesPerSecond(current.toClient-previous.toClient, elapsed)
		}
		nextCounters[key] = current
		nextRates[key] = rate

		groupRate := groupRates[connection.GroupID]
		groupRate.toBackend += rate.toBackend
		groupRate.toClient += rate.toClient
		groupRates[connection.GroupID] = groupRate

		tunnel := tunnelKey{groupID: connection.GroupID, tunnelID: connection.TunnelID}
		tunnelRate := tunnelRates[tunnel]
		tunnelRate.toBackend += rate.toBackend
		tunnelRate.toClient += rate.toClient
		tunnelRates[tunnel] = tunnelRate

		total.toBackend += rate.toBackend
		total.toClient += rate.toClient
	}

	s.mu.Lock()
	s.prevCounters = nextCounters
	s.rates = nextRates
	s.groupRates = groupRates
	s.tunnelRates = tunnelRates
	s.frpsRate = total
	s.runtimeState = state
	s.runtimeAt = now
	s.mu.Unlock()
}

func connectionKey(groupID int64, kind string, connectionID uint32) string {
	return strconv.FormatInt(groupID, 10) + "-" + kind + "-" + strconv.FormatUint(uint64(connectionID), 10)
}

// ParseConnectionKey splits a connection key produced by the diagnostics read
// model. It is the only place that accepts the key format.
func ParseConnectionKey(value string) (groupID int64, kind string, connectionID uint32, err error) {
	parts := strings.Split(value, "-")
	if len(parts) != 3 {
		return 0, "", 0, fmt.Errorf("connection key must be groupId-kind-connectionId")
	}
	groupID, err = strconv.ParseInt(parts[0], 10, 64)
	if err != nil || groupID <= 0 {
		return 0, "", 0, fmt.Errorf("connection key group id is invalid")
	}
	kind = parts[1]
	if err := validateConnectionKind(kind); err != nil {
		return 0, "", 0, err
	}
	parsed, err := strconv.ParseUint(parts[2], 10, 32)
	if err != nil || parsed == 0 {
		return 0, "", 0, fmt.Errorf("connection key connection id is invalid")
	}
	return groupID, kind, uint32(parsed), nil
}

func validateConnectionKey(groupID int64, kind string, connectionID uint32) error {
	if groupID <= 0 {
		return fmt.Errorf("group id must be greater than zero")
	}
	if err := validateConnectionKind(kind); err != nil {
		return err
	}
	if connectionID == 0 {
		return fmt.Errorf("connection id must be greater than zero")
	}
	return nil
}

func validateConnectionKind(kind string) error {
	switch kind {
	case state.ConnectionKindTCP, state.ConnectionKindUDP:
		return nil
	default:
		return fmt.Errorf("unsupported connection kind %q", kind)
	}
}

// captureTargetPort maps the public port of a connection onto the tunnel's
// local port range, mirroring connectionTargetAddr.
func captureTargetPort(localStart, remoteStart, remotePort uint16) uint16 {
	if remotePort < remoteStart {
		return localStart
	}
	port := uint32(localStart) + uint32(remotePort-remoteStart)
	if port > 65535 {
		return localStart
	}
	return uint16(port)
}

// captureBackendAddr resolves the tunnel backend endpoint used as the server
// side of the synthesized pcap flow. The pcap writer requires both endpoints to
// share one address family, so a backend that resolves to another family falls
// back to an unspecified address of the client's family while keeping the port.
func captureBackendAddr(ctx context.Context, client netip.AddrPort, host string, port uint16) netip.AddrPort {
	if port == 0 {
		port = 1
	}
	wildcard := wildcardAddr(client.Addr().Is4())
	host = strings.TrimSpace(host)
	if host == "" {
		return netip.AddrPortFrom(wildcard, port)
	}

	if addr, err := netip.ParseAddr(host); err == nil {
		addr = addr.Unmap()
		if !addr.IsUnspecified() && addr.Is4() == client.Addr().Is4() {
			return netip.AddrPortFrom(addr, port)
		}
		return netip.AddrPortFrom(wildcard, port)
	}

	lookupCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupNetIP(lookupCtx, "ip", host)
	if err != nil {
		return netip.AddrPortFrom(wildcard, port)
	}
	for _, addr := range addrs {
		addr = addr.Unmap()
		if !addr.IsUnspecified() && addr.Is4() == client.Addr().Is4() {
			return netip.AddrPortFrom(addr, port)
		}
	}
	return netip.AddrPortFrom(wildcard, port)
}

func wildcardAddr(is4 bool) netip.Addr {
	if is4 {
		return netip.AddrFrom4([4]byte{})
	}
	return netip.IPv6Unspecified()
}

func bytesPerSecond(delta int64, seconds float64) float64 {
	if delta <= 0 || seconds <= 0 {
		return 0
	}
	return float64(delta) / seconds
}

func memoryPercent(used, total int64) float64 {
	if total <= 0 {
		return 0
	}
	return float64(used) * 100 / float64(total)
}

func rowBool(row storage.Row, key string) (bool, error) {
	value, ok := row[key]
	if !ok || value == nil {
		return false, nil
	}
	switch typed := value.(type) {
	case bool:
		return typed, nil
	case int64:
		return typed != 0, nil
	case int:
		return typed != 0, nil
	case []byte:
		return strings.TrimSpace(string(typed)) != "0" && strings.TrimSpace(string(typed)) != "", nil
	case string:
		trimmed := strings.TrimSpace(typed)
		return trimmed != "0" && trimmed != "", nil
	default:
		return false, fmt.Errorf("unsupported bool value %T", value)
	}
}
