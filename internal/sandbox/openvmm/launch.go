package openvmm

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"time"

	"github.com/waltzofpearls/deepcove/internal/sandbox/vm"
	"github.com/waltzofpearls/deepcove/internal/sandbox/vmproc"
)

const readyWait = 10 * time.Second

type process struct {
	*vmproc.Process
	paths   paths
	console net.Conn
}

func launch(binary string, spec vm.Spec, p paths) (*process, error) {
	hypervisor, err := vmproc.Start("the vmm", binary, args(spec, p))
	if err != nil {
		return nil, err
	}
	for _, socket := range []string{p.vsock, p.console} {
		if err := hypervisor.WaitForFile(socket, readyWait); err != nil {
			return nil, errors.Join(err, hypervisor.Stop())
		}
	}
	console, err := net.DialTimeout("unix", p.console, readyWait)
	if err != nil {
		return nil, errors.Join(fmt.Errorf("openvmm: open the guest console %s: %w", p.console, err), hypervisor.Stop())
	}
	return &process{Process: hypervisor, paths: p, console: console}, nil
}

func (p *process) Console() io.ReadWriteCloser {
	return p.console
}

func (p *process) Stop() error {
	err := p.Process.Stop()
	if closeErr := p.console.Close(); closeErr != nil && !errors.Is(closeErr, net.ErrClosed) {
		err = errors.Join(err, closeErr)
	}
	return err
}

func (p *process) Dial(ctx context.Context, port uint32) (net.Conn, error) {
	return vmproc.DialGuest(ctx, p.paths.vsock, port)
}

func (p *process) Listen(port uint32) (net.Listener, error) {
	return vmproc.ListenGuest(p.paths.vsock, port)
}
