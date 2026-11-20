package config

import (
	"encoding/hex"
	"fmt"
	"net"
	"strconv"
	"strings"
)

const (
	clientIDHexLen     = 32
	clientSecretHexLen = 64
	keyHexLen          = clientIDHexLen + clientSecretHexLen
)

type Config struct {
	Server string
	Key    string
	TLS    bool
}

type Credentials struct {
	ClientID     [16]byte
	ClientSecret [32]byte
}

// Validate 是配置校验的唯一入口，同时返回解析后的凭据。
// 调用方不应再单独解析 key；客户端运行时直接使用这里返回的 Credentials。
func (c *Config) Validate() (Credentials, error) {
	c.Server = strings.TrimSpace(c.Server)
	c.Key = strings.TrimSpace(c.Key)

	if c.Server == "" {
		return Credentials{}, fmt.Errorf("server is required")
	}
	if c.Key == "" {
		return Credentials{}, fmt.Errorf("key is required")
	}

	host, port, err := net.SplitHostPort(c.Server)
	if err != nil {
		return Credentials{}, fmt.Errorf("server: %w", err)
	}
	if host == "" {
		return Credentials{}, fmt.Errorf("server: host is required")
	}
	portNumber, err := strconv.Atoi(port)
	if err != nil {
		return Credentials{}, fmt.Errorf("server: port must be a number")
	}
	if portNumber < 1 || portNumber > 65535 {
		return Credentials{}, fmt.Errorf("server: port must be between 1 and 65535")
	}

	credentials, err := ParseKey(c.Key)
	if err != nil {
		return Credentials{}, fmt.Errorf("key: %w", err)
	}

	return credentials, nil
}

func ParseKey(value string) (Credentials, error) {
	value = strings.TrimSpace(value)
	if len(value) != keyHexLen {
		return Credentials{}, fmt.Errorf("expected %d hex characters, got %d", keyHexLen, len(value))
	}

	return ParseCredentials(
		value[:clientIDHexLen],
		value[clientIDHexLen:],
	)
}

func ParseCredentials(clientIDValue, clientSecretValue string) (Credentials, error) {
	var credentials Credentials
	var err error

	credentials.ClientID, err = ParseClientID(clientIDValue)
	if err != nil {
		return credentials, err
	}
	credentials.ClientSecret, err = ParseClientSecret(clientSecretValue)
	if err != nil {
		return credentials, err
	}
	return credentials, nil
}

func ParseClientID(value string) ([16]byte, error) {
	raw, err := decodeLowerHex(value, clientIDHexLen)
	if err != nil {
		return [16]byte{}, err
	}

	var clientID [16]byte
	if len(raw) != len(clientID) {
		return clientID, fmt.Errorf("expected %d client_id bytes, got %d", len(clientID), len(raw))
	}
	copy(clientID[:], raw)
	return clientID, nil
}

func ParseClientSecret(value string) ([32]byte, error) {
	raw, err := decodeLowerHex(value, clientSecretHexLen)
	if err != nil {
		return [32]byte{}, err
	}

	var clientSecret [32]byte
	if len(raw) != len(clientSecret) {
		return clientSecret, fmt.Errorf("expected %d client_secret bytes, got %d", len(clientSecret), len(raw))
	}
	copy(clientSecret[:], raw)
	return clientSecret, nil
}

func decodeLowerHex(value string, expectedHexLen int) ([]byte, error) {
	value = strings.TrimSpace(value)
	if len(value) != expectedHexLen {
		return nil, fmt.Errorf("expected %d hex characters, got %d", expectedHexLen, len(value))
	}
	if strings.ToLower(value) != value {
		return nil, fmt.Errorf("must use lowercase hex")
	}

	raw, err := hex.DecodeString(value)
	if err != nil {
		return nil, err
	}
	return raw, nil
}
