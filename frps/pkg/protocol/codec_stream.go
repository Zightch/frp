package protocol

func MarshalStreamOpen(message StreamOpen) ([]byte, error) {
	var enc bodyEncoder
	enc.u32(message.TunnelID)
	enc.u16(message.RemotePort)
	if err := encodeSockAddr(&enc, message.ClientAddr); err != nil {
		return nil, err
	}
	enc.u64(message.OpenedAtMs)
	return enc.bytesValue(), nil
}

func UnmarshalStreamOpen(data []byte) (StreamOpen, error) {
	var message StreamOpen
	dec := newBodyDecoder(data)
	var err error
	if message.TunnelID, err = dec.u32(); err != nil {
		return message, err
	}
	if message.RemotePort, err = dec.u16(); err != nil {
		return message, err
	}
	if message.ClientAddr, err = decodeSockAddr(dec); err != nil {
		return message, err
	}
	if message.OpenedAtMs, err = dec.u64(); err != nil {
		return message, err
	}
	return message, dec.done()
}

func MarshalStreamOpened(message StreamOpened) ([]byte, error) {
	var enc bodyEncoder
	enc.u8(message.Status)
	enc.u16(message.ErrorCode)
	if err := enc.shortstr(message.Message); err != nil {
		return nil, err
	}
	return enc.bytesValue(), nil
}

func UnmarshalStreamOpened(data []byte) (StreamOpened, error) {
	var message StreamOpened
	dec := newBodyDecoder(data)
	var err error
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

func MarshalStreamClose(message StreamClose) ([]byte, error) {
	var enc bodyEncoder
	enc.u16(message.Reason)
	return enc.bytesValue(), nil
}

func UnmarshalStreamClose(data []byte) (StreamClose, error) {
	var message StreamClose
	dec := newBodyDecoder(data)
	var err error
	if message.Reason, err = dec.u16(); err != nil {
		return message, err
	}
	return message, dec.done()
}
