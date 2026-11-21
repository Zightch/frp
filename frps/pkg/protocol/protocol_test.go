package protocol

import (
	"errors"
	"net"
	"strings"
	"testing"
)

func TestComputeAuthProofStable(t *testing.T) {
	var secretHash [32]byte
	for i := range secretHash {
		secretHash[i] = byte(i)
	}

	var salt [16]byte
	copy(salt[:], []byte("nonce-1234567890"))

	got := ComputeAuthProof(secretHash, salt)
	want := [64]byte{
		0xf9, 0x86, 0x86, 0x99, 0x76, 0x03, 0xd8, 0x3f,
		0x08, 0x41, 0xfb, 0xe8, 0x6e, 0xfb, 0xc3, 0x7e,
		0xf5, 0xe3, 0x94, 0x4a, 0xf9, 0xcb, 0x3b, 0x7a,
		0x0a, 0x3f, 0x47, 0x22, 0xb1, 0x33, 0x6d, 0x14,
		0xbe, 0x80, 0xed, 0x65, 0xdc, 0x04, 0x37, 0x7e,
		0xaf, 0x19, 0xc0, 0x19, 0x74, 0x09, 0x69, 0x8c,
		0xbc, 0x07, 0xfd, 0xdf, 0xa8, 0x73, 0x59, 0x15,
		0x3a, 0xf1, 0xe1, 0x4c, 0x34, 0x5f, 0xdd, 0x60,
	}
	if got != want {
		t.Fatalf("unexpected auth proof: %x", got)
	}
}

func TestFrameRoundTrip(t *testing.T) {
	original := Frame{
		Type:      TypeHeartbeatPing,
		RequestID: 42,
		Body:      []byte{1, 2, 3},
	}

	wire, err := original.MarshalBinary()
	if err != nil {
		t.Fatalf("marshal frame: %v", err)
	}

	got, err := ParseFrame(wire)
	if err != nil {
		t.Fatalf("parse frame: %v", err)
	}

	if got.Version != Version {
		t.Fatalf("unexpected version: %d", got.Version)
	}
	if got.Type != original.Type {
		t.Fatalf("unexpected type: %v", got.Type)
	}
	if got.RequestID != original.RequestID {
		t.Fatalf("unexpected request id: %d", got.RequestID)
	}
	if string(got.Body) != string(original.Body) {
		t.Fatalf("unexpected body: %v", got.Body)
	}
}

func TestParseFrameRejectsInvalidFlags(t *testing.T) {
	wire, err := Frame{
		Type:  TypeAuthBegin,
		Flags: 1,
	}.MarshalBinary()
	if err == nil {
		t.Fatal("expected marshal to reject invalid flags")
	}

	protocolErr := AsProtocolError(err)
	if protocolErr == nil || protocolErr.Code != ErrorCodeProtocolInvalidFlags {
		t.Fatalf("unexpected error: %v", err)
	}

	wire = []byte{
		Version, byte(TypeAuthBegin), 0, 1,
		0, 0, 0, 1,
		0, 0, 0, 0,
	}
	_, err = ParseFrame(wire)
	protocolErr = AsProtocolError(err)
	if protocolErr == nil || protocolErr.Code != ErrorCodeProtocolInvalidFlags {
		t.Fatalf("expected invalid flags error, got %v", err)
	}
}

func TestParseFrameRejectsUnsupportedVersion(t *testing.T) {
	wire := []byte{
		Version - 1, byte(TypeAuthBegin), 0, 0,
		0, 0, 0, 1,
		0, 0, 0, 0,
	}
	_, err := ParseFrame(wire)
	protocolErr := AsProtocolError(err)
	if protocolErr == nil || protocolErr.Code != ErrorCodeProtocolInvalidVersion {
		t.Fatalf("expected invalid version error, got %v", err)
	}
}

func TestAuthBeginRoundTrip(t *testing.T) {
	var clientID [16]byte
	copy(clientID[:], []byte("1234567890abcdef"))

	body, err := MarshalAuthBegin(AuthBegin{
		ClientID:       clientID,
		ClientVersion:  "dev",
		Hostname:       "node-1",
		OS:             OSLinux,
		Arch:           ArchAMD64,
		CapabilityBits: 7,
	})
	if err != nil {
		t.Fatalf("marshal auth begin: %v", err)
	}

	got, err := UnmarshalAuthBegin(body)
	if err != nil {
		t.Fatalf("unmarshal auth begin: %v", err)
	}
	if got.ClientID != clientID {
		t.Fatalf("unexpected client id: %x", got.ClientID)
	}
	if got.ClientVersion != "dev" || got.Hostname != "node-1" {
		t.Fatalf("unexpected client fields: %#v", got)
	}
	if got.OS != OSLinux || got.Arch != ArchAMD64 || got.CapabilityBits != 7 {
		t.Fatalf("unexpected runtime fields: %#v", got)
	}
}

func TestServerHelloRoundTrip(t *testing.T) {
	var workSecret [32]byte
	for i := range workSecret {
		workSecret[i] = byte(i + 1)
	}

	body, err := MarshalServerHello(ServerHello{
		HeartbeatIntervalMs: 15000,
		SessionID:           77,
		CapabilityBits:      9,
		ServerVersion:       "dev",
		TCPWorkPoolSize:     8,
		TCPWorkSecret:       workSecret,
	})
	if err != nil {
		t.Fatalf("marshal server hello: %v", err)
	}

	got, err := UnmarshalServerHello(body)
	if err != nil {
		t.Fatalf("unmarshal server hello: %v", err)
	}
	if got.HeartbeatIntervalMs != 15000 || got.SessionID != 77 || got.CapabilityBits != 9 || got.ServerVersion != "dev" {
		t.Fatalf("unexpected server hello metadata: %#v", got)
	}
	if got.TCPWorkPoolSize != 8 || got.TCPWorkSecret != workSecret {
		t.Fatalf("unexpected tcp work config: %#v", got)
	}
}

func TestTCPWorkMessagesRoundTrip(t *testing.T) {
	helloBody, err := MarshalTCPWorkHello(TCPWorkHello{
		SessionID: 11,
	})
	if err != nil {
		t.Fatalf("marshal tcp.work.hello: %v", err)
	}
	hello, err := UnmarshalTCPWorkHello(helloBody)
	if err != nil {
		t.Fatalf("unmarshal tcp.work.hello: %v", err)
	}
	if hello.SessionID != 11 {
		t.Fatalf("unexpected tcp.work.hello: %#v", hello)
	}

	var workSecret [32]byte
	for i := range workSecret {
		workSecret[i] = byte(0xa0 + i)
	}
	registerBody, err := MarshalTCPWorkRegister(TCPWorkRegister{WorkSecret: workSecret})
	if err != nil {
		t.Fatalf("marshal tcp.work.register: %v", err)
	}
	register, err := UnmarshalTCPWorkRegister(registerBody)
	if err != nil {
		t.Fatalf("unmarshal tcp.work.register: %v", err)
	}
	if register.WorkSecret != workSecret {
		t.Fatalf("unexpected tcp.work.register: %#v", register)
	}

	readyBody, err := MarshalTCPWorkReady(TCPWorkReady{})
	if err != nil {
		t.Fatalf("marshal tcp.work.ready: %v", err)
	}
	if _, err := UnmarshalTCPWorkReady(readyBody); err != nil {
		t.Fatalf("unmarshal tcp.work.ready: %v", err)
	}
}

func TestConfigPushRoundTrip(t *testing.T) {
	host, err := ParseHost("127.0.0.1")
	if err != nil {
		t.Fatalf("parse host: %v", err)
	}

	body, err := MarshalConfigPush(ConfigPush{
		ConfigVersion: 12,
		GeneratedAtMs: 34,
		Tunnels: []TunnelEntry{
			{
				TunnelName:  "backend-api",
				TunnelID:    1,
				Protocol:    ProtocolTCP,
				TunnelFlags: TunnelFlagEnabled,
				RemoteStart: 20000,
				RemoteEnd:   20000,
				LocalHost:   host,
				LocalStart:  22,
				LocalEnd:    22,
				Revision:    5678,
				RatePolicy: TunnelRatePolicy{
					PolicyID:    77,
					Mode:        RatePolicyModeShared,
					DownlinkBPS: 10_000_000,
					UplinkBPS:   5_000_000,
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("marshal config push: %v", err)
	}

	got, err := UnmarshalConfigPush(body)
	if err != nil {
		t.Fatalf("unmarshal config push: %v", err)
	}
	if got.ConfigVersion != 12 || got.GeneratedAtMs != 34 {
		t.Fatalf("unexpected config metadata: %#v", got)
	}
	if len(got.Tunnels) != 1 {
		t.Fatalf("unexpected tunnel count: %d", len(got.Tunnels))
	}
	tunnel := got.Tunnels[0]
	if tunnel.LocalHost.String() != "127.0.0.1" {
		t.Fatalf("unexpected local host: %s", tunnel.LocalHost.String())
	}
	if tunnel.TunnelName != "backend-api" {
		t.Fatalf("unexpected tunnel name: %q", tunnel.TunnelName)
	}
	if tunnel.Revision != 5678 || tunnel.RemoteStart != 20000 || tunnel.LocalStart != 22 {
		t.Fatalf("unexpected tunnel metadata: %#v", tunnel)
	}
	if tunnel.RatePolicy != (TunnelRatePolicy{}) {
		t.Fatalf("expected config.push wire tunnel to omit rate policy fields, got %#v", tunnel.RatePolicy)
	}
}

func TestStreamMessagesRoundTrip(t *testing.T) {
	openBody, err := MarshalStreamOpen(StreamOpen{
		TunnelID:   7,
		RemotePort: 20000,
		ClientAddr: SockAddr{
			IP:   net.ParseIP("203.0.113.10").To4(),
			Port: 54321,
		},
		OpenedAtMs: 1234,
	})
	if err != nil {
		t.Fatalf("marshal stream.open: %v", err)
	}

	open, err := UnmarshalStreamOpen(openBody)
	if err != nil {
		t.Fatalf("unmarshal stream.open: %v", err)
	}
	if open.TunnelID != 7 || open.RemotePort != 20000 || open.ClientAddr.Port != 54321 || open.OpenedAtMs != 1234 {
		t.Fatalf("unexpected stream.open: %#v", open)
	}
	if open.ClientAddr.IP.String() != "203.0.113.10" {
		t.Fatalf("unexpected client ip: %s", open.ClientAddr.IP.String())
	}

	openedBody, err := MarshalStreamOpened(StreamOpened{
		Status:    StatusError,
		ErrorCode: ErrorCodeStreamLocalDialFailed,
		Message:   "dial failed",
	})
	if err != nil {
		t.Fatalf("marshal stream.opened: %v", err)
	}

	opened, err := UnmarshalStreamOpened(openedBody)
	if err != nil {
		t.Fatalf("unmarshal stream.opened: %v", err)
	}
	if opened.Status != StatusError || opened.ErrorCode != ErrorCodeStreamLocalDialFailed || opened.Message != "dial failed" {
		t.Fatalf("unexpected stream.opened: %#v", opened)
	}
}

func TestUDPMessagesRoundTrip(t *testing.T) {
	openBody, err := MarshalUDPOpen(UDPOpen{
		TunnelID:   8,
		RemotePort: 21000,
		ClientAddr: SockAddr{
			IP:   net.ParseIP("2001:db8::10"),
			Port: 45678,
		},
		IdleTimeoutMs: 30000,
	})
	if err != nil {
		t.Fatalf("marshal udp.open: %v", err)
	}

	open, err := UnmarshalUDPOpen(openBody)
	if err != nil {
		t.Fatalf("unmarshal udp.open: %v", err)
	}
	if open.TunnelID != 8 || open.RemotePort != 21000 || open.ClientAddr.Port != 45678 || open.IdleTimeoutMs != 30000 {
		t.Fatalf("unexpected udp.open: %#v", open)
	}
	if open.ClientAddr.IP.String() != "2001:db8::10" {
		t.Fatalf("unexpected client ip: %s", open.ClientAddr.IP.String())
	}

	closeBody, err := MarshalUDPClose(UDPClose{
		ReasonCode: CloseReasonIdleTimeout,
		Initiator:  InitiatorFRPS,
		Message:    "idle timeout",
	})
	if err != nil {
		t.Fatalf("marshal udp.close: %v", err)
	}

	closeMessage, err := UnmarshalUDPClose(closeBody)
	if err != nil {
		t.Fatalf("unmarshal udp.close: %v", err)
	}
	if closeMessage.ReasonCode != CloseReasonIdleTimeout || closeMessage.Initiator != InitiatorFRPS || closeMessage.Message != "idle timeout" {
		t.Fatalf("unexpected udp.close: %#v", closeMessage)
	}
}

func TestErrorBodyRejectsInvalidBool(t *testing.T) {
	body := []byte{0x04, 0x4d, 0x02, 0x00, 0x00}
	_, err := UnmarshalErrorBody(body)
	if err == nil {
		t.Fatal("expected invalid bool error")
	}
	var protocolErr *ProtocolError
	if !errors.As(err, &protocolErr) || protocolErr.Code != ErrorCodeProtocolBadBody {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestStreamDataFrameRoundTrip(t *testing.T) {
	original := Frame{
		Type:     TypeStreamData,
		StreamID: 7,
		Body:     []byte("payload"),
	}
	wire, err := original.MarshalBinary()
	if err != nil {
		t.Fatalf("marshal frame: %v", err)
	}
	got, err := ParseFrame(wire)
	if err != nil {
		t.Fatalf("parse frame: %v", err)
	}
	if got.Type != TypeStreamData || got.StreamID != 7 || string(got.Body) != "payload" {
		t.Fatalf("unexpected frame: %#v", got)
	}
}

func TestStreamCloseFlags(t *testing.T) {
	body, err := MarshalStreamClose(StreamClose{Reason: CloseReasonEOF})
	if err != nil {
		t.Fatalf("marshal close: %v", err)
	}
	wire, err := Frame{
		Type:     TypeStreamClose,
		Flags:    StreamCloseFlagHalf,
		StreamID: 3,
		Body:     body,
	}.MarshalBinary()
	if err != nil {
		t.Fatalf("marshal frame: %v", err)
	}
	got, err := ParseFrame(wire)
	if err != nil {
		t.Fatalf("parse frame: %v", err)
	}
	if got.Flags != StreamCloseFlagHalf {
		t.Fatalf("unexpected flags: %d", got.Flags)
	}
	closeMessage, err := UnmarshalStreamClose(got.Body)
	if err != nil {
		t.Fatalf("unmarshal close: %v", err)
	}
	if closeMessage.Reason != CloseReasonEOF {
		t.Fatalf("unexpected reason: %d", closeMessage.Reason)
	}

	if _, err := (Frame{Type: TypeStreamClose, Flags: 1 << 1}).MarshalBinary(); err == nil {
		t.Fatal("expected unsupported flags error")
	}
	if _, err := ParseFrame([]byte{
		Version, byte(TypeStreamClose), 0, 2,
		0, 0, 0, 0,
		0, 0, 0, 1,
	}); err == nil {
		t.Fatal("expected unsupported flags error")
	}
}

func TestStreamCloseResultDistinguishesHalfCloseAndAbort(t *testing.T) {
	body, err := MarshalStreamClose(StreamClose{Reason: CloseReasonEOF})
	if err != nil {
		t.Fatalf("marshal close: %v", err)
	}

	if err := StreamCloseResult(Frame{Flags: StreamCloseFlagHalf, Body: body}); err != nil {
		t.Fatalf("half close should be accepted, got %v", err)
	}

	err = StreamCloseResult(Frame{Body: body})
	if err == nil {
		t.Fatal("expected abort error without half flag")
	}
	if !strings.Contains(err.Error(), "stream aborted") {
		t.Fatalf("unexpected abort error: %v", err)
	}

	if err := StreamCloseResult(Frame{Flags: StreamCloseFlagHalf, Body: []byte{1}}); err == nil {
		t.Fatal("expected decode error for truncated close body")
	}
}

func TestParseFrameInPlaceAliasesBody(t *testing.T) {
	wire, err := Frame{
		Type: TypeStreamData,
		Body: []byte("alias"),
	}.MarshalBinary()
	if err != nil {
		t.Fatalf("marshal frame: %v", err)
	}
	frame, err := ParseFrameInPlace(wire)
	if err != nil {
		t.Fatalf("parse frame: %v", err)
	}
	if len(frame.Body) != 5 || &frame.Body[0] != &wire[HeaderLen] {
		t.Fatalf("body does not alias the source buffer")
	}
}

func TestFrameBodyLimit(t *testing.T) {
	if _, err := (Frame{Type: TypeStreamData, Body: make([]byte, MaxDataBodyLen+1)}).MarshalBinary(); err == nil {
		t.Fatal("expected marshal body limit error")
	}
	wire := make([]byte, HeaderLen+MaxDataBodyLen+1)
	wire[0] = Version
	wire[1] = byte(TypeStreamData)
	if _, err := ParseFrameInPlace(wire); err == nil {
		t.Fatal("expected parse body limit error")
	}
}

func TestConfigPushRejectsOversizeBody(t *testing.T) {
	tunnels := make([]TunnelEntry, 1000)
	for i := range tunnels {
		tunnels[i] = TunnelEntry{
			TunnelName:  strings.Repeat("a", 60),
			TunnelID:    uint32(i + 1),
			Protocol:    ProtocolTCP,
			RemoteStart: 20000,
			RemoteEnd:   20000,
			LocalHost:   Host{Type: HostTypeIPv4, IP: net.IPv4(127, 0, 0, 1)},
			LocalStart:  8080,
			LocalEnd:    8080,
		}
	}
	_, err := MarshalConfigPush(ConfigPush{Tunnels: tunnels})
	protocolErr := AsProtocolError(err)
	if protocolErr == nil || protocolErr.Code != ErrorCodeConfigApplyFailed {
		t.Fatalf("expected config apply failure, got %v", err)
	}
}

func TestStreamFlowControlFrames(t *testing.T) {
	for _, tc := range []struct {
		frameType Type
		name      string
	}{
		{TypeStreamPause, "stream.pause"},
		{TypeStreamResume, "stream.resume"},
	} {
		if !tc.frameType.Known() {
			t.Fatalf("%s should be a known type", tc.name)
		}
		if got := tc.frameType.String(); got != tc.name {
			t.Fatalf("unexpected type name: %q", got)
		}

		wire, err := Frame{Type: tc.frameType, StreamID: 7}.MarshalBinary()
		if err != nil {
			t.Fatalf("marshal %s: %v", tc.name, err)
		}
		frame, err := ParseFrame(wire)
		if err != nil {
			t.Fatalf("parse %s: %v", tc.name, err)
		}
		if frame.StreamID != 7 || len(frame.Body) != 0 {
			t.Fatalf("unexpected %s frame: %#v", tc.name, frame)
		}
		if _, err := (Frame{Type: tc.frameType, Flags: 1, StreamID: 7}).MarshalBinary(); err == nil {
			t.Fatalf("%s should reject non-zero flags", tc.name)
		}
	}
}

func TestFlowControlWatermarksAreConsistent(t *testing.T) {
	if FlowLowWatermark <= 0 || FlowHighWatermark <= FlowLowWatermark {
		t.Fatalf("unexpected watermarks: low=%d high=%d", FlowLowWatermark, FlowHighWatermark)
	}
	if FlowHighWatermark < MaxDataBodyLen {
		t.Fatalf("high watermark %d should hold at least one full frame", FlowHighWatermark)
	}
}
