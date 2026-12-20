package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-keyring/keyring"
	"golang.org/x/oauth2"
)

const (
	// The Windows Credential Manager limits a credential blob to 2560 bytes,
	// and Entra ID tokens can exceed that, so tokens are split across entries.
	tokenPartSize    = 2048
	maxTokenParts    = 16
	maxTokenLength   = 16 << 10
	maxIDPResponse   = 1 << 20
	tokenEarlyExpiry = 2 * time.Minute
	offlineAccess    = "offline_access"
	reloginHint      = "Run rokadoc-cli auth login --method oidc again"
)

// oidcConfig is the non-secret part of an OIDC sign-in, stored with the Base URL.
type oidcConfig struct {
	Issuer   string `json:"issuer"`
	ClientID string `json:"client_id"`
	Scope    string `json:"scope"`
	TokenURL string `json:"token_url"`
}

func (o oidcConfig) valid() bool {
	_, issuerErr := validateBaseURL(o.Issuer)
	return issuerErr == nil && validClientID(o.ClientID) && validScope(o.Scope) && validEndpoint(o.TokenURL)
}

// oidcBinding identifies the Base URL and IdP settings that a token belongs to.
func (c credentials) oidcBinding() string {
	data, _ := json.Marshal(struct {
		BaseURL string     `json:"base_url"`
		OIDC    oidcConfig `json:"oidc"`
	}{c.BaseURL, c.OIDC})
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// oidcToken is cached in the OS keyring between invocations.
type oidcToken struct {
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token,omitempty"`
	Expiry       time.Time `json:"expiry"`
	// Binding identifies the configuration that obtained the token; see oidcBinding.
	Binding string `json:"binding"`
}

func (t oidcToken) valid() bool {
	return validToken(t.AccessToken) && (t.RefreshToken == "" || validToken(t.RefreshToken))
}

func validToken(value string) bool { return len(value) <= maxTokenLength && validAPIKey(value) }

func validClientID(value string) bool { return len(value) <= 256 && validAPIKey(value) }

// validScope accepts RFC 6749 scope tokens separated by single spaces.
func validScope(value string) bool {
	if len(value) > 4096 || len(strings.Fields(value)) == 0 {
		return false
	}
	return strings.IndexFunc(value, func(r rune) bool { return r != ' ' && (r < 0x21 || r > 0x7e || r == '"' || r == '\\') }) == -1
}

// requestedScopes adds offline_access so that the IdP issues a refresh token.
func requestedScopes(scope string) []string {
	scopes := strings.Fields(scope)
	if !slices.Contains(scopes, offlineAccess) {
		scopes = append(scopes, offlineAccess)
	}
	return scopes
}

func validEndpoint(value string) bool {
	u, err := url.Parse(value)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.Fragment == "" &&
		!strings.Contains(value, "#") && strings.IndexFunc(value, func(r rune) bool { return r < 33 || r > 126 }) == -1
}

type tokenStore struct {
	get    func(part int) ([]byte, error)
	set    func(part int, data []byte) error
	remove func(part int) error
}

func osTokenStore() tokenStore {
	account := func(part int) string { return "oidc-token-" + strconv.Itoa(part) }
	return tokenStore{
		get:    func(part int) ([]byte, error) { return keyring.Get(keyringService, account(part)) },
		set:    func(part int, data []byte) error { return keyring.Set(keyringService, account(part), data) },
		remove: func(part int) error { return keyring.Delete(keyringService, account(part)) },
	}
}

func (s tokenStore) available() bool { return s.get != nil && s.set != nil && s.remove != nil }

func (s tokenStore) load() (oidcToken, error) {
	if !s.available() {
		return oidcToken{}, errors.New("the OIDC token store is unavailable")
	}
	var data []byte
	defer func() { clear(data) }()
	for part := 0; part < maxTokenParts; part++ {
		chunk, err := s.get(part)
		if errors.Is(err, keyring.ErrNotFound) {
			if part == 0 {
				return oidcToken{}, errors.New("the OIDC sign-in is missing. " + strings.Replace(reloginHint, " again", " in a terminal", 1))
			}
			break
		}
		if err != nil {
			return oidcToken{}, errors.New("could not read the OS keyring. Check that it is available and unlocked")
		}
		data = append(data, chunk...)
		clear(chunk)
	}
	var token oidcToken
	if json.Unmarshal(data, &token) != nil || !token.valid() {
		return oidcToken{}, errors.New("invalid OIDC sign-in in the OS keyring. " + reloginHint)
	}
	return token, nil
}

func (s tokenStore) save(token oidcToken) error {
	if !s.available() {
		return errors.New("the OIDC token store is unavailable")
	}
	if !token.valid() {
		return errors.New("the identity provider returned an invalid token")
	}
	// #nosec G117 -- This serialization is only passed to the OS keyring and its buffer is cleared below.
	data, err := json.Marshal(token)
	if err != nil {
		return errors.New("could not encode the OIDC sign-in")
	}
	defer clear(data)
	parts := (len(data) + tokenPartSize - 1) / tokenPartSize
	if parts > maxTokenParts {
		return errors.New("the OIDC token is too large to store")
	}
	for part := range parts {
		chunk := data[part*tokenPartSize : min(len(data), (part+1)*tokenPartSize)]
		if err := s.set(part, chunk); err != nil {
			return errors.New("could not save the OIDC sign-in to the OS keyring. Check that it is available and unlocked")
		}
	}
	return s.clearFrom(parts)
}

func (s tokenStore) clear() error {
	if !s.available() {
		return nil
	}
	return s.clearFrom(0)
}

// clearFrom removes parts left over from a longer token. The keyring reports
// no error for deleting an absent entry, so reads find the end of the token.
func (s tokenStore) clearFrom(first int) error {
	for part := first; part < maxTokenParts; part++ {
		_, err := s.get(part)
		if errors.Is(err, keyring.ErrNotFound) {
			return nil
		}
		if err != nil || s.remove(part) != nil {
			return errors.New("could not remove the OIDC sign-in from the OS keyring")
		}
	}
	return nil
}

// accessToken returns a cached access token or refreshes it with the saved refresh token.
func (c cli) accessToken(ctx context.Context, config credentials) (string, error) {
	cached, err := c.boundToken(ctx, config)
	if err != nil {
		return "", err
	}
	// Refresh early only when a refresh token can replace the access token.
	margin := tokenEarlyExpiry
	if cached.RefreshToken == "" {
		margin = 0
	}
	if time.Until(cached.Expiry) > margin {
		return cached.AccessToken, nil
	}
	if cached.RefreshToken == "" {
		return "", errors.New("the OIDC sign-in has expired. " + reloginHint)
	}
	fresh, err := c.refreshToken(ctx, config.OIDC, cached.RefreshToken)
	if err != nil {
		return "", err
	}
	fresh.Binding = cached.Binding
	if _, err := awaitResult(ctx, func() (struct{}, error) { return struct{}{}, c.tokens.save(fresh) }); err != nil {
		if ctx.Err() != nil {
			return "", err
		}
		// The previous refresh token remains usable; the next run refreshes again.
		fmt.Fprintln(c.errOut, "rokadoc-cli: warning: could not save the refreshed OIDC sign-in")
	}
	return fresh.AccessToken, nil
}

// boundToken loads the cached token only if the saved configuration obtained it.
// A sign-in interrupted between saving the token and the configuration must not
// send a token to another environment's Base URL or token endpoint.
func (c cli) boundToken(ctx context.Context, config credentials) (oidcToken, error) {
	cached, err := awaitResult(ctx, c.tokens.load)
	if err != nil {
		return oidcToken{}, err
	}
	if subtle.ConstantTimeCompare([]byte(cached.Binding), []byte(config.oidcBinding())) != 1 {
		return oidcToken{}, errors.New("the saved OIDC sign-in belongs to another configuration. " + reloginHint)
	}
	return cached, nil
}

// refreshToken sends the scope with the refresh grant, which Entra ID requires
// to issue a token for the rokadoc API instead of its default resource.
func (c cli) refreshToken(ctx context.Context, config oidcConfig, refresh string) (oidcToken, error) {
	form := url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {refresh},
		"client_id":     {config.ClientID},
		"scope":         {strings.Join(requestedScopes(config.Scope), " ")},
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, config.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return oidcToken{}, errors.New("could not create the token refresh request")
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Accept", jsonType)
	response, err := c.http.Do(request)
	if err != nil {
		return oidcToken{}, identityNetworkError(ctx)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, maxIDPResponse))
	defer clear(body)
	if err != nil {
		return oidcToken{}, identityNetworkError(ctx)
	}
	if response.StatusCode != http.StatusOK {
		var failure struct {
			Code string `json:"error"`
		}
		_ = json.Unmarshal(body, &failure)
		return oidcToken{}, identityRejection("token refresh", failure.Code, response.StatusCode, true)
	}
	var result struct {
		AccessToken  string          `json:"access_token"`
		TokenType    string          `json:"token_type"`
		RefreshToken string          `json:"refresh_token"`
		ExpiresIn    json.RawMessage `json:"expires_in"`
	}
	if json.Unmarshal(body, &result) != nil || !strings.EqualFold(result.TokenType, "Bearer") {
		return oidcToken{}, errors.New("the identity provider returned an invalid token")
	}
	seconds, err := strconv.ParseInt(strings.Trim(string(result.ExpiresIn), `"`), 10, 64)
	if err != nil || seconds < 0 {
		seconds = 0
	}
	token := oidcToken{AccessToken: result.AccessToken, RefreshToken: result.RefreshToken, Expiry: time.Now().Add(time.Duration(min(seconds, 1<<31)) * time.Second)}
	if token.RefreshToken == "" {
		token.RefreshToken = refresh
	}
	if !token.valid() {
		return oidcToken{}, errors.New("the identity provider returned an invalid token")
	}
	return token, nil
}

func identityNetworkError(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return networkError(err)
	}
	return errors.New("could not reach the identity provider. Check network access and its TLS certificate" + proxyHint())
}

// identityRejection reports only a short OAuth error code; descriptions may echo request data.
func identityRejection(action, code string, status int, refresh bool) error {
	switch {
	case refresh && (code == "invalid_grant" || code == "interaction_required" || code == "login_required" || code == "consent_required"):
		return errors.New("the OIDC sign-in has expired or was revoked. " + reloginHint)
	case code == "access_denied":
		return errors.New("the sign-in was denied")
	case code == "expired_token":
		return errors.New("the device code expired before the sign-in completed")
	case len(code) > 0 && len(code) <= 64 && strings.IndexFunc(code, func(r rune) bool { return r != '_' && (r < 'a' || r > 'z') }) == -1:
		return fmt.Errorf("the identity provider rejected the %s (%s, HTTP %d)", action, code, status)
	}
	return fmt.Errorf("the identity provider rejected the %s (HTTP %d)", action, status)
}

func oauthError(ctx context.Context, action string, err error) error {
	if ctx.Err() != nil {
		return networkError(ctx.Err())
	}
	var rejected *oauth2.RetrieveError
	if errors.As(err, &rejected) {
		status := 0
		if rejected.Response != nil {
			status = rejected.Response.StatusCode
		}
		return identityRejection(action, rejected.ErrorCode, status, false)
	}
	return errors.New("could not complete the " + action + " with the identity provider. Check network access and its TLS certificate" + proxyHint())
}

type oidcProvider struct {
	authURL, tokenURL, deviceURL string
}

// discover reads the issuer's OpenID Provider Metadata and checks that it names the same issuer.
func (c cli) discover(ctx context.Context, issuer string) (oidcProvider, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, issuer+"/.well-known/openid-configuration", nil)
	if err != nil {
		return oidcProvider{}, errors.New("could not create the OIDC discovery request")
	}
	request.Header.Set("Accept", jsonType)
	response, err := c.http.Do(request)
	if err != nil {
		return oidcProvider{}, identityNetworkError(ctx)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return oidcProvider{}, fmt.Errorf("OIDC discovery failed with HTTP %d. Check the issuer URL", response.StatusCode)
	}
	var metadata struct {
		Issuer    string `json:"issuer"`
		AuthURL   string `json:"authorization_endpoint"`
		TokenURL  string `json:"token_endpoint"`
		DeviceURL string `json:"device_authorization_endpoint"`
	}
	if json.NewDecoder(io.LimitReader(response.Body, maxIDPResponse)).Decode(&metadata) != nil {
		if err := ctx.Err(); err != nil {
			return oidcProvider{}, networkError(err)
		}
		return oidcProvider{}, errors.New("the issuer returned an invalid OIDC discovery document")
	}
	if strings.TrimSuffix(metadata.Issuer, "/") != issuer {
		return oidcProvider{}, errors.New("the OIDC discovery document names a different issuer. Check the issuer URL")
	}
	for _, endpoint := range []string{metadata.AuthURL, metadata.TokenURL, metadata.DeviceURL} {
		if endpoint != "" && !validEndpoint(endpoint) {
			return oidcProvider{}, errors.New("the OIDC discovery document contains an endpoint that does not use HTTPS")
		}
	}
	if metadata.TokenURL == "" {
		return oidcProvider{}, errors.New("the OIDC discovery document has no token endpoint")
	}
	return oidcProvider{authURL: metadata.AuthURL, tokenURL: metadata.TokenURL, deviceURL: metadata.DeviceURL}, nil
}

// oauthContext makes oauth2 use the CLI transport and the operation deadline,
// including for requests that the library creates without a context.
func (c cli) oauthContext(ctx context.Context) context.Context {
	base := c.http.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	client := &http.Client{Transport: contextTransport{ctx, base}, CheckRedirect: c.http.CheckRedirect}
	return context.WithValue(ctx, oauth2.HTTPClient, client)
}

type contextTransport struct {
	ctx  context.Context
	base http.RoundTripper
}

func (t contextTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return t.base.RoundTrip(request.WithContext(t.ctx))
}

func tokenFromOAuth(token *oauth2.Token) (oidcToken, error) {
	result := oidcToken{AccessToken: token.AccessToken, RefreshToken: token.RefreshToken, Expiry: token.Expiry}
	if !strings.EqualFold(token.Type(), "Bearer") || !result.valid() {
		return oidcToken{}, errors.New("the identity provider returned an invalid token")
	}
	if result.Expiry.IsZero() {
		// Without a lifetime, use the token once and refresh it on the next run.
		result.Expiry = time.Now()
	}
	return result, nil
}

// deviceSignIn uses the OAuth 2.0 Device Authorization Grant (RFC 8628).
func (c cli) deviceSignIn(ctx context.Context, conf *oauth2.Config) (*oauth2.Token, error) {
	ctx = c.oauthContext(ctx)
	device, err := conf.DeviceAuth(ctx)
	if err != nil {
		return nil, oauthError(ctx, "device authorization", err)
	}
	if device.DeviceCode == "" || len(device.UserCode) == 0 || len(device.UserCode) > 64 || !validEndpoint(device.VerificationURI) {
		return nil, errors.New("the identity provider returned an invalid device authorization")
	}
	fmt.Fprintf(c.errOut, "To sign in, open %s and enter the code %s\n", terminalText(device.VerificationURI), terminalText(device.UserCode))
	token, err := conf.DeviceAccessToken(ctx, device)
	if err != nil && ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded) {
		// DeviceAccessToken stops polling at the device code's expiry.
		return nil, identityRejection("device sign-in", "expired_token", 0, false)
	}
	if err != nil {
		return nil, oauthError(ctx, "device sign-in", err)
	}
	return token, nil
}

type callbackResult struct{ code, failure string }

// browserSignIn uses the authorization code flow with PKCE and a loopback redirect (RFC 8252).
func (c cli) browserSignIn(ctx context.Context, conf *oauth2.Config) (*oauth2.Token, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, errors.New("could not listen on a loopback port for the sign-in redirect")
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listeners := []net.Listener{listener}
	// Browsers may resolve localhost to IPv6 first; IPv6 is optional.
	if ipv6, err := net.Listen("tcp", net.JoinHostPort("::1", strconv.Itoa(port))); err == nil {
		listeners = append(listeners, ipv6)
	}
	state, err := randomState()
	if err != nil {
		return nil, err
	}
	results := make(chan callbackResult, 1)
	server := &http.Server{
		Handler:           callbackHandler(state, results),
		ReadHeaderTimeout: 10 * time.Second,
		ErrorLog:          log.New(io.Discard, "", 0),
	}
	for _, l := range listeners {
		go func() { _ = server.Serve(l) }()
	}
	defer server.Close()

	conf.RedirectURL = "http://localhost:" + strconv.Itoa(port)
	verifier := oauth2.GenerateVerifier()
	authURL := conf.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier))
	fmt.Fprintf(c.errOut, "Opening a browser to sign in. If it does not open, visit this URL:\n%s\n", authURL)
	if c.openBrowser != nil && c.openBrowser(authURL) != nil {
		fmt.Fprintln(c.errOut, "Could not open a browser. Open the URL above manually.")
	}
	var result callbackResult
	select {
	case result = <-results:
	case <-ctx.Done():
		return nil, networkError(ctx.Err())
	}
	if result.failure != "" {
		return nil, identityRejection("sign-in", result.failure, http.StatusOK, false)
	}
	ctx = c.oauthContext(ctx)
	token, err := conf.Exchange(ctx, result.code, oauth2.VerifierOption(verifier))
	if err != nil {
		return nil, oauthError(ctx, "authorization code exchange", err)
	}
	return token, nil
}

func randomState() (string, error) {
	data := make([]byte, 32)
	if _, err := rand.Read(data); err != nil {
		return "", errors.New("could not generate a random sign-in state")
	}
	return base64.RawURLEncoding.EncodeToString(data), nil
}

func callbackHandler(state string, results chan<- callbackResult) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if r.Method != http.MethodGet || r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		query := r.URL.Query()
		// Ignore responses without the issued state so that other pages cannot end the sign-in.
		if subtle.ConstantTimeCompare([]byte(query.Get("state")), []byte(state)) != 1 {
			http.Error(w, "Invalid sign-in response.", http.StatusBadRequest)
			return
		}
		result := callbackResult{code: query.Get("code"), failure: query.Get("error")}
		if result.failure == "" && !validToken(result.code) {
			result.failure = "invalid_request"
		}
		message := "Sign-in complete. You can close this window and return to the terminal."
		if result.failure != "" {
			message = "Sign-in failed. Return to the terminal for details."
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, message)
		select {
		case results <- result:
		default:
		}
	})
}

// openSystemBrowser starts the user's browser without a shell.
func openSystemBrowser(target string) error {
	if !validEndpoint(target) {
		return errors.New("refusing to open a non-HTTPS URL")
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		// #nosec G204 -- The URL is a validated HTTPS endpoint passed as a single argument without a shell.
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", target)
	case "darwin":
		// #nosec G204 -- The URL is a validated HTTPS endpoint passed as a single argument without a shell.
		cmd = exec.Command("open", target)
	default:
		// #nosec G204 -- The URL is a validated HTTPS endpoint passed as a single argument without a shell.
		cmd = exec.Command("xdg-open", target)
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, nil, nil
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

type oidcLogin struct {
	baseURL, issuer, clientID, scope string
	device                           bool
	timeout                          time.Duration
}

func (c cli) loginOIDC(ctx context.Context, settings oidcLogin) error {
	if httpDebugAtStartup || unsafeHTTPDebug(os.Getenv("GODEBUG")) {
		return errors.New("disable HTTP/2 debugging in GODEBUG before signing in")
	}
	if settings.baseURL == "" || settings.issuer == "" || settings.clientID == "" || settings.scope == "" {
		var err error
		if settings, err = c.promptOIDC(settings); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, settings.timeout)
	defer cancel()
	provider, err := c.discover(ctx, settings.issuer)
	if err != nil {
		return err
	}
	conf := &oauth2.Config{
		ClientID: settings.clientID,
		Scopes:   requestedScopes(settings.scope),
		Endpoint: oauth2.Endpoint{AuthURL: provider.authURL, TokenURL: provider.tokenURL, DeviceAuthURL: provider.deviceURL, AuthStyle: oauth2.AuthStyleInParams},
	}
	var token *oauth2.Token
	switch {
	case settings.device && provider.deviceURL == "":
		return errors.New("the identity provider does not support the device authorization grant. Sign in without --device-code")
	case settings.device:
		token, err = c.deviceSignIn(ctx, conf)
	case provider.authURL == "":
		return errors.New("the identity provider has no authorization endpoint. Sign in with --device-code")
	default:
		token, err = c.browserSignIn(ctx, conf)
	}
	if err != nil {
		return err
	}
	signIn, err := tokenFromOAuth(token)
	if err != nil {
		return err
	}
	config := credentials{BaseURL: settings.baseURL, OIDC: oidcConfig{Issuer: settings.issuer, ClientID: settings.clientID, Scope: settings.scope, TokenURL: provider.tokenURL}}
	signIn.Binding = config.oidcBinding()
	// Save the token before the configuration that refers to it. If the second
	// write fails, the binding keeps the previous configuration from using it.
	if err := c.tokens.save(signIn); err != nil {
		return err
	}
	if err := c.save(config); err != nil {
		return err
	}
	fmt.Fprintln(c.errOut, "Saved the OIDC sign-in to the OS keyring.")
	return nil
}

// validateOIDCSettings checks values that were supplied before any prompt.
func validateOIDCSettings(settings *oidcLogin) error {
	if settings.baseURL != "" {
		u, err := validateBaseURL(settings.baseURL)
		if err != nil {
			return err
		}
		settings.baseURL = u.String()
	}
	if settings.issuer != "" {
		u, err := validateBaseURL(settings.issuer)
		if err != nil {
			return errors.New("the issuer URL must use HTTPS and omit credentials, query, and fragment")
		}
		settings.issuer = u.String()
	}
	if settings.clientID != "" && !validClientID(settings.clientID) {
		return errors.New("the client ID must contain printable ASCII without spaces")
	}
	if settings.scope != "" && !validScope(settings.scope) {
		return errors.New("the scope must contain space-separated OAuth scope values")
	}
	return nil
}
