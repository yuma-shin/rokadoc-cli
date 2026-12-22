package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode/utf8"
)

type usageError string

func (e usageError) Error() string { return string(e) }

type requestOptions struct {
	ids                                  map[string]*string
	query, form                          parameters
	spaceID, spaceName, output, flowJSON string
	timeout                              time.Duration
	// buffered marks output kept in memory by a caller that outlives the request.
	// The write must finish before the request returns.
	buffered bool
	// onEvent receives Agent Flow events in place of the raw stream.
	onEvent func(kind, payload string)
}

func (c cli) run(ctx context.Context, args []string) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" || args[0] == "help" && len(args) == 1 {
		c.help("")
		return nil
	}
	if len(args) == 1 && (args[0] == "version" || args[0] == "--version") {
		fmt.Fprintln(c.out, version)
		return nil
	}
	if args[0] == "help" {
		return c.run(ctx, append(append([]string{}, args[1:]...), "--help"))
	}
	if len(args) == 2 && args[0] == "version" && isHelp(args[1]) {
		fmt.Fprintln(c.out, "Usage: rokadoc-cli version (or rokadoc-cli --version)")
		return nil
	}
	if len(args) == 1 || isHelp(args[1]) {
		if c.help(args[0]) {
			return nil
		}
		return usageError("unknown command. See rokadoc-cli --help")
	}
	// Check the proxy settings before reading credentials; help needs no network.
	if c.proxyErr != nil && !(len(args) == 3 && isHelp(args[2])) {
		return c.proxyErr
	}
	command := args[0] + " " + args[1]
	args = args[2:]
	switch command {
	case "auth login":
		return c.runLogin(ctx, args)
	case "auth status", "auth logout":
		if len(args) == 1 && isHelp(args[0]) {
			fmt.Fprintln(c.out, "Usage: rokadoc-cli", command)
			return nil
		}
		if len(args) != 0 {
			return usageError("this command accepts no arguments")
		}
		if command == "auth logout" {
			if err := c.logout(); err != nil {
				return err
			}
			if err := c.tokens.clear(); err != nil {
				return err
			}
			fmt.Fprintln(c.errOut, "Removed local credentials from the OS keyring.")
			return nil
		}
		return c.status(ctx)
	case "spaces id":
		return c.runSpaceID(ctx, args)
	case mcpCommandName:
		return c.runMCP(ctx, args)
	}
	for _, endpoint := range endpoints {
		if endpoint.command == command {
			return c.runEndpoint(ctx, endpoint, args)
		}
	}
	return usageError("unknown command. See rokadoc-cli --help")
}

// runLogin keeps the API key prompt as the default and adds OIDC sign-in behind --method oidc.
func (c cli) runLogin(ctx context.Context, args []string) error {
	f := c.flags("auth login", "Save credentials in the OS keyring. The API key method prompts for the Base URL and API key.\n"+
		"The oidc method signs in through the identity provider in a browser with PKCE, or with --device-code on another device,\n"+
		"and prompts in a terminal for settings that are not given as flags.")
	method := f.String("method", "api-key", "authentication method: api-key or oidc")
	var settings oidcLogin
	f.StringVar(&settings.baseURL, "base-url", "", "rokadoc API Base URL (oidc only)")
	f.StringVar(&settings.issuer, "issuer", "", "OIDC issuer URL, e.g. https://login.microsoftonline.com/TENANT_ID/v2.0 (oidc only)")
	f.StringVar(&settings.clientID, "client-id", "", "OIDC client ID of the public client application (oidc only)")
	f.StringVar(&settings.scope, "scope", "", "space-separated scopes for the rokadoc API; offline_access is added (oidc only)")
	f.BoolVar(&settings.device, "device-code", false, "sign in with a code on another device instead of a local browser (oidc only)")
	f.DurationVar(&settings.timeout, "timeout", 5*time.Minute, "time limit for the OIDC sign-in after the prompts (oidc only)")
	if err := parseFlags(f, args); err != nil {
		return ignoreHelp(err)
	}
	var oidcOnly []string
	f.Visit(func(flag *flag.Flag) {
		if flag.Name != "method" {
			oidcOnly = append(oidcOnly, flag.Name)
		}
	})
	switch *method {
	case "api-key":
		if len(oidcOnly) != 0 {
			return usageError("--" + oidcOnly[0] + " requires --method oidc")
		}
		return c.loginAPIKey()
	case "oidc":
	default:
		return usageError("--method must be api-key or oidc")
	}
	for _, name := range oidcOnly {
		if value := f.Lookup(name).Value.String(); value == "" {
			return usageError("--" + name + " must not be empty")
		}
	}
	if settings.timeout <= 0 {
		return usageError("--timeout must be positive")
	}
	if err := validateOIDCSettings(&settings); err != nil {
		return usageError(err.Error())
	}
	return c.loginOIDC(ctx, settings)
}

func (c cli) status(ctx context.Context) error {
	config, err := awaitResult(ctx, c.load)
	if err != nil {
		return err
	}
	method := "api-key"
	if config.usesOIDC() {
		if _, err := c.boundToken(ctx, config); err != nil {
			return err
		}
		method = "oidc"
	}
	fmt.Fprintln(c.out, "Credentials are configured in the OS keyring.")
	fmt.Fprintln(c.out, "Authentication method:", method)
	return nil
}

func isHelp(value string) bool { return value == "--help" || value == "-h" }

func (c cli) help(group string) bool {
	if group == "" {
		fmt.Fprintln(c.out, "Usage: rokadoc-cli <command> <action> [flags]\n\nCommands:")
	}
	commands := []struct{ name, summary string }{
		{"auth login", "Save an API key or OIDC sign-in and the Base URL in the OS keyring"},
		{"auth status", "Check for saved credentials"},
		{"auth logout", "Remove saved credentials"},
		{"spaces id", "Resolve an exact space name to its ID"},
	}
	for _, e := range endpoints {
		commands = append(commands, struct{ name, summary string }{e.command, e.summary})
	}
	commands = append(commands, struct{ name, summary string }{mcpCommandName, mcpSummary})
	found := false
	for _, command := range commands {
		if group == "" || strings.HasPrefix(command.name, group+" ") {
			fmt.Fprintf(c.out, "  %-23s %s\n", command.name, command.summary)
			found = true
		}
	}
	if group == "" {
		fmt.Fprintln(c.out, "  version                 Print the CLI version")
	}
	if found {
		fmt.Fprintln(c.out, "\nRun rokadoc-cli <command> <action> --help for flags.")
	}
	if group == "" {
		// Indented lines are commands; keep this note unindented for scripts that parse them.
		fmt.Fprintln(c.out, "\nThe CLI connects directly by default. Set ROKADOC_USE_PROXY=1 to use HTTPS_PROXY and NO_PROXY\nfor rokadoc and the OIDC identity provider.")
	}
	return found
}

func (c cli) flags(command, description string) *flag.FlagSet {
	f := flag.NewFlagSet(command, flag.ContinueOnError)
	f.SetOutput(io.Discard)
	f.Usage = func() {
		fmt.Fprintf(c.out, "Usage: rokadoc-cli %s [flags]\n\n%s\n\n", command, description)
		f.SetOutput(c.out)
		f.PrintDefaults()
		f.SetOutput(io.Discard)
	}
	return f
}

func parseFlags(f *flag.FlagSet, args []string) error {
	// flag calls Usage for both syntax errors and explicit help.
	showHelp := f.Usage
	f.Usage = func() {}
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			showHelp()
			return flag.ErrHelp
		}
		// The standard flag parser's error may quote a supplied value.
		return usageError("invalid flags. Run the command with --help")
	}
	if f.NArg() != 0 {
		return usageError("unexpected positional argument. Run the command with --help")
	}
	return nil
}

func (o *requestOptions) registerSpace(f *flag.FlagSet) {
	selector := func(dst *string) func(string) error {
		return func(value string) error {
			if strings.TrimSpace(value) == "" || o.spaceID != "" || o.spaceName != "" {
				return usageError("specify a single non-empty space selector")
			}
			*dst = value
			return nil
		}
	}
	f.Func("space-id", "rokadoc space ID (one non-empty selector only)", selector(&o.spaceID))
	f.Func("space-name", "resolve a non-empty exact space name before the request", selector(&o.spaceName))
}

func (o *requestOptions) registerOutput(f *flag.FlagSet, timeout time.Duration) {
	f.StringVar(&o.output, "output", "", "write to a new file or use - for stdout (redirect stdout for binary downloads)")
	f.DurationVar(&o.timeout, "timeout", timeout, "time limit for the operation (e.g. 30s, 10m)")
}

func (c cli) runEndpoint(ctx context.Context, e endpoint, args []string) error {
	f := c.flags(e.command, e.description())
	var o requestOptions
	o.ids = make(map[string]*string)
	for _, segment := range strings.Split(e.path, "/") {
		name, placeholder := pathParameter(segment)
		if placeholder && name != "space_id" {
			o.ids[name] = f.String(strings.ReplaceAll(name, "_", "-"), "", "required path parameter "+name)
		}
	}
	if e.space != "" {
		o.registerSpace(f)
	}
	if e.multipart {
		f.Func("form", "multipart text field KEY=VALUE (repeat the key for array items)", o.form.add(literal))
		f.Func("form-file", "multipart text field KEY=PATH read from a file without a filename part", o.form.add(textFile))
		f.Func("file", "multipart file upload KEY=PATH", o.form.add(uploadFile))
	}
	if e.accept == eventType {
		f.StringVar(&o.flowJSON, "flow-json", "", "read Agent Flow JSON from this file and encode it as encoded_flow")
	}
	f.Func("query", "API query parameter KEY=VALUE (repeat in array order, 16 MiB total encoded query)", o.query.add(literal))
	f.Func("query-file", "API query parameter KEY=PATH read verbatim from a file", o.query.add(textFile))
	o.registerOutput(f, e.timeout())
	if err := parseFlags(f, args); err != nil {
		return ignoreHelp(err)
	}
	if o.timeout <= 0 {
		return usageError("--timeout must be positive")
	}
	ctx, cancel := context.WithTimeout(ctx, o.timeout)
	defer cancel()
	if err := o.prepare(ctx, e); err != nil {
		return err
	}
	if e.download && c.stdoutIsTerminal && o.output == "-" {
		return usageError("cannot write a binary download to a terminal. Use --output PATH or redirect stdout")
	}
	if err := ctx.Err(); err != nil {
		return networkError(err)
	}
	return withOutput(c.out, o.output, func(out io.Writer) error {
		return c.requestEndpoint(ctx, e, o, out)
	})
}

func ignoreHelp(err error) error {
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	return err
}

func pathParameter(segment string) (string, bool) {
	return strings.Trim(segment, "{}"), strings.HasPrefix(segment, "{") && strings.HasSuffix(segment, "}")
}

func validPathValue(value string) bool {
	return strings.TrimSpace(value) != "" && value != "." && value != ".." &&
		!strings.ContainsAny(value, "/\\%") && strings.IndexFunc(value, func(r rune) bool { return r < 32 || r == 127 }) < 0
}

func (o *requestOptions) prepare(ctx context.Context, e endpoint) error {
	if e.download && o.output == "" {
		return usageError("downloads require --output PATH or --output - for stdout")
	}
	for name, value := range o.ids {
		if !validPathValue(*value) {
			return usageError("missing or invalid --" + strings.ReplaceAll(name, "_", "-"))
		}
	}
	if err := o.prepareSpace(ctx, e.space); err != nil {
		return err
	}
	if e.space == spaceQuery && o.spaceID != "" {
		o.query = append(o.query, parameter{name: "space_id", value: o.spaceID})
	}
	if err := o.query.prepareQuery(ctx); err != nil {
		return err
	}
	if o.flowJSON != "" {
		if o.form.has("encoded_flow", false) || o.form.has("encoded_flow", true) {
			return usageError("--flow-json and other encoded_flow inputs are mutually exclusive")
		}
		data, err := readInput(ctx, o.flowJSON, maxInputSize)
		if err != nil {
			return err
		}
		if !isJSONObject(data) {
			return usageError("Agent Flow input must be a JSON object")
		}
		o.form = append(o.form, parameter{name: "encoded_flow", value: base64.StdEncoding.EncodeToString(data)})
	}
	for _, name := range e.required {
		if (!e.multipart && o.query.has(name, false)) || (e.multipart && o.form.has(name, name == "upload_file")) {
			continue
		}
		return usageError("missing required API parameter " + name)
	}
	return nil
}

func isJSONObject(data []byte) bool {
	trimmed := bytes.TrimSpace(data)
	return len(trimmed) > 0 && trimmed[0] == '{' && utf8.Valid(data) && json.Valid(data)
}

func withOutput(stdout io.Writer, destination string, write func(io.Writer) error) (err error) {
	if destination == "" || destination == "-" {
		return write(stdout)
	}
	// #nosec G304 -- The caller selects the destination with --output; exclusive creation protects existing files.
	file, err := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return errors.New("could not create output file. Verify that the path is valid and unused")
	}
	defer func() {
		original, statErr := file.Stat()
		if closeErr := file.Close(); closeErr != nil && err == nil {
			err = errors.New("could not close output file")
		}
		if err != nil {
			// Remove only the file opened by this invocation.
			info, lookupErr := os.Lstat(destination)
			if statErr == nil && lookupErr == nil && os.SameFile(info, original) {
				if removeErr := os.Remove(destination); removeErr != nil {
					err = errors.Join(err, errors.New("could not remove incomplete output file"))
				}
			}
		}
	}()
	return write(file)
}

func (c cli) runSpaceID(ctx context.Context, args []string) error {
	f := c.flags("spaces id", "Resolve an exact space name and print its ID.")
	name := f.String("name", "", "required exact space name")
	timeout := f.Duration("timeout", 2*time.Minute, "time limit for the operation")
	if err := parseFlags(f, args); err != nil {
		return ignoreHelp(err)
	}
	if *name == "" || *timeout <= 0 {
		return usageError("specify --name and a positive timeout")
	}
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	config, err := c.requestCredentials(ctx)
	if err != nil {
		return err
	}
	id, err := c.resolveSpace(ctx, config, *name)
	if err != nil {
		return err
	}
	if c.stdoutIsTerminal {
		id = terminalText(id)
	}
	return writeOutput(ctx, c.out, true, func(w io.Writer) error {
		if _, err := fmt.Fprintln(w, id); err != nil {
			return errors.New("could not write space ID")
		}
		return nil
	})
}

func (c cli) requestEndpoint(ctx context.Context, e endpoint, o requestOptions, out io.Writer) error {
	config, err := c.requestCredentials(ctx)
	if err != nil {
		return err
	}
	if o.spaceName != "" {
		o.spaceID, err = c.resolveSpace(ctx, config, o.spaceName)
		if err != nil {
			return err
		}
	}
	if o.spaceName != "" && e.space == spaceQuery {
		// The resolved ID was unavailable during argument validation.
		o.query = append(o.query, parameter{name: "space_id", value: o.spaceID})
		if err := o.query.prepareQuery(ctx); err != nil {
			return err
		}
	}
	if o.spaceID != "" && e.space == spaceForm {
		o.form = append(o.form, parameter{name: "space_id", value: o.spaceID})
	}
	parts := strings.Split(e.path, "/")
	for i, part := range parts {
		if name, ok := pathParameter(part); ok {
			if name == "space_id" {
				parts[i] = o.spaceID
			} else {
				parts[i] = *o.ids[name]
			}
		}
	}
	target, err := requestURL(config, strings.Join(parts, "/"), o.query.values())
	if err != nil {
		return err
	}
	accept := e.accept
	if accept == "" {
		accept = jsonType
	}
	stdout := !o.buffered && (o.output == "" || o.output == "-")
	display := c.stdoutIsTerminal && stdout
	if e.multipart {
		body, err := newMultipart(ctx, o.form)
		if err != nil {
			return err
		}
		defer body.close()
		response, err := c.request(ctx, config, e.method, target, accept, "", body)
		return writeResponse(ctx, response, err, e, out, display, stdout, o.onEvent)
	}
	var spaceHeaderValue string
	if e.space == spaceHeader {
		spaceHeaderValue = o.spaceID
	}
	response, err := c.request(ctx, config, e.method, target, accept, spaceHeaderValue, nil)
	return writeResponse(ctx, response, err, e, out, display, stdout, o.onEvent)
}
