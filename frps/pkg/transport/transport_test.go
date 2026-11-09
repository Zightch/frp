package transport

import (
	"bytes"
	"encoding/binary"
	"errors"
	"net"
	"testing"
	"time"
)

func TestFrameRoundTrip(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()

	frame := []byte{
		1, 2, 0, 0,
		0, 0, 0, 1,
		0, 0, 0, 0,
		'b', 'o', 'd', 'y',
	}

	errCh := make(chan error, 1)
	go func() {
		errCh <- WriteFrame(client, frame, time.Second)
	}()

	got, err := ReadFrame(server, time.Second)
	if err != nil {
		t.Fatalf("read frame: %v", err)
	}
	if err := <-errCh; err != nil {
		t.Fatalf("write frame: %v", err)
	}

	if !bytes.Equal(got, frame) {
		t.Fatalf("unexpected frame: got %v want %v", got, frame)
	}
}

func TestLengthFieldEncodesPayloadMinusOne(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()

	errCh := make(chan error, 1)
	go func() {
		var prefix [LengthPrefixSize]byte
		binary.LittleEndian.PutUint32(prefix[:], 0)
		_, err := client.Write(append(prefix[:], 'x'))
		errCh <- err
	}()

	got, err := ReadFrame(server, time.Second)
	if err != nil {
		t.Fatalf("read frame: %v", err)
	}
	if err := <-errCh; err != nil {
		t.Fatalf("write frame: %v", err)
	}
	if !bytes.Equal(got, []byte{'x'}) {
		t.Fatalf("unexpected payload: %v", got)
	}
}

func TestReadFrameRejectsPayloadAboveMax(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()

	errCh := make(chan error, 1)
	go func() {
		var prefix [LengthPrefixSize]byte
		binary.LittleEndian.PutUint32(prefix[:], MaxFramePayload)
		_, err := client.Write(prefix[:])
		errCh <- err
	}()

	_, err := ReadFrame(server, time.Second)
	if !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("expected ErrFrameTooLarge, got %v", err)
	}
	if err := <-errCh; err != nil {
		t.Fatalf("write length prefix: %v", err)
	}
}

func TestReadFrameRejectsFourGiBField(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()

	errCh := make(chan error, 1)
	go func() {
		var prefix [LengthPrefixSize]byte
		binary.LittleEndian.PutUint32(prefix[:], ^uint32(0))
		_, err := client.Write(prefix[:])
		errCh <- err
	}()

	_, err := ReadFrame(server, time.Second)
	if !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("expected ErrFrameTooLarge, got %v", err)
	}
	if err := <-errCh; err != nil {
		t.Fatalf("write length prefix: %v", err)
	}
}

func TestReadFrameAcceptsMaxPayload(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()

	frame := bytes.Repeat([]byte{'m'}, MaxFramePayload)
	errCh := make(chan error, 1)
	go func() {
		errCh <- WriteFrame(client, frame, time.Second)
	}()

	got, err := ReadFrame(server, time.Second)
	if err != nil {
		t.Fatalf("read frame: %v", err)
	}
	if err := <-errCh; err != nil {
		t.Fatalf("write frame: %v", err)
	}
	if !bytes.Equal(got, frame) {
		t.Fatalf("unexpected frame length: %d", len(got))
	}
}

func TestWriteFrameRejectsEmptyPayload(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()

	err := WriteFrame(client, nil, time.Second)
	if !errors.Is(err, ErrEmptyFrame) {
		t.Fatalf("expected ErrEmptyFrame, got %v", err)
	}
}

func TestWriteFrameRejectsPayloadAboveMax(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()

	err := WriteFrame(client, make([]byte, MaxFramePayload+1), time.Second)
	if !errors.Is(err, ErrFrameTooLarge) {
		t.Fatalf("expected ErrFrameTooLarge, got %v", err)
	}
}

func TestReadFrameIntoReusesBuffer(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()

	first := []byte("first-frame")
	second := []byte("second-frame")

	errCh := make(chan error, 1)
	go func() {
		if err := WriteFrame(client, first, time.Second); err != nil {
			errCh <- err
			return
		}
		errCh <- WriteFrame(client, second, time.Second)
	}()

	buffer := make([]byte, MaxFramePayload)
	gotFirst, err := ReadFrameInto(server, time.Second, buffer)
	if err != nil {
		t.Fatalf("read first frame: %v", err)
	}
	if !bytes.Equal(gotFirst, first) {
		t.Fatalf("unexpected first frame: %v", gotFirst)
	}
	gotSecond, err := ReadFrameInto(server, time.Second, buffer)
	if err != nil {
		t.Fatalf("read second frame: %v", err)
	}
	if !bytes.Equal(gotSecond, second) {
		t.Fatalf("unexpected second frame: %v", gotSecond)
	}
	if err := <-errCh; err != nil {
		t.Fatalf("write frames: %v", err)
	}
}

func TestReadFrameIntoRejectsSmallBuffer(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()

	_, err := ReadFrameInto(server, time.Second, make([]byte, MaxFramePayload-1))
	if !errors.Is(err, ErrBufferTooSmall) {
		t.Fatalf("expected ErrBufferTooSmall, got %v", err)
	}
}

func TestWriteFrameVectoredMatchesWriteFrame(t *testing.T) {
	header := []byte("0123456789ab")
	body := []byte("payload")

	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()

	errCh := make(chan error, 1)
	go func() {
		errCh <- WriteFrameVectored(client, header, body, time.Second)
	}()

	got, err := ReadFrame(server, time.Second)
	if err != nil {
		t.Fatalf("read frame: %v", err)
	}
	if err := <-errCh; err != nil {
		t.Fatalf("write frame: %v", err)
	}
	want := append(append([]byte(nil), header...), body...)
	if !bytes.Equal(got, want) {
		t.Fatalf("unexpected frame: got %v want %v", got, want)
	}
}
