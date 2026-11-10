package protocol

func MarshalHeartbeatPing(message HeartbeatPing) ([]byte, error) {
	var enc bodyEncoder
	enc.u64(message.ClientUnixMs)
	enc.u32(message.ActiveStreams)
	enc.u32(message.ActiveUDPSessions)
	enc.u64(message.LastAckedConfigVersion)
	return enc.bytesValue(), nil
}

func UnmarshalHeartbeatPing(data []byte) (HeartbeatPing, error) {
	var message HeartbeatPing
	dec := newBodyDecoder(data)
	var err error
	if message.ClientUnixMs, err = dec.u64(); err != nil {
		return message, err
	}
	if message.ActiveStreams, err = dec.u32(); err != nil {
		return message, err
	}
	if message.ActiveUDPSessions, err = dec.u32(); err != nil {
		return message, err
	}
	if message.LastAckedConfigVersion, err = dec.u64(); err != nil {
		return message, err
	}
	return message, dec.done()
}

func MarshalHeartbeatPong(message HeartbeatPong) ([]byte, error) {
	var enc bodyEncoder
	enc.u64(message.ClientUnixMs)
	enc.u64(message.ServerUnixMs)
	return enc.bytesValue(), nil
}

func UnmarshalHeartbeatPong(data []byte) (HeartbeatPong, error) {
	var message HeartbeatPong
	dec := newBodyDecoder(data)
	var err error
	if message.ClientUnixMs, err = dec.u64(); err != nil {
		return message, err
	}
	if message.ServerUnixMs, err = dec.u64(); err != nil {
		return message, err
	}
	return message, dec.done()
}

func MarshalErrorBody(message ErrorBody) ([]byte, error) {
	var enc bodyEncoder
	enc.u16(message.ErrorCode)
	enc.bool(message.Retryable)
	if err := enc.shortstr(message.Message); err != nil {
		return nil, err
	}
	return enc.bytesValue(), nil
}

func UnmarshalErrorBody(data []byte) (ErrorBody, error) {
	var message ErrorBody
	dec := newBodyDecoder(data)
	var err error
	if message.ErrorCode, err = dec.u16(); err != nil {
		return message, err
	}
	if message.Retryable, err = dec.bool(); err != nil {
		return message, err
	}
	if message.Message, err = dec.shortstr(); err != nil {
		return message, err
	}
	return message, dec.done()
}
