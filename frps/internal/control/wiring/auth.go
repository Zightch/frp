package wiring

import (
	"context"
	"crypto/rand"
	"fmt"
	"log/slog"
	"math/big"
	"net"
	"time"

	controlauth "github.com/zightch/frp/frps/internal/control/protocol/auth"
	controlprotocolerrors "github.com/zightch/frp/frps/internal/control/protocol/errors"
	controlruntime "github.com/zightch/frp/frps/internal/control/runtime"
	controlsession "github.com/zightch/frp/frps/internal/control/session"
	"github.com/zightch/frp/frps/pkg/protocol"
)

const defaultTCPWorkPoolSize = 32

func (s *Server) authenticate(conn net.Conn, expectedClientID [16]byte, logger *slog.Logger) (*sessionState, *controlsession.Agent, error) {
	result, err := controlauth.Authenticate(controlauth.AuthenticateOptions{
		Conn:             conn,
		ExpectedClientID: expectedClientID,
		Reader:           controlauth.FrameReaderFunc(s.readFrame),
		Writer:           s.frameWriter(conn, nil),
		Repository:       s.repo,
		Challenges:       s.authChallenges,
		ReadTimeout:      s.timeouts().ControlRead,
		FailureDelay:     s.authFailureDelay,
		Sleep:            time.Sleep,
	})
	if err != nil {
		return nil, nil, err
	}
	group := result.Group

	sessionID := s.nextSessionID.Add(1)
	workSecret, err := randomTCPWorkSecret()
	if err != nil {
		return nil, nil, fmt.Errorf("generate tcp work secret: %w", err)
	}
	remoteEndpoint := connectionRemoteEndpoint(conn)
	claim := s.supervisor.ClaimAuthenticatedGroupSlot(group.ID, sessionID, remoteEndpoint)
	if !claim.Accepted {
		message := "other frpc already online"
		if claim.OccupiedEndpoint != "" {
			message = fmt.Sprintf("other frpc already online ip=%s", claim.OccupiedEndpoint)
		}
		return nil, nil, controlprotocolerrors.ReplyError(
			s.frameWriter(conn, nil),
			result.FinishRequestID,
			0,
			protocol.ErrorCodeAuthClientLimitReached,
			"%s",
			message,
		)
	}

	session := newSessionState(
		sessionID,
		group,
		controlruntime.RuntimeSnapshotForGroup(group),
		controlruntime.SessionReadTimeout(s.timeouts().HeartbeatInterval, s.timeouts().ControlRead),
	)
	session.SetTCPWorkConfig(defaultTCPWorkPoolSize, workSecret)
	session.SetSharedRateLimitStore(s.sharedRate)
	session.udpAdmission = s.udpAdmission
	session.notifyUDPEviction = func(id uint32) {
		if err := s.sendUDPClose(conn, session, id, protocol.CloseReasonAdminTerminated, "udp session capacity reached"); err != nil && logger != nil {
			logger.Warn("notify UDP session eviction failed", "session_id", id, "error", err)
		}
	}
	initial := controlsession.NewState(group.ID, session.ID)
	desired := controlruntime.DesiredRuntimeFromGroup(group)
	initial.Desired = &desired

	runtime := &runtimeExecutor{
		groupID: group.ID,
		conn:    conn,
		logger:  logger,
		session: session,
	}
	agent := s.supervisor.AttachSession(context.Background(), initial, runtime)
	if agent == nil {
		s.supervisor.ReleaseGroupSlot(group.ID, sessionID)
		return nil, nil, fmt.Errorf("control supervisor is unavailable")
	}
	attachEvent := controlsession.SessionAttached{
		ConnID:         conn.RemoteAddr().String(),
		HelloRequestID: result.FinishRequestID,
	}
	if !agent.Enqueue(attachEvent) {
		s.supervisor.DetachRuntime(session.ID)
		return nil, nil, fmt.Errorf("control session attach failed")
	}

	return session, agent, nil
}

func (s *Server) authFailureDelay() time.Duration {
	values := s.timeouts()
	minDelay := values.AuthFailDelayMin
	maxDelay := values.AuthFailDelayMax
	if maxDelay <= minDelay {
		return minDelay
	}

	span := int64(maxDelay - minDelay)
	n, err := rand.Int(rand.Reader, big.NewInt(span+1))
	if err != nil {
		return minDelay
	}
	return minDelay + time.Duration(n.Int64())
}

func randomTCPWorkSecret() ([32]byte, error) {
	var secret [32]byte
	_, err := rand.Read(secret[:])
	return secret, err
}

func connectionRemoteEndpoint(conn net.Conn) string {
	if conn == nil {
		return ""
	}
	return remoteAddrEndpoint(conn.RemoteAddr())
}

func remoteAddrEndpoint(addr net.Addr) string {
	if addr == nil {
		return ""
	}
	return addr.String()
}
