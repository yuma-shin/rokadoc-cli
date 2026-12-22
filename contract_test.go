package main

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const (
	fixtureKey = "rokadoc-test-key"
	spaceID    = "space-123"
	spaceName  = "設計チーム"
	flowJSON   = `{"message":"要約して","agent_nodes":[],"edges":[]}`
	jsonOutput = "{\"fixture\":true}\n"
	flowOutput = "data: {\"type\":\"final_output\"}\n\ndata: [DONE]\n\n"
)

// The subprocess uses the production CLI and HTTP transport. These two fixtures
// replace the account stored in the OS keyring and the trust anchor for loopback TLS.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "__rokadoc_contract_test" {
		client := newHTTPClient()
		roots := x509.NewCertPool()
		if !roots.AppendCertsFromPEM([]byte(os.Getenv("ROKADOC_SPEC_CA"))) {
			fmt.Fprintln(os.Stderr, "missing test server certificate")
			os.Exit(99)
		}
		client.Transport.(*http.Transport).TLSClientConfig.RootCAs = roots
		proxyErr := configureProxy(client.Transport.(*http.Transport), os.Getenv)
		app := cli{proxyErr: proxyErr, out: os.Stdout, stdoutIsTerminal: os.Getenv("ROKADOC_SPEC_TERMINAL") == "true", errOut: os.Stderr, http: client, load: func() (credentials, error) {
			return credentials{BaseURL: os.Getenv("ROKADOC_SPEC_URL"), APIKey: fixtureKey}, nil
		}}
		if dir := os.Getenv("ROKADOC_SPEC_STORE"); dir != "" {
			configureSpecStore(&app, dir)
		}
		os.Exit(runCommand(context.Background(), app, os.Args[2:]))
	}
	os.Exit(m.Run())
}

type cliResult struct {
	code           int
	stdout, stderr string
}

func invokeCLI(t *testing.T, server *httptest.Server, args ...string) cliResult {
	t.Helper()
	return invokeCLIWithOutput(t, server, false, args...)
}

func invokeCLIWithOutput(t *testing.T, server *httptest.Server, terminal bool, args ...string) cliResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, executable, append([]string{"__rokadoc_contract_test"}, args...)...)
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	cmd.Env = append(cmd.Environ(), "ROKADOC_SPEC_URL="+server.URL, "ROKADOC_SPEC_CA="+string(cert), "ROKADOC_SPEC_TERMINAL="+strconv.FormatBool(terminal))
	return commandResult(t, cmd)
}

func commandResult(t *testing.T, cmd *exec.Cmd) cliResult {
	t.Helper()
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	result := cliResult{stdout: stdout.String(), stderr: stderr.String()}
	var status *exec.ExitError
	if errors.As(err, &status) {
		result.code = status.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return result
}

// The method, path, field names, and responses below are independently transcribed
// from the rokadoc API reference and the reference implementation of spaces/join.
// https://docs.rokadoc.ntt.com/docs/api/
// https://github.com/yuma-shin/rokadoc-mcp-server
func TestRESTCommandContracts_REQ_001(t *testing.T) {
	input := filepath.Join(t.TempDir(), "input.pdf")
	flowFile := filepath.Join(t.TempDir(), "flow.json")
	writeFixture(t, input, "%PDF-test\x00\r\n")
	writeFixture(t, flowFile, flowJSON)
	spaceQuery := url.Values{"space_id": {spaceID}}
	withSpace := []string{"--space-id", spaceID}
	conversionID := []string{"--conversion-id", "conversion-123"}
	cases := []struct {
		name, method, path  string
		args                []string
		query, form         url.Values
		spaceHeader, file   string
		contentType, output string
	}{
		{name: "spaces list", method: "GET", path: "/v1/user/spaces/join"},
		{name: "conversion create", method: "POST", path: "/v1/api/conversions", args: append([]string{"--file", "upload_file=" + input, "--form", "from_page=2"}, withSpace...), form: url.Values{"from_page": {"2"}, "space_id": {spaceID}}, file: "%PDF-test\x00\r\n"},
		{name: "conversion list", method: "GET", path: "/v1/user/conversions", args: append([]string{"--query", "page=2"}, withSpace...), query: url.Values{"page": {"2"}, "space_id": {spaceID}}},
		{name: "conversion status", method: "GET", path: "/v1/user/conversions/conversion-123/status", args: append(conversionID, withSpace...), query: spaceQuery},
		{name: "conversion document", method: "GET", path: "/v1/user/conversions/conversion-123/document", args: append(conversionID, withSpace...), query: spaceQuery},
		{name: "conversion pdf", method: "GET", path: "/v1/user/conversions/conversion-123/downloadpdf", args: append(append([]string{"--output", "-"}, conversionID...), withSpace...), query: spaceQuery, contentType: "application/pdf", output: "%PDF-test\n"},
		{name: "conversion jpeg", method: "GET", path: "/v1/user/conversions/conversion-123/part/jpeg", args: append(append([]string{"--output", "-", "--query", "page_number=3"}, conversionID...), withSpace...), query: url.Values{"page_number": {"3"}, "space_id": {spaceID}}, contentType: "image/jpeg", output: "\xff\xd8\xff\xd9"},
		{name: "conversion delete", method: "DELETE", path: "/v1/user/conversions/conversion-123", args: conversionID},
		{name: "tag list", method: "GET", path: "/v1/user/conversions/conversion-123/tags", args: append(conversionID, withSpace...), query: spaceQuery},
		{name: "tag add", method: "POST", path: "/v1/user/conversions/conversion-123/tags", args: append(append([]string{"--form", "tag_name=設計"}, conversionID...), withSpace...), form: url.Values{"tag_name": {"設計"}, "space_id": {spaceID}}},
		{name: "tag delete", method: "DELETE", path: "/v1/user/conversions/conversion-123/tags", args: append(append([]string{"--form", "tag_name=設計"}, conversionID...), withSpace...), form: url.Values{"tag_name": {"設計"}, "space_id": {spaceID}}},
		{name: "storage usage", method: "GET", path: "/v1/user/storage/usage", args: withSpace, query: spaceQuery},
		{name: "search query", method: "GET", path: "/v1/api/search", args: append([]string{"--query", "message=設計 & 運用", "--query", "tags_filter=a", "--query", "tags_filter=b"}, withSpace...), query: url.Values{"message": {"設計 & 運用"}, "tags_filter": {"a", "b"}, "space_id": {spaceID}}},
		{name: "search rag", method: "POST", path: "/v1/api/rag", args: append([]string{"--form", "message=手順", "--form", "chatlog_id=chat-123"}, withSpace...), form: url.Values{"message": {"手順"}, "chatlog_id": {"chat-123"}, "space_id": {spaceID}}},
		{name: "chat list", method: "GET", path: "/v1/user/chatlog", args: withSpace, query: spaceQuery},
		{name: "chat get", method: "GET", path: "/v1/user/chatlog/chat-123", args: append([]string{"--chatlog-id", "chat-123"}, withSpace...), query: spaceQuery},
		{name: "chat update", method: "PUT", path: "/v1/user/chatlog/chat-123", args: append([]string{"--chatlog-id", "chat-123", "--form", "chatlog_title=設計"}, withSpace...), form: url.Values{"chatlog_title": {"設計"}, "space_id": {spaceID}}},
		{name: "chat feedback", method: "PUT", path: "/v1/user/chatlog/message/message-123", args: []string{"--message-id", "message-123", "--form", "feedback=good"}, form: url.Values{"feedback": {"good"}}},
		{name: "knowledge list", method: "GET", path: "/v1/user/knowledge", args: withSpace, query: spaceQuery},
		{name: "knowledge create", method: "POST", path: "/v1/api/knowledge", args: append([]string{"--form", "title=設計", "--form", "content=本文"}, withSpace...), form: url.Values{"title": {"設計"}, "content": {"本文"}, "space_id": {spaceID}}},
		{name: "knowledge update", method: "PUT", path: "/v1/api/knowledge/knowledge-123", args: append([]string{"--knowledge-id", "knowledge-123", "--form", "title=設計", "--form-file", "content=" + flowFile}, withSpace...), form: url.Values{"title": {"設計"}, "content": {flowJSON}, "space_id": {spaceID}}},
		{name: "knowledge delete", method: "DELETE", path: "/v1/api/knowledge/knowledge-123", args: append([]string{"--knowledge-id", "knowledge-123"}, withSpace...), spaceHeader: spaceID},
		{name: "workflow list", method: "GET", path: "/v1/user/agent-workflow-presets"},
		{name: "workflow list-space", method: "GET", path: "/v1/space/space-123/agent-workflow-presets", args: withSpace},
		{name: "workflow get", method: "GET", path: "/v1/api/agent-workflow-presets/preset-123", args: []string{"--preset-id", "preset-123"}},
		{name: "workflow run", method: "POST", path: "/v1/api/agentflow", args: append([]string{"--flow-json", flowFile}, withSpace...), form: url.Values{"encoded_flow": {base64.StdEncoding.EncodeToString([]byte(flowJSON))}, "space_id": {spaceID}}, contentType: "text/event-stream", output: flowOutput},
		{name: "workflow attachment", method: "GET", path: "/v1/api/agentflow/message/message-123/attachments/attachment-123", args: append([]string{"--message-id", "message-123", "--attachment-id", "attachment-123", "--output", "-"}, withSpace...), query: spaceQuery, contentType: "application/octet-stream", output: "\x00attachment"},
		{name: "workflow export", method: "GET", path: "/v1/api/artifacts/artifact-123/revisions/2/exports/report.html", args: append([]string{"--artifact-id", "artifact-123", "--revision-no", "2", "--name", "report.html", "--output", "-"}, withSpace...), query: spaceQuery, contentType: "text/html", output: "<p>report</p>"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			contentType, output := tc.contentType, tc.output
			if contentType == "" {
				contentType, output = "application/json", jsonOutput
			}
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if r.Method != tc.method || r.URL.EscapedPath() != tc.path {
					t.Errorf("request = %s %s, want %s %s", r.Method, r.URL.EscapedPath(), tc.method, tc.path)
				}
				if r.Header.Get("api-key") != fixtureKey || r.Header.Get("Authorization") != "" || r.Header.Get("space-id") != tc.spaceHeader {
					t.Error("incorrect REST authentication or space header")
				}
				if !sameValues(r.URL.Query(), tc.query) {
					t.Errorf("query = %v, want %v", r.URL.Query(), tc.query)
				}
				verifyForm(t, r, tc.form, tc.file)
				w.Header().Set("Content-Type", contentType)
				io.WriteString(w, output)
			}))
			defer server.Close()
			result := invokeCLI(t, server, append(strings.Fields(tc.name), tc.args...)...)
			if result.code != 0 || result.stderr != "" || result.stdout != output || requests.Load() != 1 {
				t.Fatalf("got %+v and %d requests, want exit 0, one request and stdout %q", result, requests.Load(), output)
			}
		})
	}
}

func sameValues(actual, expected url.Values) bool {
	return len(actual) == 0 && len(expected) == 0 || reflect.DeepEqual(actual, expected)
}

func verifyForm(t *testing.T, r *http.Request, fields url.Values, content string) {
	t.Helper()
	if fields == nil {
		if r.ContentLength != 0 || r.Header.Get("Content-Type") != "" {
			t.Error("expected a request without a body")
		}
		return
	}
	if err := r.ParseMultipartForm(64 << 10); err != nil {
		t.Errorf("expected multipart/form-data: %v", err)
		return
	}
	if !sameValues(r.MultipartForm.Value, fields) {
		t.Errorf("form = %v, want %v", r.MultipartForm.Value, fields)
	}
	files := r.MultipartForm.File
	if content == "" {
		if len(files) != 0 {
			t.Error("unexpected attached file")
		}
		return
	}
	file, header, err := r.FormFile("upload_file")
	if err != nil {
		t.Error(err)
		return
	}
	defer file.Close()
	payload, err := io.ReadAll(file)
	if err != nil || len(files) != 1 || len(files["upload_file"]) != 1 || header.Filename != "input.pdf" || string(payload) != content {
		t.Error("the selected PDF did not arrive as an unchanged upload_file part")
	}
}

func writeFixture(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestSpaceSelection_REQ_002(t *testing.T) {
	for _, tc := range []struct {
		name, spaces string
		args         []string
		code         int
		stdout       string
		queries      int32
	}{
		{"print exact ID", `[{"space_id":"space-123","space_name":"設計チーム"}]`, []string{"spaces", "id", "--name", spaceName}, 0, spaceID + "\n", 0},
		{"use exact ID", `[{"space_id":"space-123","space_name":"設計チーム"}]`, []string{"storage", "usage", "--space-name", spaceName}, 0, jsonOutput, 1},
		{"reject partial name", `[{"space_id":"space-123","space_name":"設計チーム追加"}]`, []string{"storage", "usage", "--space-name", spaceName}, 1, "", 0},
		{"reject duplicate names", `[{"space_id":"space-123","space_name":"設計チーム"},{"space_id":"space-124","space_name":"設計チーム"}]`, []string{"storage", "usage", "--space-name", spaceName}, 1, "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var lookups, queries atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.Header.Get("api-key") != fixtureKey {
					t.Error("expected an authenticated GET")
				}
				switch r.URL.Path {
				case "/v1/user/spaces/join":
					lookups.Add(1)
					fmt.Fprintf(w, `{"data":%s}`, tc.spaces)
				case "/v1/user/storage/usage":
					queries.Add(1)
					if lookups.Load() != 1 || r.URL.Query().Get("space_id") != spaceID {
						t.Error("the usage request must use the space ID obtained from the lookup")
					}
					io.WriteString(w, jsonOutput)
				default:
					t.Errorf("unexpected request %s", r.URL.Path)
				}
			}))
			defer server.Close()
			result := invokeCLI(t, server, tc.args...)
			if result.code != tc.code || result.stdout != tc.stdout || queries.Load() != tc.queries || lookups.Load() != 1 {
				t.Fatalf("got %+v, lookups %d, usage calls %d", result, lookups.Load(), queries.Load())
			}
		})
	}
}

func TestFailuresProtectCredentialsAndOutput_REQ_003(t *testing.T) {
	var redirected, requests atomic.Int32
	receiver := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		redirected.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer receiver.Close()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		switch r.URL.Path {
		case "/v1/user/spaces/join":
			w.Header().Set("Location", receiver.URL+"/"+fixtureKey)
			w.WriteHeader(http.StatusFound)
		case "/v1/api/search":
			w.WriteHeader(http.StatusUnauthorized)
		case "/v1/user/conversions/conversion-123/part/jpeg":
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"img_name":"missing.jpg"}`)
			return
		case "/v1/user/conversions/conversion-123/downloadpdf":
			w.Header().Set("Content-Type", "application/pdf")
			w.Header().Set("Content-Length", "100")
			io.WriteString(w, "%PDF-truncated")
			return
		default:
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		io.WriteString(w, fixtureKey)
	}))
	defer server.Close()
	out := filepath.Join(t.TempDir(), "download")
	for _, tc := range []struct {
		args     []string
		code     int
		requests int32
	}{
		{[]string{"spaces", "list"}, 1, 1},
		{[]string{"search", "query", "--query", "message=abc"}, 1, 1},
		{[]string{"search", "query"}, 2, 0},
		{[]string{"knowledge", "update", "--knowledge-id", "knowledge-123", "--form", "title=one"}, 2, 0},
		{[]string{"conversion", "jpeg", "--conversion-id", "conversion-123", "--output", out}, 1, 1},
		{[]string{"conversion", "pdf", "--conversion-id", "conversion-123", "--output", out}, 1, 1},
	} {
		before := requests.Load()
		result := invokeCLI(t, server, tc.args...)
		if result.code != tc.code || result.stderr == "" || result.stdout != "" || strings.Contains(result.stderr, fixtureKey) || strings.Contains(result.stderr, server.URL) || requests.Load()-before != tc.requests || redirected.Load() != 0 {
			t.Fatalf("%v: got %+v, %d requests, %d redirects", tc.args, result, requests.Load()-before, redirected.Load())
		}
		if _, err := os.Stat(out); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("failed command created output: %v", err)
		}
	}
	writeFixture(t, out, "existing data")
	before := requests.Load()
	result := invokeCLI(t, server, "conversion", "pdf", "--conversion-id", "conversion-123", "--output", out)
	data, err := os.ReadFile(out)
	if err != nil || string(data) != "existing data" || result.code != 1 || requests.Load() != before {
		t.Fatalf("existing output was not protected: %v, result %+v", err, result)
	}
}

func TestDownloadTimeoutRemovesIncompleteFile_REQ_003(t *testing.T) {
	sent := make(chan struct{}, 1)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/pdf")
		io.WriteString(w, "%PDF-incomplete")
		w.(http.Flusher).Flush()
		sent <- struct{}{}
		<-r.Context().Done()
	}))
	defer server.Close()

	out := filepath.Join(t.TempDir(), "download.pdf")
	result := invokeCLI(t, server, "conversion", "pdf", "--conversion-id", "conversion-123", "--output", out, "--timeout", "2s")
	if len(sent) == 0 || result.code != 1 || result.stdout != "" || !strings.Contains(result.stderr, "request timed out") {
		t.Fatalf("expected a timeout while reading the download, got %+v", result)
	}
	if _, err := os.Stat(out); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected the incomplete output to be removed, got %v", err)
	}
}

func TestAgentFlowTerminalEvents_REQ_004(t *testing.T) {
	for _, tc := range []struct {
		name, stream string
		code         int
	}{
		{"complete", flowOutput, 0},
		{"continue after user input", "data: {\"type\":\"interrupt\"}\n\n", 0},
		{"reported error", "data: {\"type\":\"error\"}\n\n", 1},
		{"disconnected before completion", "data: {\"type\":\"final_output\"}\n\n", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
				io.WriteString(w, tc.stream)
			}))
			defer server.Close()
			result := invokeCLI(t, server, "workflow", "run", "--form", "encoded_flow=e30=")
			if result.code != tc.code || result.stdout != tc.stream {
				t.Fatalf("got %+v, want exit %d and the original SSE events", result, tc.code)
			}
		})
	}
}

func TestTerminalOutput_REQ_011(t *testing.T) {
	const text = "文書\x1b\u0085\u202e\r\n"
	const escaped = "文書" + `\x1b\u0085\u202e\r` + "\n"
	const pdf = "%PDF-fixture\x00\x1b\n"
	var requests atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		switch r.URL.Path {
		case "/v1/api/search":
			io.WriteString(w, text)
		case "/v1/api/agentflow":
			w.Header().Set("Content-Type", eventType)
			io.WriteString(w, ": "+text+"\n"+flowOutput)
		case "/v1/user/conversions/conversion-123/downloadpdf":
			w.Header().Set("Content-Type", "application/pdf")
			io.WriteString(w, pdf)
		default:
			t.Errorf("unexpected path: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	for _, tc := range []struct {
		name     string
		args     []string
		terminal bool
		want     string
	}{
		{"interactive text", []string{"search", "query", "--query", "message=fixture"}, true, escaped},
		{"piped text", []string{"search", "query", "--query", "message=fixture"}, false, text},
		{"interactive events", []string{"workflow", "run", "--form", "encoded_flow=e30="}, true, ": " + strings.TrimSuffix(escaped, `\r`+"\n") + "\n\n" + flowOutput},
		{"piped PDF", []string{"conversion", "pdf", "--conversion-id", "conversion-123", "--output", "-"}, false, pdf},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := invokeCLIWithOutput(t, server, tc.terminal, tc.args...)
			if result.code != 0 || result.stdout != tc.want || result.stderr != "" {
				t.Fatalf("got exit %d, stdout %q, stderr %q; want stdout %q with exit 0", result.code, result.stdout, result.stderr, tc.want)
			}
		})
	}

	before := requests.Load()
	result := invokeCLIWithOutput(t, server, true, "conversion", "pdf", "--conversion-id", "conversion-123", "--output", "-")
	if result.code != 2 || result.stdout != "" || !strings.Contains(result.stderr, "terminal") || requests.Load() != before {
		t.Fatalf("binary output to the terminal should be rejected before making a request, got exit %d, stdout %q, stderr %q", result.code, result.stdout, result.stderr)
	}

	file := filepath.Join(t.TempDir(), "download.pdf")
	result = invokeCLIWithOutput(t, server, true, "conversion", "pdf", "--conversion-id", "conversion-123", "--output", file)
	data, err := os.ReadFile(file)
	if result.code != 0 || result.stdout != "" || result.stderr != "" || err != nil || string(data) != pdf {
		t.Fatalf("expected the original binary in the output file, got %+v, data %q, err %v", result, data, err)
	}
}

func TestMCPCommandsAreUnavailable_REQ_005(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("command made an unexpected HTTP request to %s", r.URL.Path)
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()
	// The local server for Claude Desktop (REQ-014) is the only MCP command.
	result := invokeCLI(t, server, "--help")
	if result.code != 0 || strings.Contains(strings.Replace(result.stdout, "  mcp serve ", "", 1), "mcp") {
		t.Fatalf("main help exposed an MCP command other than mcp serve: %+v", result)
	}
	for _, action := range []string{"tools", "call"} {
		if result := invokeCLI(t, server, "mcp", action); result.code != 2 || result.stdout != "" {
			t.Fatalf("mcp %s was not rejected as an unknown command: %+v", action, result)
		}
	}
}
