package wiring

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	controltcp "github.com/zightch/frp/frps/internal/control/runtime/serve/tcp"
	"github.com/zightch/frp/frps/pkg/protocol"
	"github.com/zightch/frp/frps/pkg/ratepolicy"
	"github.com/zightch/frp/frps/pkg/streamflow"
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
	openOp, err := controltcp.PreparePublicStreamOpen(serve.session, serve.runtimeIO.configVersion, serve.tunnel, serve.remotePort, publicConn, s.clock.Now().UTC())
	if err != nil || openOp.Blocked {
		_ = publicConn.Close()
		return
	}

	handle, ok := serve.session.AcquireTCPWorkConnWait(s.tcpWorkAcquireWaitTimeout())
	if !ok || handle == nil {
		serve.session.ClosePublicStream(openOp.StreamID)
		return
	}

	stream, err := s.openMuxStream(handle, openOp)
	if err != nil {
		if serve.logger != nil {
			serve.logger.Warn("tcp work stream open failed", "stream_id", openOp.StreamID, "tunnel_id", serve.tunnel.TunnelID, "error", err)
		}
		serve.session.ClosePublicStream(openOp.StreamID)
		serve.session.ReleaseTCPWorkConn(handle)
		return
	}

	s.relayPublicTCPOverMuxStream(serve.session, openOp, stream, handle)
}

// openMuxStream 在已有 work 连接上注册一条流并等待 stream.opened。
func (s *Server) openMuxStream(handle *tcpWorkConnHandle, openOp controltcp.StreamOpenOperation) (*muxStream, error) {
	mux := handle.Mux()
	if mux == nil {
		return nil, fmt.Errorf("work connection has no mux")
	}

	stream, err := mux.register(openOp.StreamID, openOp.OpenFrame.RequestID)
	if err != nil {
		return nil, err
	}
	if err := mux.WriteFrame(openOp.OpenFrame); err != nil {
		mux.Unregister(stream)
		return nil, err
	}

	select {
	case openErr := <-stream.State:
		if openErr != nil {
			mux.Unregister(stream)
			return nil, openErr
		}
		return stream, nil
	case <-time.After(s.timeouts().ControlWrite):
		mux.AbortStream(stream, protocol.CloseReasonIdleTimeout)
		return nil, fmt.Errorf("stream open timeout")
	}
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
func (s *Server) relayPublicTCPOverMuxStream(session *sessionState, openOp controltcp.StreamOpenOperation, stream *muxStream, handle *tcpWorkConnHandle) {
	limitCtx, limiters := streamRateLimitForTCPWork(session, openOp.StreamID)
	downstream, upstream := tcpRelayLimiters(limiters)

	mux := handle.Mux()
	var wg sync.WaitGroup
	wg.Go(func() {
		if err := relayPublicToMux(handle, stream, openOp.Stream, limitCtx, downstream); err != nil {
			mux.AbortStream(stream, protocol.CloseReasonReadError)
		}
	})
	if err := relayMuxToPublic(stream, openOp.Stream, limitCtx, upstream); err != nil {
		mux.AbortStream(stream, protocol.CloseReasonWriteError)
	}
	wg.Wait()
	mux.Unregister(stream)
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
		if err := stream.Gate.Wait(); err != nil {
			return err
		}

		n, err := observed.Read(buffer)
		if n > 0 {
			writeErr := ratepolicy.WritePayload(limitCtx, limiter, protocol.MaxDataBodyLen, buffer[:n], func(chunk []byte) error {
				return mux.WriteFrame(protocol.Frame{
					Type:     protocol.TypeStreamData,
					StreamID: stream.ID,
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
			return mux.WriteFrame(streamflow.CloseFrame(stream.ID, protocol.CloseReasonEOF))
		}
		return err
	}
}

// relayMuxToPublic 是接收方向：把 work 连接送来的数据写进公网连接。
func relayMuxToPublic(stream *muxStream, publicStream *publicStream, limitCtx context.Context, limiter ratepolicy.Limiter) error {
	return stream.DrainTo(publicStream.Conn, func(chunk []byte) error {
		return writePublicPayload(publicStream, limitCtx, limiter, chunk)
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

func (s *Server) tcpWorkAcquireWaitTimeout() time.Duration {
	return s.timeouts().TCPWorkAcquireWait
}
