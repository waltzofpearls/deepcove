package keyproxy

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/waltzofpearls/deepcove/internal/llmproxy"
)

// seenRequest is what reached the provider.
type seenRequest struct {
	host, path, body                    string
	authorization, apiKey, googleAPIKey string
	// keyInAddress is the key a Gemini style client sent as a parameter of the address.
	keyInAddress string
}

// testProxy is a proxy whose providers are one test server, reached the way a VM reaches it: every
// connection, whatever name it asks for, lands on the proxy.
type testProxy struct {
	proxy    *Proxy
	seen     []seenRequest
	provider *httptest.Server
	addr     string
}

func newTestProxy(t *testing.T, keyFor KeyFor, respond http.HandlerFunc) *testProxy {
	t.Helper()
	tp := &testProxy{}
	tp.provider = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		tp.seen = append(tp.seen, seenRequest{
			r.Host, r.URL.Path, string(body),
			r.Header.Get("Authorization"), r.Header.Get("X-Api-Key"), r.Header.Get("X-Goog-Api-Key"),
			r.URL.Query().Get("key"),
		})
		if respond != nil {
			respond(w, r)
		}
	}))
	t.Cleanup(tp.provider.Close)
	proxy, err := New(t.TempDir(), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	providerURL, _ := url.Parse(tp.provider.URL)
	proxy.upstream = func(llmproxy.Provider) *url.URL {
		return providerURL
	}
	tp.proxy = proxy
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	tp.addr = listener.Addr().String()
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				_ = proxy.Serve(conn, keyFor)
			}()
		}
	}()
	return tp
}

// client is an agent in a VM: it trusts the proxy's certificate, and every name it calls leads to the
// proxy.
func (tp *testProxy) client(t *testing.T) *http.Client {
	t.Helper()
	trusted := x509.NewCertPool()
	if !trusted.AppendCertsFromPEM([]byte(tp.proxy.CAPEM())) {
		t.Fatal("the proxy's certificate is not PEM")
	}
	transport := &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: trusted, MinVersion: tls.VersionTLS12},
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, tp.addr)
		},
	}
	t.Cleanup(transport.CloseIdleConnections)
	return &http.Client{Transport: transport, Timeout: 10 * time.Second}
}

func TestProxy_Serve(t *testing.T) {
	keptFor := map[string]string{"s1": "kept-key"}
	cases := []struct {
		name string
		host string
		// header is where the agent puts value, empty for the key parameter of the address.
		header string
		value  string
		// alsoInAddress sends value in the key parameter of the address as well as in header.
		alsoInAddress bool
		keyFor        KeyFor
		noKeys        bool
		want          seenRequest
		wantNot       bool
		// wantStatus is the status the agent gets, 200 when empty.
		wantStatus int
		wantError  string
	}{
		{
			name: "a stand-in in X-Api-Key becomes the key the host keeps",
			host: "api.anthropic.com", header: "X-Api-Key", value: llmproxy.AuthToken("s1"),
			want: seenRequest{host: "api.anthropic.com", path: "/v1/messages", body: "{}", apiKey: "kept-key"},
		},
		{
			name: "a bearer stand-in becomes a bearer key",
			host: "api.openai.com", header: "Authorization", value: "Bearer " + llmproxy.AuthToken("s1"),
			want: seenRequest{host: "api.openai.com", path: "/v1/messages", body: "{}", authorization: "Bearer kept-key"},
		},
		{
			name: "a stand-in with a provider's prefix in front is still the session's",
			host: "api.openai.com", header: "Authorization", value: "Bearer sk-" + llmproxy.AuthToken("s1"),
			want: seenRequest{host: "api.openai.com", path: "/v1/messages", body: "{}", authorization: "Bearer kept-key"},
		},
		{
			name: "a Gemini style stand-in becomes a Gemini style key",
			host: "generativelanguage.googleapis.com", header: "X-Goog-Api-Key", value: llmproxy.AuthToken("s1"),
			want: seenRequest{host: "generativelanguage.googleapis.com", path: "/v1/messages", body: "{}", googleAPIKey: "kept-key"},
		},
		{
			name: "a Gemini style stand-in in the address becomes the key there",
			host: "generativelanguage.googleapis.com", value: llmproxy.AuthToken("s1"),
			want: seenRequest{host: "generativelanguage.googleapis.com", path: "/v1/messages", body: "{}", keyInAddress: "kept-key"},
		},
		{
			name: "a stand-in sent in a header and in the address becomes the key in both",
			host: "generativelanguage.googleapis.com", header: "X-Goog-Api-Key", value: llmproxy.AuthToken("s1"), alsoInAddress: true,
			want: seenRequest{host: "generativelanguage.googleapis.com", path: "/v1/messages", body: "{}", googleAPIKey: "kept-key", keyInAddress: "kept-key"},
		},
		{
			name: "an agent's own key goes on untouched",
			host: "api.anthropic.com", header: "X-Api-Key", value: "the-agents-own-key",
			want: seenRequest{host: "api.anthropic.com", path: "/v1/messages", body: "{}", apiKey: "the-agents-own-key"},
		},
		{
			name: "a session the host keeps no key for is told so, and nothing reaches the provider",
			host: "api.anthropic.com", header: "X-Api-Key", value: llmproxy.AuthToken("another-session"),
			wantNot: true, wantStatus: http.StatusUnauthorized, wantError: "No Anthropic key on this node. Add one in deepcove Settings, API keys, then send this again.",
		},
		{
			name: "a key that cannot be read is told to the agent",
			host: "api.anthropic.com", header: "X-Api-Key", value: llmproxy.AuthToken("s1"),
			keyFor: func(string, llmproxy.Provider) (string, error) {
				return "", errors.New("session s1 does not run on this VM")
			},
			wantNot: true, wantStatus: http.StatusUnauthorized, wantError: "does not run on this VM",
		},
		{
			name: "a proxy given no keys keeps none",
			host: "api.anthropic.com", header: "X-Api-Key", value: llmproxy.AuthToken("s1"), noKeys: true,
			wantNot: true, wantStatus: http.StatusUnauthorized, wantError: "No Anthropic key on this node.",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var asked []string
			keyFor := tc.keyFor
			if keyFor == nil && !tc.noKeys {
				keyFor = func(sessionID string, provider llmproxy.Provider) (string, error) {
					asked = append(asked, sessionID+" "+provider.Host())
					return keptFor[sessionID], nil
				}
			}
			tp := newTestProxy(t, keyFor, nil)
			req, _ := http.NewRequest(http.MethodPost, "https://"+tc.host+"/v1/messages", strings.NewReader("{}"))
			if tc.header == "" || tc.alsoInAddress {
				req.URL.RawQuery = "key=" + tc.value
			}
			if tc.header != "" {
				req.Header.Set(tc.header, tc.value)
			}
			resp, err := tp.client(t).Do(req)
			if err != nil {
				t.Fatalf("request: %v", err)
			}
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			wantStatus := tc.wantStatus
			if wantStatus == 0 {
				wantStatus = http.StatusOK
			}
			if resp.StatusCode != wantStatus || !strings.Contains(string(body), tc.wantError) {
				t.Errorf("the agent got %d %s; want %d with %q", resp.StatusCode, body, wantStatus, tc.wantError)
			}
			switch {
			case tc.wantNot && len(tp.seen) != 0:
				t.Errorf("the provider got %+v, want nothing", tp.seen)
			case !tc.wantNot && (len(tp.seen) != 1 || tp.seen[0] != tc.want):
				t.Errorf("the provider got %+v, want %+v", tp.seen, tc.want)
			}
			if tc.value == "the-agents-own-key" && len(asked) != 0 {
				t.Errorf("a key was asked for %v, though the agent sent its own", asked)
			}
			if strings.HasSuffix(tc.value, llmproxy.AuthToken("s1")) && tc.keyFor == nil && !tc.noKeys &&
				!slices.Equal(asked, []string{"s1 " + tc.host}) {
				t.Errorf("a key was asked for %v, want session s1 and %s", asked, tc.host)
			}
		})
	}
}

func TestProxy_Serve_RefusesANameThatIsNoProvider(t *testing.T) {
	cases := []struct {
		name string
		host string
	}{
		{name: "another site", host: "example.com"},
		{name: "the host's own local services", host: "localhost"},
		{name: "a name that only looks like a provider", host: "api.anthropic.com.example.com"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tp := newTestProxy(t, nil, nil)
			resp, err := tp.client(t).Get("https://" + tc.host + "/")
			if err == nil {
				_ = resp.Body.Close()
				t.Fatalf("the proxy answered for %s with %d, want the connection refused", tc.host, resp.StatusCode)
			}
			if len(tp.seen) != 0 {
				t.Errorf("the provider got %+v, want nothing", tp.seen)
			}
		})
	}
}

func TestProxy_Serve_StreamsTheResponse(t *testing.T) {
	const events = 200
	cases := []struct {
		name string
		// sent is what the agent puts in X-Api-Key, and wantKey what the provider gets there.
		sent, wantKey string
	}{
		{name: "to an agent with its own key", sent: "the-agents-own-key", wantKey: "the-agents-own-key"},
		{name: "to an agent with a stand-in", sent: llmproxy.AuthToken("s1"), wantKey: "kept-key"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// The provider sends one event, waits, then sends the rest, as a model does while it writes.
			var release sync.Once
			waiting := make(chan struct{})
			sendTheRest := func() {
				release.Do(func() {
					close(waiting)
				})
			}
			defer sendTheRest()
			keyFor := func(string, llmproxy.Provider) (string, error) {
				return "kept-key", nil
			}
			tp := newTestProxy(t, keyFor, func(w http.ResponseWriter, _ *http.Request) {
				for event := range events {
					_, _ = fmt.Fprintf(w, "data: event %d\n\n", event)
					w.(http.Flusher).Flush()
					if event == 0 {
						<-waiting
					}
				}
			})
			req, _ := http.NewRequest(http.MethodPost, "https://api.anthropic.com/v1/messages", strings.NewReader("{}"))
			req.Header.Set("X-Api-Key", tc.sent)
			resp, err := tp.client(t).Do(req)
			if err != nil {
				t.Fatalf("request: %v", err)
			}
			defer func() { _ = resp.Body.Close() }()
			// The provider has not finished, so this only arrives if nothing on the way holds it back.
			stream := bufio.NewReader(resp.Body)
			if first, err := stream.ReadString('\n'); err != nil || first != "data: event 0\n" {
				t.Fatalf("the first event = %q, %v; want it before the provider is done", first, err)
			}
			sendTheRest()
			rest, err := io.ReadAll(stream)
			if err != nil {
				t.Fatalf("the rest of the stream: %v", err)
			}
			if got := strings.Count(string(rest), "data: event "); got != events-1 || !strings.HasSuffix(string(rest), fmt.Sprintf("data: event %d\n\n", events-1)) {
				t.Errorf("the rest held %d events and ended %q, want %d ending with the last one", got, rest[max(0, len(rest)-20):], events-1)
			}
			if len(tp.seen) != 1 || tp.seen[0].apiKey != tc.wantKey {
				t.Errorf("the provider got %+v, want one request with the key %q", tp.seen, tc.wantKey)
			}
		})
	}
}

func TestProxy_Serve_KeepsTheKeyOutOfAnError(t *testing.T) {
	cases := []struct {
		name string
		// header is where the agent puts its stand-in, empty for the key parameter of the address.
		header string
	}{
		{name: "a key that goes in a header", header: "X-Goog-Api-Key"},
		{name: "a key that goes in the address"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			keyFor := func(string, llmproxy.Provider) (string, error) {
				return "kept-key", nil
			}
			tp := newTestProxy(t, keyFor, nil)
			// The provider cannot be reached, so the proxy has an error to report.
			tp.provider.Close()
			var logged bytes.Buffer
			tp.proxy.logger = slog.New(slog.NewTextHandler(&logged, nil))
			req, _ := http.NewRequest(http.MethodPost, "https://generativelanguage.googleapis.com/v1/messages", strings.NewReader("{}"))
			if tc.header == "" {
				req.URL.RawQuery = "key=" + llmproxy.AuthToken("s1")
			} else {
				req.Header.Set(tc.header, llmproxy.AuthToken("s1"))
			}
			resp, err := tp.client(t).Do(req)
			if err != nil {
				t.Fatalf("request: %v", err)
			}
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusBadGateway {
				t.Fatalf("the agent got %d %s, want the proxy to say it could not reach the provider", resp.StatusCode, body)
			}
			if strings.Contains(string(body), "kept-key") {
				t.Errorf("the answer sent into the VM holds the key: %s", body)
			}
			if strings.Contains(logged.String(), "kept-key") {
				t.Errorf("the node's log holds the key: %s", logged.String())
			}
		})
	}
}

func TestStandInFrom(t *testing.T) {
	cases := []struct {
		name string
		// header is where value is sent, empty for the key parameter of the address.
		header      string
		value       string
		wantSession string
	}{
		{name: "a bearer stand-in", header: "Authorization", value: "Bearer deepcove-s1", wantSession: "s1"},
		{name: "a stand-in with a prefix", header: "Authorization", value: "Bearer sk-deepcove-s1", wantSession: "s1"},
		{name: "a plain stand-in", header: "X-Api-Key", value: "deepcove-s1", wantSession: "s1"},
		{name: "a real key", header: "X-Api-Key", value: "sk-ant-api03-secret"},
		{name: "a stand-in that names no session", header: "X-Api-Key", value: "deepcove-"},
		{name: "a header that carries no key", header: "X-Request-Id", value: "deepcove-s1"},
		{name: "a stand-in in the address", value: "deepcove-s1", wantSession: "s1"},
		{name: "a real key in the address", value: "AQ.a-real-key"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			request := &http.Request{Header: http.Header{}, URL: &url.URL{}}
			if tc.header == "" {
				request.URL.RawQuery = "key=" + tc.value
			} else {
				request.Header.Set(tc.header, tc.value)
			}
			sessionID, header := standInFrom(request)
			wantHeader := ""
			if tc.wantSession != "" {
				wantHeader = tc.header
			}
			if sessionID != tc.wantSession || header != wantHeader {
				t.Errorf("standInFrom = %q in %q, want %q in %q", sessionID, header, tc.wantSession, wantHeader)
			}
		})
	}
}

func TestHosts(t *testing.T) {
	want := []string{"api.anthropic.com", "api.openai.com", "generativelanguage.googleapis.com"}
	if got := Hosts(); !slices.Equal(got, want) {
		t.Errorf("Hosts = %v, want %v", got, want)
	}
}
