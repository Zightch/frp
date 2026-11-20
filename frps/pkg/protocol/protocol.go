package protocol

import (
	"encoding/binary"
	"errors"
	"fmt"
	"time"
)

const (
	Version   uint8 = 5
	HeaderLen       = 12
)

const (
	TypeAuthBegin            Type = 0x01
	TypeAuthChallenge        Type = 0x02
	TypeAuthFinish           Type = 0x03
	TypeServerHello          Type = 0x04
	TypeHeartbeatPing        Type = 0x05
	TypeHeartbeatPong        Type = 0x06
	TypeConfigPush           Type = 0x10
	TypeConfigAck            Type = 0x11
	TypeStreamOpen           Type = 0x20
	TypeStreamOpened         Type = 0x21
	TypeStreamData           Type = 0x22
	TypeStreamClose          Type = 0x23
	TypeStreamPause          Type = 0x24
	TypeStreamResume         Type = 0x25
	TypeUDPOpen              Type = 0x30
	TypeUDPData              Type = 0x31
	TypeUDPClose             Type = 0x32
	TypeEventReport          Type = 0x40
	TypeError                Type = 0x41
	TypeTransportClientHello Type = 0x50
	TypeTCPWorkHello         Type = 0x52
	TypeTCPWorkRegister      Type = 0x54
	TypeTCPWorkReady         Type = 0x55
)

const (
	ProtocolTCP uint8 = 1
	ProtocolUDP uint8 = 2
)

const (
	MaxDataBodyLen = 64 * 1024
)

const (
	StreamCloseFlagHalf uint16 = 1 << 0
)

// 数据面流控参数，不参与线格式。两端取值一致，便于行为可预测。
const (
	// FlowHighWatermark 单流单方向接收缓冲达到该值时发送 stream.pause。
	FlowHighWatermark = 512 * 1024
	// FlowLowWatermark 缓冲排空到该值时发送 stream.resume。
	FlowLowWatermark = FlowHighWatermark / 2
)

// FlowPauseTimeout 是单条流允许保持暂停状态的最长时间。
// 后端卡死时缓冲停在「高水位 + 在途」既不增长也不释放，只能按时间兜底。
const FlowPauseTimeout = 5 * time.Minute

const (
	StatusOK    uint8 = 1
	StatusError uint8 = 2
)

const (
	InitiatorFRPS uint8 = 1
	InitiatorFRPC uint8 = 2
)

const (
	OSWindows uint8 = 1
	OSLinux   uint8 = 2
	OSDarwin  uint8 = 3
	OSUnknown uint8 = 255
)

const (
	ArchAMD64   uint8 = 1
	ArchARM64   uint8 = 2
	Arch386     uint8 = 3
	ArchARM     uint8 = 4
	ArchUnknown uint8 = 255
)

const (
	HostTypeIPv4 uint8 = 1
	HostTypeIPv6 uint8 = 2
	HostTypeDNS  uint8 = 3
)

const (
	TunnelFlagEnabled uint8 = 1 << 0
	TunnelFlagRange   uint8 = 1 << 1
)

// ValidTunnelPort 判断隧道端口是否落在 1–65535 的合法区间内。
func ValidTunnelPort(port int64) bool {
	return port >= 1 && port <= 65535
}

const (
	RatePolicyModeNone        uint8 = 0
	RatePolicyModeIndependent uint8 = 1
	RatePolicyModeShared      uint8 = 2
)

const (
	ErrorCodeProtocolInvalidLength  uint16 = 1001
	ErrorCodeProtocolUnknownType    uint16 = 1002
	ErrorCodeProtocolInvalidVersion uint16 = 1003
	ErrorCodeProtocolInvalidFlags   uint16 = 1004
	ErrorCodeProtocolBadBody        uint16 = 1005
	ErrorCodeAuthInvalidClient      uint16 = 1101
	ErrorCodeAuthDeniedByIP         uint16 = 1102
	ErrorCodeAuthGroupDisabled      uint16 = 1103
	ErrorCodeAuthChallengeExpired   uint16 = 1104
	ErrorCodeAuthChallengeReplayed  uint16 = 1105
	ErrorCodeAuthClientLimitReached uint16 = 1107
	ErrorCodeAuthSessionNotFound    uint16 = 1108
	ErrorCodeAuthFailed             uint16 = 1110
	ErrorCodeAuthWorkFailed         uint16 = 1111
	ErrorCodeConfigApplyFailed      uint16 = 1201
	ErrorCodeStreamTunnelNotFound   uint16 = 1301
	ErrorCodeStreamLocalDialFailed  uint16 = 1302
	ErrorCodeStreamNotFound         uint16 = 1303
	ErrorCodeUDPSessionNotFound     uint16 = 1401
)

const (
	CloseReasonEOF             uint16 = 1
	CloseReasonLocalDialFailed uint16 = 2
	CloseReasonReadError       uint16 = 3
	CloseReasonWriteError      uint16 = 4
	CloseReasonAdminTerminated uint16 = 5
	CloseReasonClientOffline   uint16 = 6
	CloseReasonServerShutdown  uint16 = 7
	CloseReasonIdleTimeout     uint16 = 8
	CloseReasonProtocolError   uint16 = 9
)

type Type uint8

type ProtocolError struct {
	Code    uint16
	Message string
}

type Frame struct {
	Version   uint8
	Type      Type
	Flags     uint16
	RequestID uint32
	StreamID  uint32
	Body      []byte
}

func NewError(code uint16, format string, args ...any) *ProtocolError {
	return &ProtocolError{
		Code:    code,
		Message: fmt.Sprintf(format, args...),
	}
}

func AsProtocolError(err error) *ProtocolError {
	var protocolErr *ProtocolError
	if errors.As(err, &protocolErr) {
		return protocolErr
	}
	return nil
}

func (e *ProtocolError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return fmt.Sprintf("protocol error %d", e.Code)
}

func ParseFrame(data []byte) (Frame, error) {
	frame, err := ParseFrameInPlace(data)
	if err != nil {
		return frame, err
	}
	frame.Body = append([]byte(nil), frame.Body...)
	return frame, nil
}

// ParseFrameInPlace parses data without copying the body. The returned Body
// references data and must not outlive the buffer that holds it.
func ParseFrameInPlace(data []byte) (Frame, error) {
	if len(data) < HeaderLen {
		return Frame{}, NewError(
			ErrorCodeProtocolBadBody,
			"business frame shorter than header: %d",
			len(data),
		)
	}

	frame := Frame{
		Version:   data[0],
		Type:      Type(data[1]),
		Flags:     binary.BigEndian.Uint16(data[2:4]),
		RequestID: binary.BigEndian.Uint32(data[4:8]),
		StreamID:  binary.BigEndian.Uint32(data[8:12]),
		Body:      data[HeaderLen:],
	}

	if frame.Version != Version {
		return frame, NewError(
			ErrorCodeProtocolInvalidVersion,
			"unsupported protocol version %d",
			frame.Version,
		)
	}
	if err := validateFrameFlags(frame.Type, frame.Flags); err != nil {
		return frame, err
	}
	if !frame.Type.Known() {
		return frame, NewError(
			ErrorCodeProtocolUnknownType,
			"unknown message type 0x%02x",
			uint8(frame.Type),
		)
	}
	if len(frame.Body) > MaxDataBodyLen {
		return frame, NewError(
			ErrorCodeProtocolBadBody,
			"business frame body exceeds %d bytes",
			MaxDataBodyLen,
		)
	}

	return frame, nil
}

func (f Frame) MarshalBinary() ([]byte, error) {
	header, err := MarshalHeader(f)
	if err != nil {
		return nil, err
	}

	frame := make([]byte, HeaderLen+len(f.Body))
	copy(frame[:HeaderLen], header[:])
	copy(frame[HeaderLen:], f.Body)
	return frame, nil
}

// MarshalHeader encodes the fixed 12-byte business header.
func MarshalHeader(f Frame) ([HeaderLen]byte, error) {
	var header [HeaderLen]byte

	if len(f.Body) > MaxDataBodyLen {
		return header, NewError(ErrorCodeProtocolBadBody, "business frame body exceeds %d bytes", MaxDataBodyLen)
	}
	version := f.Version
	if version == 0 {
		version = Version
	}
	if version != Version {
		return header, NewError(ErrorCodeProtocolInvalidVersion, "unsupported protocol version %d", version)
	}
	if err := validateFrameFlags(f.Type, f.Flags); err != nil {
		return header, err
	}
	if !f.Type.Known() {
		return header, NewError(ErrorCodeProtocolUnknownType, "unknown message type 0x%02x", uint8(f.Type))
	}

	header[0] = version
	header[1] = byte(f.Type)
	binary.BigEndian.PutUint16(header[2:4], f.Flags)
	binary.BigEndian.PutUint32(header[4:8], f.RequestID)
	binary.BigEndian.PutUint32(header[8:12], f.StreamID)
	return header, nil
}

func validateFrameFlags(frameType Type, flags uint16) error {
	switch frameType {
	case TypeStreamClose:
		if flags&^StreamCloseFlagHalf != 0 {
			return NewError(ErrorCodeProtocolInvalidFlags, "unsupported flags %d", flags)
		}
	default:
		if flags != 0 {
			return NewError(ErrorCodeProtocolInvalidFlags, "unsupported flags %d", flags)
		}
	}
	return nil
}

func (t Type) Known() bool {
	switch t {
	case TypeAuthBegin,
		TypeAuthChallenge,
		TypeAuthFinish,
		TypeServerHello,
		TypeHeartbeatPing,
		TypeHeartbeatPong,
		TypeConfigPush,
		TypeConfigAck,
		TypeStreamOpen,
		TypeStreamOpened,
		TypeStreamData,
		TypeStreamClose,
		TypeStreamPause,
		TypeStreamResume,
		TypeUDPOpen,
		TypeUDPData,
		TypeUDPClose,
		TypeEventReport,
		TypeError,
		TypeTransportClientHello,
		TypeTCPWorkHello,
		TypeTCPWorkRegister,
		TypeTCPWorkReady:
		return true
	default:
		return false
	}
}

func (t Type) String() string {
	switch t {
	case TypeAuthBegin:
		return "auth.begin"
	case TypeAuthChallenge:
		return "auth.challenge"
	case TypeAuthFinish:
		return "auth.finish"
	case TypeServerHello:
		return "server.hello"
	case TypeHeartbeatPing:
		return "heartbeat.ping"
	case TypeHeartbeatPong:
		return "heartbeat.pong"
	case TypeConfigPush:
		return "config.push"
	case TypeConfigAck:
		return "config.ack"
	case TypeStreamOpen:
		return "stream.open"
	case TypeStreamOpened:
		return "stream.opened"
	case TypeStreamData:
		return "stream.data"
	case TypeStreamClose:
		return "stream.close"
	case TypeStreamPause:
		return "stream.pause"
	case TypeStreamResume:
		return "stream.resume"
	case TypeUDPOpen:
		return "udp.open"
	case TypeUDPData:
		return "udp.data"
	case TypeUDPClose:
		return "udp.close"
	case TypeEventReport:
		return "event.report"
	case TypeError:
		return "error"
	case TypeTransportClientHello:
		return "transport.client_hello"
	case TypeTCPWorkHello:
		return "tcp.work.hello"
	case TypeTCPWorkRegister:
		return "tcp.work.register"
	case TypeTCPWorkReady:
		return "tcp.work.ready"
	default:
		return fmt.Sprintf("unknown(0x%02x)", uint8(t))
	}
}
