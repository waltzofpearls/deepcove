package openvmm

import (
	"errors"
	"net"
	"sync"
	"time"

	"github.com/containers/gvisor-tap-vsock/pkg/types"

	"github.com/waltzofpearls/deepcove/internal/sandbox/usernet"
)

const linkCloseWait = 5 * time.Second

type vmNetwork struct {
	listener net.Listener
	network  *usernet.Network
	served   chan struct{}

	mu       sync.Mutex
	link     net.Conn
	isClosed bool
}

func serveNetwork(socket string, allow []string) (*vmNetwork, error) {
	network, err := usernet.Start(allow)
	if err != nil {
		return nil, err
	}
	listener, err := net.Listen("unix", socket)
	if err != nil {
		network.Close()
		return nil, err
	}
	vmNet := &vmNetwork{listener: listener, network: network, served: make(chan struct{})}
	go vmNet.serveOneVM()
	return vmNet, nil
}

func (n *vmNetwork) serveOneVM() {
	defer close(n.served)
	defer n.network.Close()
	link, err := n.listener.Accept()
	_ = n.listener.Close()
	if err != nil {
		return
	}
	n.mu.Lock()
	n.link = link
	isClosed := n.isClosed
	n.mu.Unlock()
	if !isClosed {
		_ = n.network.Serve(link, types.QemuProtocol)
	}
	_ = link.Close()
}

func (n *vmNetwork) Close() error {
	err := n.listener.Close()
	n.mu.Lock()
	n.isClosed = true
	if n.link != nil {
		_ = n.link.Close()
	}
	n.mu.Unlock()
	if errors.Is(err, net.ErrClosed) {
		err = nil
	}
	select {
	case <-n.served:
		return err
	case <-time.After(linkCloseWait):
		return errors.Join(err, errors.New("openvmm: the guest network is still shutting down"))
	}
}
