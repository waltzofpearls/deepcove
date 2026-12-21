// Package keyproxy keeps model providers' API keys on the host. A session in a VM holds a stand-in for
// each key and calls the provider at its real address. Inside the VM that address leads here, where the
// stand-in is swapped for the real key on the way out, so no key ever enters a VM.
package keyproxy

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	"github.com/waltzofpearls/deepcove/internal/llmproxy"
)

const (
	// VSockPort is the vsock port the host serves the proxy on.
	VSockPort uint32 = 1029
	// GuestPort is the port inside a VM that leads to the proxy. A provider's HTTPS port, since a
	// provider's name is what is pointed at it.
	GuestPort = 443
	// GuestCAPath is where a VM keeps the certificate an agent must trust to use the proxy.
	GuestCAPath = "/etc/deepcove/key-proxy-ca.pem"
	// GuestHostsPath is a copy of the VM's hosts file in which the providers' names lead to GuestPort.
	// An agent is started with it in place of the VM's own, so nothing else in the VM is sent here.
	GuestHostsPath = "/etc/deepcove/hosts"
)

// handshakeTimeLimit bounds how long a VM may take to say which provider it wants.
const handshakeTimeLimit = 10 * time.Second

// Hosts are the names a VM must send to the proxy: every provider the user can keep a key for. A session
// never chooses where the host sends a key, so requests are only ever sent on to one of these.
func Hosts() []string {
	providers := llmproxy.Providers()
	hosts := make([]string, 0, len(providers))
	for _, provider := range providers {
		hosts = append(hosts, provider.Host())
	}
	return hosts
}

func providerOf(host string) (llmproxy.Provider, bool) {
	for _, provider := range llmproxy.Providers() {
		if provider.Host() == host {
			return provider, true
		}
	}
	return llmproxy.Provider{}, false
}

// KeyFor returns the key the host keeps for a session and a provider, empty when it keeps none.
type KeyFor func(sessionID string, provider llmproxy.Provider) (string, error)

// keyHeaders are the headers an agent sends its key in. Most send a bearer token, an Anthropic style
// client sends X-Api-Key, and a Gemini style one X-Goog-Api-Key.
var keyHeaders = []string{"Authorization", "X-Api-Key", "X-Goog-Api-Key"}

// keyParam is the parameter of the address a Gemini style client can send its key in, in place of a
// header.
const keyParam = "key"

// standInFrom finds the stand-in a session sent in place of a key: the session's own token, which some
// providers' clients only take with a prefix of the provider's. It returns the session and the header
// the stand-in came in, which is empty when it came in the address.
func standInFrom(r *http.Request) (sessionID, header string) {
	for _, header := range keyHeaders {
		if sessionID := sessionOfStandIn(strings.TrimPrefix(r.Header.Get(header), "Bearer ")); sessionID != "" {
			return sessionID, header
		}
	}
	return sessionOfStandIn(r.URL.Query().Get(keyParam)), ""
}

// sessionOfStandIn is the session a stand-in names, empty when value is no stand-in.
func sessionOfStandIn(value string) string {
	_, sessionID, _ := strings.Cut(value, llmproxy.AuthTokenPrefix)
	return sessionID
}

// Proxy answers VMs in the place of the providers.
type Proxy struct {
	ca        *authority
	logger    *slog.Logger
	transport http.RoundTripper
	// upstream is where a provider's requests go. Always the provider's own host, but for a test.
	upstream func(llmproxy.Provider) *url.URL
}

// New builds the proxy, with its certificate authority kept in dir.
func New(dir string, logger *slog.Logger) (*Proxy, error) {
	ca, err := loadOrCreateAuthority(dir)
	if err != nil {
		return nil, err
	}
	return &Proxy{
		ca:        ca,
		logger:    logger,
		transport: http.DefaultTransport.(*http.Transport).Clone(),
		upstream: func(provider llmproxy.Provider) *url.URL {
			return &url.URL{Scheme: "https", Host: provider.Host()}
		},
	}, nil
}

// CAPEM is the certificate a VM must trust to talk to the proxy.
func (p *Proxy) CAPEM() string { return string(p.ca.pem) }

// Serve answers one connection from a VM. The VM names the provider it wants in the TLS handshake, and
// any name that is not a provider's is refused, so the proxy is no way out to anywhere else. keyFor
// answers for the sessions on that VM. Nil keeps no keys.
func (p *Proxy) Serve(conn net.Conn, keyFor KeyFor) error {
	secure := tls.Server(conn, &tls.Config{
		MinVersion: tls.VersionTLS12,
		// HTTP/1.1 towards the VM keeps this to one request at a time on a connection. The provider is
		// still spoken to in whatever it offers.
		NextProtos: []string{"http/1.1"},
		GetCertificate: func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
			if _, ok := providerOf(hello.ServerName); !ok {
				return nil, fmt.Errorf("keyproxy: %q is not a provider", hello.ServerName)
			}
			return p.ca.certificateFor(hello.ServerName)
		},
	})
	_ = secure.SetDeadline(time.Now().Add(handshakeTimeLimit))
	if err := secure.Handshake(); err != nil {
		_ = conn.Close()
		return fmt.Errorf("keyproxy: refused a connection: %w", err)
	}
	_ = secure.SetDeadline(time.Time{})
	provider, _ := providerOf(secure.ConnectionState().ServerName)
	return llmproxy.ServeConn(secure, p.handler(provider, keyFor))
}

// handler sends one provider's requests on, with the key the host keeps in place of a stand-in.
func (p *Proxy) handler(provider llmproxy.Provider, keyFor KeyFor) http.Handler {
	proxy := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(p.upstream(provider))
			r.Out.Host = provider.Host()
			kept, ok := r.In.Context().Value(swapKey{}).(swap)
			if !ok {
				// The agent sent a key of its own, so the request goes on as it is.
				return
			}
			// A client can send its stand-in in the address as well as in a header, and none goes on.
			if query := r.Out.URL.Query(); sessionOfStandIn(query.Get(keyParam)) != "" {
				query.Set(keyParam, kept.key)
				r.Out.URL.RawQuery = query.Encode()
			}
			if kept.header == "" {
				return
			}
			for _, header := range keyHeaders {
				r.Out.Header.Del(header)
			}
			if kept.header == "Authorization" {
				r.Out.Header.Set(kept.header, "Bearer "+kept.key)
			} else {
				r.Out.Header.Set(kept.header, kept.key)
			}
		},
		Transport:     p.transport,
		FlushInterval: -1, // responses stream, so never buffer
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			p.logger.Warn("key proxy request failed", "provider", provider.Name, "err", err)
			writeError(w, http.StatusBadGateway, fmt.Errorf("deepcove could not reach %s: %w", provider.Name, err))
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sessionID, header := standInFrom(r)
		ctx := r.Context()
		keyIs := "the agent's own"
		if sessionID != "" {
			key, err := keyOf(keyFor, sessionID, provider)
			if err != nil {
				p.logger.Warn("key proxy request refused", "session", sessionID, "provider", provider.Name, "err", err)
				// Not a 5xx: a client would retry it, and no retry finds a key.
				writeError(w, http.StatusUnauthorized, err)
				return
			}
			ctx = contextWithSwap(ctx, swap{header: header, key: key})
			keyIs = "kept by the host"
		}
		p.logger.Info("key proxy request", "session", sessionID, "provider", provider.Name, "method", r.Method, "path", r.URL.Path, "key", keyIs)
		// Without this, Go closes the request when the response starts, which can cut both short.
		_ = http.NewResponseController(w).EnableFullDuplex()
		proxy.ServeHTTP(w, r.WithContext(ctx))
	})
}

// keyOf is the key for a session that sent a stand-in, which must find one.
func keyOf(keyFor KeyFor, sessionID string, provider llmproxy.Provider) (string, error) {
	key := ""
	if keyFor != nil {
		var err error
		if key, err = keyFor(sessionID, provider); err != nil {
			return "", err
		}
	}
	if key == "" {
		return "", noKeyError{provider: provider.Name}
	}
	return key, nil
}

// noKeyError is what a session is told when the node keeps no key for the provider it called. It is a
// whole sentence, since the person reads it as the agent's own error line.
type noKeyError struct{ provider string }

func (e noKeyError) Error() string {
	return "No " + e.provider + " key on this node. Add one in deepcove Settings, API keys, then send this again."
}

// swap is the key to put on a request, and the header the stand-in came in, empty for the address.
type swap struct {
	header string
	key    string
}

type swapKey struct{}

func contextWithSwap(ctx context.Context, to swap) context.Context {
	return context.WithValue(ctx, swapKey{}, to)
}

// writeError answers in the shape an agent expects, so the reason lands in its own error line.
func writeError(w http.ResponseWriter, status int, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]string{"type": "deepcove_key_proxy_error", "message": err.Error()},
	})
}
