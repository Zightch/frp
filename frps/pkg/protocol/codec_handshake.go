package protocol

import (
	"crypto/hmac"
	"crypto/sha512"
	"math"
)

// ComputeAuthProof derives the login proof from the stored client secret hash and the challenge salt.
func ComputeAuthProof(secretHash [32]byte, salt [16]byte) [64]byte {
	mac := hmac.New(sha512.New, secretHash[:])
	mac.Write(salt[:])
	var proof [64]byte
	copy(proof[:], mac.Sum(nil))
	return proof
}

func MarshalTransportClientHello(message TransportClientHello) ([]byte, error) {
	var enc bodyEncoder
	enc.bytes(message.ClientID[:])
	enc.u32(message.CapabilityBits)
	return enc.bytesValue(), nil
}

func UnmarshalTransportClientHello(data []byte) (TransportClientHello, error) {
	var message TransportClientHello
	dec := newBodyDecoder(data)
	clientID, err := dec.fixedBytes(16)
	if err != nil {
		return message, err
	}
	copy(message.ClientID[:], clientID)
	if message.CapabilityBits, err = dec.u32(); err != nil {
		return message, err
	}
	return message, dec.done()
}

func MarshalTCPWorkHello(message TCPWorkHello) ([]byte, error) {
	var enc bodyEncoder
	enc.u64(message.SessionID)
	return enc.bytesValue(), nil
}

func UnmarshalTCPWorkHello(data []byte) (TCPWorkHello, error) {
	var message TCPWorkHello
	dec := newBodyDecoder(data)
	var err error
	if message.SessionID, err = dec.u64(); err != nil {
		return message, err
	}
	return message, dec.done()
}

func MarshalTCPWorkRegister(message TCPWorkRegister) ([]byte, error) {
	var enc bodyEncoder
	enc.bytes(message.WorkSecret[:])
	return enc.bytesValue(), nil
}

func UnmarshalTCPWorkRegister(data []byte) (TCPWorkRegister, error) {
	var message TCPWorkRegister
	dec := newBodyDecoder(data)
	value, err := dec.fixedBytes(32)
	if err != nil {
		return message, err
	}
	copy(message.WorkSecret[:], value)
	return message, dec.done()
}

func MarshalTCPWorkReady(message TCPWorkReady) ([]byte, error) {
	var enc bodyEncoder
	return enc.bytesValue(), nil
}

func UnmarshalTCPWorkReady(data []byte) (TCPWorkReady, error) {
	var message TCPWorkReady
	dec := newBodyDecoder(data)
	return message, dec.done()
}

func MarshalAuthBegin(message AuthBegin) ([]byte, error) {
	var enc bodyEncoder
	enc.bytes(message.ClientID[:])
	if err := enc.shortstr(message.ClientVersion); err != nil {
		return nil, err
	}
	if err := enc.shortstr(message.Hostname); err != nil {
		return nil, err
	}
	enc.u8(message.OS)
	enc.u8(message.Arch)
	enc.u32(message.CapabilityBits)
	return enc.bytesValue(), nil
}

func UnmarshalAuthBegin(data []byte) (AuthBegin, error) {
	var message AuthBegin
	dec := newBodyDecoder(data)
	clientID, err := dec.fixedBytes(16)
	if err != nil {
		return message, err
	}
	copy(message.ClientID[:], clientID)
	if message.ClientVersion, err = dec.shortstr(); err != nil {
		return message, err
	}
	if message.Hostname, err = dec.shortstr(); err != nil {
		return message, err
	}
	if message.OS, err = dec.u8(); err != nil {
		return message, err
	}
	if message.Arch, err = dec.u8(); err != nil {
		return message, err
	}
	if message.CapabilityBits, err = dec.u32(); err != nil {
		return message, err
	}
	return message, dec.done()
}

func MarshalAuthChallenge(message AuthChallenge) ([]byte, error) {
	if len(message.Token) > math.MaxUint16 {
		return nil, NewError(ErrorCodeProtocolBadBody, "auth challenge token is too long: %d", len(message.Token))
	}
	var enc bodyEncoder
	enc.bytes(message.Salt[:])
	enc.u32(message.ExpiresInMs)
	enc.u16(uint16(len(message.Token)))
	enc.bytes(message.Token)
	return enc.bytesValue(), nil
}

func UnmarshalAuthChallenge(data []byte) (AuthChallenge, error) {
	var message AuthChallenge
	dec := newBodyDecoder(data)
	salt, err := dec.fixedBytes(16)
	if err != nil {
		return message, err
	}
	copy(message.Salt[:], salt)
	if message.ExpiresInMs, err = dec.u32(); err != nil {
		return message, err
	}
	tokenLength, err := dec.u16()
	if err != nil {
		return message, err
	}
	token, err := dec.fixedBytes(int(tokenLength))
	if err != nil {
		return message, err
	}
	if len(token) > 0 {
		message.Token = append([]byte(nil), token...)
	}
	return message, dec.done()
}

func MarshalAuthFinish(message AuthFinish) ([]byte, error) {
	if len(message.Token) > math.MaxUint16 {
		return nil, NewError(ErrorCodeProtocolBadBody, "auth finish token is too long: %d", len(message.Token))
	}
	var enc bodyEncoder
	enc.u16(uint16(len(message.Token)))
	enc.bytes(message.Token)
	enc.bytes(message.Proof[:])
	return enc.bytesValue(), nil
}

func UnmarshalAuthFinish(data []byte) (AuthFinish, error) {
	var message AuthFinish
	dec := newBodyDecoder(data)
	tokenLength, err := dec.u16()
	if err != nil {
		return message, err
	}
	token, err := dec.fixedBytes(int(tokenLength))
	if err != nil {
		return message, err
	}
	if len(token) > 0 {
		message.Token = append([]byte(nil), token...)
	}
	proof, err := dec.fixedBytes(64)
	if err != nil {
		return message, err
	}
	copy(message.Proof[:], proof)
	return message, dec.done()
}

func MarshalServerHello(message ServerHello) ([]byte, error) {
	var enc bodyEncoder
	enc.u32(message.HeartbeatIntervalMs)
	enc.u64(message.SessionID)
	enc.u32(message.CapabilityBits)
	if err := enc.shortstr(message.ServerVersion); err != nil {
		return nil, err
	}
	enc.u16(message.TCPWorkPoolSize)
	enc.bytes(message.TCPWorkSecret[:])
	return enc.bytesValue(), nil
}

func UnmarshalServerHello(data []byte) (ServerHello, error) {
	var message ServerHello
	dec := newBodyDecoder(data)
	var err error
	if message.HeartbeatIntervalMs, err = dec.u32(); err != nil {
		return message, err
	}
	if message.SessionID, err = dec.u64(); err != nil {
		return message, err
	}
	if message.CapabilityBits, err = dec.u32(); err != nil {
		return message, err
	}
	if message.ServerVersion, err = dec.shortstr(); err != nil {
		return message, err
	}
	if message.TCPWorkPoolSize, err = dec.u16(); err != nil {
		return message, err
	}
	secret, err := dec.fixedBytes(32)
	if err != nil {
		return message, err
	}
	copy(message.TCPWorkSecret[:], secret)
	return message, dec.done()
}
