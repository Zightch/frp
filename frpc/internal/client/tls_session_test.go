package client

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"io"
	"log/slog"
	"math/big"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/zightch/frp/frps/pkg/protocol"
)

func TestClientRunSessionUsesTLSBeforeHello(t *testing.T) {
	credentials := testCredentials(t)

	certPEM, pair := newTLSServerCertificate(t)
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(certPEM) {
		t.Fatal("append tls test certificate to root pool")
	}

	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()

	client := New(testConfig(), slog.New(slog.NewTextHandler(io.Discard, nil)), "test-client")
	client.config.TLS = true
	client.buildTLSConfig = func(host string) (*tls.Config, error) {
		return &tls.Config{
			MinVersion: tls.VersionTLS12,
			RootCAs:    roots,
			ServerName: host,
		}, nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	serverDone := make(chan struct{})
	go func() {
		defer close(serverDone)
		defer serverConn.Close()

		tlsServer := tls.Server(serverConn, &tls.Config{
			MinVersion:   tls.VersionTLS12,
			Certificates: []tls.Certificate{pair},
		})
		if err := tlsServer.Handshake(); err != nil {
			t.Errorf("server tls handshake: %v", err)
			return
		}

		performPlainTransportHello(t, tlsServer, credentials.ClientID)

		frame := readFrame(t, tlsServer)
		if frame.Type != protocol.TypeAuthBegin {
			t.Errorf("expected auth.begin, got %s", frame.Type.String())
			return
		}
		frame = serveAuthChallenge(t, tlsServer, frame, credentials)

		helloBody, err := protocol.MarshalServerHello(protocol.ServerHello{
			HeartbeatIntervalMs: 50,
			SessionID:           11,
			ServerVersion:       "test-server",
		})
		if err != nil {
			t.Errorf("marshal server.hello: %v", err)
			return
		}
		writeFrame(t, tlsServer, protocol.Frame{
			Type:      protocol.TypeServerHello,
			RequestID: frame.RequestID,
			Body:      helloBody,
		})

		configPushBody, err := protocol.MarshalConfigPush(protocol.ConfigPush{
			ConfigVersion: 99,
			GeneratedAtMs: 1234,
		})
		if err != nil {
			t.Errorf("marshal config.push: %v", err)
			return
		}
		writeFrame(t, tlsServer, protocol.Frame{
			Type:      protocol.TypeConfigPush,
			RequestID: 2147483648,
			Body:      configPushBody,
		})

		frame = readFrame(t, tlsServer)
		if frame.Type != protocol.TypeConfigAck {
			t.Errorf("expected config.ack, got %s", frame.Type.String())
			return
		}

		frame = readFrame(t, tlsServer)
		if frame.Type != protocol.TypeHeartbeatPing {
			t.Errorf("expected heartbeat.ping, got %s", frame.Type.String())
			return
		}
		ping, err := protocol.UnmarshalHeartbeatPing(frame.Body)
		if err != nil {
			t.Errorf("unmarshal heartbeat.ping: %v", err)
			return
		}

		pongBody, err := protocol.MarshalHeartbeatPong(protocol.HeartbeatPong{
			ClientUnixMs: ping.ClientUnixMs,
			ServerUnixMs: uint64(time.Now().UTC().UnixMilli()),
		})
		if err != nil {
			t.Errorf("marshal heartbeat.pong: %v", err)
			return
		}
		writeFrame(t, tlsServer, protocol.Frame{
			Type:      protocol.TypeHeartbeatPong,
			RequestID: frame.RequestID,
			Body:      pongBody,
		})

		cancel()
		<-ctx.Done()
	}()

	if err := client.runSession(ctx, clientConn, credentials); err != nil {
		t.Fatalf("run session: %v", err)
	}

	select {
	case <-serverDone:
	case <-time.After(2 * time.Second):
		t.Fatal("mock tls server did not exit")
	}
}

func TestClientTLSHandshakePreservesCertificateError(t *testing.T) {
	credentials := testCredentials(t)
	_, pair := newTLSServerCertificate(t)
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()

	client := New(testConfig(), slog.New(slog.NewTextHandler(io.Discard, nil)), "test-client")
	client.config.TLS = true
	client.buildTLSConfig = func(host string) (*tls.Config, error) {
		return &tls.Config{
			MinVersion: tls.VersionTLS12,
			ServerName: host,
		}, nil
	}

	serverDone := make(chan struct{})
	go func() {
		defer close(serverDone)
		defer serverConn.Close()

		tlsServer := tls.Server(serverConn, &tls.Config{
			MinVersion:   tls.VersionTLS12,
			Certificates: []tls.Certificate{pair},
		})
		if err := tlsServer.Handshake(); err == nil {
			t.Error("expected tls server handshake to fail after client certificate rejection")
		}
	}()

	err := client.runSession(context.Background(), clientConn, credentials)
	var remote *remoteError
	if errors.As(err, &remote) {
		t.Fatalf("certificate failure was misclassified as remote error: %v", err)
	}
	if err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Fatalf("expected certificate error, got %T %[1]v", err, err)
	}

	select {
	case <-serverDone:
	case <-time.After(2 * time.Second):
		t.Fatal("mock tls server did not exit")
	}
}

func newTLSServerCertificate(t *testing.T) ([]byte, tls.Certificate) {
	t.Helper()

	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate tls test key: %v", err)
	}

	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject: pkix.Name{
			CommonName: "127.0.0.1",
		},
		NotBefore:             time.Now().Add(-time.Minute),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
	}

	der, err := x509.CreateCertificate(rand.Reader, template, template, &privateKey.PublicKey, privateKey)
	if err != nil {
		t.Fatalf("create tls test certificate: %v", err)
	}

	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(privateKey)})
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatalf("build tls test key pair: %v", err)
	}
	return certPEM, pair
}
