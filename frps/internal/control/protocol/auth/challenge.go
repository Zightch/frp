package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/zightch/frp/frps/pkg/protocol"
)

const (
	defaultChallengeTTL = 30 * time.Second
	tokenVersion        = 1
	tokenMACLen         = 32
	tokenFixedLen       = 1 + 8 + 8 + 16 + 16
	tokenLen            = tokenFixedLen + tokenMACLen
)

var ErrInvalidToken = errors.New("auth challenge token is invalid")

type Clock interface {
	Now() time.Time
}

type ChallengeServiceOptions struct {
	Clock   Clock
	TTL     time.Duration
	TTLFunc func() time.Duration
	Key     [32]byte
	Random  io.Reader
}

type ChallengeService struct {
	clock   Clock
	ttl     time.Duration
	ttlFunc func() time.Duration
	key     [32]byte
	random  io.Reader
}

// IssuedChallenge carries the challenge sent to the client plus the connection binding used for verification.
type IssuedChallenge struct {
	Frame        protocol.AuthChallenge
	ConnectionID [8]byte
}

// NewTokenKey generates a process-scoped signing key for challenge tokens.
func NewTokenKey(random io.Reader) ([32]byte, error) {
	if random == nil {
		random = rand.Reader
	}
	var key [32]byte
	_, err := io.ReadFull(random, key[:])
	return key, err
}

func NewChallengeService(options ChallengeServiceOptions) *ChallengeService {
	random := options.Random
	if random == nil {
		random = rand.Reader
	}
	ttl := options.TTL
	if ttl <= 0 {
		ttl = defaultChallengeTTL
	}
	return &ChallengeService{
		clock:   options.Clock,
		ttl:     ttl,
		ttlFunc: options.TTLFunc,
		key:     options.Key,
		random:  random,
	}
}

// Issue builds a self-contained challenge token without consulting any repository.
func (s *ChallengeService) Issue(clientID [16]byte) (IssuedChallenge, error) {
	if s == nil {
		return IssuedChallenge{}, fmt.Errorf("auth challenge service is nil")
	}

	var connectionID [8]byte
	if _, err := io.ReadFull(s.random, connectionID[:]); err != nil {
		return IssuedChallenge{}, err
	}
	var salt [16]byte
	if _, err := io.ReadFull(s.random, salt[:]); err != nil {
		return IssuedChallenge{}, err
	}

	ttl := s.currentTTL()
	expiresAt := s.now().Add(ttl)
	token := s.encodeToken(expiresAt, connectionID, clientID, salt)

	return IssuedChallenge{
		Frame: protocol.AuthChallenge{
			Salt:        salt,
			ExpiresInMs: uint32(ttl / time.Millisecond),
			Token:       token,
		},
		ConnectionID: connectionID,
	}, nil
}

// VerifyToken validates the token signature, expiry, connection binding and client binding, and returns its salt.
func (s *ChallengeService) VerifyToken(token []byte, connectionID [8]byte, clientID [16]byte) ([16]byte, error) {
	if s == nil {
		return [16]byte{}, fmt.Errorf("auth challenge service is nil")
	}
	if len(token) != tokenLen {
		return [16]byte{}, ErrInvalidToken
	}

	payload := token[:tokenFixedLen]
	mac := token[tokenFixedLen:]
	expectedMAC := s.mac(payload)
	if subtle.ConstantTimeCompare(expectedMAC, mac) != 1 {
		return [16]byte{}, ErrInvalidToken
	}
	if token[0] != tokenVersion {
		return [16]byte{}, ErrInvalidToken
	}

	expiresAtMs := int64(binary.BigEndian.Uint64(payload[1:9]))
	if s.now().UnixMilli() > expiresAtMs {
		return [16]byte{}, ErrInvalidToken
	}
	if subtle.ConstantTimeCompare(payload[9:17], connectionID[:]) != 1 {
		return [16]byte{}, ErrInvalidToken
	}
	if subtle.ConstantTimeCompare(payload[17:33], clientID[:]) != 1 {
		return [16]byte{}, ErrInvalidToken
	}

	var salt [16]byte
	copy(salt[:], payload[33:49])
	return salt, nil
}

// VerifyProof compares the client proof with the expected HMAC-SHA512 value in constant time.
func VerifyProof(secretHash [32]byte, salt [16]byte, proof [64]byte) bool {
	expected := protocol.ComputeAuthProof(secretHash, salt)
	return hmac.Equal(expected[:], proof[:])
}

func (s *ChallengeService) encodeToken(expiresAt time.Time, connectionID [8]byte, clientID [16]byte, salt [16]byte) []byte {
	payload := make([]byte, tokenFixedLen)
	payload[0] = tokenVersion
	binary.BigEndian.PutUint64(payload[1:9], uint64(expiresAt.UnixMilli()))
	copy(payload[9:17], connectionID[:])
	copy(payload[17:33], clientID[:])
	copy(payload[33:49], salt[:])

	token := make([]byte, 0, tokenLen)
	token = append(token, payload...)
	token = append(token, s.mac(payload)...)
	return token
}

func (s *ChallengeService) mac(payload []byte) []byte {
	mac := hmac.New(sha256.New, s.key[:])
	mac.Write(payload)
	return mac.Sum(nil)
}

func (s *ChallengeService) currentTTL() time.Duration {
	if s.ttlFunc != nil {
		if ttl := s.ttlFunc(); ttl > 0 {
			return ttl
		}
	}
	return s.ttl
}

func (s *ChallengeService) now() time.Time {
	if s.clock == nil {
		return time.Now().UTC()
	}
	return s.clock.Now()
}
