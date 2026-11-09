package wiring

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"github.com/zightch/frp/frps/pkg/protocol"
	"github.com/zightch/frp/frps/pkg/ratepolicy"
	"github.com/zightch/frp/frps/pkg/tap"
	"github.com/zightch/frp/frps/pkg/transport"
)

func (s *Server) serveTunnelListenerOverTCPWork(serve tunnelRuntimeServeContext, listener net.Listener) {
	for {
		publicConn, err := listener.Accept()
		if err != nil {
			if isTCPListenerClosed(err) {
				return
			}
			if serve.logger != nil {
				serve.logger.Warn("tcp tunnel accept failed", "tunnel_id", serve.tunnel.TunnelID, "error", err)
			}
			continue
		}

		go s.handlePublicTCPWorkConnection(serve, publicConn)
	}
}

func isTCPListenerClosed(err error) bool {
	return errors.Is(err, net.ErrClosed)
}

func (s *Server) handlePublicTCPWorkConnection(serve tunnelRuntimeServeContext, publicConn net.Conn) {
	openOp, err := serve.session.preparePublicStreamOpen(serve.runtimeIO.configVersion, serve.tunnel, serve.remotePort, publicConn, s.clock.Now().UTC())
	if err != nil {
		_ = publicConn.Close()
		return
	}
	if openOp.blocked {
		_ = publicConn.Close()
		return
	}

	workConn, ok := serve.session.AcquireTCPWorkConnWait(s.tcpWorkAcquireWaitTimeout())
	if !ok || workConn == nil {
		serve.session.ClosePublicStream(openOp.streamID)
		return
	}

	if err := s.openTCPWorkStream(workConn, serve.session, openOp); err != nil {
		if serve.logger != nil {
			serve.logger.Warn("tcp work stream open failed", "stream_id", openOp.streamID, "tunnel_id", serve.tunnel.TunnelID, "error", err)
		}
		serve.session.ClosePublicStream(openOp.streamID)
		var rejected streamOpenRejectedError
		if errors.As(err, &rejected) {
			serve.session.ReleaseTCPWorkConn(workConn)
		} else {
			serve.session.RetireTCPWorkConn(workConn)
		}
		return
	}

	go s.relayPublicTCPOverWorkConn(serve.session, openOp.streamID, openOp.stream, workConn)
}

func (s *Server) openTCPWorkStream(workConn net.Conn, session *sessionState, openOp sessionStreamOpenOperation) error {
	if err := s.writeFrameWithSession(workConn, session, openOp.openFrame); err != nil {
		return err
	}

	frame, err := s.readFrameWithSessionTimeout(workConn, session, s.timeouts().ControlWrite)
	if err != nil {
		return err
	}
	if frame.Type == protocol.TypeError {
		errorBody, unmarshalErr := protocol.UnmarshalErrorBody(frame.Body)
		if unmarshalErr != nil {
			return unmarshalErr
		}
		return fmt.Errorf("%s", errorBody.Message)
	}
	if err := s.handleStreamOpened(workConn, session, frame); err != nil {
		return err
	}

	select {
	case openErr := <-openOp.stream.Ready:
		if openErr != nil {
			return streamOpenRejectedError{err: openErr}
		}
		return nil
	case <-time.After(s.timeouts().ControlWrite):
		return fmt.Errorf("stream open timeout")
	}
}

type streamOpenRejectedError struct {
	err error
}

func (e streamOpenRejectedError) Error() string {
	return e.err.Error()
}

func (e streamOpenRejectedError) Unwrap() error {
	return e.err
}

func (s *Server) relayPublicTCPOverWorkConn(session *sessionState, streamID uint32, stream *publicStream, workConn net.Conn) {
	limitCtx, limiters := streamRateLimitForTCPWork(session, streamID)
	var writeMu sync.Mutex

	errCh := make(chan error, 2)
	go func() {
		errCh <- relayPublicToWork(workConn, &writeMu, streamID, stream, limitCtx, limiters.Uplink)
	}()
	go func() {
		errCh <- relayWorkToPublic(workConn, streamID, stream, limitCtx, limiters.Downlink)
	}()

	firstErr := <-errCh
	if firstErr != nil {
		_ = workConn.Close()
		_ = stream.Conn.Close()
	}
	secondErr := <-errCh

	session.ClosePublicStream(streamID)
	if firstErr == nil && secondErr == nil {
		session.ReleaseTCPWorkConn(workConn)
		return
	}
	session.RetireTCPWorkConn(workConn)
}

func relayPublicToWork(workConn net.Conn, writeMu *sync.Mutex, streamID uint32, stream *publicStream, limitCtx context.Context, limiter ratepolicy.Limiter) error {
	observed := &observedReader{reader: stream.Conn, stream: stream, direction: tap.ToBackend}
	buffer := make([]byte, ratepolicy.ChunkSize(limiter, protocol.MaxDataBodyLen))

	for {
		n, err := observed.Read(buffer)
		if n > 0 {
			writeErr := ratepolicy.WritePayload(limitCtx, limiter, protocol.MaxDataBodyLen, buffer[:n], func(chunk []byte) error {
				return writeStreamFrame(workConn, writeMu, protocol.Frame{
					Type:     protocol.TypeStreamData,
					StreamID: streamID,
					Body:     chunk,
				})
			})
			if writeErr != nil {
				return writeErr
			}
		}

		if err == nil {
			continue
		}
		if errors.Is(err, io.EOF) {
			return writeStreamClose(workConn, writeMu, streamID, protocol.CloseReasonEOF, true)
		}
		_ = writeStreamClose(workConn, writeMu, streamID, protocol.CloseReasonReadError, false)
		return err
	}
}

func relayWorkToPublic(workConn net.Conn, streamID uint32, stream *publicStream, limitCtx context.Context, limiter ratepolicy.Limiter) error {
	buffer := make([]byte, transport.MaxFramePayload)

	for {
		data, err := transport.ReadFrameInto(workConn, 0, buffer)
		if err != nil {
			return err
		}
		frame, err := protocol.ParseFrameInPlace(data)
		if err != nil {
			return err
		}

		switch frame.Type {
		case protocol.TypeStreamData:
			if frame.StreamID != streamID {
				return fmt.Errorf("stream.data for stream %d on stream %d connection", frame.StreamID, streamID)
			}
			if frame.RequestID != 0 {
				return fmt.Errorf("stream.data requestId must be zero")
			}
			if len(frame.Body) == 0 {
				return fmt.Errorf("stream.data body is empty")
			}
			if err := writePublicPayload(stream, limitCtx, limiter, frame.Body); err != nil {
				return err
			}
		case protocol.TypeStreamClose:
			if frame.StreamID != streamID {
				return fmt.Errorf("stream.close for stream %d on stream %d connection", frame.StreamID, streamID)
			}
			closeMessage, err := protocol.UnmarshalStreamClose(frame.Body)
			if err != nil {
				return err
			}
			if frame.Flags&protocol.StreamCloseFlagHalf == 0 {
				return fmt.Errorf("stream aborted: reason=%d", closeMessage.Reason)
			}
			closeErr := closeTCPWrite(stream.Conn)
			if closeErr != nil && !errors.Is(closeErr, net.ErrClosed) {
				return closeErr
			}
			return nil
		default:
			return fmt.Errorf("unexpected work frame %s", frame.Type)
		}
	}
}

func writeStreamFrame(conn net.Conn, writeMu *sync.Mutex, frame protocol.Frame) error {
	header, err := protocol.MarshalHeader(frame)
	if err != nil {
		return err
	}
	writeMu.Lock()
	defer writeMu.Unlock()
	return transport.WriteFrameVectored(conn, header[:], frame.Body, 0)
}

func writeStreamClose(conn net.Conn, writeMu *sync.Mutex, streamID uint32, reason uint16, half bool) error {
	body, err := protocol.MarshalStreamClose(protocol.StreamClose{Reason: reason})
	if err != nil {
		return err
	}
	flags := uint16(0)
	if half {
		flags = protocol.StreamCloseFlagHalf
	}
	return writeStreamFrame(conn, writeMu, protocol.Frame{
		Type:     protocol.TypeStreamClose,
		Flags:    flags,
		StreamID: streamID,
		Body:     body,
	})
}

func writePublicPayload(stream *publicStream, limitCtx context.Context, limiter ratepolicy.Limiter, payload []byte) error {
	return ratepolicy.WritePayload(limitCtx, limiter, protocol.MaxDataBodyLen, payload, func(chunk []byte) error {
		if err := writeConnFull(stream.Conn, chunk); err != nil {
			return err
		}
		observeStreamWrite(stream, tap.ToClient, chunk)
		return nil
	})
}

func observeStreamWrite(stream *publicStream, direction tap.Direction, payload []byte) {
	if stream == nil || len(payload) == 0 {
		return
	}
	stream.Touch(time.Now().UTC())
	switch direction {
	case tap.ToBackend:
		stream.BytesToBackend.Add(int64(len(payload)))
	case tap.ToClient:
		stream.BytesToClient.Add(int64(len(payload)))
	}
	if captures := stream.Captures.Current(); !captures.Empty() {
		captures.Write(direction, payload)
	}
}

func streamRateLimitForTCPWork(session *sessionState, streamID uint32) (context.Context, ratepolicy.TunnelLimiters) {
	if session == nil {
		return context.Background(), ratepolicy.TunnelLimiters{}
	}

	limitCtx, limiters, ok := session.StreamRateLimit(streamID)
	if !ok || limitCtx == nil {
		return context.Background(), ratepolicy.TunnelLimiters{}
	}
	return limitCtx, limiters
}

// observedReader counts bytes per direction and forwards payload copies to the
// sinks attached to the stream. Touch is driven by reads so both directions and
// the rate-limited path share the same idle bookkeeping.
type observedReader struct {
	reader    io.Reader
	stream    *publicStream
	direction tap.Direction
}

func (r *observedReader) Read(payload []byte) (int, error) {
	n, err := r.reader.Read(payload)
	if n <= 0 || r.stream == nil {
		return n, err
	}

	r.stream.Touch(time.Now().UTC())
	switch r.direction {
	case tap.ToBackend:
		r.stream.BytesToBackend.Add(int64(n))
	case tap.ToClient:
		r.stream.BytesToClient.Add(int64(n))
	}
	if captures := r.stream.Captures.Current(); !captures.Empty() {
		captures.Write(r.direction, payload[:n])
	}
	return n, err
}

func writeConnFull(conn net.Conn, payload []byte) error {
	for len(payload) > 0 {
		n, err := conn.Write(payload)
		if err != nil {
			return err
		}
		payload = payload[n:]
	}
	return nil
}

func closeTCPWrite(conn net.Conn) error {
	if closeWriter, ok := conn.(interface{ CloseWrite() error }); ok {
		return closeWriter.CloseWrite()
	}
	return conn.Close()
}

func (s *Server) tcpWorkAcquireWaitTimeout() time.Duration {
	return s.timeouts().TCPWorkAcquireWait
}
