package diagnostics

import (
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/zightch/frp/frps/internal/clock"
	"github.com/zightch/frp/frps/internal/storage"
	"github.com/zightch/frp/frps/pkg/tap"
)

const captureQueueDepth = 256

// errCaptureExists is returned when the connection already has a capture task.
var errCaptureExists = errors.New("抓包任务已存在，请直接去抓包页查看")

type captureManager struct {
	dir     string
	store   *storage.SQL
	runtime Runtime
	clock   clock.Clock
	logger  *slog.Logger

	mu       sync.Mutex
	active   map[int64]*activeCapture
	starting map[string]struct{}
}

type activeCapture struct {
	record       CaptureRecord
	key          string
	groupID      int64
	kind         string
	connectionID uint32

	sink *captureSink
	file *os.File
	gzip *gzip.Writer
}

type captureTarget struct {
	record       CaptureRecord
	key          string
	groupID      int64
	kind         string
	connectionID uint32
	flow         tap.Flow
}

func newCaptureManager(dir string, store *storage.SQL, runtime Runtime, clockSource clock.Clock, logger *slog.Logger) *captureManager {
	if clockSource == nil {
		clockSource = clock.NewRealClock()
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &captureManager{
		dir:      dir,
		store:    store,
		runtime:  runtime,
		clock:    clockSource,
		logger:   logger,
		active:   make(map[int64]*activeCapture),
		starting: make(map[string]struct{}),
	}
}

func (m *captureManager) Start(ctx context.Context, target captureTarget) (CaptureRecord, error) {
	if target.key != "" {
		if err := m.reserve(target.key); err != nil {
			return CaptureRecord{}, err
		}
		defer m.release(target.key)
	}

	if err := os.MkdirAll(m.dir, 0o755); err != nil {
		return CaptureRecord{}, fmt.Errorf("create capture directory: %w", err)
	}

	record := target.record
	record.Status = CaptureStatusActive
	record.Format = captureFormatPcap
	record.StartedAtMs = uint64(m.clock.Now().UTC().UnixMilli())

	id, err := insertCaptureRecord(ctx, m.store, record)
	if err != nil {
		return CaptureRecord{}, err
	}
	record.ID = id
	record.FileName = captureFileName(record)

	filePath := filepath.Join(m.dir, record.FileName)
	file, err := os.OpenFile(filePath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		record.Status = CaptureStatusFailed
		record.Error = err.Error()
		_ = updateCaptureResult(ctx, m.store, record)
		return record, fmt.Errorf("create capture file: %w", err)
	}

	gzipWriter := gzip.NewWriter(file)
	pcap, err := tap.NewPcapWriter(gzipWriter, target.flow)
	if err != nil {
		_ = gzipWriter.Close()
		_ = file.Close()
		_ = os.Remove(filePath)
		record.Status = CaptureStatusFailed
		record.Error = err.Error()
		_ = updateCaptureResult(ctx, m.store, record)
		return record, fmt.Errorf("start pcap writer: %w", err)
	}

	sink := newCaptureSink(pcap)
	if err := m.runtime.AttachCapture(target.groupID, target.kind, target.connectionID, sink); err != nil {
		sink.Close()
		_ = gzipWriter.Close()
		_ = file.Close()
		_ = os.Remove(filePath)
		record.Status = CaptureStatusFailed
		record.Error = err.Error()
		_ = updateCaptureResult(ctx, m.store, record)
		return record, err
	}

	if err := updateCaptureFileName(ctx, m.store, id, record.FileName); err != nil {
		_ = m.runtime.DetachCapture(target.groupID, target.kind, target.connectionID, sink)
		sink.Close()
		_ = gzipWriter.Close()
		_ = file.Close()
		return record, err
	}

	m.mu.Lock()
	m.active[id] = &activeCapture{
		record:       record,
		key:          target.key,
		groupID:      target.groupID,
		kind:         target.kind,
		connectionID: target.connectionID,
		sink:         sink,
		file:         file,
		gzip:         gzipWriter,
	}
	m.mu.Unlock()

	return record, nil
}

// reserve claims the connection for one capture task. A connection may have at
// most one active or starting capture; different connections are independent.
func (m *captureManager) reserve(key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, ok := m.starting[key]; ok {
		return errCaptureExists
	}
	for _, capture := range m.active {
		if capture.key == key {
			return errCaptureExists
		}
	}
	m.starting[key] = struct{}{}
	return nil
}

func (m *captureManager) release(key string) {
	m.mu.Lock()
	delete(m.starting, key)
	m.mu.Unlock()
}

// Stop finalizes one active capture and returns the stored record.
func (m *captureManager) Stop(ctx context.Context, id int64) (CaptureRecord, error) {
	m.mu.Lock()
	active := m.active[id]
	delete(m.active, id)
	m.mu.Unlock()

	if active == nil {
		return getCaptureRecord(ctx, m.store, id)
	}

	_ = m.runtime.DetachCapture(active.groupID, active.kind, active.connectionID, active.sink)
	active.sink.Close()

	closeErr := active.gzip.Close()
	fileErr := active.file.Close()

	record := active.record
	record.Status = CaptureStatusStopped
	record.PacketCount = active.sink.Packets()
	record.ByteCount = active.sink.Bytes()
	record.StoppedAtMs = uint64(m.clock.Now().UTC().UnixMilli())
	record.Error = active.sink.Error()
	if info, err := os.Stat(filepath.Join(m.dir, record.FileName)); err == nil {
		record.ByteCount = info.Size()
	}
	switch {
	case closeErr != nil:
		record.Error = closeErr.Error()
	case fileErr != nil:
		record.Error = fileErr.Error()
	}

	if err := updateCaptureResult(ctx, m.store, record); err != nil {
		return record, err
	}
	return record, nil
}

// Delete stops a capture if needed, removes its file and deletes the record.
func (m *captureManager) Delete(ctx context.Context, id int64) error {
	record, err := m.Stop(ctx, id)
	if err != nil {
		return err
	}
	if record.FileName != "" {
		if err := os.Remove(filepath.Join(m.dir, record.FileName)); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("delete capture file: %w", err)
		}
	}
	return deleteCaptureRecord(ctx, m.store, id)
}

// StopStale stops captures whose connection disappeared from the runtime.
func (m *captureManager) StopStale(ctx context.Context, alive map[string]struct{}) {
	m.mu.Lock()
	stale := make([]int64, 0)
	for id, active := range m.active {
		if _, ok := alive[active.key]; !ok {
			stale = append(stale, id)
		}
	}
	m.mu.Unlock()

	for _, id := range stale {
		if _, err := m.Stop(ctx, id); err != nil {
			m.logger.Warn("stop stale capture failed", "capture_id", id, "error", err)
		}
	}
}

func (m *captureManager) StopAll(ctx context.Context) {
	m.mu.Lock()
	ids := make([]int64, 0, len(m.active))
	for id := range m.active {
		ids = append(ids, id)
	}
	m.mu.Unlock()

	for _, id := range ids {
		if _, err := m.Stop(ctx, id); err != nil {
			m.logger.Warn("stop capture on shutdown failed", "capture_id", id, "error", err)
		}
	}
}

func (m *captureManager) ActiveRecord(id int64) (CaptureRecord, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	active, ok := m.active[id]
	if !ok {
		return CaptureRecord{}, false
	}
	record := active.record
	record.PacketCount = active.sink.Packets()
	record.ByteCount = active.sink.Bytes()
	return record, true
}

func (m *captureManager) FilePath(record CaptureRecord) string {
	return filepath.Join(m.dir, record.FileName)
}

func captureFileName(record CaptureRecord) string {
	stamp := time.UnixMilli(int64(record.StartedAtMs)).UTC().Format("20060102T150405")
	parts := []string{
		fmt.Sprintf("%06d", record.ID),
		sanitizeNamePart(record.GroupName),
		sanitizeNamePart(record.TunnelName),
		stamp,
	}
	return strings.Join(parts, "-") + ".pcap.gz"
}

func sanitizeNamePart(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "unknown"
	}
	var builder strings.Builder
	for _, char := range value {
		switch {
		case unicode.IsLetter(char), unicode.IsDigit(char), char == '.', char == '_':
			builder.WriteRune(char)
		default:
			builder.WriteByte('_')
		}
		if builder.Len() >= 24 {
			break
		}
	}
	return builder.String()
}

type capturePacket struct {
	direction tap.Direction
	payload   []byte
}

// captureSink queues payload copies for one pcap writer. Write blocks only when
// the queue is full, so a slow disk slows the captured connection instead of
// dropping bytes.
type captureSink struct {
	ch   chan capturePacket
	stop chan struct{}
	done chan struct{}

	mu     sync.RWMutex
	closed bool

	packets atomic.Int64
	bytes   atomic.Int64

	errMu sync.Mutex
	err   error
}

func newCaptureSink(pcap *tap.PcapWriter) *captureSink {
	sink := &captureSink{
		ch:   make(chan capturePacket, captureQueueDepth),
		stop: make(chan struct{}),
		done: make(chan struct{}),
	}
	go sink.run(pcap)
	return sink
}

func (s *captureSink) Write(direction tap.Direction, payload []byte) {
	if s == nil || len(payload) == 0 {
		return
	}

	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return
	}

	copied := append([]byte(nil), payload...)
	select {
	case s.ch <- capturePacket{direction: direction, payload: copied}:
	case <-s.stop:
	}
}

func (s *captureSink) Close() {
	if s == nil {
		return
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	close(s.stop)
	s.mu.Unlock()

	<-s.done
}

func (s *captureSink) Packets() int64 {
	return s.packets.Load()
}

func (s *captureSink) Bytes() int64 {
	return s.bytes.Load()
}

func (s *captureSink) Error() string {
	s.errMu.Lock()
	defer s.errMu.Unlock()
	if s.err == nil {
		return ""
	}
	return s.err.Error()
}

func (s *captureSink) run(pcap *tap.PcapWriter) {
	defer close(s.done)
	for {
		select {
		case packet := <-s.ch:
			s.persist(pcap, packet)
		case <-s.stop:
			for {
				select {
				case packet := <-s.ch:
					s.persist(pcap, packet)
				default:
					return
				}
			}
		}
	}
}

func (s *captureSink) persist(pcap *tap.PcapWriter, packet capturePacket) {
	s.errMu.Lock()
	failed := s.err != nil
	s.errMu.Unlock()
	if failed {
		return
	}

	if err := pcap.Write(packet.direction, packet.payload); err != nil {
		s.errMu.Lock()
		s.err = err
		s.errMu.Unlock()
		return
	}
	s.packets.Add(1)
	s.bytes.Add(int64(len(packet.payload)))
}
