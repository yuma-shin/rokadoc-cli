package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Synthetic proxy account. It does not identify a real proxy or user.
const (
	proxyHost   = "rokadoc.test"
	proxyUser   = "proxy-user"
	proxySecret = "proxy-secret"
)

// newProxyOnlyServer serves TLS for a reserved .test name that does not resolve,
// so a request reaches it only through the test proxy. Go never proxies loopback
// addresses, which is why the fixtures cannot use the usual 127.0.0.1 URL.
func newProxyOnlyServer(t *testing.T, handler http.Handler) *httptest.Server {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: proxyHost},
		DNSNames:              []string{proxyHost},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(handler)
	server.TLS = &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	server.EnableHTTP2 = true
	server.StartTLS()
	t.Cleanup(server.Close)
	_, port, err := net.SplitHostPort(server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	server.URL = "https://" + proxyHost + ":" + port
	return server
}

// connectProxy is a minimal HTTP CONNECT proxy that tunnels every target to upstream.
type connectProxy struct {
	*httptest.Server
	connects atomic.Int32
	mu       sync.Mutex
	targets  []string
	auth     []string
}

func newConnectProxy(t *testing.T, upstream string, reject bool) *connectProxy {
	t.Helper()
	p := &connectProxy{}
	p.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect {
			http.Error(w, "CONNECT only", http.StatusMethodNotAllowed)
			return
		}
		p.connects.Add(1)
		p.mu.Lock()
		p.targets = append(p.targets, r.Host)
		p.auth = append(p.auth, r.Header.Get("Proxy-Authorization"))
		p.mu.Unlock()
		if reject {
			w.Header().Set("Proxy-Authenticate", `Basic realm="test"`)
			w.WriteHeader(http.StatusProxyAuthRequired)
			return
		}
		backend, err := net.DialTimeout("tcp", upstream, 5*time.Second)
		if err != nil {
			http.Error(w, "upstream unavailable", http.StatusBadGateway)
			return
		}
		client, buffered, err := http.NewResponseController(w).Hijack()
		if err != nil {
			_ = backend.Close()
			return
		}
		if _, err := io.WriteString(client, "HTTP/1.1 200 Connection established\r\n\r\n"); err != nil {
			_ = client.Close()
			_ = backend.Close()
			return
		}
		go func() {
			_, _ = io.Copy(backend, buffered)
			_ = backend.Close()
		}()
		go func() {
			_, _ = io.Copy(client, backend)
			_ = client.Close()
		}()
	}))
	t.Cleanup(p.Close)
	return p
}

func (p *connectProxy) seen() (targets, auth []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.targets...), append([]string(nil), p.auth...)
}

// proxyURL embeds the synthetic proxy account, as users do for Basic proxy authentication.
func (p *connectProxy) proxyURL() string {
	return "http://" + proxyUser + ":" + proxySecret + "@" + strings.TrimPrefix(p.URL, "http://")
}

// invokeProxyCLI runs the CLI with every proxy variable cleared before env applies,
// so the developer's own proxy settings cannot change the result.
func invokeProxyCLI(t *testing.T, server *httptest.Server, dir string, env []string, args ...string) cliResult {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), executable, append([]string{"__rokadoc_contract_test"}, args...)...)
	cmd.WaitDelay = 30 * time.Second
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	cmd.Env = append(cmd.Environ(), "ROKADOC_SPEC_URL="+server.URL, "ROKADOC_SPEC_CA="+string(cert),
		"ROKADOC_USE_PROXY=", "HTTPS_PROXY=", "https_proxy=", "HTTP_PROXY=", "http_proxy=", "NO_PROXY=", "no_proxy=")
	if dir != "" {
		cmd.Env = append(cmd.Env, "ROKADOC_SPEC_STORE="+dir)
	}
	cmd.Env = append(cmd.Env, env...)
	return commandResult(t, cmd)
}

func leaksProxySecret(text string) bool {
	return strings.Contains(text, proxySecret) || strings.Contains(text, fixtureKey) || leaksToken(text)
}

func TestProxyOptIn_REQ_013(t *testing.T) {
	var apiCalls atomic.Int32
	server := newProxyOnlyServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		apiCalls.Add(1)
		if r.URL.Path != "/v1/user/spaces/join" || r.Header.Get("api-key") != fixtureKey || r.Header.Get("Proxy-Authorization") != "" {
			t.Errorf("unexpected API request %s", r.URL.Path)
		}
		io.WriteString(w, jsonOutput)
	}))
	upstream := server.Listener.Addr().String()
	target := strings.TrimPrefix(server.URL, "https://")
	wantAuth := "Basic " + base64.StdEncoding.EncodeToString([]byte(proxyUser+":"+proxySecret))

	t.Run("opted in uses HTTPS_PROXY", func(t *testing.T) {
		apiCalls.Store(0)
		proxy := newConnectProxy(t, upstream, false)
		got := invokeProxyCLI(t, server, "", []string{"ROKADOC_USE_PROXY=1", "HTTPS_PROXY=" + proxy.proxyURL()}, "spaces", "list")
		if got.code != 0 || got.stdout != jsonOutput || got.stderr != "" || leaksProxySecret(got.stdout+got.stderr) {
			t.Fatalf("exit %d, stdout %q, stderr %q", got.code, got.stdout, got.stderr)
		}
		targets, auth := proxy.seen()
		if len(targets) == 0 || apiCalls.Load() != 1 {
			t.Fatalf("CONNECT %d, API calls %d; want the request tunnelled through the proxy", len(targets), apiCalls.Load())
		}
		for i := range targets {
			if targets[i] != target || auth[i] != wantAuth {
				t.Errorf("CONNECT %q with authorization %t; want %q with the proxy account", targets[i], auth[i] == wantAuth, target)
			}
		}
	})

	for _, tc := range []struct {
		name, reason string
		env          []string
	}{
		{"unset ignores HTTPS_PROXY", "", nil},
		{"zero ignores HTTPS_PROXY", "", []string{"ROKADOC_USE_PROXY=0"}},
		{"NO_PROXY connects directly", "proxy", []string{"ROKADOC_USE_PROXY=1", "NO_PROXY=" + proxyHost}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			apiCalls.Store(0)
			proxy := newConnectProxy(t, upstream, false)
			env := append([]string{"HTTPS_PROXY=" + proxy.proxyURL()}, tc.env...)
			got := invokeProxyCLI(t, server, "", env, "spaces", "list")
			// The test name does not resolve, so only the proxy could have reached the server.
			if got.code != 1 || got.stdout != "" || leaksProxySecret(got.stdout+got.stderr) {
				t.Errorf("exit %d, stdout %q, stderr %q", got.code, got.stdout, got.stderr)
			}
			if proxy.connects.Load() != 0 || apiCalls.Load() != 0 {
				t.Errorf("CONNECT %d, API calls %d; want a direct connection", proxy.connects.Load(), apiCalls.Load())
			}
			if strings.Contains(got.stderr, "HTTPS_PROXY") != (tc.reason == "proxy") {
				t.Errorf("stderr %q: the proxy hint must appear only when the proxy is enabled", got.stderr)
			}
		})
	}

	t.Run("proxy rejection hides the account", func(t *testing.T) {
		apiCalls.Store(0)
		proxy := newConnectProxy(t, upstream, true)
		got := invokeProxyCLI(t, server, "", []string{"ROKADOC_USE_PROXY=1", "HTTPS_PROXY=" + proxy.proxyURL()}, "spaces", "list")
		if got.code != 1 || got.stdout != "" || !strings.Contains(got.stderr, "HTTPS_PROXY") || leaksProxySecret(got.stderr) ||
			strings.Contains(got.stderr, proxy.URL) {
			t.Errorf("exit %d, stderr %q", got.code, got.stderr)
		}
		if proxy.connects.Load() == 0 || apiCalls.Load() != 0 {
			t.Errorf("CONNECT %d, API calls %d", proxy.connects.Load(), apiCalls.Load())
		}
	})
}

func TestProxySettingsValidation_REQ_013(t *testing.T) {
	server := newProxyOnlyServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("unexpected API request") }))
	for _, tc := range []struct {
		name, want string
		code       int
		env        []string
	}{
		{"unknown opt-in value", "ROKADOC_USE_PROXY", 2, []string{"ROKADOC_USE_PROXY=true"}},
		{"malformed proxy URL", "HTTPS_PROXY", 1, []string{"ROKADOC_USE_PROXY=1", "HTTPS_PROXY=http://" + proxyUser + ":" + proxySecret + "@[::1"}},
		{"unsupported proxy scheme", "HTTPS_PROXY", 1, []string{"ROKADOC_USE_PROXY=1", "HTTPS_PROXY=socks5://" + proxyUser + ":" + proxySecret + "@127.0.0.1:1080"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// An empty store fails with exit 1 if the CLI reads credentials before the proxy check.
			got := invokeProxyCLI(t, server, t.TempDir(), tc.env, "spaces", "list")
			if got.code != tc.code || got.stdout != "" || !strings.Contains(got.stderr, tc.want) || leaksProxySecret(got.stderr) {
				t.Errorf("exit %d, stderr %q", got.code, got.stderr)
			}
			for _, args := range [][]string{{"--help"}, {"spaces", "list", "--help"}, {"--version"}} {
				if help := invokeProxyCLI(t, server, t.TempDir(), tc.env, args...); help.code != 0 || help.stdout == "" {
					t.Errorf("%v: exit %d; help and version must not depend on network settings", args, help.code)
				}
			}
		})
	}
	help := invokeProxyCLI(t, server, "", nil, "--help")
	if help.code != 0 || !strings.Contains(help.stdout, "ROKADOC_USE_PROXY=1") || !strings.Contains(help.stdout, "NO_PROXY") {
		t.Errorf("--help does not document the proxy opt-in: %q", help.stdout)
	}
}

func TestProxyURLForms_REQ_013(t *testing.T) {
	for value, want := range map[string]bool{
		"proxy.example.test:8080":                            true, // Go reads a value without a scheme as http://.
		"127.0.0.1:8080":                                     true,
		"http://proxy.example.test:8080":                     true,
		"https://proxy.example.test":                         true,
		"http://user:" + proxySecret + "@proxy.example.test": true,
		"socks5://proxy.example.test:1080":                   false,
		"http://":                                            false,
		"http://user:" + proxySecret + "@[::1":               false,
		"http://proxy.example.test\n":                        false,
	} {
		transport := newHTTPClient().Transport.(*http.Transport)
		env := map[string]string{proxyOptIn: "1", "https_proxy": value}
		if err := configureProxy(transport, func(key string) string { return env[key] }); (err == nil) != want || (transport.Proxy != nil) != want {
			t.Errorf("%q: error %v, proxy set %t", value, err, transport.Proxy != nil)
		} else if err != nil && strings.Contains(err.Error(), proxySecret) {
			t.Errorf("%q: the error shows the proxy URL", value)
		}
	}
}

func TestProxyOIDC_REQ_013(t *testing.T) {
	var server *httptest.Server
	var polls, apiCalls atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/idp/.well-known/openid-configuration", discoveryHandler(&server))
	mux.HandleFunc("/device", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"device_code": "device-123", "user_code": fixtureUserCode, "verification_uri": server.URL + "/verify", "expires_in": 60, "interval": 1})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		if polls.Add(1) == 1 {
			writeJSON(w, 400, map[string]string{"error": "authorization_pending"})
			return
		}
		writeJSON(w, 200, freshTokenResponse())
	})
	mux.HandleFunc("/v1/user/spaces/join", func(w http.ResponseWriter, r *http.Request) {
		apiCalls.Add(1)
		if r.Header.Get("Authorization") != "Bearer "+freshAccess {
			t.Error("expected the OIDC bearer token")
		}
		io.WriteString(w, jsonOutput)
	})
	server = newProxyOnlyServer(t, mux)
	proxy := newConnectProxy(t, server.Listener.Addr().String(), false)
	env := []string{"ROKADOC_USE_PROXY=1", "HTTPS_PROXY=" + proxy.proxyURL()}

	dir := t.TempDir()
	login := invokeProxyCLI(t, server, dir, env, "auth", "login", "--method", "oidc", "--base-url", server.URL, "--issuer", server.URL+"/idp",
		"--client-id", fixtureClient, "--scope", fixtureScope, "--device-code", "--timeout", "30s")
	if login.code != 0 || login.stdout != "" || !strings.Contains(login.stderr, fixtureUserCode) || leaksProxySecret(login.stderr) {
		t.Fatalf("login exit %d, stderr %q", login.code, login.stderr)
	}
	got := invokeProxyCLI(t, server, dir, env, "spaces", "list")
	if got.code != 0 || got.stdout != jsonOutput || got.stderr != "" || leaksProxySecret(got.stdout+got.stderr) {
		t.Fatalf("exit %d, stderr %q", got.code, got.stderr)
	}
	if polls.Load() != 2 || apiCalls.Load() != 1 || proxy.connects.Load() < 2 {
		t.Errorf("token polls %d, API calls %d, CONNECT %d; want IdP and API traffic through the proxy", polls.Load(), apiCalls.Load(), proxy.connects.Load())
	}
}
