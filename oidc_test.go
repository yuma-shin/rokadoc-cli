package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-keyring/keyring"
)

// Synthetic OIDC values. They do not identify a real tenant, application, or user.
const (
	fixtureClient   = "rokadoc-test-client"
	fixtureScope    = "api://rokadoc-test/user_impersonation"
	fixtureAccess   = "fixture-access-token"
	fixtureRefresh  = "fixture-refresh-token"
	freshAccess     = "fresh-access-token"
	freshRefresh    = "fresh-refresh-token"
	fixtureUserCode = "WDJB-MJHT"
	statusOutput    = "Credentials are configured in the OS keyring.\nAuthentication method: "
)

// fileSecret backs one keyring entry with a file so subprocess tests never use the OS store.
func fileSecret(path string) (func() ([]byte, error), func([]byte) error, func() error) {
	get := func() ([]byte, error) {
		// #nosec G304 -- Tests choose the path inside their temporary directory.
		data, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			return nil, keyring.ErrNotFound
		}
		return data, err
	}
	set := func(data []byte) error { return os.WriteFile(path, data, 0o600) }
	remove := func() error {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	return get, set, remove
}

func specStores(dir string) (credentialStore, tokenStore) {
	var creds credentialStore
	creds.get, creds.set, creds.remove = fileSecret(filepath.Join(dir, "credentials"))
	part := func(i int) string { return filepath.Join(dir, "token-"+strconv.Itoa(i)) }
	tokens := tokenStore{
		get:    func(i int) ([]byte, error) { get, _, _ := fileSecret(part(i)); return get() },
		set:    func(i int, data []byte) error { _, set, _ := fileSecret(part(i)); return set(data) },
		remove: func(i int) error { _, _, remove := fileSecret(part(i)); return remove() },
	}
	return creds, tokens
}

// configureSpecStore replaces the OS keyring and the browser for subprocess tests.
func configureSpecStore(app *cli, dir string) {
	creds, tokens := specStores(dir)
	app.load, app.save, app.logout, app.tokens = creds.load, creds.save, creds.logout, tokens
	app.openBrowser = nil
	if os.Getenv("ROKADOC_SPEC_BROWSER") == "true" {
		// Act as the user's browser: follow the IdP redirect to the loopback callback.
		browser := &http.Client{Transport: app.http.Transport, Timeout: 10 * time.Second}
		app.openBrowser = func(target string) error {
			go func() {
				if response, err := browser.Get(target); err == nil {
					_ = response.Body.Close()
				}
			}()
			return nil
		}
	}
}

func invokeStoredCLI(t *testing.T, server *httptest.Server, dir string, env []string, args ...string) cliResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, executable, append([]string{"__rokadoc_contract_test"}, args...)...)
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	cmd.Env = append(cmd.Environ(), "ROKADOC_SPEC_URL="+server.URL, "ROKADOC_SPEC_CA="+string(cert), "ROKADOC_SPEC_STORE="+dir)
	cmd.Env = append(cmd.Env, env...)
	return commandResult(t, cmd)
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func freshTokenResponse() map[string]any {
	return map[string]any{"access_token": freshAccess, "token_type": "Bearer", "expires_in": 3600, "refresh_token": freshRefresh}
}

func requestsScopes(t *testing.T, scope string) {
	t.Helper()
	fields := strings.Fields(scope)
	if !slices.Contains(fields, fixtureScope) || !slices.Contains(fields, "offline_access") {
		t.Errorf("scope = %q, want the API scope and offline_access", scope)
	}
}

func discoveryHandler(server **httptest.Server) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		base := (*server).URL
		writeJSON(w, 200, map[string]string{
			"issuer":                        base + "/idp",
			"authorization_endpoint":        base + "/authorize",
			"token_endpoint":                base + "/token",
			"device_authorization_endpoint": base + "/device",
		})
	}
}

func leaksToken(text string) bool {
	for _, secret := range []string{fixtureAccess, fixtureRefresh, freshAccess, freshRefresh, "auth-code", "device-123"} {
		if strings.Contains(text, secret) {
			return true
		}
	}
	return false
}

func TestOIDCBearerRefresh_REQ_012(t *testing.T) {
	var tokenCalls, apiCalls atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		tokenCalls.Add(1)
		if err := r.ParseForm(); err != nil || r.Method != http.MethodPost {
			t.Error("expected a form POST")
		}
		if r.PostForm.Get("grant_type") != "refresh_token" || r.PostForm.Get("refresh_token") != fixtureRefresh ||
			r.PostForm.Get("client_id") != fixtureClient || r.PostForm.Has("client_secret") || r.Header.Get("Authorization") != "" {
			t.Errorf("unexpected refresh request: %v", r.PostForm)
		}
		requestsScopes(t, r.PostForm.Get("scope"))
		writeJSON(w, 200, freshTokenResponse())
	})
	mux.HandleFunc("/v1/user/spaces/join", func(w http.ResponseWriter, r *http.Request) {
		apiCalls.Add(1)
		if r.Header.Get("Authorization") != "Bearer "+freshAccess || r.Header.Get("api-key") != "" {
			t.Error("expected only the OIDC bearer token")
		}
		io.WriteString(w, jsonOutput)
	})
	server := httptest.NewTLSServer(mux)
	defer server.Close()

	dir := t.TempDir()
	creds, tokens := specStores(dir)
	config := credentials{BaseURL: server.URL, OIDC: oidcConfig{Issuer: server.URL + "/idp", ClientID: fixtureClient, Scope: fixtureScope, TokenURL: server.URL + "/token"}}
	if err := creds.save(config); err != nil {
		t.Fatal(err)
	}
	if err := tokens.save(oidcToken{AccessToken: fixtureAccess, RefreshToken: fixtureRefresh, Expiry: time.Now().Add(-time.Minute), Binding: config.oidcBinding()}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		got := invokeStoredCLI(t, server, dir, nil, "spaces", "list")
		if got.code != 0 || got.stdout != jsonOutput || got.stderr != "" || leaksToken(got.stdout+got.stderr) {
			t.Fatalf("exit %d, stderr %q", got.code, got.stderr)
		}
	}
	if tokenCalls.Load() != 1 || apiCalls.Load() != 2 {
		t.Errorf("token calls %d, API calls %d; want a single refresh reused by the second run", tokenCalls.Load(), apiCalls.Load())
	}
	stored, err := tokens.load()
	if err != nil || stored.AccessToken != freshAccess || stored.RefreshToken != freshRefresh || time.Until(stored.Expiry) < 50*time.Minute || stored.Binding != config.oidcBinding() {
		t.Error("refreshed token was not saved")
	}
	status := invokeStoredCLI(t, server, dir, nil, "auth", "status")
	if status.code != 0 || status.stdout != statusOutput+"oidc\n" {
		t.Errorf("auth status = %d %q", status.code, status.stdout)
	}
}

func TestOIDCRefreshFailure_REQ_012(t *testing.T) {
	for _, tc := range []struct {
		name   string
		tokens bool
		status int
		body   map[string]any
		want   string
	}{
		{name: "revoked", tokens: true, status: 400, body: map[string]any{"error": "invalid_grant", "error_description": fixtureRefresh}, want: "auth login --method oidc"},
		{name: "server error", tokens: true, status: 500, body: map[string]any{"error": fixtureRefresh}, want: "HTTP 500"},
		{name: "invalid token", tokens: true, status: 200, body: map[string]any{"access_token": "bad token", "token_type": "Bearer", "expires_in": 3600}, want: "invalid token"},
		{name: "wrong type", tokens: true, status: 200, body: map[string]any{"access_token": freshAccess, "token_type": "mac", "expires_in": 3600}, want: "invalid token"},
		{name: "missing sign-in", want: "auth login --method oidc"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, tc.status, tc.body) })
			mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { t.Error("API called without a valid token") })
			server := httptest.NewTLSServer(mux)
			defer server.Close()
			dir := t.TempDir()
			creds, tokens := specStores(dir)
			config := credentials{BaseURL: server.URL, OIDC: oidcConfig{Issuer: server.URL + "/idp", ClientID: fixtureClient, Scope: fixtureScope, TokenURL: server.URL + "/token"}}
			if err := creds.save(config); err != nil {
				t.Fatal(err)
			}
			if tc.tokens {
				if err := tokens.save(oidcToken{AccessToken: fixtureAccess, RefreshToken: fixtureRefresh, Expiry: time.Now(), Binding: config.oidcBinding()}); err != nil {
					t.Fatal(err)
				}
			}
			got := invokeStoredCLI(t, server, dir, nil, "spaces", "list")
			if got.code != 1 || got.stdout != "" || !strings.Contains(got.stderr, tc.want) || leaksToken(got.stderr) || strings.Contains(got.stderr, "bad token") {
				t.Errorf("exit %d, stderr %q", got.code, got.stderr)
			}
		})
	}
}

// An interrupted sign-in to another environment must not pair its tokens with the
// previous configuration, which would send them to the previous Base URL or IdP.
func TestOIDCTokenBoundToConfiguration_REQ_012(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		t.Errorf("request with tokens from another configuration: %s", r.URL.Path)
	}))
	defer server.Close()
	dir := t.TempDir()
	creds, tokens := specStores(dir)
	previous := credentials{BaseURL: server.URL, OIDC: oidcConfig{Issuer: server.URL + "/idp", ClientID: fixtureClient, Scope: fixtureScope, TokenURL: server.URL + "/token"}}
	next := credentials{BaseURL: "https://rokadoc.example.invalid", OIDC: oidcConfig{Issuer: "https://idp.example.invalid", ClientID: "other-client", Scope: fixtureScope, TokenURL: "https://idp.example.invalid/token"}}
	if previous.oidcBinding() == next.oidcBinding() || previous.oidcBinding() == "" {
		t.Fatal("bindings must identify the configuration")
	}
	if err := creds.save(previous); err != nil {
		t.Fatal(err)
	}
	for _, expiry := range []time.Time{time.Now().Add(time.Hour), time.Now().Add(-time.Hour)} {
		if err := tokens.save(oidcToken{AccessToken: freshAccess, RefreshToken: freshRefresh, Expiry: expiry, Binding: next.oidcBinding()}); err != nil {
			t.Fatal(err)
		}
		for _, args := range [][]string{{"spaces", "list"}, {"auth", "status"}} {
			got := invokeStoredCLI(t, server, dir, nil, args...)
			if got.code != 1 || got.stdout != "" || !strings.Contains(got.stderr, "auth login --method oidc") || leaksToken(got.stderr) {
				t.Errorf("%v: exit %d, stderr %q", args, got.code, got.stderr)
			}
		}
	}
	if requests.Load() != 0 {
		t.Error("tokens reached the previous environment")
	}
}

// Without a refresh token, the access token stays usable until its actual expiry.
func TestOIDCAccessWithoutRefresh_REQ_012(t *testing.T) {
	var apiCalls atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) { t.Error("refresh attempted without a refresh token") })
	mux.HandleFunc("/v1/user/spaces/join", func(w http.ResponseWriter, r *http.Request) {
		apiCalls.Add(1)
		if r.Header.Get("Authorization") != "Bearer "+fixtureAccess {
			t.Error("expected the cached access token")
		}
		io.WriteString(w, jsonOutput)
	})
	server := httptest.NewTLSServer(mux)
	defer server.Close()
	dir := t.TempDir()
	creds, tokens := specStores(dir)
	config := credentials{BaseURL: server.URL, OIDC: oidcConfig{Issuer: server.URL + "/idp", ClientID: fixtureClient, Scope: fixtureScope, TokenURL: server.URL + "/token"}}
	if err := creds.save(config); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		lifetime time.Duration
		ok       bool
	}{{time.Minute, true}, {-time.Second, false}} {
		if err := tokens.save(oidcToken{AccessToken: fixtureAccess, Expiry: time.Now().Add(tc.lifetime), Binding: config.oidcBinding()}); err != nil {
			t.Fatal(err)
		}
		got := invokeStoredCLI(t, server, dir, nil, "spaces", "list")
		if tc.ok && (got.code != 0 || got.stdout != jsonOutput) {
			t.Errorf("unexpired token rejected: exit %d, stderr %q", got.code, got.stderr)
		}
		if !tc.ok && (got.code != 1 || !strings.Contains(got.stderr, "auth login --method oidc")) {
			t.Errorf("expired token accepted: exit %d, stderr %q", got.code, got.stderr)
		}
	}
	if apiCalls.Load() != 1 {
		t.Errorf("API calls = %d, want 1", apiCalls.Load())
	}
}

func TestOIDCDeviceLogin_REQ_012(t *testing.T) {
	var server *httptest.Server
	var polls atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/idp/.well-known/openid-configuration", discoveryHandler(&server))
	mux.HandleFunc("/device", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil || r.Method != http.MethodPost || r.PostForm.Get("client_id") != fixtureClient {
			t.Error("unexpected device authorization request")
		}
		requestsScopes(t, r.PostForm.Get("scope"))
		writeJSON(w, 200, map[string]any{"device_code": "device-123", "user_code": fixtureUserCode, "verification_uri": server.URL + "/verify", "expires_in": 60, "interval": 1})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil || r.PostForm.Get("grant_type") != "urn:ietf:params:oauth:grant-type:device_code" ||
			r.PostForm.Get("device_code") != "device-123" || r.PostForm.Get("client_id") != fixtureClient {
			t.Errorf("unexpected device token request: %v", r.PostForm)
		}
		if polls.Add(1) == 1 {
			writeJSON(w, 400, map[string]string{"error": "authorization_pending"})
			return
		}
		writeJSON(w, 200, freshTokenResponse())
	})
	server = httptest.NewTLSServer(mux)
	defer server.Close()

	dir := t.TempDir()
	got := invokeStoredCLI(t, server, dir, nil, "auth", "login", "--method", "oidc", "--base-url", server.URL, "--issuer", server.URL+"/idp",
		"--client-id", fixtureClient, "--scope", fixtureScope, "--device-code", "--timeout", "30s")
	if got.code != 0 || got.stdout != "" || !strings.Contains(got.stderr, fixtureUserCode) || !strings.Contains(got.stderr, server.URL+"/verify") || leaksToken(got.stderr) {
		t.Fatalf("exit %d, stderr %q", got.code, got.stderr)
	}
	creds, tokens := specStores(dir)
	want := credentials{BaseURL: server.URL, OIDC: oidcConfig{Issuer: server.URL + "/idp", ClientID: fixtureClient, Scope: fixtureScope, TokenURL: server.URL + "/token"}}
	if config, err := creds.load(); err != nil || config != want {
		t.Errorf("saved configuration = %+v, %v", config, err)
	}
	if stored, err := tokens.load(); err != nil || stored.AccessToken != freshAccess || stored.RefreshToken != freshRefresh || stored.Binding != want.oidcBinding() {
		t.Error("device sign-in token was not saved for the saved configuration")
	}
	status := invokeStoredCLI(t, server, dir, nil, "auth", "status")
	if status.code != 0 || status.stdout != statusOutput+"oidc\n" {
		t.Errorf("auth status = %d %q", status.code, status.stdout)
	}
	if logout := invokeStoredCLI(t, server, dir, nil, "auth", "logout"); logout.code != 0 {
		t.Errorf("auth logout = %d", logout.code)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Errorf("logout left %d keyring entries", len(entries))
	}
}

func TestOIDCDeviceExpiry_REQ_012(t *testing.T) {
	var server *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("/idp/.well-known/openid-configuration", discoveryHandler(&server))
	mux.HandleFunc("/device", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"device_code": "device-123", "user_code": fixtureUserCode, "verification_uri": server.URL + "/verify", "expires_in": 2, "interval": 1})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 400, map[string]string{"error": "authorization_pending"})
	})
	server = httptest.NewTLSServer(mux)
	defer server.Close()
	dir := t.TempDir()
	got := invokeStoredCLI(t, server, dir, nil, "auth", "login", "--method", "oidc", "--base-url", server.URL, "--issuer", server.URL+"/idp",
		"--client-id", fixtureClient, "--scope", fixtureScope, "--device-code", "--timeout", "30s")
	if got.code != 1 || !strings.Contains(got.stderr, "device code expired") {
		t.Errorf("exit %d, stderr %q", got.code, got.stderr)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Error("expired device sign-in saved keyring entries")
	}
}

func TestOIDCBrowserLogin_REQ_012(t *testing.T) {
	for _, approve := range []bool{true, false} {
		t.Run(strconv.FormatBool(approve), func(t *testing.T) {
			var server *httptest.Server
			var mu sync.Mutex
			var challenge, redirect string
			mux := http.NewServeMux()
			mux.HandleFunc("/idp/.well-known/openid-configuration", discoveryHandler(&server))
			mux.HandleFunc("/authorize", func(w http.ResponseWriter, r *http.Request) {
				q := r.URL.Query()
				target, err := url.Parse(q.Get("redirect_uri"))
				if err != nil || target.Scheme != "http" || target.Hostname() != "localhost" || target.Port() == "" || q.Get("response_type") != "code" ||
					q.Get("client_id") != fixtureClient || q.Get("code_challenge_method") != "S256" || len(q.Get("code_challenge")) != 43 || len(q.Get("state")) < 32 {
					t.Errorf("unexpected authorization request: %v", q)
					http.Error(w, "bad request", 400)
					return
				}
				requestsScopes(t, q.Get("scope"))
				mu.Lock()
				challenge, redirect = q.Get("code_challenge"), q.Get("redirect_uri")
				mu.Unlock()
				// A forged callback without the issued state must not complete the sign-in.
				forged, err := (&http.Client{Timeout: 5 * time.Second}).Get(redirect + "/?code=forged&state=wrong")
				if err != nil || forged.StatusCode != http.StatusBadRequest {
					t.Error("callback accepted a forged state")
				}
				if err == nil {
					forged.Body.Close()
				}
				result := url.Values{"state": {q.Get("state")}}
				if approve {
					result.Set("code", "auth-code")
				} else {
					result.Set("error", "access_denied")
					result.Set("error_description", fixtureRefresh)
				}
				http.Redirect(w, r, redirect+"/?"+result.Encode(), http.StatusFound)
			})
			mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
				if err := r.ParseForm(); err != nil {
					t.Error(err)
				}
				mu.Lock()
				defer mu.Unlock()
				digest := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
				if r.PostForm.Get("grant_type") != "authorization_code" || r.PostForm.Get("code") != "auth-code" || r.PostForm.Get("client_id") != fixtureClient ||
					r.PostForm.Get("redirect_uri") != redirect || base64.RawURLEncoding.EncodeToString(digest[:]) != challenge || r.PostForm.Has("client_secret") {
					t.Errorf("unexpected code exchange: %v", r.PostForm)
				}
				writeJSON(w, 200, freshTokenResponse())
			})
			server = httptest.NewTLSServer(mux)
			defer server.Close()

			dir := t.TempDir()
			got := invokeStoredCLI(t, server, dir, []string{"ROKADOC_SPEC_BROWSER=true"}, "auth", "login", "--method", "oidc", "--base-url", server.URL,
				"--issuer", server.URL+"/idp", "--client-id", fixtureClient, "--scope", fixtureScope, "--timeout", "20s")
			creds, tokens := specStores(dir)
			config, loadErr := creds.load()
			stored, tokenErr := tokens.load()
			if leaksToken(got.stdout + got.stderr) {
				t.Error("sign-in output contains a token or code")
			}
			if approve {
				if got.code != 0 || got.stdout != "" || !strings.Contains(got.stderr, server.URL+"/authorize?") || loadErr != nil || config.OIDC.ClientID != fixtureClient ||
					tokenErr != nil || stored.AccessToken != freshAccess {
					t.Errorf("exit %d, stderr %q", got.code, got.stderr)
				}
			} else if got.code != 1 || !strings.Contains(got.stderr, "denied") || loadErr == nil || tokenErr == nil {
				t.Errorf("exit %d, stderr %q", got.code, got.stderr)
			}
		})
	}
}

func TestOIDCLoginValidation_REQ_012(t *testing.T) {
	var server *httptest.Server
	var requests atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/other/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		writeJSON(w, 200, map[string]string{"issuer": server.URL + "/idp", "token_endpoint": server.URL + "/token", "device_authorization_endpoint": server.URL + "/device"})
	})
	mux.HandleFunc("/plain/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		writeJSON(w, 200, map[string]string{"issuer": server.URL + "/plain", "token_endpoint": "http://example.invalid/token", "device_authorization_endpoint": server.URL + "/device"})
	})
	mux.HandleFunc("/nodevice/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		writeJSON(w, 200, map[string]string{"issuer": server.URL + "/nodevice", "token_endpoint": server.URL + "/token"})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { requests.Add(1); http.NotFound(w, r) })
	server = httptest.NewTLSServer(mux)
	defer server.Close()
	oidc := func(issuer string, extra ...string) []string {
		args := []string{"auth", "login", "--method", "oidc", "--base-url", server.URL, "--issuer", issuer, "--client-id", fixtureClient, "--scope", fixtureScope, "--device-code"}
		return append(args, extra...)
	}
	for _, args := range [][]string{
		{"auth", "login", "--issuer", server.URL},
		{"auth", "login", "--device-code"},
		{"auth", "login", "--method", "saml"},
		{"auth", "login", "--method", "oidc", "extra"},
		{"auth", "login", "--method", "oidc", "--issuer", "http://example.invalid"},
		{"auth", "login", "--method", "oidc", "--base-url", "https://example.invalid/?q=1"},
		{"auth", "login", "--method", "oidc", "--client-id", "bad client"},
		{"auth", "login", "--method", "oidc", "--scope", ""},
		{"auth", "login", "--method", "oidc", "--scope", "bad\"scope"},
		{"auth", "login", "--method", "oidc", "--timeout", "0s"},
	} {
		got := invokeStoredCLI(t, server, t.TempDir(), nil, args...)
		if got.code != 2 || got.stdout != "" || got.stderr == "" {
			t.Errorf("%v: exit %d, stderr %q", args, got.code, got.stderr)
		}
	}
	if requests.Load() != 0 {
		t.Error("invalid arguments reached the identity provider")
	}
	for issuer, want := range map[string]string{
		server.URL + "/other":    "issuer",
		server.URL + "/plain":    "HTTPS",
		server.URL + "/nodevice": "device",
		server.URL + "/missing":  "HTTP 404",
	} {
		dir := t.TempDir()
		got := invokeStoredCLI(t, server, dir, nil, oidc(issuer)...)
		if got.code != 1 || !strings.Contains(got.stderr, want) {
			t.Errorf("%s: exit %d, stderr %q", issuer, got.code, got.stderr)
		}
		if entries, _ := os.ReadDir(dir); len(entries) != 0 {
			t.Error("failed sign-in saved keyring entries")
		}
	}
	// Prompts for omitted settings need a terminal; a pipe must not wait for input.
	got := invokeStoredCLI(t, server, t.TempDir(), nil, "auth", "login", "--method", "oidc")
	if got.code != 1 || !strings.Contains(got.stderr, "terminal") {
		t.Errorf("non-interactive prompt: exit %d, stderr %q", got.code, got.stderr)
	}
	help := invokeStoredCLI(t, server, t.TempDir(), nil, "auth", "login", "--help")
	for _, flag := range []string{"-method", "-issuer", "-client-id", "-scope", "-device-code"} {
		if help.code != 0 || !strings.Contains(help.stdout, flag) {
			t.Errorf("auth login --help is missing %s", flag)
		}
	}
}

func TestTokenStoreParts_REQ_012(t *testing.T) {
	parts := map[int][]byte{}
	store := tokenStore{
		get: func(i int) ([]byte, error) {
			data, ok := parts[i]
			if !ok {
				return nil, keyring.ErrNotFound
			}
			return bytes.Clone(data), nil
		},
		set:    func(i int, data []byte) error { parts[i] = bytes.Clone(data); return nil },
		remove: func(i int) error { delete(parts, i); return nil },
	}
	if _, err := store.load(); err == nil || !strings.Contains(err.Error(), "auth login --method oidc") {
		t.Error("missing token accepted")
	}
	expiry := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	large := oidcToken{AccessToken: strings.Repeat("a", 5000), RefreshToken: strings.Repeat("r", 3000), Expiry: expiry}
	if err := store.save(large); err != nil {
		t.Fatal(err)
	}
	if len(parts) < 4 {
		t.Errorf("large token stored in %d parts", len(parts))
	}
	for _, data := range parts {
		// The Windows Credential Manager rejects blobs larger than 2560 bytes.
		if len(data) > tokenPartSize || len(data) > 2560 {
			t.Errorf("part has %d bytes", len(data))
		}
	}
	if got, err := store.load(); err != nil || got.AccessToken != large.AccessToken || got.RefreshToken != large.RefreshToken || !got.Expiry.Equal(expiry) {
		t.Error("large token round trip failed")
	}
	full := oidcToken{AccessToken: strings.Repeat("a", maxTokenLength), RefreshToken: strings.Repeat("r", 15000), Expiry: expiry}
	if err := store.save(full); err != nil {
		t.Fatal(err)
	}
	if got, err := store.load(); len(parts) != maxTokenParts || err != nil || got.RefreshToken != full.RefreshToken {
		t.Errorf("token in %d parts did not load: %v", len(parts), err)
	}
	small := oidcToken{AccessToken: fixtureAccess, RefreshToken: fixtureRefresh, Expiry: expiry}
	if err := store.save(small); err != nil {
		t.Fatal(err)
	}
	if got, err := store.load(); err != nil || len(parts) != 1 || got.AccessToken != fixtureAccess {
		t.Error("stale parts remained after a shorter token")
	}
	if err := store.save(oidcToken{AccessToken: strings.Repeat("a", 64<<10), Expiry: expiry}); err == nil {
		t.Error("oversized token accepted")
	}
	if got, err := store.load(); err != nil || got.AccessToken != fixtureAccess {
		t.Error("oversized token replaced the stored token")
	}
	for _, data := range []string{"{", `{"access_token":"a b","expiry":"2026-01-01T00:00:00Z"}`, `{"refresh_token":"x\n"}`} {
		parts = map[int][]byte{0: []byte(data)}
		if _, err := store.load(); err == nil {
			t.Errorf("invalid token entry accepted: %q", data)
		}
	}
	parts = map[int][]byte{0: []byte("x"), 1: []byte("y")}
	if err := store.clear(); err != nil || len(parts) != 0 {
		t.Error("clear left token parts")
	}
	failure := errors.New(fixtureRefresh)
	failing := tokenStore{
		get:    func(int) ([]byte, error) { return nil, failure },
		set:    func(int, []byte) error { return failure },
		remove: func(int) error { return failure },
	}
	_, readErr := failing.load()
	for _, err := range []error{readErr, failing.save(small), failing.clear()} {
		if err == nil || strings.Contains(err.Error(), fixtureRefresh) {
			t.Error("unsafe or missing token store diagnostic")
		}
	}
	if _, err := (tokenStore{}).load(); err == nil {
		t.Error("missing token store accepted")
	}
}

func TestOIDCCredentialEntries_REQ_012(t *testing.T) {
	var saved []byte
	store := credentialStore{
		get: func() ([]byte, error) {
			if saved == nil {
				return nil, keyring.ErrNotFound
			}
			return bytes.Clone(saved), nil
		},
		set:    func(data []byte) error { saved = bytes.Clone(data); return nil },
		remove: func() error { saved = nil; return nil },
	}
	want := credentials{BaseURL: "https://example.invalid", OIDC: oidcConfig{Issuer: "https://idp.example.invalid/tenant/v2.0", ClientID: fixtureClient, Scope: fixtureScope, TokenURL: "https://idp.example.invalid/tenant/oauth2/v2.0/token"}}
	if err := store.save(want); err != nil {
		t.Fatal(err)
	}
	if got, err := store.load(); err != nil || got != want {
		t.Error("OIDC credential round trip failed")
	}
	// Entries written by earlier versions contain only the Base URL and API key.
	saved = []byte(`{"base_url":"https://example.invalid","api_key":"` + fixtureKey + `"}`)
	if got, err := store.load(); err != nil || got != (credentials{BaseURL: "https://example.invalid", APIKey: fixtureKey}) {
		t.Error("API key entry from an earlier version was rejected")
	}
	valid := `"issuer":"https://idp.example.invalid","client_id":"c","scope":"s","token_url":"https://idp.example.invalid/token"`
	for _, data := range []string{
		`{"base_url":"https://example.invalid","api_key":"` + fixtureKey + `","oidc":{` + valid + `}}`,
		`{"base_url":"https://example.invalid","oidc":{"issuer":"https://idp.example.invalid","client_id":"c","scope":"s","token_url":"http://idp.example.invalid/token"}}`,
		`{"base_url":"https://example.invalid","oidc":{"issuer":"https://idp.example.invalid","client_id":"c","scope":"s"}}`,
		`{"base_url":"https://example.invalid","oidc":{"issuer":"https://idp.example.invalid","client_id":"a b","scope":"s","token_url":"https://idp.example.invalid/token"}}`,
		`{"base_url":"https://example.invalid","oidc":{"issuer":"http://idp.example.invalid","client_id":"c","scope":"s","token_url":"https://idp.example.invalid/token"}}`,
		`{"base_url":"http://example.invalid","oidc":{` + valid + `}}`,
	} {
		saved = []byte(data)
		if _, err := store.load(); err == nil {
			t.Errorf("invalid OIDC entry accepted: %s", data)
		}
	}
	for scope, ok := range map[string]bool{fixtureScope: true, "openid " + fixtureScope: true, "": false, " ": false, "a\"b": false, "a\\b": false, "文": false} {
		if validScope(scope) != ok {
			t.Errorf("validScope(%q) != %v", scope, ok)
		}
	}
	if got := requestedScopes(fixtureScope); !slices.Equal(got, []string{fixtureScope, "offline_access"}) {
		t.Errorf("requestedScopes = %v", got)
	}
	if got := requestedScopes("offline_access " + fixtureScope); !slices.Equal(got, []string{"offline_access", fixtureScope}) {
		t.Errorf("requestedScopes duplicated offline_access: %v", got)
	}
}
