package auth

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"testing"
	"time"

	controldomainruntime "github.com/zightch/frp/frps/internal/control/domain/runtime"
	controlrepo "github.com/zightch/frp/frps/internal/control/repo"
	"github.com/zightch/frp/frps/pkg/protocol"
)

func TestChallengeTokenBindsConnectionClientAndExpiry(t *testing.T) {
	clock := &manualClock{now: time.Date(2026, 4, 28, 10, 0, 0, 0, time.UTC)}
	var clientID [16]byte
	copy(clientID[:], []byte("client-id-000001"))
	service := newTestChallengeService(t, clock, 5*time.Second)

	issued, err := service.Issue(clientID)
	if err != nil {
		t.Fatalf("issue challenge: %v", err)
	}
	if issued.Frame.ExpiresInMs != 5000 {
		t.Fatalf("unexpected ttl: %d", issued.Frame.ExpiresInMs)
	}

	salt, err := service.VerifyToken(issued.Frame.Token, issued.ConnectionID, clientID)
	if err != nil {
		t.Fatalf("verify token: %v", err)
	}
	if salt != issued.Frame.Salt {
		t.Fatalf("token salt mismatch: got %x want %x", salt, issued.Frame.Salt)
	}

	var otherConnection [8]byte
	if _, err := service.VerifyToken(issued.Frame.Token, otherConnection, clientID); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("expected connection mismatch rejection, got %v", err)
	}
	var otherClient [16]byte
	copy(otherClient[:], []byte("client-id-000002"))
	if _, err := service.VerifyToken(issued.Frame.Token, issued.ConnectionID, otherClient); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("expected client mismatch rejection, got %v", err)
	}

	tampered := append([]byte(nil), issued.Frame.Token...)
	tampered[20] ^= 0xff
	if _, err := service.VerifyToken(tampered, issued.ConnectionID, clientID); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("expected signature rejection, got %v", err)
	}

	clock.now = clock.now.Add(6 * time.Second)
	if _, err := service.VerifyToken(issued.Frame.Token, issued.ConnectionID, clientID); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("expected expiry rejection, got %v", err)
	}
}

func TestAuthenticateIssuesChallengeBeforeRepositoryLookup(t *testing.T) {
	clock := &manualClock{now: time.Date(2026, 4, 28, 10, 0, 0, 0, time.UTC)}
	var clientID [16]byte
	copy(clientID[:], []byte("client-id-000001"))
	var secretHash [32]byte
	copy(secretHash[:], []byte("0123456789abcdef0123456789abcdef"))

	repo := &countingRepository{group: controldomainruntime.GroupRuntime{
		ID:               7,
		Enabled:          true,
		ClientSecretHash: secretHash,
	}}
	writer := &recordingFrameWriter{onWrite: func(count int) {
		if repo.calls != 0 {
			t.Fatalf("repository must not be queried before the challenge is issued: calls=%d", repo.calls)
		}
	}}
	reader := &authExchangeReader{
		t:          t,
		clientID:   clientID,
		secretHash: secretHash,
		writer:     writer,
	}

	result, err := Authenticate(AuthenticateOptions{
		Conn:             noopConn{},
		ExpectedClientID: clientID,
		Reader:           reader,
		Writer:           writer,
		Repository:       repo,
		Challenges:       newTestChallengeService(t, clock, 5*time.Second),
		ReadTimeout:      time.Second,
	})
	if err != nil {
		t.Fatalf("authenticate: %v", err)
	}
	if result.Group.ID != 7 || result.FinishRequestID != 22 {
		t.Fatalf("unexpected result: %#v", result)
	}
	if repo.calls != 1 {
		t.Fatalf("expected exactly one repository lookup after proof, got %d", repo.calls)
	}
	if len(writer.frames) != 1 || writer.frames[0].Type != protocol.TypeAuthChallenge {
		t.Fatalf("unexpected written frames: %#v", writer.frames)
	}
}

func TestAuthenticateUnknownClientUsesUnifiedFailureAndDelay(t *testing.T) {
	clock := &manualClock{now: time.Date(2026, 4, 28, 10, 0, 0, 0, time.UTC)}
	var clientID [16]byte
	copy(clientID[:], []byte("client-id-000001"))

	writer := &recordingFrameWriter{}
	reader := &authExchangeReader{
		t:        t,
		clientID: clientID,
		writer:   writer,
	}
	var slept []time.Duration

	_, err := Authenticate(AuthenticateOptions{
		Conn:             noopConn{},
		ExpectedClientID: clientID,
		Reader:           reader,
		Writer:           writer,
		Repository:       &countingRepository{err: controlrepo.ErrGroupNotFound},
		Challenges:       newTestChallengeService(t, clock, 5*time.Second),
		ReadTimeout:      time.Second,
		FailureDelay:     func() time.Duration { return 3 * time.Second },
		Sleep:            func(delay time.Duration) { slept = append(slept, delay) },
	})
	if code := protocolErrorCode(t, err); code != protocol.ErrorCodeAuthFailed {
		t.Fatalf("unexpected error code: %d", code)
	}
	if len(slept) != 1 || slept[0] != 3*time.Second {
		t.Fatalf("expected one failure delay, got %#v", slept)
	}
	assertLastErrorFrame(t, writer, protocol.ErrorCodeAuthFailed)
}

func TestAuthenticateInvalidProofUsesUnifiedFailure(t *testing.T) {
	clock := &manualClock{now: time.Date(2026, 4, 28, 10, 0, 0, 0, time.UTC)}
	var clientID [16]byte
	copy(clientID[:], []byte("client-id-000001"))
	var secretHash [32]byte
	copy(secretHash[:], []byte("0123456789abcdef0123456789abcdef"))

	writer := &recordingFrameWriter{}
	reader := &authExchangeReader{
		t:             t,
		clientID:      clientID,
		secretHash:    secretHash,
		proofOverride: &[64]byte{1, 2, 3},
		writer:        writer,
	}
	var slept []time.Duration

	_, err := Authenticate(AuthenticateOptions{
		Conn:             noopConn{},
		ExpectedClientID: clientID,
		Reader:           reader,
		Writer:           writer,
		Repository: &countingRepository{group: controldomainruntime.GroupRuntime{
			ID:               7,
			Enabled:          true,
			ClientSecretHash: secretHash,
		}},
		Challenges:   newTestChallengeService(t, clock, 5*time.Second),
		ReadTimeout:  time.Second,
		FailureDelay: func() time.Duration { return time.Second },
		Sleep:        func(delay time.Duration) { slept = append(slept, delay) },
	})
	if code := protocolErrorCode(t, err); code != protocol.ErrorCodeAuthFailed {
		t.Fatalf("unexpected error code: %d", code)
	}
	if len(slept) != 1 || slept[0] != time.Second {
		t.Fatalf("expected one failure delay, got %#v", slept)
	}
	assertLastErrorFrame(t, writer, protocol.ErrorCodeAuthFailed)
}

func TestAuthenticateDisabledGroupAfterValidProofIsNotDelayed(t *testing.T) {
	clock := &manualClock{now: time.Date(2026, 4, 28, 10, 0, 0, 0, time.UTC)}
	var clientID [16]byte
	copy(clientID[:], []byte("client-id-000001"))
	var secretHash [32]byte
	copy(secretHash[:], []byte("0123456789abcdef0123456789abcdef"))

	writer := &recordingFrameWriter{}
	reader := &authExchangeReader{
		t:          t,
		clientID:   clientID,
		secretHash: secretHash,
		writer:     writer,
	}
	var slept []time.Duration

	_, err := Authenticate(AuthenticateOptions{
		Conn:             noopConn{},
		ExpectedClientID: clientID,
		Reader:           reader,
		Writer:           writer,
		Repository: &countingRepository{group: controldomainruntime.GroupRuntime{
			ID:               7,
			Enabled:          false,
			ClientSecretHash: secretHash,
		}},
		Challenges:   newTestChallengeService(t, clock, 5*time.Second),
		ReadTimeout:  time.Second,
		FailureDelay: func() time.Duration { return time.Second },
		Sleep:        func(delay time.Duration) { slept = append(slept, delay) },
	})
	if code := protocolErrorCode(t, err); code != protocol.ErrorCodeAuthGroupDisabled {
		t.Fatalf("unexpected error code: %d", code)
	}
	if len(slept) != 0 {
		t.Fatalf("disabled group must not be delayed: %#v", slept)
	}
}

func TestDecodeAuthBeginFrameRejectsClientMismatch(t *testing.T) {
	var expected [16]byte
	copy(expected[:], []byte("client-id-000001"))
	var actual [16]byte
	copy(actual[:], []byte("client-id-000002"))

	_, err := DecodeAuthBeginFrame(authBeginFrame(t, actual, 1), expected)
	if code := protocolErrorCode(t, err); code != protocol.ErrorCodeAuthInvalidClient {
		t.Fatalf("unexpected error code: got %d want %d", code, protocol.ErrorCodeAuthInvalidClient)
	}
}

func TestDecodeAuthFinishFrameRejectsStreamID(t *testing.T) {
	frame := authFinishFrame(t, []byte("token"), [64]byte{}, 1)
	frame.StreamID = 99

	_, err := DecodeAuthFinishFrame(frame)
	if code := protocolErrorCode(t, err); code != protocol.ErrorCodeProtocolBadBody {
		t.Fatalf("unexpected error code: got %d want %d", code, protocol.ErrorCodeProtocolBadBody)
	}
}

func newTestChallengeService(t *testing.T, clock *manualClock, ttl time.Duration) *ChallengeService {
	t.Helper()

	key, err := NewTokenKey(bytes.NewReader(bytes.Repeat([]byte{0x42}, 32)))
	if err != nil {
		t.Fatalf("new token key: %v", err)
	}
	return NewChallengeService(ChallengeServiceOptions{
		Clock:  clock,
		TTL:    ttl,
		Key:    key,
		Random: bytes.NewReader(bytes.Repeat([]byte{0x11}, 24)),
	})
}

type manualClock struct {
	now time.Time
}

func (c *manualClock) Now() time.Time {
	return c.now
}

type countingRepository struct {
	group controldomainruntime.GroupRuntime
	err   error
	calls int
}

func (r *countingRepository) LoadGroupRuntimeByClientID(context.Context, [16]byte) (controldomainruntime.GroupRuntime, error) {
	r.calls++
	return r.group, r.err
}

// authExchangeReader acts like a client: it reads the issued challenge from the writer and replies with a proof.
type authExchangeReader struct {
	t             *testing.T
	clientID      [16]byte
	secretHash    [32]byte
	proofOverride *[64]byte
	writer        *recordingFrameWriter
	step          int
}

func (r *authExchangeReader) ReadFrame(net.Conn) (protocol.Frame, error) {
	switch r.step {
	case 0:
		r.step++
		return authBeginFrame(r.t, r.clientID, 11), nil
	case 1:
		r.step++
		if len(r.writer.frames) != 1 {
			return protocol.Frame{}, fmt.Errorf("expected one auth.challenge frame, got %d", len(r.writer.frames))
		}
		challenge, err := protocol.UnmarshalAuthChallenge(r.writer.frames[0].Body)
		if err != nil {
			return protocol.Frame{}, err
		}
		proof := protocol.ComputeAuthProof(r.secretHash, challenge.Salt)
		if r.proofOverride != nil {
			proof = *r.proofOverride
		}
		return authFinishFrame(r.t, challenge.Token, proof, 22), nil
	default:
		return protocol.Frame{}, fmt.Errorf("frame reader exhausted")
	}
}

type recordingFrameWriter struct {
	frames  []protocol.Frame
	onWrite func(count int)
}

func (w *recordingFrameWriter) WriteFrame(frame protocol.Frame) error {
	w.frames = append(w.frames, frame)
	if w.onWrite != nil {
		w.onWrite(len(w.frames))
	}
	return nil
}

func assertLastErrorFrame(t *testing.T, writer *recordingFrameWriter, wantCode uint16) {
	t.Helper()

	if len(writer.frames) < 2 {
		t.Fatalf("expected challenge and error frames, got %#v", writer.frames)
	}
	frame := writer.frames[len(writer.frames)-1]
	if frame.Type != protocol.TypeError {
		t.Fatalf("expected error frame, got %s", frame.Type.String())
	}
	body, err := protocol.UnmarshalErrorBody(frame.Body)
	if err != nil {
		t.Fatalf("unmarshal error body: %v", err)
	}
	if body.ErrorCode != wantCode {
		t.Fatalf("unexpected error code: got %d want %d", body.ErrorCode, wantCode)
	}
}

func protocolErrorCode(t *testing.T, err error) uint16 {
	t.Helper()

	var protocolErr *protocol.ProtocolError
	if !errors.As(err, &protocolErr) {
		t.Fatalf("expected protocol error, got %T %[1]v", err)
	}
	return protocolErr.Code
}

func authBeginFrame(t *testing.T, clientID [16]byte, requestID uint32) protocol.Frame {
	t.Helper()

	body, err := protocol.MarshalAuthBegin(protocol.AuthBegin{
		ClientID:      clientID,
		ClientVersion: "test-client",
		Hostname:      "node-1",
		OS:            protocol.OSLinux,
		Arch:          protocol.ArchAMD64,
	})
	if err != nil {
		t.Fatalf("marshal auth.begin: %v", err)
	}
	return protocol.Frame{
		Type:      protocol.TypeAuthBegin,
		RequestID: requestID,
		Body:      body,
	}
}

func authFinishFrame(t *testing.T, token []byte, proof [64]byte, requestID uint32) protocol.Frame {
	t.Helper()

	body, err := protocol.MarshalAuthFinish(protocol.AuthFinish{
		Token: token,
		Proof: proof,
	})
	if err != nil {
		t.Fatalf("marshal auth.finish: %v", err)
	}
	return protocol.Frame{
		Type:      protocol.TypeAuthFinish,
		RequestID: requestID,
		Body:      body,
	}
}

type noopConn struct{}

func (noopConn) Read([]byte) (int, error)         { return 0, nil }
func (noopConn) Write([]byte) (int, error)        { return 0, nil }
func (noopConn) Close() error                     { return nil }
func (noopConn) LocalAddr() net.Addr              { return noopAddr("local") }
func (noopConn) RemoteAddr() net.Addr             { return noopAddr("remote") }
func (noopConn) SetDeadline(time.Time) error      { return nil }
func (noopConn) SetReadDeadline(time.Time) error  { return nil }
func (noopConn) SetWriteDeadline(time.Time) error { return nil }

type noopAddr string

func (a noopAddr) Network() string { return string(a) }
func (a noopAddr) String() string  { return string(a) }
