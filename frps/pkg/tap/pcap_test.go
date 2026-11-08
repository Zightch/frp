package tap

import (
	"bytes"
	"encoding/binary"
	"net/netip"
	"testing"
	"time"
)

func TestPcapWriterWritesGlobalHeaderAndTcpRecords(t *testing.T) {
	buffer := &bytes.Buffer{}
	flow := Flow{
		Client:  netip.MustParseAddrPort("203.0.113.5:45678"),
		Server:  netip.MustParseAddrPort("192.0.2.10:20000"),
		IPProto: IPProtoTCP,
	}
	writer, err := NewPcapWriter(buffer, flow)
	if err != nil {
		t.Fatalf("new pcap writer: %v", err)
	}

	if err := writer.Write(ToBackend, []byte("request")); err != nil {
		t.Fatalf("write request: %v", err)
	}
	if err := writer.Write(ToClient, []byte("response")); err != nil {
		t.Fatalf("write response: %v", err)
	}

	data := buffer.Bytes()
	if len(data) < 24 {
		t.Fatalf("pcap too short: %d", len(data))
	}
	if got := binary.LittleEndian.Uint32(data[0:]); got != pcapMagicMicro {
		t.Fatalf("unexpected pcap magic: %#x", got)
	}
	if got := binary.LittleEndian.Uint32(data[20:]); got != pcapLinkTypeRaw {
		t.Fatalf("unexpected link type: %d", got)
	}

	records := readPcapRecords(t, data[24:])
	if len(records) != 2 {
		t.Fatalf("unexpected record count: %d", len(records))
	}

	first := records[0].packet
	if first[9] != IPProtoTCP {
		t.Fatalf("unexpected ip protocol: %d", first[9])
	}
	if got := netip.AddrFrom4([4]byte{first[12], first[13], first[14], first[15]}); got.String() != "203.0.113.5" {
		t.Fatalf("unexpected source address: %s", got)
	}
	transport := first[20:]
	if got := binary.BigEndian.Uint16(transport[0:]); got != 45678 {
		t.Fatalf("unexpected source port: %d", got)
	}
	if got := binary.BigEndian.Uint32(transport[4:]); got != 0 {
		t.Fatalf("unexpected first sequence: %d", got)
	}
	if got := string(transport[20:]); got != "request" {
		t.Fatalf("unexpected first payload: %q", got)
	}

	second := records[1].packet
	secondTransport := second[20:]
	if got := binary.BigEndian.Uint16(secondTransport[0:]); got != 20000 {
		t.Fatalf("unexpected second source port: %d", got)
	}
	if got := binary.BigEndian.Uint32(secondTransport[4:]); got != 0 {
		t.Fatalf("unexpected server first sequence: %d", got)
	}
	if got := string(secondTransport[20:]); got != "response" {
		t.Fatalf("unexpected second payload: %q", got)
	}

	if err := writer.Write(ToBackend, []byte("more")); err != nil {
		t.Fatalf("write third payload: %v", err)
	}
	third := readPcapRecords(t, buffer.Bytes()[24:])[2].packet
	if got := binary.BigEndian.Uint32(third[24:]); got != uint32(len("request")) {
		t.Fatalf("unexpected third sequence: %d", got)
	}
}

func TestPcapWriterEncodesIPv6AndUDP(t *testing.T) {
	buffer := &bytes.Buffer{}
	flow := Flow{
		Client:  netip.MustParseAddrPort("[2001:db8::5]:53000"),
		Server:  netip.MustParseAddrPort("[2001:db8::10]:20001"),
		IPProto: IPProtoUDP,
	}
	writer, err := NewPcapWriter(buffer, flow)
	if err != nil {
		t.Fatalf("new pcap writer: %v", err)
	}
	if err := writer.Write(ToBackend, []byte("datagram")); err != nil {
		t.Fatalf("write datagram: %v", err)
	}

	records := readPcapRecords(t, buffer.Bytes()[24:])
	if len(records) != 1 {
		t.Fatalf("unexpected record count: %d", len(records))
	}
	packet := records[0].packet
	if packet[0]>>4 != 6 {
		t.Fatalf("expected ipv6 version nibble, got %#x", packet[0])
	}
	if packet[6] != IPProtoUDP {
		t.Fatalf("unexpected next header: %d", packet[6])
	}
	transport := packet[40:]
	if got := binary.BigEndian.Uint16(transport[0:]); got != 53000 {
		t.Fatalf("unexpected source port: %d", got)
	}
	if got := binary.BigEndian.Uint16(transport[4:]); got != uint16(8+len("datagram")) {
		t.Fatalf("unexpected udp length: %d", got)
	}
	if got := string(transport[8:]); got != "datagram" {
		t.Fatalf("unexpected payload: %q", got)
	}
}

func TestPcapWriterRejectsMixedFamilies(t *testing.T) {
	_, err := NewPcapWriter(&bytes.Buffer{}, Flow{
		Client:  netip.MustParseAddrPort("203.0.113.5:45678"),
		Server:  netip.MustParseAddrPort("[2001:db8::10]:20000"),
		IPProto: IPProtoTCP,
	})
	if err == nil {
		t.Fatal("expected mixed families to be rejected")
	}
}

func TestHolderAttachDetach(t *testing.T) {
	holder := &Holder{}
	first := &recordingSink{}
	second := &recordingSink{}

	holder.Attach(first)
	holder.Attach(second)
	holder.Current().Write(ToClient, []byte("payload"))

	if len(first.payloads) != 1 || len(second.payloads) != 1 {
		t.Fatalf("expected both sinks to receive payload: %d %d", len(first.payloads), len(second.payloads))
	}

	holder.Detach(first)
	holder.Current().Write(ToClient, []byte("payload"))
	if len(first.payloads) != 1 {
		t.Fatalf("expected detached sink to stop receiving: %d", len(first.payloads))
	}
	if len(second.payloads) != 2 {
		t.Fatalf("expected remaining sink to keep receiving: %d", len(second.payloads))
	}
}

type recordingSink struct {
	payloads []string
}

func (s *recordingSink) Write(_ Direction, payload []byte) {
	s.payloads = append(s.payloads, string(payload))
}

type pcapRecord struct {
	packet []byte
}

func readPcapRecords(t *testing.T, data []byte) []pcapRecord {
	t.Helper()
	records := make([]pcapRecord, 0)
	for len(data) > 0 {
		if len(data) < 16 {
			t.Fatalf("truncated record header")
		}
		length := int(binary.LittleEndian.Uint32(data[8:]))
		data = data[16:]
		if len(data) < length {
			t.Fatalf("truncated record payload: %d < %d", len(data), length)
		}
		records = append(records, pcapRecord{packet: data[:length]})
		data = data[length:]
	}
	return records
}

func TestPcapWriterUsesProvidedClock(t *testing.T) {
	buffer := &bytes.Buffer{}
	writer, err := NewPcapWriter(buffer, Flow{
		Client:  netip.MustParseAddrPort("203.0.113.5:45678"),
		Server:  netip.MustParseAddrPort("192.0.2.10:20000"),
		IPProto: IPProtoTCP,
	})
	if err != nil {
		t.Fatalf("new pcap writer: %v", err)
	}
	fixed := time.Unix(1_700_000_000, 500_000_000).UTC()
	writer.now = func() time.Time { return fixed }
	if err := writer.Write(ToClient, []byte("x")); err != nil {
		t.Fatalf("write: %v", err)
	}

	record := buffer.Bytes()[24:]
	if got := binary.LittleEndian.Uint32(record[0:]); got != uint32(fixed.Unix()) {
		t.Fatalf("unexpected seconds: %d", got)
	}
	if got := binary.LittleEndian.Uint32(record[4:]); got != 500_000 {
		t.Fatalf("unexpected microseconds: %d", got)
	}
}
