package client

import (
	"bytes"
	"crypto/sha256"
	"net"
	"testing"
	"time"

	appconfig "github.com/zightch/frp/frpc/internal/config"
	"github.com/zightch/frp/frps/pkg/protocol"
)

const testChallengeSaltValue = "nonce-1234567890"

func testAuthChallenge() protocol.AuthChallenge {
	challenge := protocol.AuthChallenge{
		ExpiresInMs: 5000,
		Token:       []byte("test-challenge-token"),
	}
	copy(challenge.Salt[:], testChallengeSaltValue)
	return challenge
}

// serveAuthChallenge answers auth.begin with a challenge and verifies the client's proof.
// It returns the client's auth.finish frame so callers can reuse its request id.
func serveAuthChallenge(t *testing.T, conn net.Conn, beginFrame protocol.Frame, credentials appconfig.Credentials) protocol.Frame {
	t.Helper()

	challenge := testAuthChallenge()
	challengeBody, err := protocol.MarshalAuthChallenge(challenge)
	if err != nil {
		t.Fatalf("marshal auth.challenge: %v", err)
	}
	writeFrame(t, conn, protocol.Frame{
		Type:      protocol.TypeAuthChallenge,
		RequestID: beginFrame.RequestID,
		Body:      challengeBody,
	})

	finishFrame := readFrame(t, conn)
	if finishFrame.Type != protocol.TypeAuthFinish {
		t.Fatalf("expected auth.finish, got %s", finishFrame.Type.String())
	}
	finish, err := protocol.UnmarshalAuthFinish(finishFrame.Body)
	if err != nil {
		t.Fatalf("unmarshal auth.finish: %v", err)
	}
	if !bytes.Equal(finish.Token, challenge.Token) {
		t.Fatal("unexpected auth challenge token")
	}
	secretHash := sha256.Sum256(credentials.ClientSecret[:])
	if finish.Proof != protocol.ComputeAuthProof(secretHash, challenge.Salt) {
		t.Fatal("unexpected auth proof")
	}
	return finishFrame
}

func TestLoginReadTimeoutCoversServerFailureDelay(t *testing.T) {
	// The server allows at most 10s of auth failure delay; the login read must wait longer.
	if loginReadTimeout <= 10*time.Second {
		t.Fatalf("login read timeout %s does not cover the maximum auth failure delay", loginReadTimeout)
	}
}

