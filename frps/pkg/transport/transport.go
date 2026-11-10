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
	// 12 is the business frame header size; larger headers use net.Buffers.
	smallFrameWriteBufferSize = LengthPrefixSize + 12 + smallFrameWriteThreshold
)

var smallFrameWritePool = sync.Pool{
	New: func() any {
		return make([]byte, smallFrameWriteBufferSize)
	},
}

var (
	ErrEmptyFrame     = errors.New("frame payload is empty")
	ErrFrameTooLarge  = errors.New("frame payload exceeds maximum")
	ErrBufferTooSmall = errors.New("frame buffer is smaller than maximum payload")
)

func ReadFrame(conn net.Conn, timeout time.Duration) ([]byte, error) {
	if conn == nil {
		return nil, fmt.Errorf("connection is nil")
	}

	var lengthPrefix [LengthPrefixSize]byte
	if err := setReadDeadline(conn, timeout); err != nil {
		return nil, err
	}
	if _, err := io.ReadFull(conn, lengthPrefix[:]); err != nil {
		clearReadDeadline(conn, timeout)
		return nil, err
	}

	length := framePayloadLength(lengthPrefix[:])
	if length > MaxFramePayload {
		clearReadDeadline(conn, timeout)
		return nil, ErrFrameTooLarge
	}

	frame := make([]byte, int(length))
	if _, err := io.ReadFull(conn, frame); err != nil {
		clearReadDeadline(conn, timeout)
		return nil, err
	}

	clearReadDeadline(conn, timeout)
	return frame, nil
}

// ReadFrameInto reads one frame into buffer and returns the populated slice.
// buffer must be at least MaxFramePayload bytes so any valid frame fits without
// a fresh allocation.
func ReadFrameInto(conn net.Conn, timeout time.Duration, buffer []byte) ([]byte, error) {
	if conn == nil {
		return nil, fmt.Errorf("connection is nil")
	}
	if len(buffer) < MaxFramePayload {
		return nil, ErrBufferTooSmall
	}

	var lengthPrefix [LengthPrefixSize]byte
	if err := setReadDeadline(conn, timeout); err != nil {
		return nil, err
	}
	if _, err := io.ReadFull(conn, lengthPrefix[:]); err != nil {
		clearReadDeadline(conn, timeout)
		return nil, err
	}

	length := framePayloadLength(lengthPrefix[:])
	if length > MaxFramePayload {
		clearReadDeadline(conn, timeout)
		return nil, ErrFrameTooLarge
	}

	frame := buffer[:int(length)]
	if _, err := io.ReadFull(conn, frame); err != nil {
		clearReadDeadline(conn, timeout)
		return nil, err
	}

	clearReadDeadline(conn, timeout)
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

func writeFramePayload(conn net.Conn, lengthPrefix, header, body []byte) error {
	if len(header) <= 12 && len(body) > 0 && len(body) <= smallFrameWriteThreshold {
		buffer := smallFrameWritePool.Get().([]byte)
		defer smallFrameWritePool.Put(buffer)

		offset := copy(buffer, lengthPrefix)
		offset += copy(buffer[offset:], header)
		offset += copy(buffer[offset:], body)
		return writeFull(conn, buffer[:offset])
	}

	if len(header) <= 12 {
		var head [LengthPrefixSize + 12]byte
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
