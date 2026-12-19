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
)

//go:embed plugins/rokadoc/skills/rokadoc/scripts/cli-version.txt
var bundledVersion string

var version = strings.TrimSpace(bundledVersion)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	app := cli{out: os.Stdout, errOut: os.Stderr, load: loadCredentials, http: newHTTPClient()}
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
	out    io.Writer
	errOut *os.File
	load   func() (credentials, error)
	http   *http.Client
}
