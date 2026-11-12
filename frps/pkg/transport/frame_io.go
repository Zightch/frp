package transport

import (
	"fmt"
	"net"
	"time"
)

type FrameSide string

const (
	FrameSideClient FrameSide = "client"
	FrameSideServer FrameSide = "server"
)

type FrameContext struct {
	Side      FrameSide
	ConnID    string
	GroupID   int64
	SessionID uint64
}

type FrameIO interface {
	ReadFrame(conn net.Conn, timeout time.Duration, context FrameContext) ([]byte, error)
	WriteFrame(conn net.Conn, frame []byte, timeout time.Duration, context FrameContext) error
}

type RealFrameIO struct{}

func (RealFrameIO) ReadFrame(conn net.Conn, timeout time.Duration, _ FrameContext) ([]byte, error) {
	return ReadFrame(conn, timeout)
}

func (RealFrameIO) WriteFrame(conn net.Conn, frame []byte, timeout time.Duration, _ FrameContext) error {
	return WriteFrame(conn, frame, timeout)
}

type connIDProvider interface {
	TransportConnID() string
}

func ConnectionID(conn net.Conn) string {
	if conn == nil {
		return ""
	}
	if provider, ok := conn.(connIDProvider); ok {
		return provider.TransportConnID()
	}
	return fmt.Sprintf("%T@%p", conn, conn)
}

// VectoredFrameIO 是可选能力：把业务头和 body 分开写出，
// 避免为整帧分配缓冲并复制 body。不实现时回退到拼接整帧。
type VectoredFrameIO interface {
	WriteFrameVectored(conn net.Conn, header, body []byte, timeout time.Duration, context FrameContext) error
}

func (RealFrameIO) WriteFrameVectored(conn net.Conn, header, body []byte, timeout time.Duration, _ FrameContext) error {
	return WriteFrameVectored(conn, header, body, timeout)
}

// SlicedFrameIO 是可选能力：把帧读进调用方提供的缓冲，返回其中的切片。
// 返回的切片引用该缓冲，调用方复用缓冲前必须先处理完这一帧。
type SlicedFrameIO interface {
	ReadFrameInto(conn net.Conn, timeout time.Duration, buffer []byte, context FrameContext) ([]byte, error)
}

func (RealFrameIO) ReadFrameInto(conn net.Conn, timeout time.Duration, buffer []byte, _ FrameContext) ([]byte, error) {
	return ReadFrameInto(conn, timeout, buffer)
}
