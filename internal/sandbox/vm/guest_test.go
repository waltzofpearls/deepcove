package vm

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/waltzofpearls/deepcove/internal/guestcfg"
	"github.com/waltzofpearls/deepcove/internal/keyproxy"
	"github.com/waltzofpearls/deepcove/internal/llmproxy"
)

func TestGuestPing(t *testing.T) {
	m := newFakeMachine()
	g := NewGuest(m, nil)

	if err := g.Ping(); err == nil {
		t.Error("a guest with no control service should not answer")
	}
	m.answerControl()
	if err := g.Ping(); err != nil {
		t.Errorf("Ping: %v", err)
	}
}

// A stopped guest must fail fast rather than wait out the dial timeout.
func TestGuestPingOnAStoppedMachine(t *testing.T) {
	m := newFakeMachine()
	m.answerControl()
	g := NewGuest(m, nil)
	_ = m.Stop()

	if err := g.Ping(); err == nil {
		t.Error("a stopped guest should not answer")
	}
}

func TestGuestStopAsksTheGuestFirst(t *testing.T) {
	m := newFakeMachine()
	m.answerControl()
	g := NewGuest(m, nil)

	if err := g.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if m.Running() {
		t.Error("the guest is still running after Stop")
	}
	if m.stops != 1 {
		t.Errorf("the backend was stopped %d times, want 1", m.stops)
	}
}

func TestGuest_Stop_StopsAFrozenGuestWithoutAnError(t *testing.T) {
	// Never answers the control port.
	machine := newFakeMachine()
	guest := NewGuest(machine, nil)

	if err := guest.Stop(); err != nil {
		t.Errorf("Stop = %v, want no error: the VM did stop", err)
	}
	if machine.Running() {
		t.Error("the frozen guest is still running after Stop")
	}
}

// WaitReady must not report a bare timeout: the console tail is the only evidence of why a guest failed.
func TestWaitReadyReportsTheConsole(t *testing.T) {
	m := newFakeMachine()
	g := NewGuest(m, nil)
	g.CaptureConsole("")
	if _, err := m.console.Write([]byte("Kernel panic - not syncing\n")); err != nil {
		t.Fatal(err)
	}
	// The drain runs in the background, so give it a moment to see the write.
	time.Sleep(20 * time.Millisecond)

	err := g.WaitReady(context.Background(), 10*time.Millisecond)
	if err == nil {
		t.Fatal("WaitReady should fail when the guest never answers")
	}
	if !strings.Contains(err.Error(), "Kernel panic") {
		t.Errorf("the error should carry the console tail, got: %v", err)
	}
}

// The guest fetches its configuration over vsock at boot, so the host has to be listening before it asks.
func TestServeConfigAnswersTheGuest(t *testing.T) {
	m := newFakeMachine()
	g := NewGuest(m, nil)
	want := guestcfg.Config{Entrypoint: []string{"/bin/sh"}}
	if err := g.ServeConfig(want); err != nil {
		t.Fatalf("ServeConfig: %v", err)
	}

	conn, err := m.dialHost(guestcfg.Port)
	if err != nil {
		t.Fatalf("dial the config service: %v", err)
	}
	defer func() { _ = conn.Close() }()

	got, err := guestcfg.Fetch(conn)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if len(got.Entrypoint) != 1 || got.Entrypoint[0] != want.Entrypoint[0] {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

// Stopping the guest closes the service listeners: a VM that is gone must not leave a port answering.
func TestStopClosesServices(t *testing.T) {
	m := newFakeMachine()
	m.answerControl()
	g := NewGuest(m, nil)
	if err := g.ServeConfig(guestcfg.Config{}); err != nil {
		t.Fatalf("ServeConfig: %v", err)
	}
	if err := g.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}

	if _, err := m.dialHost(guestcfg.Port); err == nil {
		t.Error("the config service still answers after Stop")
	}
}

// countingCloser records how many times it was closed.
type countingCloser struct {
	mu     sync.Mutex
	closed int
}

func (c *countingCloser) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed++
	return nil
}

// Services are registered while the VM boots, which can be after a shutdown has already released it.
// Holding onto one then would leak a listener nothing ever closes.
func TestKeepAfterReleaseClosesItStraightAway(t *testing.T) {
	g := NewGuest(newFakeMachine(), nil)
	if err := g.ForceStop(); err != nil {
		t.Fatalf("ForceStop: %v", err)
	}

	closer := &countingCloser{}
	g.keep(closer)

	closer.mu.Lock()
	defer closer.mu.Unlock()
	if closer.closed != 1 {
		t.Errorf("closed %d times, want once", closer.closed)
	}
}

// Run with -race: registering a service and tearing the guest down happen on different goroutines.
func TestKeepWhileReleasing(t *testing.T) {
	g := NewGuest(newFakeMachine(), nil)

	var wg sync.WaitGroup
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			g.keep(&countingCloser{})
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		_ = g.ForceStop()
	}()
	wg.Wait()
}

func TestGuest_ServeKeyProxy(t *testing.T) {
	proxy, err := keyproxy.New(t.TempDir(), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("keyproxy.New: %v", err)
	}
	m := newFakeMachine()
	g := NewGuest(m, nil)
	// The node keeps no key, and says which provider it was asked for.
	keyFor := func(sessionID string, provider llmproxy.Provider) (string, error) {
		if sessionID != "s1" || provider.ID != llmproxy.Anthropic.ID {
			return "", fmt.Errorf("asked for %s on %s", sessionID, provider.Name)
		}
		return "", nil
	}
	if err := g.ServeKeyProxy(proxy, keyFor); err != nil {
		t.Fatalf("ServeKeyProxy: %v", err)
	}
	trusted := x509.NewCertPool()
	trusted.AppendCertsFromPEM([]byte(proxy.CAPEM()))
	cases := []struct {
		name string
		host string
		// wantAnswer is what the proxy says to a session's stand-in, empty when the name is refused.
		wantAnswer string
	}{
		{name: "a provider's name is answered from this VM's keys, and the node keeps none", host: "api.anthropic.com", wantAnswer: "No Anthropic key on this node."},
		{name: "any other name is refused", host: "example.com"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			conn, err := m.dialHost(keyproxy.VSockPort)
			if err != nil {
				t.Fatalf("dial the key proxy: %v", err)
			}
			defer func() { _ = conn.Close() }()
			_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
			secure := tls.Client(conn, &tls.Config{RootCAs: trusted, ServerName: tc.host, MinVersion: tls.VersionTLS12})
			err = secure.Handshake()
			if tc.wantAnswer == "" {
				if err == nil {
					t.Errorf("the proxy answered for %s, want it refused", tc.host)
				}
				return
			}
			if err != nil {
				t.Fatalf("handshake: %v", err)
			}
			req, _ := http.NewRequest(http.MethodPost, "https://"+tc.host+"/v1/messages", nil)
			req.Header.Set("X-Api-Key", llmproxy.AuthToken("s1"))
			if err := req.Write(secure); err != nil {
				t.Fatalf("write: %v", err)
			}
			resp, err := http.ReadResponse(bufio.NewReader(secure), req)
			if err != nil {
				t.Fatalf("read: %v", err)
			}
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusUnauthorized || !strings.Contains(string(body), tc.wantAnswer) {
				t.Errorf("got %d %s, want 401 with %q", resp.StatusCode, body, tc.wantAnswer)
			}
		})
	}
}
