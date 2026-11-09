package client

import (
	"errors"
	"fmt"
	"io"
	"net"
	"sync"

	"github.com/zightch/frp/frps/pkg/protocol"
	"github.com/zightch/frp/frps/pkg/transport"
)

func (c *Client) handleWorkStreamOpen(conn net.Conn, state *sessionState, frame protocol.Frame) error {
	if frame.Type != protocol.TypeStreamOpen {
		return fmt.Errorf("unsupported work message type %s", frame.Type.String())
	}
	if frame.RequestID == 0 {
		return fmt.Errorf("stream.open requestId must be non-zero")
	}
	if frame.StreamID == 0 {
		return fmt.Errorf("stream.open streamId must be non-zero")
	}

	open, err := protocol.UnmarshalStreamOpen(frame.Body)
	if err != nil {
		return err
	}

	_, stream, errorCode, err := c.prepareLocalTCPStream(state, open)
	if err != nil {
		_ = c.replyStreamOpened(conn, state, frame, protocol.StreamOpened{
			Status:    protocol.StatusError,
			ErrorCode: errorCode,
			Message:   err.Error(),
		})
		// 这条流失败不影响 work 连接本身，继续等待下一条 stream.open。
		return nil
	}

	if !state.addStream(frame.StreamID, stream) {
		_ = stream.conn.Close()
		_ = c.replyStreamOpened(conn, state, frame, protocol.StreamOpened{
			Status:    protocol.StatusError,
			ErrorCode: protocol.ErrorCodeProtocolBadBody,
			Message:   fmt.Sprintf("stream %d already exists", frame.StreamID),
		})
		return fmt.Errorf("stream %d already exists", frame.StreamID)
	}

	if err := c.replyStreamOpened(conn, state, frame, protocol.StreamOpened{Status: protocol.StatusOK}); err != nil {
		state.closeStream(frame.StreamID)
		return err
	}

	return c.relayWorkConnToLocal(conn, state, frame.StreamID, stream)
}

func (c *Client) relayWorkConnToLocal(workConn net.Conn, state *sessionState, streamID uint32, stream *localStream) error {
	var writeMu sync.Mutex

	errCh := make(chan error, 2)
	go func() {
		errCh <- relayLocalToWork(workConn, &writeMu, streamID, stream)
	}()
	go func() {
		errCh <- relayWorkToLocal(workConn, streamID, stream)
	}()

	firstErr := <-errCh
	if firstErr != nil {
		_ = workConn.Close()
		_ = stream.conn.Close()
	}
	secondErr := <-errCh

	state.closeStream(streamID)
	if firstErr != nil {
		return firstErr
	}
	return secondErr
}

func relayLocalToWork(workConn net.Conn, writeMu *sync.Mutex, streamID uint32, stream *localStream) error {
	buffer := make([]byte, protocol.MaxDataBodyLen)

	for {
		n, err := stream.conn.Read(buffer)
		if n > 0 {
			if writeErr := writeStreamFrame(workConn, writeMu, protocol.Frame{
				Type:     protocol.TypeStreamData,
				StreamID: streamID,
				Body:     buffer[:n],
			}); writeErr != nil {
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

func relayWorkToLocal(workConn net.Conn, streamID uint32, stream *localStream) error {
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
			if err := writeConnFull(stream.conn, frame.Body); err != nil {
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
			closeErr := closeTCPWrite(stream.conn)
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

func closeTCPWrite(conn net.Conn) error {
	if closeWriter, ok := conn.(interface{ CloseWrite() error }); ok {
		return closeWriter.CloseWrite()
	}
	return conn.Close()
}
