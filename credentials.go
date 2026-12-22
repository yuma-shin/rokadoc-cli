package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"strings"

	"github.com/go-keyring/keyring"
	"golang.org/x/term"
)

const (
	keyringService = "rokadoc-cli"
	keyringAccount = "credentials"
	defaultBaseURL = "https://api.rokadoc.ntt.com"
)

type credentials struct {
	BaseURL string     `json:"base_url"`
	APIKey  string     `json:"api_key,omitempty"`
	OIDC    oidcConfig `json:"oidc,omitzero"`
	// accessToken is the OIDC bearer token for this invocation and is never stored here.
	accessToken string
}

func (c credentials) usesOIDC() bool { return c.OIDC != (oidcConfig{}) }

// net/http reads GODEBUG during initialization and checks for either substring,
// even if another entry later disables it. Changing the environment here is too late.
var httpDebugAtStartup = unsafeHTTPDebug(os.Getenv("GODEBUG"))

func unsafeHTTPDebug(debug string) bool {
	return strings.Contains(debug, "http2debug=1") || strings.Contains(debug, "http2debug=2")
}

func (c cli) requestCredentials(ctx context.Context) (credentials, error) {
	if httpDebugAtStartup || unsafeHTTPDebug(os.Getenv("GODEBUG")) {
		return credentials{}, errors.New("disable HTTP/2 debugging in GODEBUG before using the API")
	}
	release, err := c.lockCredentials(ctx)
	if err != nil {
		return credentials{}, err
	}
	defer release()
	config, err := awaitResult(ctx, c.load)
	if err != nil || !config.usesOIDC() {
		return config, err
	}
	config.accessToken, err = c.accessToken(ctx, config)
	if err != nil {
		return credentials{}, err
	}
	return config, nil
}

func (c cli) lockCredentials(ctx context.Context) (release func(), err error) {
	if c.credentialLock == nil {
		return func() {}, nil
	}
	select {
	case c.credentialLock <- struct{}{}:
		return func() { <-c.credentialLock }, nil
	case <-ctx.Done():
		return nil, networkError(ctx.Err())
	}
}

func validateBaseURL(value string) (*url.URL, error) {
	u, err := url.Parse(value)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		u.ForceQuery || u.RawQuery != "" || strings.Contains(value, "#") ||
		u.RawPath != "" || strings.ContainsAny(u.Path, "\\\r\n\t") {
		return nil, errors.New("the base URL must use HTTPS and omit credentials, query, and fragment")
	}
	u.Path = strings.TrimSuffix(u.Path, "/")
	if u.Path != "" && path.Clean(u.Path) != u.Path {
		return nil, errors.New("the base URL contains an invalid path")
	}
	return u, nil
}

func validAPIKey(key string) bool {
	return key != "" && strings.IndexFunc(key, func(r rune) bool { return r < 33 || r > 126 }) == -1
}

type credentialStore struct {
	get    func() ([]byte, error)
	set    func([]byte) error
	remove func() error
}

func osCredentialStore() credentialStore {
	return credentialStore{
		get:    func() ([]byte, error) { return keyring.Get(keyringService, keyringAccount) },
		set:    func(data []byte) error { return keyring.Set(keyringService, keyringAccount, data) },
		remove: func() error { return keyring.Delete(keyringService, keyringAccount) },
	}
}

func (s credentialStore) load() (credentials, error) {
	data, err := s.get()
	if errors.Is(err, keyring.ErrNotFound) {
		return credentials{}, errors.New("credentials are missing. Run rokadoc-cli auth login in a terminal")
	}
	if err != nil {
		return credentials{}, errors.New("could not read the OS keyring. Check that it is available and unlocked")
	}
	defer clear(data)
	var config credentials
	if json.Unmarshal(data, &config) != nil || !validMethod(config) {
		return credentials{}, errors.New("invalid keyring entry. Run rokadoc-cli auth login again")
	}
	if _, err := validateBaseURL(config.BaseURL); err != nil {
		return credentials{}, errors.New("invalid keyring entry. Run rokadoc-cli auth login again")
	}
	return config, nil
}

// validMethod accepts either an API key or an OIDC configuration, never both.
func validMethod(config credentials) bool {
	if config.usesOIDC() {
		return config.APIKey == "" && config.OIDC.valid()
	}
	return validAPIKey(config.APIKey)
}

func (c cli) loginAPIKey() error {
	config, err := c.readLogin()
	if err != nil {
		return err
	}
	if err := c.save(config); err != nil {
		return err
	}
	// A previous OIDC sign-in is no longer referenced; failing to remove it is harmless.
	_ = c.tokens.clear()
	fmt.Fprintln(c.errOut, "Saved credentials to the OS keyring.")
	return nil
}

func (s credentialStore) save(config credentials) error {
	// #nosec G117 -- This serialization is only passed to the OS keyring and its buffer is cleared below.
	data, err := json.Marshal(config)
	if err != nil {
		return errors.New("could not encode credentials")
	}
	defer clear(data)
	if err := s.set(data); err != nil {
		return errors.New("could not save credentials to the OS keyring. Check that it is available and unlocked")
	}
	return nil
}

func (c cli) readLogin() (config credentials, err error) {
	err = c.withTerminal("auth login requires a terminal for hidden input", func(terminal *term.Terminal) error {
		config, err = readLoginFields(terminal.ReadPassword)
		return err
	})
	return config, err
}

// withTerminal runs prompts on the controlling terminal and never waits on a pipe.
func (c cli) withTerminal(required string, prompt func(*term.Terminal) error) error {
	fd := int(os.Stdin.Fd())
	if c.errOut == nil || !term.IsTerminal(fd) || !term.IsTerminal(int(c.errOut.Fd())) {
		return errors.New(required)
	}
	state, err := term.MakeRaw(fd)
	if err != nil {
		return errors.New("could not enable terminal input")
	}
	defer term.Restore(fd, state)
	terminal := term.NewTerminal(struct {
		io.Reader
		io.Writer
	}{os.Stdin, c.errOut}, "")
	err = prompt(terminal)
	if err != nil {
		fmt.Fprint(c.errOut, "\r\n")
	}
	return err
}

// promptOIDC asks for the settings that were not given as flags. They are not secret.
func (c cli) promptOIDC(settings oidcLogin) (oidcLogin, error) {
	err := c.withTerminal("auth login --method oidc requires a terminal or the --base-url, --issuer, --client-id, and --scope flags", func(terminal *term.Terminal) error {
		read := func(prompt string) (string, error) {
			terminal.SetPrompt(prompt)
			line, err := terminal.ReadLine()
			if err != nil {
				return "", errors.New("input interrupted")
			}
			return strings.TrimSpace(line), nil
		}
		var err error
		settings, err = readOIDCFields(settings, read)
		return err
	})
	return settings, err
}

func readOIDCFields(settings oidcLogin, read func(string) (string, error)) (oidcLogin, error) {
	fields := []struct {
		value  *string
		prompt string
	}{
		{&settings.baseURL, "Base URL (Enter for " + defaultBaseURL + "): "},
		{&settings.issuer, "OIDC issuer URL: "},
		{&settings.clientID, "OIDC client ID: "},
		{&settings.scope, "Scope for the rokadoc API: "},
	}
	for _, field := range fields {
		if *field.value != "" {
			continue
		}
		value, err := read(field.prompt)
		if err != nil {
			return oidcLogin{}, err
		}
		if value == "" && field.value == &settings.baseURL {
			value = defaultBaseURL
		}
		if value == "" {
			return oidcLogin{}, errors.New("the OIDC settings must not be empty")
		}
		*field.value = value
	}
	if err := validateOIDCSettings(&settings); err != nil {
		return oidcLogin{}, err
	}
	return settings, nil
}

func readLoginFields(read func(string) (string, error)) (credentials, error) {
	base, err := read("Base URL (Enter for " + defaultBaseURL + "): ")
	if err != nil {
		return credentials{}, errors.New("input interrupted while reading the base URL")
	}
	if base == "" {
		base = defaultBaseURL
	}
	u, err := validateBaseURL(base)
	if err != nil {
		return credentials{}, err
	}
	key, err := read("API key: ")
	if err != nil {
		return credentials{}, errors.New("API key input interrupted")
	}
	if !validAPIKey(key) {
		return credentials{}, errors.New("API key must contain printable ASCII without spaces")
	}
	return credentials{BaseURL: u.String(), APIKey: key}, nil
}

func (s credentialStore) logout() error {
	if err := s.remove(); err != nil && !errors.Is(err, keyring.ErrNotFound) {
		return errors.New("could not remove credentials from the OS keyring")
	}
	return nil
}
