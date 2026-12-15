//go:build linux

package guestinit

import (
	"context"
	"fmt"
	"io"
	"net"

	"github.com/mdlayher/vsock"

	"github.com/waltzofpearls/deepcove/internal/guestserve"
	"github.com/waltzofpearls/deepcove/internal/llmproxy"
)

// serveAgentEndpoint gives the agent a local address for its LLM calls and splices every connection to
// the host over vsock. The guest parses nothing: the host is the side that speaks to the gateway.
func serveAgentEndpoint(port int) error {
	return servePipeToHost(port, llmproxy.HostVSockPort)
}

// servePipeToHost gives the guest a local port and splices every connection on it to one vsock port of
// the host. The guest parses nothing.
func servePipeToHost(port int, hostPort uint32) error {
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return fmt.Errorf("listen on port %d: %w", port, err)
	}
	// The same accept loop the vsock services use: a failed accept is retried rather than ending the
	// service, and a panic in one connection cannot take PID 1, and the kernel, with it.
	go func() {
		pipe := func(local net.Conn) {
			pipeToHost(local, hostPort)
		}
		if err := guestserve.Accept(context.Background(), ln, logf, pipe); err != nil {
			logf("WARNING: the local port %d stopped: %v", port, err)
		}
	}()
	return nil
}

// pipeToHost copies one agent connection to the host and back until either end hangs up.
func pipeToHost(agent net.Conn, hostPort uint32) {
	defer func() { _ = agent.Close() }()
	host, err := vsock.Dial(hostContextID, hostPort, nil)
	if err != nil {
		logf("WARNING: the host's port %d cannot be reached: %v", hostPort, err)
		return
	}
	defer func() { _ = host.Close() }()

	// The agent closes first when it is done, which ends the upstream copy and then the downstream one.
	go func() {
		_, _ = io.Copy(host, agent)
		_ = host.Close()
	}()
	_, _ = io.Copy(agent, host)
}
