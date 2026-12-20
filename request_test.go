package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestInvalidSelectors_REQ_002(t *testing.T) {
	var requests atomic.Int32
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1) }))
	defer s.Close()
	p := filepath.Join(t.TempDir(), "fixture.pdf")
	writeFixture(t, p, "fixture")
	for _, args := range [][]string{
		{"--space-id="}, {"--space-name="}, {"--space-name", "  "},
		{"--space-id", "one", "--space-id", "two"}, {"--space-name", "one", "--space-name", "two"},
		{"--space-id", "one", "--space-name", "two"}, {"--space-id", "one", "--form", "space_id=two"},
		{"--form", "space_id="}, {"--form", "space_id=one", "--form", "space_id=two"},
		{"--query", "space_id=one"}, {"--file", "space_id=" + p},
	} {
		got := invokeCLI(t, s, append([]string{"conversion", "create", "--file", "upload_file=" + p}, args...)...)
		if got.code != 2 || got.stdout != "" || got.stderr == "" {
			t.Errorf("invalid selector %v: exit %d", args, got.code)
		}
	}
	if requests.Load() != 0 {
		t.Errorf("made %d requests for invalid selectors", requests.Load())
	}
}

func TestOrderedParameters_REQ_001(t *testing.T) {
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		want := []string{"first", "second", "first"}
		if !reflect.DeepEqual(r.URL.Query()["item"], want) {
			t.Error("query order changed")
		}
		if err := r.ParseMultipartForm(4096); err != nil {
			t.Error(err)
			return
		}
		if !reflect.DeepEqual(r.MultipartForm.Value["item"], want) {
			t.Error("multipart order changed")
		}
		if r.FormValue("space_id") != "first" {
			t.Error("valid space_id was lost")
		}
		io.WriteString(w, jsonOutput)
	}))
	defer s.Close()
	p := filepath.Join(t.TempDir(), "field.txt")
	writeFixture(t, p, "first")
	got := invokeCLI(t, s, "search", "rag", "--form", "message=ok", "--form-file", "space_id="+p,
		"--query-file", "item="+p, "--query", "item=second", "--query-file", "item="+p,
		"--form-file", "item="+p, "--form", "item=second", "--form-file", "item="+p)
	if got.code != 0 || got.stdout != jsonOutput {
		t.Errorf("ordered parameters: %v", got)
	}
}

func TestQueryBudget_REQ_001(t *testing.T) {
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("oversized request sent") }))
	defer s.Close()
	p := filepath.Join(t.TempDir(), "query")
	for _, tc := range []struct {
		data  string
		extra []string
	}{
		{strings.Repeat("a", 9<<20), []string{"--query-file", "extra=" + p}},
		{strings.Repeat("?", 6<<20), nil},
	} {
		writeFixture(t, p, tc.data)
		got := invokeCLI(t, s, append([]string{"search", "query", "--query-file", "message=" + p}, tc.extra...)...)
		if got.code != 2 || got.stdout != "" || !strings.Contains(got.stderr, "16 MiB") {
			t.Errorf("query budget: exit %d, diagnostic %q", got.code, got.stderr)
		}
	}
}

func TestQueryBoundary_REQ_001(t *testing.T) {
	var all []byte
	for i := range 256 {
		all = append(all, byte(i))
	}
	if encodedValueSize(string(all)) != len(url.QueryEscape(string(all))) {
		t.Fatal("query length disagrees with net/url")
	}
	p := parameters{{name: "q", value: strings.Repeat("a", maxInputSize-2)}}
	if err := p.prepareQuery(t.Context()); err != nil {
		t.Fatal("exact limit should be allowed", err)
	}
	o := requestOptions{query: p, spaceID: "one"}
	if err := o.prepare(t.Context(), endpoint{space: spaceQuery}); err != queryTooLarge {
		t.Error("space selector must count before credential lookup")
	}
	p = append(p, parameter{name: "x"})
	if err := p.prepareQuery(t.Context()); err != queryTooLarge {
		t.Fatal("separator and key must count towards limit")
	}
}

func TestDownloadStatus_REQ_003(t *testing.T) {
	for _, status := range []int{http.StatusPartialContent, http.StatusNoContent, http.StatusAccepted} {
		s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/pdf")
			if status == http.StatusPartialContent {
				w.Header().Set("Content-Range", "bytes 0-2/100")
			}
			w.WriteHeader(status)
			if status != http.StatusNoContent {
				io.WriteString(w, "pdf")
			}
		}))
		path := filepath.Join(t.TempDir(), "download.pdf")
		for _, dest := range []string{path, "-"} {
			got := invokeCLI(t, s, "conversion", "pdf", "--conversion-id", "x", "--output", dest)
			if got.code != 1 || got.stdout != "" || got.stderr == "" {
				t.Errorf("HTTP %d: %+v", status, got)
			}
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Error("partial file left behind")
			}
		}
		s.Close()
	}
}

func TestHelpAndDiagnostics_REQ_005(t *testing.T) {
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("unexpected API request") }))
	defer s.Close()
	for _, args := range [][]string{{"search", "query", "--unknown"}, {"search", "query", "--timeout", fixtureKey}, {"spaces", "id", "--bad"}} {
		got := invokeCLI(t, s, args...)
		if got.code != 2 || got.stdout != "" || got.stderr == "" || strings.Contains(got.stderr, fixtureKey) {
			t.Errorf("usage error: exit %d, stdout length %d", got.code, len(got.stdout))
		}
	}
	for command, required := range map[string][]string{
		"version":             {"Usage: rokadoc-cli version"},
		"search query":        {"--query message="},
		"search rag":          {"--form message="},
		"knowledge update":    {"--form title=", "--form content="},
		"workflow run":        {"--flow-json", "--form encoded_flow="},
		"conversion create":   {"--file upload_file="},
		"conversion pdf":      {"Required", "--output PATH"},
		"workflow list-space": {"Required", "--space-id", "--space-name"},
	} {
		got := invokeCLI(t, s, append(strings.Fields(command), "--help")...)
		if got.code != 0 || got.stderr != "" {
			t.Errorf("%s: exit %d", command, got.code)
		}
		for _, part := range required {
			if !strings.Contains(got.stdout, part) {
				t.Errorf("%s missing %s", command, part)
			}
		}
	}
}

type stalledOutput struct{ release chan struct{} }

func (w stalledOutput) Write(p []byte) (int, error) { <-w.release; return len(p), nil }

func TestOperationDeadline_REQ_003(t *testing.T) {
	if newHTTPClient().Transport.(*http.Transport).ResponseHeaderTimeout != 0 {
		t.Error("response header timer preempts --timeout")
	}
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, jsonOutput) }))
	defer s.Close()
	for _, stall := range []string{"keyring", "output"} {
		t.Run(stall, func(t *testing.T) {
			release := make(chan struct{})
			defer close(release)
			c := cli{http: s.Client(), out: io.Discard, load: func() (credentials, error) {
				if stall == "keyring" {
					<-release
				}
				return credentials{BaseURL: s.URL, APIKey: fixtureKey}, nil
			}}
			if stall == "output" {
				c.out = stalledOutput{release}
			}
			done := make(chan error, 1)
			go func() { done <- c.run(context.Background(), []string{"spaces", "list", "--timeout", "200ms"}) }()
			select {
			case err := <-done:
				if err == nil || !strings.Contains(err.Error(), "timed out") {
					t.Errorf("unexpected error: %v", err)
				}
			case <-time.After(2 * time.Second):
				t.Error("operation blocked past deadline")
			}
		})
	}
}
