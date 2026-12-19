package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type mcpTransport struct {
	base     http.RoundTripper
	endpoint *url.URL
	apiKey   string
}

func (t mcpTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if request.URL.Scheme != t.endpoint.Scheme || request.URL.Host != t.endpoint.Host ||
		request.URL.EscapedPath() != t.endpoint.EscapedPath() || request.URL.User != nil {
		return nil, errors.New("MCP request addressed outside the configured rokadoc endpoint")
	}
	withAuth := request.Clone(request.Context())
	withAuth.Header.Set("Authorization", "Bearer "+t.apiKey)
	return t.base.RoundTrip(withAuth)
}

func (c cli) runMCP(ctx context.Context, command string, args []string) error {
	call := command == "mcp call"
	var o requestOptions
	f := c.flags(command, "Use the official rokadoc Streamable HTTP MCP endpoint.")
	o.registerSpace(f)
	o.registerOutput(f, 2*time.Minute)
	var tool, input string
	var allowWrite bool
	if call {
		f.StringVar(&tool, "tool", "", "required tool name from mcp tools")
		f.StringVar(&input, "args-file", "", "JSON file containing tool arguments (defaults to {})")
		f.BoolVar(&allowWrite, "allow-write", false, "authorize a tool that may change data")
	}
	if err := parseFlags(f, args); err != nil {
		return ignoreHelp(err)
	}
	if err := o.validateSpace(false); err != nil {
		return err
	}
	if o.timeout <= 0 || call && strings.TrimSpace(tool) == "" {
		return usageError("specify a positive timeout and, for mcp call, a tool name")
	}
	arguments := json.RawMessage("{}")
	if input != "" {
		data, err := readInput(input)
		if err != nil {
			return err
		}
		if !isJSONObject(data) {
			return usageError("tool arguments must be a JSON object")
		}
		arguments = data
	}
	ctx, cancel := context.WithTimeout(ctx, o.timeout)
	defer cancel()
	return withOutput(c.out, o.output, func(out io.Writer) error {
		session, err := c.connectMCP(ctx, o)
		if err != nil {
			return err
		}
		defer session.Close()
		encoder := json.NewEncoder(out)
		encoder.SetIndent("", "  ")
		if !call {
			tools := make([]*mcp.Tool, 0)
			for item, err := range session.Tools(ctx, nil) {
				if err != nil {
					return errors.New("could not list rokadoc MCP tools")
				}
				tools = append(tools, item)
			}
			return writeMCPJSON(encoder, tools)
		}
		if !allowWrite {
			if err := requireReadOnlyTool(ctx, session, tool); err != nil {
				return err
			}
		}
		result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: arguments})
		if err != nil {
			return errors.New("rokadoc MCP tool request failed")
		}
		if err := writeMCPJSON(encoder, result); err != nil {
			return err
		}
		if result.IsError {
			return errors.New("rokadoc MCP tool reported an error")
		}
		return nil
	})
}

func (c cli) connectMCP(ctx context.Context, o requestOptions) (*mcp.ClientSession, error) {
	config, err := c.load()
	if err != nil {
		return nil, err
	}
	if o.spaceName != "" {
		o.spaceID, err = c.resolveSpace(ctx, config, o.spaceName)
		if err != nil {
			return nil, err
		}
	}
	path := "/mcp"
	if o.spaceID != "" {
		path += "/spaces/" + o.spaceID
	}
	target, err := requestURL(config, path, nil)
	if err != nil {
		return nil, err
	}
	httpClient := &http.Client{
		Transport:     mcpTransport{base: c.http.Transport, endpoint: target, apiKey: config.APIKey},
		CheckRedirect: c.http.CheckRedirect,
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "rokadoc-cli", Version: version}, &mcp.ClientOptions{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint: target.String(), HTTPClient: httpClient, DisableStandaloneSSE: true, MaxRetries: -1,
	}, nil)
	if err != nil {
		return nil, errors.New("could not connect to the rokadoc MCP endpoint. Check authorization, network access, and TLS")
	}
	return session, nil
}

func requireReadOnlyTool(ctx context.Context, session *mcp.ClientSession, name string) error {
	for tool, err := range session.Tools(ctx, nil) {
		if err != nil {
			return errors.New("could not verify the rokadoc MCP tool's read-only annotation")
		}
		if tool.Name != name {
			continue
		}
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
			return usageError("this MCP tool requires --allow-write")
		}
		return nil
	}
	return usageError("tool not found. See rokadoc-cli mcp tools")
}

func writeMCPJSON(encoder *json.Encoder, result any) error {
	if err := encoder.Encode(result); err != nil {
		return errors.New("could not write the rokadoc MCP response")
	}
	return nil
}
