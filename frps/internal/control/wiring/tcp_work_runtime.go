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

	handle, ok := serve.session.AcquireTCPWorkConnWait(s.tcpWorkAcquireWaitTimeout())
	if !ok || handle == nil {
		serve.session.ClosePublicStream(openOp.streamID)
		return
	}

	stream, err := s.openMuxStream(handle, openOp)
	if err != nil {
		if serve.logger != nil {
			serve.logger.Warn("tcp work stream open failed", "stream_id", openOp.streamID, "tunnel_id", serve.tunnel.TunnelID, "error", err)
		}
		serve.session.ClosePublicStream(openOp.streamID)
		var rejected streamOpenRejectedError
		if errors.As(err, &rejected) {
			serve.session.ReleaseTCPWorkConn(handle)
		} else {
			serve.session.RetireTCPWorkConn(handle)
		}
		return
	}

	go s.relayPublicTCPOverMuxStream(serve.session, openOp, stream, handle)
}

// openMuxStream 在已有 work 连接上注册一条流并等待 stream.opened。
func (s *Server) openMuxStream(handle *tcpWorkConnHandle, openOp sessionStreamOpenOperation) (*muxStream, error) {
	mux := handle.Mux()
	if mux == nil {
		return nil, fmt.Errorf("work connection has no mux")
	}

	stream, err := mux.register(openOp.streamID, openOp.openFrame.RequestID)
	if err != nil {
		return nil, err
	}
	if err := mux.writeFrame(openOp.openFrame); err != nil {
		mux.unregister(openOp.streamID)
		return nil, err
	}

	select {
	case openErr := <-stream.opened:
		if openErr != nil {
			mux.unregister(openOp.streamID)
			return nil, openErr
		}
		return stream, nil
	case <-time.After(s.timeouts().ControlWrite):
		mux.unregister(openOp.streamID)
		return nil, fmt.Errorf("stream open timeout")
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

// tcpRelayLimiters 返回 TCP 两个中继方向应使用的限速器。
//
// 方向定义见 docs/frps/design/rate-policy.md：
//   - 下行：公网客户端 -> frps -> frpc -> 本地服务，即 relayPublicToMux
//   - 上行：本地服务 -> frpc -> frps -> 公网客户端，即 relayMuxToPublic
//
// 这两个函数名容易反向理解——relayPublicToMux 看起来像「上行」，但按项目
// 的定义它是下行（数据从公网客户端流向本地服务），别按字段名直觉写。
// UDP 路径（internal/control/runtime/serve/udp）用同一套定义：公网数据报
// 转发给后端时走 Downlink。
func tcpRelayLimiters(limiters ratepolicy.TunnelLimiters) (downstream, upstream ratepolicy.Limiter) {
	return limiters.Downlink, limiters.Uplink
}

// relayPublicTCPOverMuxStream 双向转发一条流。两个方向都结束后释放槽位。
func (s *Server) relayPublicTCPOverMuxStream(session *sessionState, openOp sessionStreamOpenOperation, stream *muxStream, handle *tcpWorkConnHandle) {
	limitCtx, limiters := streamRateLimitForTCPWork(session, openOp.streamID)
	downstream, upstream := tcpRelayLimiters(limiters)

	var (
		waitGroup   sync.WaitGroup
		downlinkErr error
		uplinkErr   error
	)
	waitGroup.Add(2)
	go func() {
		defer waitGroup.Done()
		// 公网客户端 -> frpc -> 本地服务：下行。
		downlinkErr = relayPublicToMux(handle, stream, openOp.stream, limitCtx, downstream)
	}()
	go func() {
		defer waitGroup.Done()
		// 本地服务 -> frpc -> frps -> 公网客户端：上行。
		uplinkErr = relayMuxToPublic(handle, stream, openOp.stream, limitCtx, upstream)
	}()
	waitGroup.Wait()

	session.ClosePublicStream(openOp.streamID)
	handle.Mux().unregister(openOp.streamID)

	if downlinkErr != nil || uplinkErr != nil {
		session.RetireTCPWorkConn(handle)
		return
	}
	session.ReleaseTCPWorkConn(handle)
}

// relayPublicToMux 是发送方向：读公网连接、写 stream.data。
// 对端发来 stream.pause 时阻塞在 gate 上，停止读取公网连接，
// 由 TCP 在公网连接上自然反压客户端。
func relayPublicToMux(handle *tcpWorkConnHandle, stream *muxStream, publicStream *publicStream, limitCtx context.Context, limiter ratepolicy.Limiter) error {
	mux := handle.Mux()
	observed := &observedReader{reader: publicStream.Conn, stream: publicStream, direction: tap.ToBackend}
	buffer := make([]byte, ratepolicy.ChunkSize(limiter, protocol.MaxDataBodyLen))

	for {
		if err := stream.gate.Wait(); err != nil {
			return err
		}

		n, err := observed.Read(buffer)
		if n > 0 {
			writeErr := ratepolicy.WritePayload(limitCtx, limiter, protocol.MaxDataBodyLen, buffer[:n], func(chunk []byte) error {
				return mux.writeFrame(protocol.Frame{
					Type:     protocol.TypeStreamData,
					StreamID: stream.id,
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
			return writeMuxClose(mux, stream.id, protocol.CloseReasonEOF, true)
		}
		_ = writeMuxClose(mux, stream.id, protocol.CloseReasonReadError, false)
		return err
	}
}

// relayMuxToPublic 是接收方向：把 work 连接送来的数据写进公网连接。
func relayMuxToPublic(handle *tcpWorkConnHandle, stream *muxStream, publicStream *publicStream, limitCtx context.Context, limiter ratepolicy.Limiter) error {
	for {
		chunk, release, err := stream.inbound.ReadOwned()
		if err != nil {
			closeErr := closeTCPWrite(publicStream.Conn)
			if closeErr != nil && !errors.Is(closeErr, net.ErrClosed) {
				return closeErr
			}
			return stream.peerErr
		}
		writeErr := writePublicPayload(publicStream, limitCtx, limiter, chunk)
		if release != nil {
			release()
		}
		if writeErr != nil {
			return writeErr
		}
	}
}

func writeMuxClose(mux *workConnMux, streamID uint32, reason uint16, half bool) error {
	body, err := protocol.MarshalStreamClose(protocol.StreamClose{Reason: reason})
	if err != nil {
		return err
	}
	flags := uint16(0)
	if half {
		flags = protocol.StreamCloseFlagHalf
	}
	return mux.writeFrame(protocol.Frame{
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
