package client

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/zightch/frp/frps/pkg/protocol"
	"github.com/zightch/frp/frps/pkg/streamflow"
)

type localStreamState struct {
	local      *localStream
	cancelDial context.CancelFunc
}

type workMuxStream = streamflow.MuxStream[localStreamState]

type workConnMux struct {
	*streamflow.Mux[localStreamState]
	client         *Client
	state          *sessionState
	onStreamServed func()
}

func newWorkConnMux(client *Client, state *sessionState, write func(protocol.Frame) error) *workConnMux {
	m := &workConnMux{client: client, state: state}
	m.Mux = streamflow.NewMux(write, m.handleOpen, func(stream *workMuxStream, _ error) {
		if stream.State.cancelDial != nil {
			stream.State.cancelDial()
		}
		if stream.State.local != nil {
			state.closeStream(stream.ID, stream.State.local)
		}
	})
	return m
}

func (m *workConnMux) register(id, requestID uint32) (*workMuxStream, error) {
	return m.Register(id, requestID, localStreamState{})
}

// handleOpen 注册流并在独立协程里完成本地拨号和建链，
// 避免拨号阻塞共享连接的读循环。
func (m *workConnMux) handleOpen(frame protocol.Frame) error {
	if frame.Type != protocol.TypeStreamOpen {
		return fmt.Errorf("unexpected work frame %s", frame.Type)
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

	stream, err := m.register(frame.StreamID, frame.RequestID)
	if err != nil {
		return err
	}

	go m.serveOpen(stream, open)
	return nil
}

func (m *workConnMux) serveOpen(stream *workMuxStream, open protocol.StreamOpen) {
	defer m.Unregister(stream)
	ctx, cancel := context.WithCancel(context.Background())
	if !m.WithCurrent(stream, func() { stream.State.cancelDial = cancel }) {
		cancel()
		return
	}
	local, errorCode, err := m.client.prepareLocalTCPStream(ctx, m.state, open)
	cancel()
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			_ = m.replyOpened(stream, protocol.StreamOpened{Status: protocol.StatusError, ErrorCode: errorCode, Message: err.Error()})
		}
		return
	}

	// 拨号期间可能已收到中止帧，登记本地连接与摘除流必须互斥。
	current := m.WithCurrent(stream, func() {
		if m.state.addStream(stream.ID, local) {
			stream.State.local = local
		}
	})
	if stream.State.local == nil {
		local.close()
		if current {
			_ = m.replyOpened(stream, protocol.StreamOpened{
				Status:    protocol.StatusError,
				ErrorCode: protocol.ErrorCodeProtocolBadBody,
				Message:   fmt.Sprintf("stream %d already exists", stream.ID),
			})
		}
		return
	}
	if err := m.replyOpened(stream, protocol.StreamOpened{Status: protocol.StatusOK}); err != nil {
		return
	}
	if m.onStreamServed != nil {
		m.onStreamServed()
	}
	m.relay(stream, local)
}

func (m *workConnMux) replyOpened(stream *workMuxStream, opened protocol.StreamOpened) error {
	body, err := protocol.MarshalStreamOpened(opened)
	if err != nil {
		return err
	}
	return m.WriteFrame(protocol.Frame{
		Type:      protocol.TypeStreamOpened,
		RequestID: stream.RequestID,
		StreamID:  stream.ID,
		Body:      body,
	})
}

// relay 双向转发一条流。
func (m *workConnMux) relay(stream *workMuxStream, local *localStream) {
	var wg sync.WaitGroup
	wg.Go(func() {
		if err := relayLocalToMux(m, stream, local); err != nil {
			m.AbortStream(stream, protocol.CloseReasonReadError)
		}
	})
	err := stream.DrainTo(local.conn, func(chunk []byte) error {
		return writeConnFull(local.conn, chunk)
	})
	if err != nil {
		m.AbortStream(stream, protocol.CloseReasonWriteError)
	}
	wg.Wait()
}

// relayLocalToMux 是发送方向：读本地后端连接、写 stream.data。
// 收到 frps 的 stream.pause 时阻塞在 gate 上，停止读本地连接。
func relayLocalToMux(mux *workConnMux, stream *workMuxStream, local *localStream) error {
	buffer := make([]byte, protocol.MaxDataBodyLen)

	for {
		if err := stream.Gate.Wait(); err != nil {
			return err
		}

		n, err := local.conn.Read(buffer)
		if n > 0 {
			if writeErr := mux.WriteFrame(protocol.Frame{
				Type:     protocol.TypeStreamData,
				StreamID: stream.ID,
				Body:     buffer[:n],
			}); writeErr != nil {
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
