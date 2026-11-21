package wiring

import (
	"log/slog"
	"net"
	"sync"
	"time"

	"github.com/zightch/frp/frps/internal/clock"
	controlbind "github.com/zightch/frp/frps/internal/control/bind"
	controlrepo "github.com/zightch/frp/frps/internal/control/repo"
	controlruntime "github.com/zightch/frp/frps/internal/control/runtime"
	controllistener "github.com/zightch/frp/frps/internal/control/runtime/listener"
	controlsession "github.com/zightch/frp/frps/internal/control/session"
	"github.com/zightch/frp/frps/pkg/protocol"
)

var _ controlruntime.RuntimeScannerDeps = (*Server)(nil)
var _ controlruntime.RuntimeStartDeps = (*Server)(nil)
var _ controlruntime.RuntimeServeDeps = (*Server)(nil)
var _ controlruntime.RuntimeAuditedSessionRecoveryDeps = (*Server)(nil)

func (s *Server) IsShuttingDown() bool           { return s.isShuttingDown() }
func (s *Server) Logger() *slog.Logger           { return s.logger }
func (s *Server) Repo() controlrepo.Repository   { return s.repo }
func (s *Server) Clock() clock.Clock             { return s.clock }
func (s *Server) Scheduler() clock.Scheduler     { return s.scheduler }
func (s *Server) ScanWG() *sync.WaitGroup        { return &s.scanWG }
func (s *Server) RuntimeScanPoll() time.Duration { return s.timeouts().RuntimeScanPoll }
func (s *Server) RetryTracker() *controlruntime.TunnelRetryTracker {
	if s == nil {
		return nil
	}
	return s.runtimeRetries
}

func (s *Server) ActiveSession(groupID int64) (*controlruntime.ActiveSession, bool) {
	if s == nil || s.supervisor == nil {
		return nil, false
	}
	return s.supervisor.ActiveSession(groupID)
}

func (s *Server) ResolveGroupEffectiveIP(group controlruntime.GroupRuntime) (string, error) {
	return s.resolveGroupEffectiveIP(group)
}

func (s *Server) StartTunnelListeners(opCtx controlruntime.TunnelListenerOperationContext) (controllistener.TunnelListenerBatch, error) {
	return s.startTunnelListeners(opCtx)
}

func (s *Server) ShutdownSession(session controlruntime.SessionRuntimeStartTarget) {
	if adapter, ok := session.(sessionRuntimeStartTargetAdapter); ok {
		s.shutdownSession(adapter.getSession())
	}
}

func (s *Server) ServeUDPIdleCleanup(conn net.Conn, logger controlruntime.Logger, session controlruntime.SessionRuntimeStartTarget) {
	if adapter, ok := session.(sessionRuntimeStartTargetAdapter); ok {
		s.serveUDPIdleCleanup(conn, logger, adapter.getSession())
	}
}

func (s *Server) ServeTunnelListener(serve controlruntime.TunnelRuntimeServeContext, listener net.Listener) {
	s.serveTunnelListener(convertServeContext(serve), listener)
}

func (s *Server) ServeUDPTunnelListener(serve controlruntime.TunnelRuntimeServeContext, listener controlbind.UDPListener) {
	s.serveUDPTunnelListener(convertServeContext(serve), listener)
}

func (s *Server) NewTunnelRuntimeServeContext(opCtx controlruntime.TunnelListenerOperationContext, target controlruntime.SessionRuntimeStartTarget, remotePort uint16) controlruntime.TunnelRuntimeServeContext {
	session := target.(sessionRuntimeStartTargetAdapter).getSession()
	return controlruntime.TunnelRuntimeServeContext{
		Logger:     target.Logger(),
		Session:    target,
		RuntimeIO:  newSessionRuntimeIOWriter(s, target.Conn(), session, opCtx.ConfigVersion),
		Tunnel:     opCtx.Tunnel,
		RemotePort: remotePort,
	}
}

type sessionRuntimeStartTargetAdapter interface {
	getSession() *sessionState
}

func (s *Server) RequestAuditedSessionRuntimeRecovery(sessionID uint64, targetTunnels []protocol.TunnelEntry) error {
	return s.requestAuditedSessionRuntimeRecovery(sessionID, targetTunnels)
}

func (s *Server) RuntimeExecutor(sessionID uint64) *controlruntime.RuntimeExecutor {
	runtime := s.runtimeExecutor(sessionID)
	if runtime == nil {
		return nil
	}
	return &controlruntime.RuntimeExecutor{
		GroupID: runtime.groupID,
		Conn:    runtime.conn,
		Logger:  runtime.logger,
		Session: runtime.session,
	}
}

func (s *Server) DispatchBySessionID(sessionID uint64, event controlsession.Event) bool {
	if s == nil || s.supervisor == nil {
		return false
	}
	return s.supervisor.DispatchBySessionID(sessionID, event)
}

func (s *Server) ApplyActiveSessionConfigRecovery(groupID int64, group controlruntime.GroupRuntime) error {
	active, ok := s.activeSession(groupID)
	if !ok || active == nil || active.session == nil {
		return nil
	}
	if s.supervisor == nil {
		return nil
	}
	event := active.session.PrepareDesiredGroupUpdate(group)
	s.supervisor.DispatchBySessionID(active.session.ID, event)
	return nil
}

func (s *Server) SessionState(sessionID uint64) (controlsession.SessionState, bool) {
	if s == nil || s.supervisor == nil {
		return controlsession.SessionState{}, false
	}
	return s.supervisor.SessionState(sessionID)
}

func convertServeContext(serve controlruntime.TunnelRuntimeServeContext) tunnelRuntimeServeContext {
	var session *sessionState
	if adapter, ok := serve.Session.(sessionRuntimeStartTargetAdapter); ok {
		session = adapter.getSession()
	}
	return tunnelRuntimeServeContext{
		logger:     serve.Logger,
		session:    session,
		runtimeIO:  serve.RuntimeIO.(sessionRuntimeIOWriter),
		tunnel:     serve.Tunnel,
		remotePort: serve.RemotePort,
	}
}
