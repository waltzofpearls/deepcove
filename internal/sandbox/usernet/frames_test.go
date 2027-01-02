package usernet

import (
	"bytes"
	"io"
	"net"
	"slices"
	"testing"

	"github.com/containers/gvisor-tap-vsock/pkg/types"
)

func TestWithoutHarmfulFrames(t *testing.T) {
	ethernet := bytes.Repeat([]byte{7}, 14)
	frames := [][]byte{{}, make([]byte, 1), make([]byte, 11), make([]byte, 13), ethernet}

	t.Run("a stream of length prefixed frames", func(t *testing.T) {
		var sent []byte
		for _, frame := range frames {
			sent = append(sent, streamFrame(frame)...)
		}
		link := withoutHarmfulFrames(&oneReadPerChunk{chunks: [][]byte{sent[:3], sent[3:]}}, types.QemuProtocol)
		got, err := io.ReadAll(link)
		if err != nil {
			t.Fatal(err)
		}
		if want := streamFrame(ethernet); !bytes.Equal(got, want) {
			t.Errorf("got %v, want only the ethernet frame %v", got, want)
		}
	})

	t.Run("one frame per read", func(t *testing.T) {
		link := withoutHarmfulFrames(&oneReadPerChunk{chunks: slices.Clone(frames)}, types.BessProtocol)
		frame := make([]byte, 64)
		size, err := link.Read(frame)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(frame[:size], ethernet) {
			t.Errorf("got %v, want only the ethernet frame %v", frame[:size], ethernet)
		}
	})
}

func TestWithoutHarmfulFrames_LimitsHowManySendersAVMCanClaim(t *testing.T) {
	frameFrom := func(sender byte) []byte {
		frame := make([]byte, 14)
		frame[6+5] = sender
		return frame
	}
	var frames [][]byte
	for sender := range byte(mostSenders + 4) {
		frames = append(frames, frameFrom(sender))
	}
	frames = append(frames, frameFrom(0))
	link := withoutHarmfulFrames(&oneReadPerChunk{chunks: frames}, types.BessProtocol)
	var senders []byte
	for {
		frame := make([]byte, 64)
		size, err := link.Read(frame)
		if err != nil {
			break
		}
		senders = append(senders, frame[:size][6+5])
	}
	want := make([]byte, 0, mostSenders+1)
	for sender := range byte(mostSenders) {
		want = append(want, sender)
	}
	want = append(want, 0)
	if !bytes.Equal(senders, want) {
		t.Errorf("frames came through from senders %v, want %v", senders, want)
	}
}

type oneReadPerChunk struct {
	net.Conn
	chunks [][]byte
}

func (o *oneReadPerChunk) Read(out []byte) (int, error) {
	if len(o.chunks) == 0 {
		return 0, io.EOF
	}
	copied := copy(out, o.chunks[0])
	o.chunks = o.chunks[1:]
	return copied, nil
}
