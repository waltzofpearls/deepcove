package usernet

import (
	"bufio"
	"encoding/binary"
	"io"
	"net"

	"github.com/containers/gvisor-tap-vsock/pkg/types"
	"gvisor.dev/gvisor/pkg/tcpip/header"
)

const (
	streamLengthPrefix = 4
	largestStreamFrame = 128 << 10
	mostSenders        = 16
)

func withoutHarmfulFrames(link net.Conn, protocol types.Protocol) net.Conn {
	senders := &knownSenders{addresses: map[string]struct{}{}}
	if protocol == types.QemuProtocol {
		return &streamWithoutHarmfulFrames{Conn: link, frames: bufio.NewReader(link), senders: senders}
	}
	return datagramsWithoutHarmfulFrames{Conn: link, senders: senders}
}

type knownSenders struct {
	addresses map[string]struct{}
}

func (k *knownSenders) admits(frame []byte) bool {
	if len(frame) < header.EthernetMinimumSize {
		return false
	}
	sender := string(header.Ethernet(frame).SourceAddress())
	if _, isKnown := k.addresses[sender]; isKnown {
		return true
	}
	if len(k.addresses) >= mostSenders {
		return false
	}
	k.addresses[sender] = struct{}{}
	return true
}

type datagramsWithoutHarmfulFrames struct {
	net.Conn
	senders *knownSenders
}

func (d datagramsWithoutHarmfulFrames) Read(frame []byte) (int, error) {
	for {
		size, err := d.Conn.Read(frame)
		if err != nil || d.senders.admits(frame[:size]) {
			return size, err
		}
	}
}

type streamWithoutHarmfulFrames struct {
	net.Conn
	frames  *bufio.Reader
	senders *knownSenders
	unread  []byte
}

func (s *streamWithoutHarmfulFrames) Read(out []byte) (int, error) {
	for len(s.unread) == 0 {
		prefix := make([]byte, streamLengthPrefix)
		if _, err := io.ReadFull(s.frames, prefix); err != nil {
			return 0, err
		}
		size := binary.BigEndian.Uint32(prefix)
		if size > largestStreamFrame {
			s.unread = prefix
			break
		}
		frame := make([]byte, size)
		if _, err := io.ReadFull(s.frames, frame); err != nil {
			return 0, err
		}
		if s.senders.admits(frame) {
			s.unread = append(prefix, frame...)
		}
	}
	copied := copy(out, s.unread)
	s.unread = s.unread[copied:]
	return copied, nil
}
