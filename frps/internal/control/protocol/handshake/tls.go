package handshake

import (
	"crypto/tls"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/zightch/frp/frps/internal/tlscerts"
)

type Clock interface {
	Now() time.Time
}

type TLSCertificateProvider interface {
	CurrentCertificates() ([]tlscerts.Entry, bool)
}

type ControlTLSStore struct {
	mu      sync.RWMutex
	entries []tlscerts.Entry
}

func NewControlTLSStore() *ControlTLSStore {
	return &ControlTLSStore{}
}

func (s *ControlTLSStore) Set(entries []tlscerts.Entry) {
	if s == nil {
		return
	}
	copied := append([]tlscerts.Entry(nil), entries...)
	s.mu.Lock()
	s.entries = copied
	s.mu.Unlock()
}

func (s *ControlTLSStore) Clear() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.entries = nil
	s.mu.Unlock()
}

func (s *ControlTLSStore) CurrentCertificates() ([]tlscerts.Entry, bool) {
	if s == nil {
		return nil, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.entries) == 0 {
		return nil, false
	}
	return append([]tlscerts.Entry(nil), s.entries...), true
}

func UpgradeControlConnToTLS(conn net.Conn, clock Clock, readTimeout time.Duration, certificates TLSCertificateProvider) (net.Conn, error) {
	if conn == nil {
		return nil, fmt.Errorf("control connection is nil")
	}
	if certificates == nil {
		return nil, fmt.Errorf("control tls certificate is unavailable")
	}
	entries, ok := certificates.CurrentCertificates()
	if !ok || len(entries) == 0 {
		return nil, fmt.Errorf("control tls certificate is unavailable")
	}

	tlsConn := tls.Server(conn, &tls.Config{
		MinVersion: tls.VersionTLS12,
		GetCertificate: func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
			entry, ok := tlscerts.Select(entries, hello.ServerName)
			if !ok {
				return nil, fmt.Errorf("control tls certificate is unavailable")
			}
			return &entry.Certificate, nil
		},
	})
	now := time.Now().UTC()
	if clock != nil {
		now = clock.Now()
	}
	if err := conn.SetDeadline(now.Add(readTimeout)); err != nil {
		return nil, err
	}
	if err := tlsConn.Handshake(); err != nil {
		_ = conn.SetDeadline(time.Time{})
		return nil, err
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		return nil, err
	}
	return tlsConn, nil
}
