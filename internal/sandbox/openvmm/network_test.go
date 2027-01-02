package openvmm

import (
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestServeNetwork(t *testing.T) {
	dir, err := os.MkdirTemp("", "net")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.RemoveAll(dir)
	})
	socket := filepath.Join(dir, networkSocket)

	if _, err := serveNetwork(socket, []string{"not an address"}); err == nil {
		t.Fatal("serveNetwork accepted an allowed address that is not one")
	}

	network, err := serveNetwork(socket, nil)
	if err != nil {
		t.Fatal(err)
	}
	link, err := net.DialTimeout("unix", socket, 5*time.Second)
	if err != nil {
		t.Fatalf("connect as the vm: %v", err)
	}
	t.Cleanup(func() {
		_ = link.Close()
	})
	vmMAC := []byte{0x52, 0x54, 0x00, 0x00, 0x00, 0x02}
	whoHasTheGateway := slices.Concat(
		[]byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff}, vmMAC, []byte{0x08, 0x06},
		[]byte{0x00, 0x01, 0x08, 0x00, 6, 4, 0x00, 0x01}, vmMAC, []byte{192, 168, 127, 2},
		[]byte{0, 0, 0, 0, 0, 0}, []byte{192, 168, 127, 1},
	)
	if err := link.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := link.Write(append(binary.BigEndian.AppendUint32(nil, uint32(len(whoHasTheGateway))), whoHasTheGateway...)); err != nil {
		t.Fatalf("send a frame as the vm: %v", err)
	}
	prefix := make([]byte, 4)
	if _, err := io.ReadFull(link, prefix); err != nil {
		t.Fatalf("the network did not answer the vm: %v", err)
	}
	if _, err := io.CopyN(io.Discard, link, int64(binary.BigEndian.Uint32(prefix))); err != nil {
		t.Fatalf("read the network's answer: %v", err)
	}
	if second, err := net.DialTimeout("unix", socket, time.Second); err == nil {
		t.Cleanup(func() {
			_ = second.Close()
		})
		if err := second.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
			t.Fatal(err)
		}
		if _, err := second.Read(make([]byte, 1)); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
			t.Errorf("the network kept a second vm's link open: %v", err)
		}
	}
	if err := network.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
	if err := network.Close(); err != nil {
		t.Errorf("a second Close: %v", err)
	}
	if err := link.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := link.Read(make([]byte, 1)); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Errorf("Close left the vm's link open: %v", err)
	}
}
