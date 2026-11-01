package wiring

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"io"
	"log/slog"
	"math/big"
	"net"
	"testing"
	"time"

	"github.com/zightch/frp/frps/internal/tlscerts"
	"github.com/zightch/frp/frps/pkg/protocol"
)

func TestServerControlTLSUsesGlobalCertificate(t *testing.T) {
	server := NewServer(
		Options{
			Repository: stubRepository{},
			Timeouts:   testTimeouts(standardTimeouts()),
		},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		"test-server",
	)
	if err := server.ConfigureControlTLS([]tlscerts.Entry{
		{Certificate: newControlTestCertificate(t), Healthy: true},
	}); err != nil {
		t.Fatalf("configure control tls: %v", err)
	}

	clientRaw, serverRaw := net.Pipe()
	serverConn := &connWithRemoteAddr{
		Conn:   serverRaw,
		remote: &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 20001},
	}
	defer clientRaw.Close()

	done := make(chan struct{})
	server.registerConn(serverConn)
	server.connWG.Add(1)
	go func() {
		defer close(done)
		server.handleConnection(serverConn)
	}()

	tlsClient := tls.Client(clientRaw, &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: true,
	})
	if err := tlsClient.Handshake(); err != nil {
		t.Fatalf("client tls handshake: %v", err)
	}

	var clientID [16]byte
	copy(clientID[:], []byte("token-id-1234567"))
	performTransportHello(t, tlsClient, clientID)

	beginBody, err := protocol.MarshalAuthBegin(protocol.AuthBegin{
		ClientID: clientID,
	})
	if err != nil {
		t.Fatalf("marshal auth.begin: %v", err)
	}
	writeMessage(t, tlsClient, protocol.Frame{
		Type:      protocol.TypeAuthBegin,
		RequestID: 2,
		Body:      beginBody,
	})

	frame := readMessage(t, tlsClient)
	if frame.Type != protocol.TypeAuthChallenge {
		t.Fatalf("expected auth.challenge over tls, got %s", frame.Type.String())
	}

	_ = tlsClient.Close()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("server connection did not exit")
	}
}

func TestServerControlTLSRejectsPlaintextWhenEnabled(t *testing.T) {
	server := NewServer(
		Options{
			Repository: stubRepository{},
			Timeouts:   testTimeouts(standardTimeouts()),
		},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		"test-server",
	)
	if err := server.ConfigureControlTLS([]tlscerts.Entry{
		{Certificate: newControlTestCertificate(t), Healthy: true},
	}); err != nil {
		t.Fatalf("configure control tls: %v", err)
	}

	clientRaw, serverRaw := net.Pipe()
	serverConn := &connWithRemoteAddr{
		Conn:   serverRaw,
		remote: &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 20001},
	}
	defer clientRaw.Close()

	done := make(chan struct{})
	server.registerConn(serverConn)
	server.connWG.Add(1)
	go func() {
		defer close(done)
		server.handleConnection(serverConn)
	}()

	var clientID [16]byte
	copy(clientID[:], []byte("token-id-1234567"))
	performTransportHello(t, clientRaw, clientID)

	_ = clientRaw.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := clientRaw.Read(make([]byte, 1)); err == nil {
		t.Fatal("expected plaintext connection to be closed")
	}

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("server connection did not exit")
	}
}

func TestServerControlTLSSelectsCertificateBySNI(t *testing.T) {
	server := NewServer(
		Options{
			Repository: stubRepository{},
			Timeouts:   testTimeouts(standardTimeouts()),
		},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		"test-server",
	)
	first := newControlTestCertificateForNames(t, "first.example.com")
	second := newControlTestCertificateForNames(t, "second.example.com")
	if err := server.ConfigureControlTLS([]tlscerts.Entry{
		{Certificate: second, Healthy: true},
		{Certificate: first, Healthy: true},
	}); err != nil {
		t.Fatalf("configure control tls: %v", err)
	}

	clientRaw, serverRaw := net.Pipe()
	serverConn := &connWithRemoteAddr{
		Conn:   serverRaw,
		remote: &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 20001},
	}
	defer clientRaw.Close()

	done := make(chan struct{})
	server.registerConn(serverConn)
	server.connWG.Add(1)
	go func() {
		defer close(done)
		server.handleConnection(serverConn)
	}()

	var presented []string
	tlsClient := tls.Client(clientRaw, &tls.Config{
		MinVersion:         tls.VersionTLS12,
		ServerName:         "first.example.com",
		InsecureSkipVerify: true,
		VerifyConnection: func(state tls.ConnectionState) error {
			if len(state.PeerCertificates) > 0 {
				presented = state.PeerCertificates[0].DNSNames
			}
			return nil
		},
	})
	if err := tlsClient.Handshake(); err != nil {
		t.Fatalf("client tls handshake: %v", err)
	}
	if len(presented) != 1 || presented[0] != "first.example.com" {
		t.Fatalf("server presented the wrong certificate: %#v", presented)
	}

	_ = tlsClient.Close()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("server connection did not exit")
	}
}

func newControlTestCertificate(t *testing.T) tls.Certificate {
	t.Helper()
	return newControlTestCertificateForNames(t, "frps-control-test")
}

func newControlTestCertificateForNames(t *testing.T, dnsNames ...string) tls.Certificate {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate control tls key: %v", err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: dnsNames[0]},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		DNSNames:     dnsNames,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("create control tls certificate: %v", err)
	}
	return tls.Certificate{
		Certificate: [][]byte{der},
		PrivateKey:  key,
	}
}
