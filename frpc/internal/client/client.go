package client

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"sync"
	"time"

	appconfig "github.com/zightch/frp/frpc/internal/config"
	"github.com/zightch/frp/frps/pkg/observe"
	"github.com/zightch/frp/frps/pkg/protocol"
	"github.com/zightch/frp/frps/pkg/transport"
)

const (
	defaultDialTimeout = 5 * time.Second
	defaultReadTimeout = 5 * time.Second
	// loginReadTimeout covers the server's maximum auth failure delay plus handshake time.
	loginReadTimeout = 15 * time.Second
)

type dialFunc func(context.Context, string, string) (net.Conn, error)

type Client struct {
	config         appconfig.Config
	logger         *slog.Logger
	version        string
	dialContext    dialFunc
	readTimeout    time.Duration
	frameIO        transport.FrameIO
	buildTLSConfig func(string) (*tls.Config, error)

	reconnect reconnectBackoff
	// reconnectSleep is overridable in tests; nil uses a real timer.
	reconnectSleep func(context.Context, time.Duration) bool

	logMu           sync.Mutex
	connectState    clientConnectionState
	backendFailures map[string]struct{}

	stateMu sync.RWMutex
	state   *sessionState
}

func New(cfg appconfig.Config, logger *slog.Logger, version string) *Client {
	dialer := &net.Dialer{Timeout: defaultDialTimeout}
	return &Client{
		config:          cfg,
		logger:          logger,
		version:         version,
		dialContext:     dialer.DialContext,
		readTimeout:     defaultReadTimeout,
		frameIO:         transport.RealFrameIO{},
		connectState:    connectionStateStartup,
		backendFailures: make(map[string]struct{}),
	}
}

func (c *Client) Run(ctx context.Context) error {
	if err := c.config.Validate(); err != nil {
		return err
	}

	credentials, err := appconfig.ParseKey(c.config.Key)
	if err != nil {
		return err
	}

	var attempt uint64
	for {
		attempt++
		err := c.runOnce(ctx, credentials)
		if ctx.Err() != nil {
			return nil
		}
		if err == nil {
			return nil
		}

		wait, class := c.reconnect.next(err)
		c.noteReconnect()
		c.logReconnectAttempt(attempt, class, wait, err)
		if !c.waitReconnect(ctx, wait) {
			return nil
		}
	}
}

func (c *Client) waitReconnect(ctx context.Context, delay time.Duration) bool {
	if c == nil {
		return false
	}
	if c.reconnectSleep != nil {
		return c.reconnectSleep(ctx, delay)
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func (c *Client) runOnce(ctx context.Context, credentials appconfig.Credentials) error {
	conn, err := c.dialContext(ctx, "tcp", c.config.Server)
	if err != nil {
		return err
	}
	defer conn.Close()

	err = c.runSession(ctx, conn, credentials)
	if err == nil {
		return nil
	}
	return err
}

func (c *Client) runSession(ctx context.Context, conn net.Conn, credentials appconfig.Credentials) error {
	conn, state, err := c.login(conn, credentials)
	if err != nil {
		return err
	}
	c.stateMu.Lock()
	c.state = state
	c.stateMu.Unlock()
	defer func() {
		c.stateMu.Lock()
		if c.state == state {
			c.state = nil
		}
		c.stateMu.Unlock()
	}()

	sessionCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer state.closeAllTCPWorkConns()
	defer state.closeAllStreams()
	defer state.closeAllUDPSessions()

	workers := 2
	if state.tcpWorkPoolTargetValue() > 0 {
		workers++
	}
	errCh := make(chan error, workers)
	go func() {
		errCh <- c.readLoop(sessionCtx, conn, state)
	}()
	go func() {
		errCh <- c.heartbeatLoop(sessionCtx, conn, state)
	}()
	if state.tcpWorkPoolTargetValue() > 0 {
		go func() {
			errCh <- c.workPoolLoop(sessionCtx, state)
		}()
	}

	select {
	case <-ctx.Done():
		_ = conn.Close()
		return nil
	case err := <-errCh:
		cancel()
		_ = conn.Close()
		if errors.Is(err, context.Canceled) || errors.Is(err, net.ErrClosed) {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("session closed unexpectedly: %w", err)
		}
		return err
	}
}

func (c *Client) applyConfigPush(conn net.Conn, state *sessionState, frame protocol.Frame) error {
	if frame.RequestID == 0 {
		return fmt.Errorf("config.push requestId must be non-zero")
	}
	if frame.StreamID != 0 {
		return fmt.Errorf("config.push streamId must be zero")
	}

	push, err := protocol.UnmarshalConfigPush(frame.Body)
	if err != nil {
		return err
	}
	if err := validateConfigPush(push); err != nil {
		return err
	}

	reloadSummary := state.applyReloadedSnapshot(push)
	if len(push.Tunnels) == 0 {
		state.setRecoveryMode(observe.RecoveryModeEmptyConfig)
	} else {
		state.setRecoveryMode(observe.RecoveryModeRunning)
	}
	ackBody, err := protocol.MarshalConfigAck(protocol.ConfigAck{
		ConfigVersion: push.ConfigVersion,
		AppliedAtMs:   uint64(time.Now().UTC().UnixMilli()),
		Status:        protocol.StatusOK,
	})
	if err != nil {
		return err
	}

	if err := c.writeMessageWithState(conn, state, &state.writeMu, protocol.Frame{
		Type:      protocol.TypeConfigAck,
		RequestID: frame.RequestID,
		Body:      ackBody,
	}); err != nil {
		return err
	}
	state.lastAckedConfigVersion.Store(push.ConfigVersion)
	c.resetBackendFailures()
	c.logConfigApplied(push, reloadSummary)
	return nil
}

func (c *Client) readMessage(conn net.Conn, timeout time.Duration) (protocol.Frame, error) {
	return c.readMessageWithState(conn, nil, timeout)
}

func (c *Client) readMessageWithState(conn net.Conn, state *sessionState, timeout time.Duration) (protocol.Frame, error) {
	frameBytes, err := c.frameIO.ReadFrame(conn, timeout, c.frameContext(conn, state))
	if err != nil {
		return protocol.Frame{}, err
	}
	return protocol.ParseFrame(frameBytes)
}

func (c *Client) writeMessage(conn net.Conn, writeMu *sync.Mutex, frame protocol.Frame) error {
	return c.writeMessageWithState(conn, nil, writeMu, frame)
}

func (c *Client) writeMessageWithState(conn net.Conn, state *sessionState, writeMu *sync.Mutex, frame protocol.Frame) error {
	if writeMu != nil {
		writeMu.Lock()
		defer writeMu.Unlock()
	}

	frameBytes, err := frame.MarshalBinary()
	if err != nil {
		return err
	}
	return c.frameIO.WriteFrame(conn, frameBytes, c.readTimeout, c.frameContext(conn, state))
}

// readWorkFrameInto 把一帧读进调用方缓冲，避免整帧分配。
func (c *Client) readWorkFrameInto(conn net.Conn, state *sessionState, buffer []byte) ([]byte, error) {
	if sliced, ok := c.frameIO.(transport.SlicedFrameIO); ok {
		return sliced.ReadFrameInto(conn, 0, buffer, c.frameContext(conn, state))
	}
	return c.frameIO.ReadFrame(conn, 0, c.frameContext(conn, state))
}

// writeWorkFrame 写数据面帧：不设单帧写超时，并避免整帧复制。
// 连接级错误由读循环和会话生命周期兜底。
func (c *Client) writeWorkFrame(conn net.Conn, frame protocol.Frame) error {
	header, err := protocol.MarshalHeader(frame)
	if err != nil {
		return err
	}
	return transport.WriteFrameVectored(conn, header[:], frame.Body, 0)
}

func (c *Client) remoteError(frame protocol.Frame) error {
	errorBody, err := protocol.UnmarshalErrorBody(frame.Body)
	if err != nil {
		return err
	}
	return &remoteError{
		Code:      errorBody.ErrorCode,
		Retryable: errorBody.Retryable,
		Message:   errorBody.Message,
	}
}

func (c *Client) frameContext(conn net.Conn, state *sessionState) transport.FrameContext {
	frameContext := transport.FrameContext{
		Side:   transport.FrameSideClient,
		ConnID: transport.ConnectionID(conn),
	}
	if state != nil {
		frameContext.SessionID = state.sessionID
	}
	return frameContext
}

func (c *Client) currentState() *sessionState {
	c.stateMu.RLock()
	defer c.stateMu.RUnlock()
	return c.state
}
