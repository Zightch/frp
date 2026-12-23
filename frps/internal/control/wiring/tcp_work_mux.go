package wiring

import (
	"errors"
	"fmt"

	"github.com/zightch/frp/frps/pkg/protocol"
	"github.com/zightch/frp/frps/pkg/streamflow"
)

type openResult chan error

func (r openResult) signal(err error) {
	select {
	case r <- err:
	default:
	}
}

type muxStream = streamflow.MuxStream[openResult]

type workConnMux struct {
	*streamflow.Mux[openResult]
}

func newWorkConnMux(session *sessionState, write func(protocol.Frame) error) *workConnMux {
	m := &workConnMux{}
	m.Mux = streamflow.NewMux(write, m.handleOpened, func(stream *muxStream, err error) {
		stream.State.signal(err)
		session.ClosePublicStream(stream.ID)
	})
	return m
}

func (m *workConnMux) register(id, requestID uint32) (*muxStream, error) {
	return m.Register(id, requestID, make(openResult, 1))
}

func (m *workConnMux) handleOpened(frame protocol.Frame) error {
	if frame.Type != protocol.TypeStreamOpened {
		return fmt.Errorf("unexpected work frame %s", frame.Type)
	}
	opened, err := protocol.UnmarshalStreamOpened(frame.Body)
	if err != nil {
		return err
	}
	var result error
	switch opened.Status {
	case protocol.StatusOK:
	case protocol.StatusError:
		result = errors.New(opened.Message)
	default:
		return fmt.Errorf("unsupported stream.opened status %d", opened.Status)
	}
	stream := m.Lookup(frame.StreamID)
	if stream == nil {
		// 等待超时后可能还有在途的拨号结果。
		return nil
	}
	if frame.RequestID != stream.RequestID {
		return fmt.Errorf("stream.opened requestId %d does not match %d", frame.RequestID, stream.RequestID)
	}
	stream.State.signal(result)
	return nil
}
