package transport

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"
)

const (
	LengthPrefixSize = 4
	MaxFramePayload  = 65 * 1024
	// smallFrameWriteThreshold keeps one small frame in a single Write call.
	smallFrameWriteThreshold = 8 * 1024
	// smallHeaderLimit 是能和长度前缀合成一次写的头部上限。
	// 它只是写路径的合并阈值，不表示业务头长度。
	smallHeaderLimit = 64
)

var smallFrameWritePool = sync.Pool{
	New: func() any {
		return make([]byte, smallFrameWriteThreshold)
	},
}

var (
	ErrEmptyFrame    = errors.New("frame payload is empty")
	ErrFrameTooLarge = errors.New("frame payload exceeds maximum")
)

// ReadFrameLength reads the length prefix and returns the payload length.
// When timeout > 0 it arms the read deadline and leaves it armed, so the
// ReadFrameBody that follows shares the same window. Any error path clears it.
func ReadFrameLength(conn net.Conn, timeout time.Duration) (int, error) {
	if conn == nil {
		return 0, fmt.Errorf("connection is nil")
	}

	var lengthPrefix [LengthPrefixSize]byte
	if err := setReadDeadline(conn, timeout); err != nil {
		return 0, err
	}
	if _, err := io.ReadFull(conn, lengthPrefix[:]); err != nil {
		clearReadDeadline(conn, timeout)
		return 0, err
	}

	length := framePayloadLength(lengthPrefix[:])
	if length > MaxFramePayload {
		clearReadDeadline(conn, timeout)
		return 0, ErrFrameTooLarge
	}
	return int(length), nil
}

// ReadFrameBody reads exactly len(dst) payload bytes and clears the read
// deadline armed by ReadFrameLength.
func ReadFrameBody(conn net.Conn, timeout time.Duration, dst []byte) error {
	if conn == nil {
		return fmt.Errorf("connection is nil")
	}
	if _, err := io.ReadFull(conn, dst); err != nil {
		clearReadDeadline(conn, timeout)
		return err
	}
	clearReadDeadline(conn, timeout)
	return nil
}

func ReadFrame(conn net.Conn, timeout time.Duration) ([]byte, error) {
	length, err := ReadFrameLength(conn, timeout)
	if err != nil {
		return nil, err
	}
	frame := make([]byte, length)
	if err := ReadFrameBody(conn, timeout, frame); err != nil {
		return nil, err
	}
	return frame, nil
}

func WriteFrame(conn net.Conn, frame []byte, timeout time.Duration) error {
	if conn == nil {
		return fmt.Errorf("connection is nil")
	}
	return WriteFrameVectored(conn, frame, nil, timeout)
}

// WriteFrameVectored writes one frame without joining header and body.
// On platforms with writev support this is a single write call.
func WriteFrameVectored(conn net.Conn, header []byte, body []byte, timeout time.Duration) error {
	if conn == nil {
		return fmt.Errorf("connection is nil")
	}

	payloadLength := len(header) + len(body)
	if payloadLength == 0 {
		return ErrEmptyFrame
	}
	if payloadLength > MaxFramePayload {
		return ErrFrameTooLarge
	}

	var lengthPrefix [LengthPrefixSize]byte
	binary.LittleEndian.PutUint32(lengthPrefix[:], uint32(payloadLength-1))

	if err := setWriteDeadline(conn, timeout); err != nil {
		return err
	}
	if err := writeFramePayload(conn, lengthPrefix[:], header, body); err != nil {
		clearWriteDeadline(conn, timeout)
		return err
	}

	clearWriteDeadline(conn, timeout)
	return nil
}

// writeFramePayload joins small frames into one pooled buffer so they leave in
// a single Write call; larger frames use net.Buffers without copying.
func writeFramePayload(conn net.Conn, lengthPrefix, header, body []byte) error {
	if total := LengthPrefixSize + len(header) + len(body); total <= smallFrameWriteThreshold {
		buffer := smallFrameWritePool.Get().([]byte)
		defer smallFrameWritePool.Put(buffer)

		offset := copy(buffer, lengthPrefix)
		offset += copy(buffer[offset:], header)
		offset += copy(buffer[offset:], body)
		return writeFull(conn, buffer[:offset])
	}

	// 小头和长度前缀在栈上拼成一块，把 writev 项数压到两项。
	if len(header) <= smallHeaderLimit {
		var head [LengthPrefixSize + smallHeaderLimit]byte
		offset := copy(head[:], lengthPrefix)
		offset += copy(head[offset:], header)
		buffers := net.Buffers{head[:offset]}
		if len(body) > 0 {
			buffers = append(buffers, body)
		}
		_, err := buffers.WriteTo(conn)
		return err
	}

	buffers := net.Buffers{lengthPrefix, header}
	if len(body) > 0 {
		buffers = append(buffers, body)
	}
	_, err := buffers.WriteTo(conn)
	return err
}

func writeFull(conn net.Conn, payload []byte) error {
	for len(payload) > 0 {
		n, err := conn.Write(payload)
		if err != nil {
			return err
		}
		payload = payload[n:]
	}
	return nil
}

func framePayloadLength(prefix []byte) uint64 {
	return uint64(binary.LittleEndian.Uint32(prefix)) + 1
}

func setReadDeadline(conn net.Conn, timeout time.Duration) error {
	if timeout <= 0 {
		return nil
	}
	return conn.SetReadDeadline(time.Now().Add(timeout))
}

func clearReadDeadline(conn net.Conn, timeout time.Duration) {
	if timeout > 0 {
		_ = conn.SetReadDeadline(time.Time{})
	}
}

func setWriteDeadline(conn net.Conn, timeout time.Duration) error {
	if timeout <= 0 {
		return nil
	}
	return conn.SetWriteDeadline(time.Now().Add(timeout))
}

func clearWriteDeadline(conn net.Conn, timeout time.Duration) {
	if timeout > 0 {
		_ = conn.SetWriteDeadline(time.Time{})
	}
}
