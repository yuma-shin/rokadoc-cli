package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type toolArgs = map[string]any

// startMCP runs the production server as a subprocess, as Claude Desktop does.
func startMCP(t *testing.T, server *httptest.Server, env ...string) *mcp.ClientSession {
	t.Helper()
	// t.Context ends before cleanup and would kill the server instead of closing stdin.
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	client := mcp.NewClient(&mcp.Implementation{Name: "fixture", Version: "1.0.0"}, nil)
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: mcpCommand(t, ctx, server, env...)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := session.Close(); err != nil {
			t.Errorf("the server did not exit cleanly: %v", err)
		}
	})
	return session
}

func mcpCommand(t *testing.T, ctx context.Context, server *httptest.Server, env ...string) *exec.Cmd {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, executable, "__rokadoc_contract_test", "mcp", "serve")
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	cmd.Env = append(append(cmd.Environ(), "ROKADOC_SPEC_URL="+server.URL, "ROKADOC_SPEC_CA="+string(cert)), env...)
	return cmd
}

func callTool(t *testing.T, session *mcp.ClientSession, name string, args toolArgs) (string, bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: protocol error: %v", name, err)
	}
	var text []string
	for _, content := range result.Content {
		text = append(text, content.(*mcp.TextContent).Text)
	}
	return strings.Join(text, "\n"), result.IsError
}

// Methods, paths and fields are transcribed from the rokadoc API reference,
// independently of the tool definitions.
func TestMCPToolContracts_REQ_014(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "input.pdf")
	writeFixture(t, input, "%PDF-test\x00\r\n")
	inSpace := url.Values{"space_id": {spaceID}}
	const read, add, destroy = "read", "add", "destroy"
	cases := []struct {
		name, method, path string
		effect             string
		args               toolArgs
		query, form        url.Values
		spaceHeader, file  string
		contentType, reply string
	}{
		{name: "spaces_list", method: "GET", path: "/v1/user/spaces/join", effect: read},
		{name: "conversion_create", method: "POST", path: "/v1/api/conversions", effect: destroy, args: toolArgs{"upload_file": input, "from_page": 2, "is_overwrite": false, "knowledge_ids": []string{"a", "b"}, "space_id": spaceID}, form: url.Values{"from_page": {"2"}, "is_overwrite": {"false"}, "knowledge_ids": {"a", "b"}, "space_id": {spaceID}}, file: "%PDF-test\x00\r\n"},
		{name: "conversion_list", method: "GET", path: "/v1/user/conversions", effect: read, args: toolArgs{"page": 2, "status_filter": []string{"Running", "Failed"}, "space_id": spaceID}, query: url.Values{"page": {"2"}, "status_filter": {"Running", "Failed"}, "space_id": {spaceID}}},
		{name: "conversion_status", method: "GET", path: "/v1/user/conversions/conversion-123/status", effect: read, args: toolArgs{"conversion_id": "conversion-123", "space_id": spaceID}, query: inSpace},
		{name: "conversion_document", method: "GET", path: "/v1/user/conversions/conversion-123/document", effect: read, args: toolArgs{"conversion_id": "conversion-123", "space_id": spaceID}, query: inSpace},
		{name: "conversion_pdf", method: "GET", path: "/v1/user/conversions/conversion-123/downloadpdf", effect: add, args: toolArgs{"conversion_id": "conversion-123", "space_id": spaceID}, query: inSpace, contentType: "application/pdf", reply: "%PDF-test\n"},
		{name: "conversion_jpeg", method: "GET", path: "/v1/user/conversions/conversion-123/part/jpeg", effect: add, args: toolArgs{"conversion_id": "conversion-123", "page_number": 3, "space_id": spaceID}, query: url.Values{"page_number": {"3"}, "space_id": {spaceID}}, contentType: "image/jpeg", reply: "\xff\xd8\xff\xd9"},
		{name: "conversion_delete", method: "DELETE", path: "/v1/user/conversions/conversion-123", effect: destroy, args: toolArgs{"conversion_id": "conversion-123"}},
		{name: "tag_list", method: "GET", path: "/v1/user/conversions/conversion-123/tags", effect: read, args: toolArgs{"conversion_id": "conversion-123", "space_id": spaceID}, query: inSpace},
		{name: "tag_add", method: "POST", path: "/v1/user/conversions/conversion-123/tags", effect: add, args: toolArgs{"conversion_id": "conversion-123", "tag_name": "設計", "space_id": spaceID}, form: url.Values{"tag_name": {"設計"}, "space_id": {spaceID}}},
		{name: "tag_delete", method: "DELETE", path: "/v1/user/conversions/conversion-123/tags", effect: destroy, args: toolArgs{"conversion_id": "conversion-123", "tag_name": "設計", "space_id": spaceID}, form: url.Values{"tag_name": {"設計"}, "space_id": {spaceID}}},
		{name: "storage_usage", method: "GET", path: "/v1/user/storage/usage", effect: read, args: toolArgs{"space_id": spaceID}, query: inSpace},
		{name: "search_query", method: "GET", path: "/v1/api/search", effect: read, args: toolArgs{"message": "設計 & 運用", "tags_filter": []string{"a", "b"}, "tags_filter_include": true, "space_id": spaceID}, query: url.Values{"message": {"設計 & 運用"}, "tags_filter": {"a", "b"}, "tags_filter_include": {"true"}, "space_id": {spaceID}}},
		{name: "search_rag", method: "POST", path: "/v1/api/rag", effect: add, args: toolArgs{"message": "手順\n=2", "chatlog_id": "chat-123", "temperature": 0.5, "space_id": spaceID}, form: url.Values{"message": {"手順\n=2"}, "chatlog_id": {"chat-123"}, "temperature": {"0.5"}, "space_id": {spaceID}}},
		{name: "chat_list", method: "GET", path: "/v1/user/chatlog", effect: read, args: toolArgs{"offset": 100, "q": "設計", "space_id": spaceID}, query: url.Values{"offset": {"100"}, "q": {"設計"}, "space_id": {spaceID}}},
		{name: "chat_get", method: "GET", path: "/v1/user/chatlog/chat-123", effect: read, args: toolArgs{"chatlog_id": "chat-123", "space_id": spaceID}, query: inSpace},
		{name: "chat_update", method: "PUT", path: "/v1/user/chatlog/chat-123", effect: destroy, args: toolArgs{"chatlog_id": "chat-123", "chatlog_title": "設計", "space_id": spaceID}, form: url.Values{"chatlog_title": {"設計"}, "space_id": {spaceID}}},
		{name: "chat_feedback", method: "PUT", path: "/v1/user/chatlog/message/message-123", effect: destroy, args: toolArgs{"message_id": "message-123", "feedback": "good"}, form: url.Values{"feedback": {"good"}}},
		{name: "knowledge_list", method: "GET", path: "/v1/user/knowledge", effect: read, args: toolArgs{"space_id": spaceID}, query: inSpace},
		{name: "knowledge_create", method: "POST", path: "/v1/api/knowledge", effect: add, args: toolArgs{"title": "設計", "content": "本文", "space_id": spaceID}, form: url.Values{"title": {"設計"}, "content": {"本文"}, "space_id": {spaceID}}},
		{name: "knowledge_update", method: "PUT", path: "/v1/api/knowledge/knowledge-123", effect: destroy, args: toolArgs{"knowledge_id": "knowledge-123", "title": "", "content": "本文", "space_id": spaceID}, form: url.Values{"title": {""}, "content": {"本文"}, "space_id": {spaceID}}},
		{name: "knowledge_delete", method: "DELETE", path: "/v1/api/knowledge/knowledge-123", effect: destroy, args: toolArgs{"knowledge_id": "knowledge-123", "space_id": spaceID}, spaceHeader: spaceID},
		{name: "workflow_list", method: "GET", path: "/v1/user/agent-workflow-presets", effect: read, args: toolArgs{"kind": "workflow"}, query: url.Values{"kind": {"workflow"}}},
		{name: "workflow_list_space", method: "GET", path: "/v1/space/space-123/agent-workflow-presets", effect: read, args: toolArgs{"space_id": spaceID}},
		{name: "workflow_get", method: "GET", path: "/v1/api/agent-workflow-presets/preset-123", effect: read, args: toolArgs{"preset_id": "preset-123"}},
		{name: "workflow_run", method: "POST", path: "/v1/api/agentflow", effect: destroy, args: toolArgs{"flow": json.RawMessage(flowJSON), "chatlog_id": "chat-123", "space_id": spaceID}, form: url.Values{"encoded_flow": {base64.StdEncoding.EncodeToString([]byte(flowJSON))}, "chatlog_id": {"chat-123"}, "space_id": {spaceID}}, contentType: "text/event-stream", reply: flowOutput},
		{name: "workflow_attachment", method: "GET", path: "/v1/api/agentflow/message/message-123/attachments/attachment-123", effect: add, args: toolArgs{"message_id": "message-123", "attachment_id": "attachment-123", "space_id": spaceID}, query: inSpace, contentType: "application/octet-stream", reply: "\x00attachment"},
		{name: "workflow_export", method: "GET", path: "/v1/api/artifacts/artifact-123/revisions/2/exports/report.html", effect: add, args: toolArgs{"artifact_id": "artifact-123", "revision_no": 2, "name": "report.html", "space_id": spaceID}, query: inSpace, contentType: "text/html", reply: "<p>report</p>"},
	}
	current := make(chan int, 1)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tc := cases[<-current]
		if r.Method != tc.method || r.URL.EscapedPath() != tc.path {
			t.Errorf("%s: request = %s %s, want %s %s", tc.name, r.Method, r.URL.EscapedPath(), tc.method, tc.path)
		}
		if r.Header.Get("api-key") != fixtureKey || r.Header.Get("space-id") != tc.spaceHeader {
			t.Errorf("%s: incorrect authentication or space header", tc.name)
		}
		if !sameValues(r.URL.Query(), tc.query) {
			t.Errorf("%s: query = %v, want %v", tc.name, r.URL.Query(), tc.query)
		}
		verifyForm(t, r, tc.form, tc.file)
		contentType, reply := tc.contentType, tc.reply
		if contentType == "" {
			contentType, reply = "application/json", jsonOutput
		}
		w.Header().Set("Content-Type", contentType)
		io.WriteString(w, reply)
	}))
	defer server.Close()
	session := startMCP(t, server)

	listed, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	tools := make(map[string]*mcp.Tool)
	for _, tool := range listed.Tools {
		tools[tool.Name] = tool
	}
	// Every CLI operation except the interactive sign-in and sign-out is a tool.
	if len(tools) != len(cases)+2 || len(cases) != len(endpoints) || tools["spaces_id"] == nil || tools["auth_status"] == nil {
		t.Errorf("listed %d tools, want the %d API operations, spaces_id and auth_status", len(tools), len(endpoints))
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tool := tools[tc.name]
			if tool == nil {
				t.Fatal("tool is not listed")
			}
			hints := tool.Annotations
			if hints == nil || hints.ReadOnlyHint != (tc.effect == read) || hints.DestructiveHint == nil || *hints.DestructiveHint != (tc.effect == destroy) {
				t.Errorf("annotations = %+v, want effect %q", hints, tc.effect)
			}
			args := toolArgs{}
			for key, value := range tc.args {
				args[key] = value
			}
			output := filepath.Join(dir, tc.name)
			download := tc.contentType != "" && tc.name != "workflow_run"
			if download {
				args["output_path"] = output
			}
			current <- i
			text, failed := callTool(t, session, tc.name, args)
			if failed {
				t.Fatalf("tool failed: %s", text)
			}
			switch {
			case download:
				data, err := os.ReadFile(output)
				if err != nil || string(data) != tc.reply || !strings.Contains(text, output) {
					t.Errorf("saved %q, message %q, error %v", data, text, err)
				}
			case tc.name == "workflow_run":
				if text != `{"type":"final_output"}`+"\n" {
					t.Errorf("events = %q", text)
				}
			case text != jsonOutput:
				t.Errorf("result = %q, want the API response", text)
			}
		})
	}
}

func TestMCPInvalidArguments_REQ_014(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("invalid arguments caused a request to %s", r.URL.Path)
	}))
	defer server.Close()
	dir := t.TempDir()
	existing := filepath.Join(dir, "existing")
	writeFixture(t, existing, "existing data")
	session := startMCP(t, server)
	for _, tc := range []struct {
		name, tool string
		args       toolArgs
		want       string
	}{
		{"missing field", "search_query", toolArgs{}, "message"},
		{"missing path field", "conversion_status", toolArgs{}, "conversion_id"},
		{"unsafe path field", "conversion_status", toolArgs{"conversion_id": "../spaces"}, "conversion_id"},
		{"unknown field", "search_query", toolArgs{"message": "a", "top_k": 3}, "top_k"},
		{"empty space", "search_query", toolArgs{"message": "a", "space_id": " "}, "space_id"},
		{"null space", "search_query", toolArgs{"message": "a", "space_name": nil}, "space_name"},
		{"two spaces", "search_query", toolArgs{"message": "a", "space_id": "a", "space_name": "b"}, "space"},
		{"space on another tool", "conversion_delete", toolArgs{"conversion_id": "a", "space_id": "b"}, "space_id"},
		{"required space", "workflow_list_space", toolArgs{}, "space_id"},
		{"wrong type", "search_query", toolArgs{"message": "a", "search_top_k": "three"}, "search_top_k"},
		{"fraction", "search_query", toolArgs{"message": "a", "search_top_k": 1.5}, "search_top_k"},
		{"unknown choice", "chat_feedback", toolArgs{"message_id": "a", "feedback": "great"}, "feedback"},
		{"relative upload", "conversion_create", toolArgs{"upload_file": "input.pdf"}, "absolute"},
		{"missing upload", "conversion_create", toolArgs{"upload_file": filepath.Join(dir, "missing.pdf")}, "input file"},
		{"relative download", "conversion_pdf", toolArgs{"conversion_id": "a", "output_path": "out.pdf"}, "absolute"},
		{"missing download path", "conversion_pdf", toolArgs{"conversion_id": "a"}, "output_path"},
		{"empty name", "spaces_id", toolArgs{"name": " "}, "name"},
		{"existing download", "conversion_pdf", toolArgs{"conversion_id": "a", "output_path": existing}, "output file"},
		{"flow is not an object", "workflow_run", toolArgs{"flow": "e30="}, "flow"},
		{"negative offset", "spaces_list", toolArgs{"response_offset": -1}, "response_offset"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text, failed := callTool(t, session, tc.tool, tc.args)
			if !failed || !strings.Contains(text, tc.want) || strings.Contains(text, "--") {
				t.Errorf("failed = %v, message %q, want a tool error about %q without CLI flags", failed, text, tc.want)
			}
		})
	}
	if data, err := os.ReadFile(existing); err != nil || string(data) != "existing data" {
		t.Errorf("existing file changed: %q, %v", data, err)
	}
}

func TestMCPFailuresKeepServing_REQ_014(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/api/search":
			w.WriteHeader(http.StatusUnauthorized)
			io.WriteString(w, fixtureKey)
		case "/v1/user/conversions/a/downloadpdf":
			w.Header().Set("Content-Type", "application/pdf")
			w.Header().Set("Content-Length", "100")
			io.WriteString(w, "%PDF-truncated")
		case "/v1/user/conversions/a":
			w.WriteHeader(http.StatusNoContent)
		case "/v1/user/spaces/join":
			io.WriteString(w, `{"data":[{"space_id":"space-123","space_name":"設計チーム"},{"space_id":"space-124","space_name":"Design/QA 100%"}]}`)
		case "/v1/user/storage/usage":
			if r.URL.Query().Get("space_id") != spaceID {
				t.Error("the space name was not resolved")
			}
			io.WriteString(w, jsonOutput)
		}
	}))
	defer server.Close()
	session := startMCP(t, server)
	text, failed := callTool(t, session, "search_query", toolArgs{"message": "a"})
	if !failed || !strings.Contains(text, "HTTP 401") || strings.Contains(text, fixtureKey) || strings.Contains(text, server.URL) {
		t.Errorf("rejected request: failed = %v, message %q", failed, text)
	}
	out := filepath.Join(t.TempDir(), "out.pdf")
	if text, failed := callTool(t, session, "conversion_pdf", toolArgs{"conversion_id": "a", "output_path": out}); !failed {
		t.Errorf("an incomplete download succeeded: %q", text)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Errorf("incomplete download was kept: %v", err)
	}
	if text, failed := callTool(t, session, "conversion_delete", toolArgs{"conversion_id": "a"}); failed || text == "" {
		t.Errorf("empty response: failed = %v, message %q", failed, text)
	}
	if text, failed := callTool(t, session, "storage_usage", toolArgs{"space_name": spaceName}); failed || text != jsonOutput {
		t.Errorf("space name: failed = %v, message %q", failed, text)
	}
	if text, failed := callTool(t, session, "spaces_id", toolArgs{"name": spaceName}); failed || text != spaceID {
		t.Errorf("spaces_id: failed = %v, message %q", failed, text)
	}
	// A name is only compared with the list, so it may contain characters that a path segment may not.
	if text, failed := callTool(t, session, "spaces_id", toolArgs{"name": "Design/QA 100%"}); failed || text != "space-124" {
		t.Errorf("spaces_id with a slash: failed = %v, message %q", failed, text)
	}
	if text, failed := callTool(t, session, "auth_status", nil); failed || !strings.Contains(text, "api-key") || strings.Contains(text, fixtureKey) {
		t.Errorf("auth_status: failed = %v, message %q", failed, text)
	}
}

func TestMCPLargeResponse_REQ_014(t *testing.T) {
	document := `{"text":"` + strings.Repeat("文書", 100_000) + `"}`
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, document) }))
	defer server.Close()
	session := startMCP(t, server)
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "conversion_document", Arguments: toolArgs{"conversion_id": "a"}})
	if err != nil || result.IsError || len(result.Content) != 2 {
		t.Fatalf("result = %+v, error = %v; want the text and a note on the next offset", result, err)
	}
	var collected strings.Builder
	for range 10 {
		collected.WriteString(result.Content[0].(*mcp.TextContent).Text)
		if len(result.Content) == 1 {
			break
		}
		if note := result.Content[1].(*mcp.TextContent).Text; !strings.Contains(note, "response_offset") {
			t.Fatalf("note = %q", note)
		}
		result, err = session.CallTool(t.Context(), &mcp.CallToolParams{Name: "conversion_document", Arguments: toolArgs{"conversion_id": "a", "response_offset": collected.Len()}})
		if err != nil || result.IsError {
			t.Fatalf("result = %+v, error = %v", result, err)
		}
	}
	if collected.String() != document {
		t.Error("the parts do not add up to the document")
	}
}

func TestMCPAgentFlowEvents_REQ_014(t *testing.T) {
	const start = `{"type":"chatlog_id","id":"chat-123"}`
	const chunk = `{"type":"message_chunk","content":"文","node":"a"}`
	event := func(payloads ...string) string {
		return "data: " + strings.Join(payloads, "\n\ndata: ") + "\n\n"
	}
	interrupt := `{"type":"interrupt","status":"waiting_for_input","choice":{"options":[{"id":"yes","label":"はい"}]}}`
	artifact := `{"type":"artifact","artifact":{"artifact_id":"artifact-123"}}`
	large := `{"type":"final_output","final_content":"` + strings.Repeat("文", maxToolText) + `"}`
	attachments := make([]string, 5000)
	for i := range attachments {
		attachments[i] = `{"type":"attachment","message_id":"message-123","attachments":[{"id":"attachment-123"}]}`
	}
	search := `{"type":"search_info","result":"` + strings.Repeat("x", maxToolText) + `"}`
	for _, tc := range []struct {
		name, stream string
		failed       bool
		want, reject []string
	}{
		{"complete", event(start, chunk, chunk, `{"type":"final_output","final_content":"文書"}`, "[DONE]"), false, []string{start, `"final_content":"文書"`}, []string{"message_chunk", "[DONE]"}},
		{"interrupt", event(start, `{"type":"interrupt","status":"waiting_for_input"}`), false, []string{start, "waiting_for_input"}, nil},
		{"error after partial run", event(start, `{"type":"error","error_code":"E1"}`), true, []string{start, "E1", "chat_get"}, nil},
		{"disconnected", event(start, chunk), true, []string{start, "ended before", "chat_get"}, nil},
		{"interrupt after a large result", event(start, large, artifact, interrupt), false, []string{start, `"final_content":"文`, artifact, interrupt, "truncated", "chat_get"}, nil},
		{"interrupt after many events", event(append(append([]string{start}, attachments...), interrupt)...), false, []string{start, interrupt, "chat_get"}, nil},
		{"error after a large result", event(start, large, `{"type":"error","error_code":"E1"}`), true, []string{start, "E1", "truncated"}, nil},
		{"large intermediate event", event(start, search, `{"type":"final_output","final_content":"文書"}`, "[DONE]"), false, []string{start, `"final_content":"文書"`, "omitted"}, []string{"xxx"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", eventType)
				io.WriteString(w, tc.stream)
			}))
			defer server.Close()
			text, failed := callTool(t, startMCP(t, server), "workflow_run", toolArgs{"flow": toolArgs{"message": "a"}})
			if failed != tc.failed {
				t.Errorf("failed = %v, message %.500q", failed, text)
			}
			if len(text) > maxToolText+1024 || !utf8.ValidString(text) {
				t.Errorf("result has %d bytes, valid UTF-8 = %v", len(text), utf8.ValidString(text))
			}
			for _, want := range tc.want {
				if !strings.Contains(text, want) {
					t.Errorf("message %.500q lacks %q", text, want)
				}
			}
			for _, reject := range tc.reject {
				if strings.Contains(text, reject) {
					t.Errorf("message %.500q contains %q", text, reject)
				}
			}
		})
	}
}

// Clients call tools in parallel; a rotated refresh token can be used only once.
func TestMCPParallelRefresh_REQ_014(t *testing.T) {
	var refreshes atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, _ *http.Request) {
		refreshes.Add(1)
		time.Sleep(200 * time.Millisecond)
		writeJSON(w, 200, freshTokenResponse())
	})
	mux.HandleFunc("/v1/user/spaces/join", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+freshAccess {
			t.Error("expected the refreshed token")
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
	session := startMCP(t, server, "ROKADOC_SPEC_STORE="+dir)
	var calls sync.WaitGroup
	for range 4 {
		calls.Go(func() {
			result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "spaces_list"})
			if err != nil || result.IsError {
				t.Errorf("parallel call failed: %v", err)
			}
		})
	}
	calls.Wait()
	if refreshes.Load() != 1 {
		t.Errorf("refreshed %d times, want 1", refreshes.Load())
	}
}

func TestMCPServeCommand_REQ_014(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("unexpected request") }))
	defer server.Close()
	cmd := mcpCommand(t, t.Context(), server)
	cmd.Stdin = strings.NewReader("")
	if got := commandResult(t, cmd); got.code != 0 || got.stdout != "" || got.stderr != "" {
		t.Errorf("closed stdin: %+v, want exit 0 without output", got)
	}
	cmd = mcpCommand(t, t.Context(), server, "ROKADOC_USE_PROXY=invalid")
	if got := commandResult(t, cmd); got.code != 2 || got.stdout != "" || !strings.Contains(got.stderr, "ROKADOC_USE_PROXY") {
		t.Errorf("invalid proxy opt-in: %+v", got)
	}
	if got := invokeCLI(t, server, "mcp", "serve", "extra"); got.code != 2 || got.stdout != "" || got.stderr == "" {
		t.Errorf("extra argument: %+v", got)
	}
	if got := invokeCLI(t, server, "mcp", "serve", "--help"); got.code != 0 || !strings.Contains(got.stdout, "Usage: rokadoc-cli mcp serve") {
		t.Errorf("help: %+v", got)
	}
}
