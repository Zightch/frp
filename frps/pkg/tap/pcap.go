package tap

import (
	"encoding/binary"
	"fmt"
	"io"
	"net/netip"
	"time"
)

const (
	pcapLinkTypeRaw = 101
	pcapSnapLen     = 65535

	IPProtoTCP = 6
	IPProtoUDP = 17

	pcapMagicMicro = 0xa1b2c3d4
	pcapVersion    = 2
	pcapThisZone   = 0
	pcapSigFigs    = 0
)

// Flow describes the two endpoints of one proxied connection. The pcap file
// stores payloads with synthesized IP and transport headers built from these
// endpoints, so the output opens as one stream in Wireshark.
type Flow struct {
	Client  netip.AddrPort
	Server  netip.AddrPort
	IPProto uint8
}

// PcapWriter encodes payload copies into a stream-oriented pcap file. It writes
// the global header on construction and one record per payload afterwards.
type PcapWriter struct {
	w      io.Writer
	flow   Flow
	family int
	now    func() time.Time

	seqClient uint32
	seqServer uint32
	packetID  uint32
	buffer    []byte
}

// NewPcapWriter validates the flow, writes the pcap global header and returns a
// writer that appends one packet per Write call.
func NewPcapWriter(w io.Writer, flow Flow) (*PcapWriter, error) {
	if w == nil {
		return nil, fmt.Errorf("pcap writer target is nil")
	}
	normalized, family, err := normalizeFlow(flow)
	if err != nil {
		return nil, err
	}

	header := make([]byte, 24)
	binary.LittleEndian.PutUint32(header[0:], pcapMagicMicro)
	binary.LittleEndian.PutUint16(header[4:], pcapVersion)
	binary.LittleEndian.PutUint16(header[6:], pcapVersion)
	binary.LittleEndian.PutUint32(header[8:], pcapThisZone)
	binary.LittleEndian.PutUint32(header[12:], pcapSigFigs)
	binary.LittleEndian.PutUint32(header[16:], pcapSnapLen)
	binary.LittleEndian.PutUint32(header[20:], pcapLinkTypeRaw)
	if _, err := w.Write(header); err != nil {
		return nil, fmt.Errorf("write pcap global header: %w", err)
	}

	return &PcapWriter{
		w:      w,
		flow:   normalized,
		family: family,
		now:    time.Now,
	}, nil
}

// Write encodes one payload as a packet in the given direction.
func (p *PcapWriter) Write(direction Direction, payload []byte) error {
	if p == nil || len(payload) == 0 {
		return nil
	}

	var src, dst netip.AddrPort
	var seq, ack uint32
	switch direction {
	case ToBackend:
		src, dst = p.flow.Client, p.flow.Server
		seq, ack = p.seqClient, p.seqServer
		p.seqClient += uint32(len(payload))
	case ToClient:
		src, dst = p.flow.Server, p.flow.Client
		seq, ack = p.seqServer, p.seqClient
		p.seqServer += uint32(len(payload))
	default:
		return fmt.Errorf("unsupported tap direction %d", direction)
	}

	packet := p.encodePacket(src, dst, seq, ack, payload)
	if len(packet) > pcapSnapLen {
		return fmt.Errorf("pcap record length %d exceeds snap length %d", len(packet), pcapSnapLen)
	}

	now := p.now().UTC()
	record := make([]byte, 16, 16+len(packet))
	binary.LittleEndian.PutUint32(record[0:], uint32(now.Unix()))
	binary.LittleEndian.PutUint32(record[4:], uint32(now.Nanosecond()/1000))
	binary.LittleEndian.PutUint32(record[8:], uint32(len(packet)))
	binary.LittleEndian.PutUint32(record[12:], uint32(len(packet)))
	record = append(record, packet...)
	p.buffer = record

	if _, err := p.w.Write(record); err != nil {
		return fmt.Errorf("write pcap record: %w", err)
	}
	return nil
}

func (p *PcapWriter) encodePacket(src, dst netip.AddrPort, seq, ack uint32, payload []byte) []byte {
	transportLen := 20 + len(payload)
	if p.flow.IPProto == IPProtoUDP {
		transportLen = 8 + len(payload)
	}

	var headerLen int
	if p.family == 4 {
		headerLen = 20
	} else {
		headerLen = 40
	}
	packet := make([]byte, headerLen+transportLen)
	transport := packet[headerLen:]

	if p.flow.IPProto == IPProtoUDP {
		binary.BigEndian.PutUint16(transport[0:], src.Port())
		binary.BigEndian.PutUint16(transport[2:], dst.Port())
		binary.BigEndian.PutUint16(transport[4:], uint16(transportLen))
		copy(transport[8:], payload)
		binary.BigEndian.PutUint16(transport[6:], transportChecksum(src.Addr(), dst.Addr(), p.flow.IPProto, transport))
	} else {
		binary.BigEndian.PutUint16(transport[0:], src.Port())
		binary.BigEndian.PutUint16(transport[2:], dst.Port())
		binary.BigEndian.PutUint32(transport[4:], seq)
		binary.BigEndian.PutUint32(transport[8:], ack)
		transport[12] = 5 << 4
		transport[13] = 0x18
		binary.BigEndian.PutUint16(transport[14:], 65535)
		copy(transport[20:], payload)
		binary.BigEndian.PutUint16(transport[16:], transportChecksum(src.Addr(), dst.Addr(), p.flow.IPProto, transport))
	}

	p.packetID++
	if p.family == 4 {
		src4 := src.Addr().As4()
		dst4 := dst.Addr().As4()
		packet[0] = 0x45
		binary.BigEndian.PutUint16(packet[2:], uint16(headerLen+transportLen))
		binary.BigEndian.PutUint16(packet[4:], uint16(p.packetID))
		binary.BigEndian.PutUint16(packet[6:], 0x4000)
		packet[8] = 64
		packet[9] = p.flow.IPProto
		copy(packet[12:], src4[:])
		copy(packet[16:], dst4[:])
		binary.BigEndian.PutUint16(packet[10:], internetChecksum(checksumSum(packet[:20])))
		return packet
	}

	src16 := src.Addr().As16()
	dst16 := dst.Addr().As16()
	packet[0] = 0x60
	binary.BigEndian.PutUint16(packet[4:], uint16(transportLen))
	packet[6] = p.flow.IPProto
	packet[7] = 64
	copy(packet[8:], src16[:])
	copy(packet[24:], dst16[:])
	return packet
}

func normalizeFlow(flow Flow) (Flow, int, error) {
	if flow.IPProto != IPProtoTCP && flow.IPProto != IPProtoUDP {
		return Flow{}, 0, fmt.Errorf("unsupported tap ip protocol %d", flow.IPProto)
	}
	client := normalizeAddrPort(flow.Client)
	server := normalizeAddrPort(flow.Server)
	if !client.Addr().IsValid() || !server.Addr().IsValid() {
		return Flow{}, 0, fmt.Errorf("tap flow requires valid client and server addresses")
	}
	if client.Port() == 0 || server.Port() == 0 {
		return Flow{}, 0, fmt.Errorf("tap flow requires non-zero client and server ports")
	}
	clientIs4 := client.Addr().Is4()
	serverIs4 := server.Addr().Is4()
	if clientIs4 != serverIs4 {
		return Flow{}, 0, fmt.Errorf("tap flow endpoints must share one ip family")
	}
	family := 6
	if clientIs4 {
		family = 4
	}
	return Flow{Client: client, Server: server, IPProto: flow.IPProto}, family, nil
}

func normalizeAddrPort(value netip.AddrPort) netip.AddrPort {
	addr := value.Addr().Unmap()
	if !addr.IsValid() {
		return value
	}
	return netip.AddrPortFrom(addr, value.Port())
}

func transportChecksum(src, dst netip.Addr, proto uint8, segment []byte) uint16 {
	var sum uint32
	if src.Is4() {
		src4 := src.As4()
		dst4 := dst.As4()
		pseudo := make([]byte, 12)
		copy(pseudo[0:], src4[:])
		copy(pseudo[4:], dst4[:])
		pseudo[9] = proto
		binary.BigEndian.PutUint16(pseudo[10:], uint16(len(segment)))
		sum = checksumSum(pseudo) + checksumSum(segment)
	} else {
		src16 := src.As16()
		dst16 := dst.As16()
		pseudo := make([]byte, 40)
		copy(pseudo[0:], src16[:])
		copy(pseudo[16:], dst16[:])
		binary.BigEndian.PutUint32(pseudo[32:], uint32(len(segment)))
		pseudo[39] = proto
		sum = checksumSum(pseudo) + checksumSum(segment)
	}
	return internetChecksum(sum)
}

func checksumSum(data []byte) uint32 {
	var sum uint32
	for index := 0; index+1 < len(data); index += 2 {
		sum += uint32(binary.BigEndian.Uint16(data[index : index+2]))
	}
	if len(data)%2 == 1 {
		sum += uint32(data[len(data)-1]) << 8
	}
	return sum
}

func internetChecksum(sum uint32) uint16 {
	for sum>>16 != 0 {
		sum = (sum & 0xffff) + (sum >> 16)
	}
	return ^uint16(sum)
}
