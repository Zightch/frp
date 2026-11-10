package protocol

import "math"

func MarshalConfigPush(message ConfigPush) ([]byte, error) {
	if len(message.Tunnels) > math.MaxUint16 {
		return nil, NewError(ErrorCodeProtocolBadBody, "too many tunnels: %d", len(message.Tunnels))
	}

	var enc bodyEncoder
	enc.u64(message.ConfigVersion)
	enc.u64(message.GeneratedAtMs)
	enc.u16(uint16(len(message.Tunnels)))
	for _, tunnel := range message.Tunnels {
		if tunnel.TunnelID == 0 {
			return nil, NewError(ErrorCodeProtocolBadBody, "tunnel id must be non-zero")
		}
		if err := encodeTunnelEntry(&enc, tunnel); err != nil {
			return nil, err
		}
	}
	body := enc.bytesValue()
	if len(body) > MaxDataBodyLen {
		return nil, NewError(
			ErrorCodeConfigApplyFailed,
			"config push body exceeds %d bytes: %d tunnels",
			MaxDataBodyLen,
			len(message.Tunnels),
		)
	}
	return body, nil
}

func UnmarshalConfigPush(data []byte) (ConfigPush, error) {
	var message ConfigPush
	dec := newBodyDecoder(data)
	var err error
	if message.ConfigVersion, err = dec.u64(); err != nil {
		return message, err
	}
	if message.GeneratedAtMs, err = dec.u64(); err != nil {
		return message, err
	}
	count, err := dec.u16()
	if err != nil {
		return message, err
	}
	message.Tunnels = make([]TunnelEntry, 0, count)
	for index := 0; index < int(count); index++ {
		tunnel, err := decodeTunnelEntry(dec)
		if err != nil {
			return message, err
		}
		message.Tunnels = append(message.Tunnels, tunnel)
	}
	return message, dec.done()
}

func MarshalConfigAck(message ConfigAck) ([]byte, error) {
	var enc bodyEncoder
	enc.u64(message.ConfigVersion)
	enc.u64(message.AppliedAtMs)
	enc.u8(message.Status)
	enc.u16(message.ErrorCode)
	if err := enc.shortstr(message.Message); err != nil {
		return nil, err
	}
	return enc.bytesValue(), nil
}

func UnmarshalConfigAck(data []byte) (ConfigAck, error) {
	var message ConfigAck
	dec := newBodyDecoder(data)
	var err error
	if message.ConfigVersion, err = dec.u64(); err != nil {
		return message, err
	}
	if message.AppliedAtMs, err = dec.u64(); err != nil {
		return message, err
	}
	if message.Status, err = dec.u8(); err != nil {
		return message, err
	}
	if message.ErrorCode, err = dec.u16(); err != nil {
		return message, err
	}
	if message.Message, err = dec.shortstr(); err != nil {
		return message, err
	}
	return message, dec.done()
}

func encodeTunnelEntry(enc *bodyEncoder, tunnel TunnelEntry) error {
	if err := enc.shortstr(tunnel.TunnelName); err != nil {
		return err
	}
	enc.u32(tunnel.TunnelID)
	enc.u8(tunnel.Protocol)
	enc.u8(tunnel.TunnelFlags)
	enc.u8(0)
	enc.u16(tunnel.RemoteStart)
	enc.u16(tunnel.RemoteEnd)
	if err := encodeHost(enc, tunnel.LocalHost); err != nil {
		return err
	}
	enc.u16(tunnel.LocalStart)
	enc.u16(tunnel.LocalEnd)
	enc.u64(tunnel.Revision)
	return nil
}

func decodeTunnelEntry(dec *bodyDecoder) (TunnelEntry, error) {
	var tunnel TunnelEntry
	var err error
	if tunnel.TunnelName, err = dec.shortstr(); err != nil {
		return tunnel, err
	}
	if tunnel.TunnelID, err = dec.u32(); err != nil {
		return tunnel, err
	}
	if tunnel.Protocol, err = dec.u8(); err != nil {
		return tunnel, err
	}
	if tunnel.TunnelFlags, err = dec.u8(); err != nil {
		return tunnel, err
	}
	reserved, err := dec.u8()
	if err != nil {
		return tunnel, err
	}
	if reserved != 0 {
		return tunnel, NewError(ErrorCodeProtocolBadBody, "tunnel reserved field must be zero")
	}
	if tunnel.RemoteStart, err = dec.u16(); err != nil {
		return tunnel, err
	}
	if tunnel.RemoteEnd, err = dec.u16(); err != nil {
		return tunnel, err
	}
	if tunnel.LocalHost, err = decodeHost(dec); err != nil {
		return tunnel, err
	}
	if tunnel.LocalStart, err = dec.u16(); err != nil {
		return tunnel, err
	}
	if tunnel.LocalEnd, err = dec.u16(); err != nil {
		return tunnel, err
	}
	if tunnel.Revision, err = dec.u64(); err != nil {
		return tunnel, err
	}
	return tunnel, nil
}
