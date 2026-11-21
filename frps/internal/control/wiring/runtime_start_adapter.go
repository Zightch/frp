package wiring

import (
	"net"

	controlbind "github.com/zightch/frp/frps/internal/control/bind"
	controlrepo "github.com/zightch/frp/frps/internal/control/repo"
	controlruntime "github.com/zightch/frp/frps/internal/control/runtime"
	controllistener "github.com/zightch/frp/frps/internal/control/runtime/listener"
	"github.com/zightch/frp/frps/internal/system"
	"github.com/zightch/frp/frps/pkg/protocol"
)

type sessionRuntimeStartTarget struct {
	conn     net.Conn
	logger   Logger
	session  *sessionState
	group    controlrepo.GroupRuntime
	snapshot controlrepo.ConfigSnapshot
}

func (t sessionRuntimeStartTarget) SessionIsDone() bool { return t.session.IsDone() }

func (t sessionRuntimeStartTarget) SessionCanStartTunnelRuntime() bool {
	return t.session.CanStartTunnelRuntime()
}

func (t sessionRuntimeStartTarget) SessionActiveRuntimeTunnelIDs() map[uint32]struct{} {
	return t.session.ActiveRuntimeTunnelIDs()
}

func (t sessionRuntimeStartTarget) SessionResetRuntimeGenerationIfIdle() {
	t.session.ResetRuntimeGenerationIfIdle()
}

func (t sessionRuntimeStartTarget) SessionAttachTunnelListeners(configVersion uint64, tunnelID uint32, tcpListeners []net.Listener, udpListeners []controlbind.UDPListener) (bool, bool) {
	return t.session.AttachTunnelListeners(configVersion, tunnelID, tcpListeners, udpListeners)
}

func (t sessionRuntimeStartTarget) SessionHasActiveRuntimeListeners() bool {
	return t.session.HasActiveRuntimeListeners()
}

func (t sessionRuntimeStartTarget) Conn() net.Conn                          { return t.conn }
func (t sessionRuntimeStartTarget) Logger() controlruntime.Logger           { return t.logger }
func (t sessionRuntimeStartTarget) Group() controlruntime.GroupRuntime      { return t.group }
func (t sessionRuntimeStartTarget) Snapshot() controlruntime.ConfigSnapshot { return t.snapshot }
func (t sessionRuntimeStartTarget) getSession() *sessionState               { return t.session }

type sessionRuntimeStartPlan = controlruntime.SessionRuntimeStartPlan

type tunnelRuntimeServeContext struct {
	logger     Logger
	session    *sessionState
	runtimeIO  sessionRuntimeIOWriter
	tunnel     protocol.TunnelEntry
	remotePort uint16
}

func newSessionRuntimeStartTarget(conn net.Conn, logger Logger, session *sessionState) sessionRuntimeStartTarget {
	group, snapshot := session.CurrentGroupAndSnapshot()
	return sessionRuntimeStartTarget{
		conn:     conn,
		logger:   logger,
		session:  session,
		group:    group,
		snapshot: snapshot,
	}
}

func (s *Server) activeSession(groupID int64) (*activeSession, bool) {
	return s.supervisor.activeSession(groupID)
}

func (s *Server) ensureTunnelListeners(conn net.Conn, logger Logger, session *sessionState) error {
	target := newSessionRuntimeStartTarget(conn, logger, session)
	plan := controlruntime.PlanSessionRuntimeStart(s, target)
	return controlruntime.ApplySessionRuntimeStartPlan(s, target, plan)
}

func (s *Server) startTunnelListeners(opCtx controlruntime.TunnelListenerOperationContext) (controllistener.TunnelListenerBatch, error) {
	starter := controllistener.NewStarter(controllistener.StarterOptions{
		Factory: s.listeners,
	})
	return starter.StartTunnelListeners(opCtx)
}

func (s *Server) resolveGroupEffectiveIP(group controlrepo.GroupRuntime) (string, error) {
	effectiveIP, err := system.NormalizeListenIP(group.EffectiveIP)
	if err != nil {
		return "", &controlruntime.GroupEffectiveIPStartError{
			EffectiveIP: group.EffectiveIP,
			Kind:        controlruntime.GroupEffectiveIPStartErrorInvalid,
			Cause:       err,
		}
	}
	if system.IsSpecialListenIP(effectiveIP) {
		return effectiveIP, nil
	}
	if s.network != nil && !s.network.Current().HasIP(effectiveIP) {
		return "", &controlruntime.GroupEffectiveIPStartError{
			EffectiveIP: effectiveIP,
			Kind:        controlruntime.GroupEffectiveIPStartErrorNotLocal,
		}
	}
	return effectiveIP, nil
}

func (s *Server) serveTunnelListener(serve tunnelRuntimeServeContext, listener net.Listener) {
	s.serveTunnelListenerOverTCPWork(serve, listener)
}

func (s *Server) serveUDPTunnelListener(serve tunnelRuntimeServeContext, listener controlbind.UDPListener) {
	s.udpHandler().ServeUDPTunnelListener(udpServeContext(serve), listener)
}
