package wiring

import (
	controlruntime "github.com/zightch/frp/frps/internal/control/runtime"
	"github.com/zightch/frp/frps/pkg/protocol"
)

func (s *Server) TunnelRuntimeIssues() map[int64]string {
	if s == nil || s.runtimeIssues == nil {
		return nil
	}
	return s.runtimeIssues.SnapshotReasons()
}

// tunnelRuntimeIssueSnapshot 返回包含展示文案与结构化分类的问题快照。
func (s *Server) tunnelRuntimeIssueSnapshot() map[int64]controlruntime.RuntimeIssue {
	if s == nil || s.runtimeIssues == nil {
		return nil
	}
	return s.runtimeIssues.Snapshot()
}

func (s *Server) clearTunnelRuntimeIssues(tunnels []protocol.TunnelEntry) {
	if s == nil || s.runtimeIssues == nil {
		return
	}
	s.runtimeIssues.ClearTunnels(tunnels)
}

func (s *Server) recordTunnelRuntimeIssueForConfig(tunnelID uint32, configVersion uint64, reason string, kind controlruntime.RuntimeIssueKind) {
	if s == nil || s.runtimeIssues == nil {
		return
	}
	s.runtimeIssues.RecordForConfig(tunnelID, configVersion, reason, kind)
}

// recordTunnelRuntimeIssueForError 在记录时依据结构化错误判定一次分类。
func (s *Server) recordTunnelRuntimeIssueForError(tunnelID uint32, configVersion uint64, reason string, cause error) {
	s.recordTunnelRuntimeIssueForConfig(tunnelID, configVersion, reason, controlruntime.IssueKindForError(cause))
}

func (s *Server) clearUnknownTunnelRuntimeIssues(knownTunnelIDs map[int64]struct{}) {
	if s == nil || s.runtimeIssues == nil {
		return
	}
	s.runtimeIssues.ClearUnknown(knownTunnelIDs)
}

func (s *Server) RecordTunnelRuntimeIssueForConfig(tunnelID uint32, configVersion uint64, reason string, kind controlruntime.RuntimeIssueKind) {
	s.recordTunnelRuntimeIssueForConfig(tunnelID, configVersion, reason, kind)
}

func (s *Server) ClearUnknownTunnelRuntimeIssues(knownTunnelIDs map[int64]struct{}) {
	s.clearUnknownTunnelRuntimeIssues(knownTunnelIDs)
}
