package usernet

import (
	"encoding/binary"
	"io"
	"net"
	"slices"
	"testing"
	"time"

	"github.com/containers/gvisor-tap-vsock/pkg/types"
	"gvisor.dev/gvisor/pkg/tcpip/header"
)

func TestStart(t *testing.T) {
	cases := []struct {
		name    string
		allow   []string
		wantErr bool
	}{
		{name: "no allowed addresses"},
		{name: "an allowed address and network", allow: []string{"192.168.1.10", "fd00:1::/64"}},
		{name: "an allowed address that is not one", allow: []string{"not an address"}, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			network, err := Start(tc.allow)
			if (err != nil) != tc.wantErr {
				t.Fatalf("Start: got error %v, want an error: %v", err, tc.wantErr)
			}
			if tc.wantErr {
				return
			}
			if network == nil {
				t.Fatal("Start returned no network and no error")
			}
			network.Close()
		})
	}
}

func TestNetwork_Serve(t *testing.T) {
	vmMAC := []byte{0x52, 0x54, 0x00, 0x00, 0x00, 0x02}
	whoHasTheGateway := slices.Concat(
		[]byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff}, vmMAC, []byte{0x08, 0x06},
		[]byte{0x00, 0x01, 0x08, 0x00, 6, 4, 0x00, 0x01}, vmMAC, []byte{192, 168, 127, 2},
		[]byte{0, 0, 0, 0, 0, 0}, []byte{192, 168, 127, 1},
	)
	cases := []struct {
		name       string
		firstFrame []byte
	}{
		{name: "a request for the gateway"},
		{name: "after an empty frame", firstFrame: []byte{}},
		{name: "after a one byte frame", firstFrame: make([]byte, 1)},
		{name: "after a frame one byte short of ethernet", firstFrame: make([]byte, 13)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			network, err := Start(nil)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(network.Close)
			vmEnd, hostEnd := net.Pipe()
			t.Cleanup(func() {
				_ = vmEnd.Close()
			})
			go func() {
				_ = network.Serve(hostEnd, types.QemuProtocol)
			}()
			go func() {
				if tc.firstFrame != nil {
					_, _ = vmEnd.Write(streamFrame(tc.firstFrame))
				}
				_, _ = vmEnd.Write(streamFrame(whoHasTheGateway))
			}()
			if err := vmEnd.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
				t.Fatal(err)
			}
			for {
				prefix := make([]byte, streamLengthPrefix)
				if _, err := io.ReadFull(vmEnd, prefix); err != nil {
					t.Fatalf("no answer from the gateway: %v", err)
				}
				frame := make([]byte, binary.BigEndian.Uint32(prefix))
				if _, err := io.ReadFull(vmEnd, frame); err != nil {
					t.Fatalf("read a frame: %v", err)
				}
				if len(frame) < header.EthernetMinimumSize {
					t.Fatalf("a frame of %d bytes reached the network and came back", len(frame))
				}
				const arpReplyAt = 21
				isARPReply := len(frame) > arpReplyAt && frame[12] == 0x08 && frame[13] == 0x06 && frame[arpReplyAt] == 2
				if isARPReply {
					return
				}
			}
		})
	}
}

func streamFrame(frame []byte) []byte {
	return append(binary.BigEndian.AppendUint32(nil, uint32(len(frame))), frame...)
}

func TestNetwork_ServeEndsWhenTheLinkCloses(t *testing.T) {
	network, err := Start(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer network.Close()
	vmEnd, hostEnd := net.Pipe()
	served := make(chan struct{})
	go func() {
		_ = network.Serve(hostEnd, types.QemuProtocol)
		close(served)
	}()
	if err := vmEnd.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-served:
	case <-time.After(5 * time.Second):
		t.Fatal("Serve kept running after the link closed")
	}
}
