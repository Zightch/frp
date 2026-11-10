package protocol

import (
	"bytes"
	"encoding/binary"
	"math"
	"net"
)

type bodyEncoder struct {
	buf bytes.Buffer
}

func (e *bodyEncoder) bytesValue() []byte {
	return e.buf.Bytes()
}

func (e *bodyEncoder) bytes(value []byte) {
	_, _ = e.buf.Write(value)
}

func (e *bodyEncoder) u8(value uint8) {
	_ = e.buf.WriteByte(value)
}

func (e *bodyEncoder) bool(value bool) {
	if value {
		e.u8(1)
		return
	}
	e.u8(0)
}

func (e *bodyEncoder) u16(value uint16) {
	var buf [2]byte
	binary.BigEndian.PutUint16(buf[:], value)
	e.bytes(buf[:])
}

func (e *bodyEncoder) u32(value uint32) {
	var buf [4]byte
	binary.BigEndian.PutUint32(buf[:], value)
	e.bytes(buf[:])
}

func (e *bodyEncoder) u64(value uint64) {
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], value)
	e.bytes(buf[:])
}

func (e *bodyEncoder) shortstr(value string) error {
	if len(value) > math.MaxUint16 {
		return NewError(ErrorCodeProtocolBadBody, "shortstr too long: %d", len(value))
	}
	e.u16(uint16(len(value)))
	e.bytes([]byte(value))
	return nil
}

func (e *bodyEncoder) longstr(value string) error {
	if uint64(len(value)) > math.MaxUint32 {
		return NewError(ErrorCodeProtocolBadBody, "longstr too long: %d", len(value))
	}
	e.u32(uint32(len(value)))
	e.bytes([]byte(value))
	return nil
}

type bodyDecoder struct {
	data   []byte
	offset int
}

func newBodyDecoder(data []byte) *bodyDecoder {
	return &bodyDecoder{data: data}
}

func (d *bodyDecoder) done() error {
	if d.offset != len(d.data) {
		return NewError(
			ErrorCodeProtocolBadBody,
			"unexpected trailing body bytes: %d",
			len(d.data)-d.offset,
		)
	}
	return nil
}

func (d *bodyDecoder) fixedBytes(length int) ([]byte, error) {
	if length < 0 {
		return nil, NewError(ErrorCodeProtocolBadBody, "invalid byte length %d", length)
	}
	if len(d.data)-d.offset < length {
		return nil, NewError(ErrorCodeProtocolBadBody, "body truncated")
	}
	value := d.data[d.offset : d.offset+length]
	d.offset += length
	return value, nil
}

func (d *bodyDecoder) u8() (uint8, error) {
	value, err := d.fixedBytes(1)
	if err != nil {
		return 0, err
	}
	return value[0], nil
}

func (d *bodyDecoder) bool() (bool, error) {
	value, err := d.u8()
	if err != nil {
		return false, err
	}
	switch value {
	case 0:
		return false, nil
	case 1:
		return true, nil
	default:
		return false, NewError(ErrorCodeProtocolBadBody, "invalid bool value %d", value)
	}
}

func (d *bodyDecoder) u16() (uint16, error) {
	value, err := d.fixedBytes(2)
	if err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint16(value), nil
}

func (d *bodyDecoder) u32() (uint32, error) {
	value, err := d.fixedBytes(4)
	if err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint32(value), nil
}

func (d *bodyDecoder) u64() (uint64, error) {
	value, err := d.fixedBytes(8)
	if err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint64(value), nil
}

func (d *bodyDecoder) shortstr() (string, error) {
	length, err := d.u16()
	if err != nil {
		return "", err
	}
	value, err := d.fixedBytes(int(length))
	if err != nil {
		return "", err
	}
	return string(value), nil
}

func (d *bodyDecoder) longstr() (string, error) {
	length, err := d.u32()
	if err != nil {
		return "", err
	}
	value, err := d.fixedBytes(int(length))
	if err != nil {
		return "", err
	}
	return string(value), nil
}

func encodeHost(enc *bodyEncoder, host Host) error {
	enc.u8(host.Type)
	switch host.Type {
	case HostTypeIPv4:
		ip4 := host.IP.To4()
		if ip4 == nil {
			return NewError(ErrorCodeProtocolBadBody, "invalid IPv4 host")
		}
		enc.bytes(ip4)
	case HostTypeIPv6:
		ip16 := host.IP.To16()
		if ip16 == nil || host.IP.To4() != nil {
			return NewError(ErrorCodeProtocolBadBody, "invalid IPv6 host")
		}
		enc.bytes(ip16)
	case HostTypeDNS:
		if err := enc.shortstr(host.Name); err != nil {
			return err
		}
	default:
		return NewError(ErrorCodeProtocolBadBody, "unknown host type %d", host.Type)
	}
	return nil
}

func decodeHost(dec *bodyDecoder) (Host, error) {
	hostType, err := dec.u8()
	if err != nil {
		return Host{}, err
	}

	switch hostType {
	case HostTypeIPv4:
		ip, err := dec.fixedBytes(4)
		if err != nil {
			return Host{}, err
		}
		return Host{Type: HostTypeIPv4, IP: append(net.IP(nil), ip...)}, nil
	case HostTypeIPv6:
		ip, err := dec.fixedBytes(16)
		if err != nil {
			return Host{}, err
		}
		return Host{Type: HostTypeIPv6, IP: append(net.IP(nil), ip...)}, nil
	case HostTypeDNS:
		name, err := dec.shortstr()
		if err != nil {
			return Host{}, err
		}
		return Host{Type: HostTypeDNS, Name: name}, nil
	default:
		return Host{}, NewError(ErrorCodeProtocolBadBody, "unknown host type %d", hostType)
	}
}

func encodeSockAddr(enc *bodyEncoder, addr SockAddr) error {
	ip4 := addr.IP.To4()
	if ip4 != nil {
		enc.u8(HostTypeIPv4)
		enc.bytes(ip4)
		enc.u16(addr.Port)
		return nil
	}

	ip16 := addr.IP.To16()
	if ip16 == nil {
		return NewError(ErrorCodeProtocolBadBody, "invalid socket IP")
	}
	enc.u8(HostTypeIPv6)
	enc.bytes(ip16)
	enc.u16(addr.Port)
	return nil
}

func decodeSockAddr(dec *bodyDecoder) (SockAddr, error) {
	hostType, err := dec.u8()
	if err != nil {
		return SockAddr{}, err
	}

	var ip net.IP
	switch hostType {
	case HostTypeIPv4:
		raw, err := dec.fixedBytes(4)
		if err != nil {
			return SockAddr{}, err
		}
		ip = append(net.IP(nil), raw...)
	case HostTypeIPv6:
		raw, err := dec.fixedBytes(16)
		if err != nil {
			return SockAddr{}, err
		}
		ip = append(net.IP(nil), raw...)
	default:
		return SockAddr{}, NewError(ErrorCodeProtocolBadBody, "unknown socket address type %d", hostType)
	}

	port, err := dec.u16()
	if err != nil {
		return SockAddr{}, err
	}
	return SockAddr{
		IP:   ip,
		Port: port,
	}, nil
}
