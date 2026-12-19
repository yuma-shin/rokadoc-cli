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
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

type usageError string

func (e usageError) Error() string { return string(e) }

type parameter struct {
	name, value string
}

type parameters []parameter

var parameterName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*$`)

func (p *parameters) add(arg string) error {
	name, value, ok := strings.Cut(arg, "=")
	if !ok || !parameterName.MatchString(name) {
		return usageError("expected KEY=VALUE")
	}
	*p = append(*p, parameter{name, value})
	return nil
}

func (p parameters) has(name string) bool {
	for _, field := range p {
		if field.name == name {
			return true
		}
	}
	return false
}

func (p parameters) values() url.Values {
	values := make(url.Values)
	for _, field := range p {
		values.Add(field.name, field.value)
	}
	return values
}

type requestOptions struct {
	ids                                   map[string]*string
	query, queryFiles, form, texts, files parameters
	spaceID, spaceName, output, flowJSON  string
	timeout                               time.Duration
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
	if len(args) == 1 || isHelp(args[1]) {
		if c.help(args[0]) {
			return nil
		}
		return usageError("unknown command. See rokadoc-cli --help")
	}
	command := args[0] + " " + args[1]
	args = args[2:]
	switch command {
	case "auth login", "auth status", "auth logout":
		if len(args) == 1 && isHelp(args[0]) {
			fmt.Fprintln(c.out, "Usage: rokadoc-cli", command)
			return nil
		}
		if len(args) != 0 {
			return usageError("this command accepts no arguments")
		}
		switch command {
		case "auth login":
			return c.login()
		case "auth logout":
			return c.logout()
		default:
			if _, err := c.load(); err != nil {
				return err
			}
			fmt.Fprintln(c.out, "Credentials are configured in the OS keyring.")
			return nil
		}
	case "spaces id":
		return c.runSpaceID(ctx, args)
	case "mcp tools", "mcp call":
		return c.runMCP(ctx, command, args)
	}
	for _, endpoint := range endpoints {
		if endpoint.command == command {
			return c.runEndpoint(ctx, endpoint, args)
		}
	}
	return usageError("unknown command. See rokadoc-cli --help")
}

func isHelp(value string) bool { return value == "--help" || value == "-h" }

func (c cli) help(group string) bool {
	if group == "" {
		fmt.Fprintln(c.out, "Usage: rokadoc-cli <command> <action> [flags]\n\nCommands:")
	}
	commands := []struct{ name, summary string }{
		{"auth login", "Save the API key and Base URL in the OS keyring"},
		{"auth status", "Check for saved credentials"},
		{"auth logout", "Remove saved credentials"},
		{"spaces id", "Resolve an exact space name to its ID"},
		{"mcp tools", "List tools and their input schemas on the official MCP server"},
		{"mcp call", "Call a tool on the official MCP server"},
	}
	for _, e := range endpoints {
		commands = append(commands, struct{ name, summary string }{e.command, e.summary})
	}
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
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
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
	f.StringVar(&o.spaceID, "space-id", "", "rokadoc space ID")
	f.StringVar(&o.spaceName, "space-name", "", "resolve an exact space name before the request")
}

func (o *requestOptions) registerOutput(f *flag.FlagSet, timeout time.Duration) {
	f.StringVar(&o.output, "output", "", "write the response to a new file or use - for stdout")
	f.DurationVar(&o.timeout, "timeout", timeout, "time limit for the operation (e.g. 30s, 10m)")
}

func (c cli) runEndpoint(ctx context.Context, e endpoint, args []string) error {
	f := c.flags(e.command, fmt.Sprintf("%s\n%s %s", e.summary, e.method, e.path))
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
	timeout := 2 * time.Minute
	if e.multipart {
		f.Func("form", "multipart text field KEY=VALUE (repeat the key for array items)", o.form.add)
		f.Func("form-file", "multipart text field KEY=PATH read from a file without a filename part", o.texts.add)
		f.Func("file", "multipart file upload KEY=PATH", o.files.add)
		timeout = 10 * time.Minute
	}
	if e.accept == eventType {
		f.StringVar(&o.flowJSON, "flow-json", "", "read Agent Flow JSON from this file and encode it as encoded_flow")
	}
	f.Func("query", "API query parameter KEY=VALUE (repeat the key for array items)", o.query.add)
	f.Func("query-file", "API query parameter KEY=PATH read verbatim from a file", o.queryFiles.add)
	o.registerOutput(f, timeout)
	if err := parseFlags(f, args); err != nil {
		return ignoreHelp(err)
	}
	if err := o.prepare(e); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, o.timeout)
	defer cancel()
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

func (o *requestOptions) prepare(e endpoint) error {
	if o.timeout <= 0 {
		return usageError("--timeout must be positive")
	}
	if e.download && o.output == "" {
		return usageError("downloads require --output PATH or --output - for stdout")
	}
	for name, value := range o.ids {
		if !validPathValue(*value) {
			return usageError("missing or invalid --" + strings.ReplaceAll(name, "_", "-"))
		}
	}
	if err := o.validateSpace(e.space == spacePath); err != nil {
		return err
	}
	for _, input := range o.queryFiles {
		data, err := readInput(input.value)
		if err != nil {
			return err
		}
		o.query = append(o.query, parameter{input.name, string(data)})
	}
	if o.spaceID != "" || o.spaceName != "" {
		if o.query.has("space_id") || o.form.has("space_id") || o.texts.has("space_id") || o.files.has("space_id") {
			return usageError("use one space selector and remove duplicate space_id fields")
		}
	}
	if o.flowJSON != "" {
		if o.form.has("encoded_flow") || o.texts.has("encoded_flow") || o.files.has("encoded_flow") {
			return usageError("--flow-json and other encoded_flow inputs are mutually exclusive")
		}
		data, err := readInput(o.flowJSON)
		if err != nil {
			return err
		}
		if !isJSONObject(data) {
			return usageError("Agent Flow input must be a JSON object")
		}
		o.form = append(o.form, parameter{"encoded_flow", base64.StdEncoding.EncodeToString(data)})
	}
	for _, name := range e.required {
		switch {
		case !e.multipart && o.query.has(name), name == "upload_file" && o.files.has(name),
			e.multipart && name != "upload_file" && (o.form.has(name) || o.texts.has(name)):
			continue
		}
		return usageError("missing required API parameter " + name)
	}
	return nil
}

func (o requestOptions) validateSpace(required bool) error {
	if o.spaceID != "" && o.spaceName != "" {
		return usageError("--space-id and --space-name are mutually exclusive")
	}
	if o.spaceID != "" && !validPathValue(o.spaceID) {
		return usageError("invalid --space-id")
	}
	if required && o.spaceID == "" && o.spaceName == "" {
		return usageError("specify --space-id or --space-name")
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
	config, err := c.load()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	id, err := c.resolveSpace(ctx, config, *name)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintln(c.out, id); err != nil {
		return errors.New("could not write space ID")
	}
	return nil
}

func (c cli) requestEndpoint(ctx context.Context, e endpoint, o requestOptions, out io.Writer) error {
	config, err := c.load()
	if err != nil {
		return err
	}
	if o.spaceName != "" {
		o.spaceID, err = c.resolveSpace(ctx, config, o.spaceName)
		if err != nil {
			return err
		}
	}
	query := o.query.values()
	if o.spaceID != "" && e.space == spaceQuery {
		query.Set("space_id", o.spaceID)
	}
	if o.spaceID != "" && e.space == spaceForm {
		o.form = append(o.form, parameter{"space_id", o.spaceID})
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
	target, err := requestURL(config, strings.Join(parts, "/"), query)
	if err != nil {
		return err
	}
	accept := e.accept
	if accept == "" {
		accept = jsonType
	}
	if e.multipart {
		body, err := newMultipart(o.form, o.texts, o.files)
		if err != nil {
			return err
		}
		defer body.close()
		response, err := c.request(ctx, config, e.method, target, accept, "", body)
		return writeResponse(response, err, e, out)
	}
	var spaceHeaderValue string
	if e.space == spaceHeader {
		spaceHeaderValue = o.spaceID
	}
	response, err := c.request(ctx, config, e.method, target, accept, spaceHeaderValue, nil)
	return writeResponse(response, err, e, out)
}
