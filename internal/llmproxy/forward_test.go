package llmproxy

import (
	"bufio"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// serveOverPipe runs a forwarder on one end of a pipe and returns the client end, which is what a guest
// connection looks like from the host's side.
func serveOverPipe(t *testing.T, upstream string, client *http.Client) net.Conn {
	t.Helper()
	return serveOverPipeFunc(t, func() string { return upstream }, client)
}

// serveOverPipeFunc is the same, for tests that change the address while the connection is open.
func serveOverPipeFunc(t *testing.T, upstream func() string, client *http.Client) net.Conn {
	t.Helper()
	forwarder := NewForwarder(
		func() Proxy {
			return Proxy{URL: upstream()}
		},
		nil,
		func() *http.Client {
			return client
		},
		nil,
		nil,
	)
	guest, host := net.Pipe()
	done := make(chan struct{})
	go func() {
		_ = forwarder.Serve(host)
		close(done)
	}()
	t.Cleanup(func() {
		_ = guest.Close()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Error("Serve did not return after the guest hung up")
		}
	})
	if err := guest.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatalf("set deadline: %v", err)
	}
	return guest
}

func request(t *testing.T, conn net.Conn, br *bufio.Reader, path string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, "http://gateway"+path, nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("X-Forwarded-For", "10.0.0.1")
	if err := req.Write(conn); err != nil {
		t.Fatalf("write request: %v", err)
	}
	resp, err := http.ReadResponse(br, req)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	return resp
}

func TestForwarderCarriesRequestsToTheGateway(t *testing.T) {
	var gotPaths []string
	var gotForwardedFor []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPaths = append(gotPaths, r.URL.Path)
		gotForwardedFor = append(gotForwardedFor, r.Header.Get("X-Forwarded-For"))
		_, _ = io.WriteString(w, "answer:"+r.URL.Path)
	}))
	defer upstream.Close()

	conn := serveOverPipe(t, upstream.URL, nil)
	br := bufio.NewReader(conn)

	// Two requests on one connection: an agent keeps the connection alive, so a forwarder that handled
	// only the first would look fine in a single-request test and stall in real use.
	for _, path := range []string{"/v1/messages", "/v1/models"} {
		resp := request(t, conn, br, path)
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("read body: %v", err)
		}
		_ = resp.Body.Close()
		if got, want := string(body), "answer:"+path; got != want {
			t.Errorf("body = %q, want %q", got, want)
		}
		if resp.StatusCode != http.StatusOK {
			t.Errorf("status = %d, want 200", resp.StatusCode)
		}
	}
	if len(gotPaths) != 2 {
		t.Fatalf("gateway saw %d requests, want 2", len(gotPaths))
	}
	// The gateway must learn nothing about the sandbox behind the hop.
	for i, v := range gotForwardedFor {
		if v != "" {
			t.Errorf("request %d carried X-Forwarded-For %q, want none", i, v)
		}
	}
}

func TestForwarderStreamsAnAnswer(t *testing.T) {
	release := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "first\n")
		w.(http.Flusher).Flush()
		<-release
		_, _ = io.WriteString(w, "second\n")
	}))
	defer upstream.Close()

	conn := serveOverPipe(t, upstream.URL, nil)
	br := bufio.NewReader(conn)
	resp := request(t, conn, br, "/stream")
	defer func() { _ = resp.Body.Close() }()

	// The first chunk has to arrive before the gateway is done, or the answer was buffered.
	body := bufio.NewReader(resp.Body)
	line, err := body.ReadString('\n')
	if err != nil {
		t.Fatalf("read first chunk: %v", err)
	}
	if line != "first\n" {
		t.Errorf("first chunk = %q, want %q", line, "first\n")
	}
	close(release)
	rest, err := io.ReadAll(body)
	if err != nil {
		t.Fatalf("read rest: %v", err)
	}
	if string(rest) != "second\n" {
		t.Errorf("rest = %q, want %q", string(rest), "second\n")
	}
}

// An address the node cannot use has to reach the agent as an error it can print, not as a dead
// connection it waits on.
func TestForwarderAnswersWhenTheAddressIsUnusable(t *testing.T) {
	cases := []struct {
		name string
		url  string
	}{
		{name: "none configured", url: ""},
		{name: "no scheme", url: "100.75.35.244:9000"},
		{name: "no host", url: "http://"},
		{name: "not a url", url: "://nope"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			conn := serveOverPipe(t, tc.url, nil)
			resp := request(t, conn, bufio.NewReader(conn), "/v1/messages")
			defer func() { _ = resp.Body.Close() }()
			if resp.StatusCode != http.StatusBadGateway {
				t.Fatalf("status = %d, want 502", resp.StatusCode)
			}
			body, _ := io.ReadAll(resp.Body)
			if !strings.Contains(string(body), "deepcove could not forward") {
				t.Errorf("body = %q, want it to say what went wrong", body)
			}
		})
	}
}

// The address is read per request, so changing it in the UI reaches a machine that is already running.
func TestForwarderFollowsTheAddressWhileRunning(t *testing.T) {
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "first")
	}))
	defer first.Close()
	second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "second")
	}))
	defer second.Close()

	target := first.URL
	conn := serveOverPipeFunc(t, func() string { return target }, nil)
	br := bufio.NewReader(conn)

	for _, want := range []string{"first", "second"} {
		resp := request(t, conn, br, "/v1/messages")
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("read body: %v", err)
		}
		_ = resp.Body.Close()
		if string(body) != want {
			t.Fatalf("body = %q, want %q", body, want)
		}
		target = second.URL
	}
}

func TestLLMEndpointNamesTheGuestPort(t *testing.T) {
	if got := LLMEndpoint(); !strings.HasSuffix(got, "9100") || !strings.HasPrefix(got, "http://127.0.0.1:") {
		t.Errorf("LLMEndpoint() = %q", got)
	}
}

// A proxy that is configured but unreachable has to say so to both sides: the agent needs a message it
// can print, and the host needs a record that it happened.
func TestForwarderReportsAnUnreachableProxy(t *testing.T) {
	// A server that is closed straight away gives us an address nothing is listening on.
	dead := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	deadURL := dead.URL
	dead.Close()

	var logged []error
	forwarder := NewForwarder(
		func() Proxy {
			return Proxy{URL: deadURL}
		},
		nil,
		func() *http.Client { return nil },
		func(err error) { logged = append(logged, err) },
		nil,
	)
	guest, host := net.Pipe()
	go func() { _ = forwarder.Serve(host) }()
	defer func() { _ = guest.Close() }()
	if err := guest.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatalf("set deadline: %v", err)
	}

	resp := request(t, guest, bufio.NewReader(guest), "/v1/messages")
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", resp.StatusCode)
	}
	body, _ := io.ReadAll(resp.Body)
	// The address belongs in the message: "connection refused" alone does not say to what.
	if !strings.Contains(string(body), deadURL) {
		t.Errorf("body = %q, want it to name %s", body, deadURL)
	}
	if len(logged) == 0 {
		t.Error("the host was told nothing")
	}
}

// A machine several sessions share has to be accountable per session, and the id must not travel on to
// the proxy.
func TestForwarderAttributesRequestsToASession(t *testing.T) {
	var gotAuth []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = append(gotAuth, r.Header.Get("Authorization"))
	}))
	defer upstream.Close()

	var seen []string
	forwarder := NewForwarder(
		func() Proxy {
			return Proxy{URL: upstream.URL}
		},
		nil,
		func() *http.Client { return nil },
		nil,
		func(sessionID, method, path string) { seen = append(seen, sessionID+" "+method+" "+path) },
	)
	guest, host := net.Pipe()
	go func() { _ = forwarder.Serve(host) }()
	defer func() { _ = guest.Close() }()
	if err := guest.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatalf("set deadline: %v", err)
	}

	req, err := http.NewRequest(http.MethodPost, "http://proxy/v1/messages", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+AuthToken("session-42"))
	if err := req.Write(guest); err != nil {
		t.Fatalf("write request: %v", err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(guest), req)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	_ = resp.Body.Close()

	if len(seen) != 1 || seen[0] != "session-42 POST /v1/messages" {
		t.Errorf("recorded %v, want the session, method and path", seen)
	}
	if len(gotAuth) != 1 || strings.Contains(gotAuth[0], "session-42") {
		t.Errorf("the proxy saw %q; the session id must not leave this machine", gotAuth)
	}
}

func TestForwarder_route(t *testing.T) {
	type seen struct {
		server, auth, apiKey, token string
	}
	var got []seen
	serverNamed := func(name string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			got = append(got, seen{
				server: name,
				auth:   r.Header.Get("Authorization"),
				apiKey: r.Header.Get("X-Api-Key"),
				token:  r.Header.Get("Border0-Token"),
			})
		}))
	}
	token := http.Header{"Border0-Token": {"b0-secret"}}
	proxy, provider := serverNamed("proxy"), serverNamed("provider")
	defer proxy.Close()
	defer provider.Close()
	keys := map[string]APIKey{
		"with-key":    {Key: "sk-ant-1234", Provider: Provider{URL: provider.URL, KeyHeader: "X-Api-Key"}},
		"with-bearer": {Key: "sk-proj-1234", Provider: Provider{URL: provider.URL, KeyHeader: "Authorization"}},
	}

	cases := []struct {
		name         string
		sessionID    string
		sentAPIKey   string
		proxyHeaders http.Header
		wantStatus   int
		want         seen
	}{
		{
			name:       "a session with the API key goes to the provider with it",
			sessionID:  "with-key",
			wantStatus: http.StatusOK,
			want: seen{
				server: "provider",
				apiKey: "sk-ant-1234",
			},
		},
		{
			name:       "a provider that takes a bearer key gets it in Authorization",
			sessionID:  "with-bearer",
			sentAPIKey: "sk-from-the-guest",
			wantStatus: http.StatusOK,
			want: seen{
				server: "provider",
				auth:   "Bearer sk-proj-1234",
			},
		},
		{
			name:       "any other session goes to the proxy",
			sessionID:  "without",
			wantStatus: http.StatusOK,
			want: seen{
				server: "proxy",
				auth:   "Bearer deepcove",
			},
		},
		{
			name:       "a key the agent sends never reaches the proxy",
			sessionID:  "without",
			sentAPIKey: "sk-from-the-guest",
			wantStatus: http.StatusOK,
			want: seen{
				server: "proxy",
				auth:   "Bearer deepcove",
			},
		},
		{
			name:         "the proxy gets its headers",
			sessionID:    "without",
			proxyHeaders: token,
			wantStatus:   http.StatusOK,
			want: seen{
				server: "proxy",
				auth:   "Bearer deepcove",
				token:  "b0-secret",
			},
		},
		{
			name:         "the provider never gets the proxy's headers",
			sessionID:    "with-key",
			proxyHeaders: token,
			wantStatus:   http.StatusOK,
			want: seen{
				server: "provider",
				apiKey: "sk-ant-1234",
			},
		},
		{
			name:         "a proxy header replaces the placeholder Authorization",
			sessionID:    "without",
			proxyHeaders: http.Header{"Authorization": {"Bearer gw-1234"}},
			wantStatus:   http.StatusOK,
			want: seen{
				server: "proxy",
				auth:   "Bearer gw-1234",
			},
		},
		{
			name:       "a session whose key cannot be read is told why",
			sessionID:  "broken",
			wantStatus: http.StatusBadGateway,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got = nil
			forwarder := NewForwarder(
				func() Proxy {
					return Proxy{
						URL:     proxy.URL,
						Headers: tc.proxyHeaders,
					}
				},
				func(sessionID, _ string) (APIKey, error) {
					if sessionID == "broken" {
						return APIKey{}, errors.New("no API key is saved")
					}
					return keys[sessionID], nil
				},
				func() *http.Client { return nil },
				nil, nil,
			)
			guest, host := net.Pipe()
			go func() { _ = forwarder.Serve(host) }()
			defer func() { _ = guest.Close() }()
			_ = guest.SetDeadline(time.Now().Add(5 * time.Second))

			req, _ := http.NewRequest(http.MethodPost, "http://127.0.0.1:9100/v1/messages", nil)
			req.Header.Set("Authorization", "Bearer "+AuthToken(tc.sessionID))
			if tc.sentAPIKey != "" {
				req.Header.Set("X-Api-Key", tc.sentAPIKey)
			}
			if err := req.Write(guest); err != nil {
				t.Fatalf("write: %v", err)
			}
			resp, err := http.ReadResponse(bufio.NewReader(guest), req)
			if err != nil {
				t.Fatalf("read: %v", err)
			}
			_ = resp.Body.Close()
			if resp.StatusCode != tc.wantStatus {
				t.Fatalf("status = %d, want %d", resp.StatusCode, tc.wantStatus)
			}
			if tc.wantStatus == http.StatusOK && (len(got) != 1 || got[0] != tc.want) {
				t.Errorf("upstream saw %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestForwarder_LocalHandler(t *testing.T) {
	type seen struct{ path, auth, apiKey, gateway string }
	cases := []struct {
		name        string
		path        string
		header      string
		token       string
		apiKey      APIKey
		wantSession string
		wantStatus  int
		want        seen
	}{
		{
			name: "claude code sends a bearer token", path: "/llm/v1/messages", header: "Authorization",
			token: "Bearer " + AuthToken("claude-1"), wantSession: "claude-1",
			want: seen{path: "/v1/messages", auth: "Bearer deepcove", gateway: "secret"},
		},
		{
			name: "codex sends a bearer token", path: "/llm/v1/responses", header: "Authorization",
			token: "Bearer " + AuthToken("codex-1"), wantSession: "codex-1",
			want: seen{path: "/v1/responses", auth: "Bearer deepcove", gateway: "secret"},
		},
		{
			name: "pi's anthropic provider sends x-api-key", path: "/llm/v1/messages", header: "X-Api-Key",
			token: AuthToken("pi-1"), wantSession: "pi-1",
			want: seen{path: "/v1/messages", auth: "Bearer deepcove", gateway: "secret"},
		},
		{
			name: "a session on the API key goes to the provider with the key", path: "/llm/v1/messages",
			header: "X-Api-Key", token: AuthToken("pi-2"), wantSession: "pi-2",
			apiKey: APIKey{Key: "sk-real", Provider: Provider{KeyHeader: "X-Api-Key"}},
			want:   seen{path: "/v1/messages", apiKey: "sk-real"},
		},
		{
			name: "a request that names no session is refused", path: "/llm/v1/messages", header: "Authorization",
			token: "Bearer sk-something-else", wantStatus: http.StatusUnauthorized,
		},
		{
			name: "a session deepcove does not know is refused", path: "/llm/v1/messages", header: "Authorization",
			token: "Bearer " + AuthToken("unknown"), wantStatus: http.StatusBadGateway,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got seen
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got = seen{r.URL.Path, r.Header.Get("Authorization"), r.Header.Get("X-Api-Key"), r.Header.Get("X-Gateway-Token")}
			}))
			defer upstream.Close()
			apiKey := tc.apiKey
			apiKey.Provider.URL = upstream.URL
			var sessions []string
			forwarder := NewForwarder(
				func() Proxy {
					return Proxy{URL: upstream.URL, Headers: http.Header{"X-Gateway-Token": {"secret"}}}
				},
				func(sessionID, _ string) (APIKey, error) {
					if sessionID == "unknown" {
						return APIKey{}, errors.New("no such session")
					}
					return apiKey, nil
				},
				func() *http.Client { return nil },
				nil,
				func(sessionID, _, _ string) { sessions = append(sessions, sessionID) },
			)
			local := httptest.NewServer(forwarder.LocalHandler())
			defer local.Close()

			req, err := http.NewRequest(http.MethodPost, local.URL+tc.path, strings.NewReader("{}"))
			if err != nil {
				t.Fatalf("new request: %v", err)
			}
			req.Header.Set(tc.header, tc.token)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatalf("request: %v", err)
			}
			_ = resp.Body.Close()

			wantStatus := tc.wantStatus
			if wantStatus == 0 {
				wantStatus = http.StatusOK
			}
			if resp.StatusCode != wantStatus {
				t.Errorf("status %d, want %d", resp.StatusCode, wantStatus)
			}
			if got != tc.want {
				t.Errorf("the upstream saw %+v, want %+v", got, tc.want)
			}
			if tc.wantSession == "" && len(sessions) > 0 || tc.wantSession != "" && (len(sessions) != 1 || sessions[0] != tc.wantSession) {
				t.Errorf("attributed to %v, want %q", sessions, tc.wantSession)
			}
		})
	}
}

func TestForwarder_LocalHandlerOutlastsTheServerTimeout(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		for _, part := range []string{"one ", "two ", "three"} {
			_, _ = io.WriteString(w, part)
			w.(http.Flusher).Flush()
			time.Sleep(150 * time.Millisecond)
		}
	}))
	defer upstream.Close()
	forwarder := NewForwarder(func() Proxy { return Proxy{URL: upstream.URL} }, nil,
		func() *http.Client { return nil }, nil, nil)
	// The local listener ends a request after 30 seconds. A shorter limit here stands in for it.
	local := httptest.NewUnstartedServer(forwarder.LocalHandler())
	local.Config.WriteTimeout = 200 * time.Millisecond
	local.Config.ReadTimeout = 200 * time.Millisecond
	local.Start()
	defer local.Close()

	req, err := http.NewRequest(http.MethodPost, local.URL+"/llm/v1/messages", strings.NewReader("{}"))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+AuthToken("s1"))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read the answer: %v", err)
	}
	if string(body) != "one two three" {
		t.Errorf("got %q, want the whole answer", body)
	}
}

func TestForwarder_LocalHandlerLetsASlowUploadFinish(t *testing.T) {
	var got int
	upstream := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got = len(body)
	}))
	defer upstream.Close()
	forwarder := NewForwarder(func() Proxy { return Proxy{URL: upstream.URL} }, nil,
		func() *http.Client { return nil }, nil, nil)
	local := httptest.NewUnstartedServer(forwarder.LocalHandler())
	local.Config.ReadTimeout = 200 * time.Millisecond
	local.Start()
	defer local.Close()

	conn, err := net.Dial("tcp", local.Listener.Addr().String())
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer func() { _ = conn.Close() }()
	_, _ = io.WriteString(conn, "POST /llm/v1/messages HTTP/1.1\r\nHost: local\r\n"+
		"Authorization: Bearer "+AuthToken("s1")+"\r\nConnection: close\r\nContent-Length: 1000\r\n\r\n")
	for range 10 {
		_, _ = io.WriteString(conn, strings.Repeat("x", 100))
		time.Sleep(40 * time.Millisecond)
	}
	_, _ = io.ReadAll(conn)
	if got != 1000 {
		t.Errorf("the proxy got %d of 1000 bytes", got)
	}
}

func TestForwarder_ResponseStartsBeforeTheUploadEnds(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The provider responds after the first half, then reads the rest.
		_ = http.NewResponseController(w).EnableFullDuplex()
		firstHalf := make([]byte, 5)
		_, _ = io.ReadFull(r.Body, firstHalf)
		_, _ = io.WriteString(w, "early ")
		w.(http.Flusher).Flush()
		rest, _ := io.ReadAll(r.Body)
		_, _ = io.WriteString(w, string(firstHalf)+string(rest))
	}))
	defer upstream.Close()
	forwarder := NewForwarder(func() Proxy { return Proxy{URL: upstream.URL} }, nil,
		func() *http.Client { return nil }, nil, nil)
	local := httptest.NewServer(forwarder.LocalHandler())
	defer local.Close()

	conn, err := net.Dial("tcp", local.Listener.Addr().String())
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	_, _ = io.WriteString(conn, "POST /llm/v1/messages HTTP/1.1\r\nHost: local\r\n"+
		"Authorization: Bearer "+AuthToken("s1")+"\r\nContent-Length: 10\r\n\r\nfirst")
	// The second half is sent only once the response has started, so the two have to overlap.
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatalf("the response did not start before the upload ended: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	started := make([]byte, len("early "))
	if _, err := io.ReadFull(resp.Body, started); err != nil {
		t.Fatalf("the response did not start before the upload ended: %v", err)
	}
	_, _ = io.WriteString(conn, "-rest")
	rest, err := io.ReadAll(resp.Body)
	if err != nil || string(rest) != "first-rest" {
		t.Errorf("the response ended with %q, %v; want the whole upload echoed back", rest, err)
	}
}

func TestForwarder_PiProvider(t *testing.T) {
	type seen struct{ server, path, authorization, apiKey, googleAPIKey string }
	var got seen
	record := func(server string) http.HandlerFunc {
		return func(_ http.ResponseWriter, r *http.Request) {
			got = seen{server, r.URL.Path, r.Header.Get("Authorization"), r.Header.Get("X-Api-Key"), r.Header.Get("X-Goog-Api-Key")}
		}
	}
	provider := httptest.NewServer(record("provider"))
	defer provider.Close()
	proxy := httptest.NewServer(record("proxy"))
	defer proxy.Close()

	cases := []struct {
		name       string
		path       string
		header     string
		value      string
		want       seen
		wantStatus int
	}{
		{
			name: "a sharing session's token in X-Api-Key becomes the key the host keeps",
			path: "/pi/anthropic/v1/messages", header: "X-Api-Key", value: AuthToken("sharing"),
			want: seen{server: "provider", path: "/base/v1/messages", apiKey: "kept-key"},
		},
		{
			name: "a bearer token becomes a bearer key",
			path: "/pi/anthropic/chat/completions", header: "Authorization", value: "Bearer " + AuthToken("sharing"),
			want: seen{server: "provider", path: "/base/chat/completions", authorization: "Bearer kept-key"},
		},
		{
			name: "a Gemini style token becomes a Gemini style key",
			path: "/pi/anthropic/models/gemini:generate", header: "X-Goog-Api-Key", value: AuthToken("sharing"),
			want: seen{server: "provider", path: "/base/models/gemini:generate", googleAPIKey: "kept-key"},
		},
		{
			name: "a session's own key goes to the provider as it is, not to the proxy",
			path: "/pi/anthropic/v1/messages", header: "X-Api-Key", value: "the-sessions-own-key",
			want: seen{server: "provider", path: "/base/v1/messages", apiKey: "the-sessions-own-key"},
		},
		{
			name: "a sharing session with no key kept is told why",
			path: "/pi/anthropic/v1/messages", header: "X-Api-Key", value: AuthToken("no-key-kept"),
			wantStatus: http.StatusBadGateway,
		},
		{
			name: "a provider the host keeps no key for is refused",
			path: "/pi/elsewhere/v1/messages", header: "X-Api-Key", value: "the-sessions-own-key",
			wantStatus: http.StatusBadGateway,
		},
		{
			name: "any other path still goes to the proxy",
			path: "/v1/messages", header: "Authorization", value: "Bearer " + AuthToken("sharing"),
			want: seen{server: "proxy", path: "/v1/messages", authorization: "Bearer deepcove"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got = seen{}
			forwarder := NewForwarder(
				func() Proxy { return Proxy{URL: proxy.URL} },
				func(sessionID, piProvider string) (APIKey, error) {
					switch {
					case piProvider == "":
						return APIKey{}, nil
					case piProvider != "anthropic":
						return APIKey{}, errors.New("no key is kept for that provider")
					case sessionID == "no-key-kept":
						return APIKey{}, errors.New("this node keeps no API key for anthropic")
					}
					key := APIKey{Provider: Provider{URL: provider.URL + "/base"}}
					if sessionID == "sharing" {
						key.Key = "kept-key"
					}
					return key, nil
				},
				func() *http.Client { return nil },
				nil, nil,
			)
			guest, host := net.Pipe()
			go func() { _ = forwarder.Serve(host) }()
			defer func() { _ = guest.Close() }()
			_ = guest.SetDeadline(time.Now().Add(5 * time.Second))

			req, _ := http.NewRequest(http.MethodPost, "http://127.0.0.1:9100"+tc.path, nil)
			req.Header.Set(tc.header, tc.value)
			if err := req.Write(guest); err != nil {
				t.Fatalf("write: %v", err)
			}
			resp, err := http.ReadResponse(bufio.NewReader(guest), req)
			if err != nil {
				t.Fatalf("read: %v", err)
			}
			_ = resp.Body.Close()
			wantStatus := tc.wantStatus
			if wantStatus == 0 {
				wantStatus = http.StatusOK
			}
			if resp.StatusCode != wantStatus || got != tc.want {
				t.Errorf("status %d, the request arrived as %+v; want status %d, %+v", resp.StatusCode, got, wantStatus, tc.want)
			}
		})
	}
}
