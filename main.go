package main

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strings"

	"golang.org/x/term"
)

//go:embed plugins/rokadoc/skills/rokadoc/scripts/cli-version.txt
var bundledVersion string

var version = strings.TrimSpace(bundledVersion)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	store := osCredentialStore()
	client := newHTTPClient()
	proxyErr := configureProxy(client.Transport.(*http.Transport), os.Getenv)
	app := cli{
		out:              os.Stdout,
		stdoutIsTerminal: term.IsTerminal(int(os.Stdout.Fd())),
		errOut:           os.Stderr,
		load:             store.load,
		save:             store.save,
		logout:           store.logout,
		tokens:           osTokenStore(),
		openBrowser:      openSystemBrowser,
		http:             client,
		proxyErr:         proxyErr,
	}
	code := runCommand(ctx, app, os.Args[1:])
	app.http.CloseIdleConnections()
	stop()
	os.Exit(code)
}

func runCommand(ctx context.Context, app cli, args []string) int {
	if err := app.run(ctx, args); err != nil {
		fmt.Fprintln(app.errOut, "rokadoc-cli:", err)
		var invalid usageError
		if errors.As(err, &invalid) {
			return 2
		}
		return 1
	}
	return 0
}

type cli struct {
	out              io.Writer
	stdoutIsTerminal bool
	errOut           *os.File
	load             func() (credentials, error)
	save             func(credentials) error
	logout           func() error
	tokens           tokenStore
	openBrowser      func(string) error
	http             *http.Client
	// proxyErr reports invalid proxy settings for any command that may connect.
	proxyErr error
	// credentialLock serializes credential access when calls run in parallel, so
	// that a rotated OIDC refresh token is used only once. Nil for one-shot commands.
	credentialLock chan struct{}
}
