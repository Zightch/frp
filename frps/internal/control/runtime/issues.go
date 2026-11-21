package runtime

import (
	"strings"
	"sync"

	"github.com/zightch/frp/frps/pkg/protocol"
)

type tunnelIssue struct {
	Reason        string
	Kind          RuntimeIssueKind
	ConfigVersion uint64
}

type IssueStore struct {
	mu      sync.RWMutex
	tunnels map[int64]tunnelIssue
}

func NewIssueStore() *IssueStore {
	return &IssueStore{
		tunnels: make(map[int64]tunnelIssue),
	}
}

// Snapshot 返回包含展示文案与结构化分类的问题快照。
func (s *IssueStore) Snapshot() map[int64]RuntimeIssue {
	if s == nil {
		return nil
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	if len(s.tunnels) == 0 {
		return nil
	}

	issues := make(map[int64]RuntimeIssue, len(s.tunnels))
	for tunnelID, issue := range s.tunnels {
		issues[tunnelID] = RuntimeIssue{
			Reason: issue.Reason,
			Kind:   issue.Kind,
		}
	}
	return issues
}

// SnapshotReasons 返回仅包含展示文案的问题快照，供管理 API 展示 status_reason 使用。
func (s *IssueStore) SnapshotReasons() map[int64]string {
	if s == nil {
		return nil
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	if len(s.tunnels) == 0 {
		return nil
	}

	issues := make(map[int64]string, len(s.tunnels))
	for tunnelID, issue := range s.tunnels {
		issues[tunnelID] = issue.Reason
	}
	return issues
}

func (s *IssueStore) ClearTunnels(tunnels []protocol.TunnelEntry) {
	if s == nil || len(tunnels) == 0 {
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	for _, tunnel := range tunnels {
		delete(s.tunnels, int64(tunnel.TunnelID))
	}
}

func (s *IssueStore) RecordForConfig(tunnelID uint32, configVersion uint64, reason string, kind RuntimeIssueKind) {
	if s == nil || tunnelID == 0 {
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	current, ok := s.tunnels[int64(tunnelID)]
	if ok && configVersion != 0 && current.ConfigVersion > configVersion {
		return
	}

	trimmedReason := strings.TrimSpace(reason)
	if trimmedReason == "" {
		delete(s.tunnels, int64(tunnelID))
		return
	}

	s.tunnels[int64(tunnelID)] = tunnelIssue{
		Reason:        trimmedReason,
		Kind:          kind,
		ConfigVersion: configVersion,
	}
}

func (s *IssueStore) ClearUnknown(knownTunnelIDs map[int64]struct{}) {
	if s == nil {
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	for tunnelID := range s.tunnels {
		if _, ok := knownTunnelIDs[tunnelID]; ok {
			continue
		}
		delete(s.tunnels, tunnelID)
	}
}
