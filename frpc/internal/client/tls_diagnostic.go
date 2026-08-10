package client

import (
	"encoding/binary"
	"io"
	"net"
	"sync"
	"time"

	"github.com/zightch/frp/frps/pkg/protocol"
	"github.com/zightch/frp/frps/pkg/transport"
)

type tlsDiagnosticConn struct {
	net.Conn

	mu   sync.Mutex
	data []byte
}

func newTLSDiagnosticConn(conn net.Conn) *tlsDiagnosticConn {
	return &tlsDiagnosticConn{Conn: conn}
}

func (c *tlsDiagnosticConn) Read(buffer []byte) (int, error) {
	n, err := c.Conn.Read(buffer)
	if n > 0 {
		c.append(buffer[:n])
	}
	return n, err
}

func (c *tlsDiagnosticConn) append(data []byte) {
	c.mu.Lock()
	c.data = append(c.data, data...)
	c.mu.Unlock()
}

func (c *tlsDiagnosticConn) snapshot() []byte {
	c.mu.Lock()
	defer c.mu.Unlock()

	if len(c.data) == 0 {
		return nil
	}
	cloned := make([]byte, len(c.data))
	copy(cloned, c.data)
	return cloned
}

func (c *tlsDiagnosticConn) readUntil(size int, timeout time.Duration) []byte {
	for {
		data := c.snapshot()
		if len(data) >= size {
			return data
		}

		if timeout > 0 {
			_ = c.Conn.SetReadDeadline(time.Now().Add(timeout))
		}
		buffer := make([]byte, size-len(data))
		n, err := c.Conn.Read(buffer)
		if timeout > 0 {
			_ = c.Conn.SetReadDeadline(time.Time{})
		}
		if n > 0 {
			c.append(buffer[:n])
			continue
		}
		if err != nil {
			if err == io.EOF {
				return c.snapshot()
			}
			return c.snapshot()
		}
	}
}

func (c *Client) tlsDiagnosticError(conn *tlsDiagnosticConn) error {
	if conn == nil {
		return nil
	}

	data := conn.readUntil(transport.LengthPrefixSize, c.readTimeout)
	if len(data) < transport.LengthPrefixSize {
		return nil
	}
	length := int(binary.LittleEndian.Uint32(data[:transport.LengthPrefixSize]))
	if length < transport.MinFrameSize || length > transport.MaxFrameSize {
		return nil
	}

	total := transport.LengthPrefixSize + length
	if len(data) < total {
		data = conn.readUntil(total, c.readTimeout)
	}
	if len(data) < total {
		return nil
	}

	frame, err := protocol.ParseFrame(data[transport.LengthPrefixSize:total])
	if err != nil || frame.Type != protocol.TypeError {
		return nil
	}
	return c.remoteError(frame)
}
