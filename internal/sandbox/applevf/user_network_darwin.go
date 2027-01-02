//go:build darwin

package applevf

import (
	"errors"
	"fmt"
	"net"
	"os"

	"github.com/Code-Hex/vz/v3"
	"github.com/containers/gvisor-tap-vsock/pkg/types"
	"golang.org/x/sys/unix"

	"github.com/waltzofpearls/deepcove/internal/netguard"
	"github.com/waltzofpearls/deepcove/internal/sandbox/usernet"
)

// userNetwork gives the VM a network deepcove runs itself, wired the way Lima does it on macOS. Every
// connection the guest opens is made by this process, which refuses the ones netguard refuses. The guest
// cannot change that, root or not, which it can with the routes inside it.
func userNetwork(allow []string) (vz.NetworkDeviceAttachment, error) {
	if _, err := netguard.ParseAllowList(allow); err != nil {
		return nil, err
	}
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_DGRAM, 0)
	if err != nil {
		return nil, fmt.Errorf("applevf: network socket pair: %w", err)
	}
	for _, fd := range fds {
		// Lima's sizes: the defaults drop packets under load.
		_ = unix.SetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_SNDBUF, 1<<20)
		_ = unix.SetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_RCVBUF, 4<<20)
	}
	vmEnd, hostEnd := os.NewFile(uintptr(fds[0]), "vm network"), os.NewFile(uintptr(fds[1]), "host network")
	// vz keeps a copy of the descriptor, so ours closes either way.
	attachment, err := vz.NewFileHandleNetworkDeviceAttachment(vmEnd)
	_ = vmEnd.Close()
	if err != nil {
		return nil, errors.Join(fmt.Errorf("applevf: network attachment: %w", err), hostEnd.Close())
	}
	conn, err := net.FileConn(hostEnd)
	_ = hostEnd.Close()
	if err != nil {
		return nil, fmt.Errorf("applevf: network host end: %w", err)
	}
	network, err := usernet.Start(allow)
	if err != nil {
		return nil, errors.Join(err, conn.Close())
	}
	go func() {
		_ = network.Serve(conn, types.BessProtocol)
	}()
	return attachment, nil
}
