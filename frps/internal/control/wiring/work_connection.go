package wiring

import (
	"errors"
	"log/slog"
	"net"

	controlprotocolerrors "github.com/zightch/frp/frps/internal/control/protocol/errors"
	controlframeio "github.com/zightch/frp/frps/internal/control/protocol/frameio"
	"github.com/zightch/frp/frps/pkg/framebuf"
	"github.com/zightch/frp/frps/pkg/protocol"
)

func (s *Server) handleTCPWorkConnection(conn net.Conn, initialFrame protocol.Frame, logger *slog.Logger) {
	logger.Info("frpc tcp work connection accepted")

	handle, session, err := s.negotiateTCPWork(conn, initialFrame)
	if err != nil {
		level, reason := controlprotocolerrors.ConnectionDetails(err)
		logConnection(logger, level, "frpc tcp work handshake failed", err)
		logger.Info("frpc tcp work connection closed", "reason", reason)
		return
	}

	group := session.CurrentGroup()
	logger = logger.With(
		"session_id", session.ID,
		"group_id", group.ID,
		"group_name", group.Name,
	)
	logger.Info("frpc tcp work connection ready")

	<-handle.Done()

	logger.Info("frpc tcp work connection closed", "reason", "completed")
}

func (s *Server) negotiateTCPWork(conn net.Conn, initialFrame protocol.Frame) (*tcpWorkConnHandle, *sessionState, error) {
	if initialFrame.Type != protocol.TypeTCPWorkHello {
		return nil, nil, s.replyError(
			conn,
			initialFrame.RequestID,
			initialFrame.StreamID,
			protocol.ErrorCodeProtocolBadBody,
			"expected tcp.work.hello, got %s",
			initialFrame.Type.String(),
		)
	}
	if initialFrame.RequestID == 0 {
		return nil, nil, s.replyError(conn, 0, initialFrame.StreamID, protocol.ErrorCodeProtocolBadBody, "tcp.work.hello requestId must be non-zero")
	}
	if initialFrame.StreamID != 0 {
		return nil, nil, s.replyError(conn, initialFrame.RequestID, initialFrame.StreamID, protocol.ErrorCodeProtocolBadBody, "tcp.work.hello streamId must be zero")
	}

	hello, err := protocol.UnmarshalTCPWorkHello(initialFrame.Body)
	if err != nil {
		return nil, nil, s.replyProtocolError(conn, initialFrame, err)
	}

	runtime := s.runtimeExecutor(hello.SessionID)
	if runtime == nil || runtime.session == nil {
		return nil, nil, s.replyWorkAuthFailed(conn, initialFrame.RequestID)
	}
	session := runtime.session

	registerFrame, err := s.readFrameWithSessionTimeout(conn, session, s.timeouts().ControlRead)
	if err != nil {
		return nil, nil, s.replyProtocolErrorWithSession(conn, session, registerFrame, err)
	}
	if registerFrame.Type != protocol.TypeTCPWorkRegister {
		return nil, nil, s.replyErrorWithSession(
			conn,
			session,
			registerFrame.RequestID,
			registerFrame.StreamID,
			protocol.ErrorCodeProtocolBadBody,
			"expected tcp.work.register, got %s",
			registerFrame.Type.String(),
		)
	}
	if registerFrame.RequestID == 0 {
		return nil, nil, s.replyErrorWithSession(conn, session, 0, registerFrame.StreamID, protocol.ErrorCodeProtocolBadBody, "tcp.work.register requestId must be non-zero")
	}
	if registerFrame.StreamID != 0 {
		return nil, nil, s.replyErrorWithSession(conn, session, registerFrame.RequestID, registerFrame.StreamID, protocol.ErrorCodeProtocolBadBody, "tcp.work.register streamId must be zero")
	}

	register, err := protocol.UnmarshalTCPWorkRegister(registerFrame.Body)
	if err != nil {
		return nil, nil, s.replyProtocolErrorWithSession(conn, session, registerFrame, err)
	}
	if !session.MatchTCPWorkSecret(register.WorkSecret) {
		return nil, nil, s.replyWorkAuthFailed(conn, registerFrame.RequestID)
	}

	readyBody, err := protocol.MarshalTCPWorkReady(protocol.TCPWorkReady{})
	if err != nil {
		return nil, nil, err
	}
	if err := s.writeFrameWithSession(conn, session, protocol.Frame{
		Type:      protocol.TypeTCPWorkReady,
		RequestID: registerFrame.RequestID,
		Body:      readyBody,
	}); err != nil {
		return nil, nil, err
	}

	handle, err := s.registerTCPWorkConn(session, conn)
	if err != nil {
		return nil, nil, err
	}
	return handle, session, nil
}

// registerTCPWorkConn 建立 work 连接的多流状态并启动读循环。
// 读循环在握手完成后才启动，避免抢走 tcp.work.* 帧。
func (s *Server) registerTCPWorkConn(session *sessionState, conn net.Conn) (*tcpWorkConnHandle, error) {
	// 数据面帧不设单帧写超时：连接级超时由读循环和会话生命周期兜底，
	// 每帧两次 deadline 系统调用在高速转发下开销明显。
	dataWriter := controlframeio.Writer{
		Frames:       s.frames,
		Conn:         conn,
		WriteTimeout: 0,
		Context:      s.frameContext(conn, session),
	}
	mux := newWorkConnMux(session, dataWriter.WriteFrame)
	handle, err := newTCPWorkConnHandle(conn, mux)
	if err != nil {
		return nil, err
	}
	if err := session.RegisterTCPWorkConn(handle); err != nil {
		return nil, err
	}

	go mux.start(func() ([]byte, func(), error) {
		return framebuf.ReadFrameFrom(s.frames, conn, 0, s.frameContext(conn, session))
	})
	return handle, nil
}

func (s *Server) replyWorkAuthFailed(conn net.Conn, requestID uint32) error {
	return s.replyError(conn, requestID, 0, protocol.ErrorCodeAuthWorkFailed, "tcp work auth failed")
}

func (s *Server) replyTCPWorkRegisterError(conn net.Conn, session *sessionState, frame protocol.Frame, err error) error {
	switch {
	case errors.Is(err, errTCPWorkPoolClosed), errors.Is(err, net.ErrClosed):
		return s.replyErrorWithSession(
			conn,
			session,
			frame.RequestID,
			0,
			protocol.ErrorCodeAuthSessionNotFound,
			"session %d closed",
			session.ID,
		)
	default:
		return s.replyErrorWithSession(
			conn,
			session,
			frame.RequestID,
			0,
			protocol.ErrorCodeProtocolBadBody,
			"%s",
			err.Error(),
		)
	}
}
