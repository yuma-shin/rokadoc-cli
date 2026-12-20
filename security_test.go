package main

import (
	"context"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestHTTPDebug_REQ_003(t *testing.T) {
	var requests atomic.Int32
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.ProtoMajor != 2 {
			t.Error("expected HTTP/2")
		}
		io.WriteString(w, jsonOutput)
	}))
	s.EnableHTTP2 = true
	s.StartTLS()
	defer s.Close()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.Certificate().Raw})
	for _, debug := range []string{"http2debug=0", "http2debug=1", "http2debug=2,http2debug=0"} {
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		cmd := exec.CommandContext(ctx, exe, "__rokadoc_contract_test", "spaces", "list")
		cmd.Env = append(cmd.Environ(), "ROKADOC_SPEC_URL="+s.URL, "ROKADOC_SPEC_CA="+string(ca), "GODEBUG="+debug)
		got := commandResult(t, cmd)
		cancel()
		if strings.Contains(got.stdout+got.stderr, fixtureKey) {
			t.Errorf("credential exposure with %s", debug)
		}
		if debug == "http2debug=0" {
			if got.code != 0 || got.stdout != jsonOutput {
				t.Error("normal HTTP/2 failed")
			}
		} else if got.code != 1 || got.stdout != "" || !strings.Contains(got.stderr, "GODEBUG") {
			t.Errorf("unsafe debug settings accepted: %s", debug)
		}
	}
	if requests.Load() != 1 {
		t.Errorf("got %d requests, want only normal request", requests.Load())
	}
}

func TestAuthBoundaries_REQ_003(t *testing.T) {
	for _, raw := range []string{"http://example.invalid", "https://user@example.invalid", "https://example.invalid/?q=1", "https://example.invalid/#", "https://example.invalid/a/../b", "https://example.invalid/a%2Fb", "https://"} {
		if _, err := validateBaseURL(raw); err == nil {
			t.Error("accepted invalid base URL")
		}
	}
	for _, key := range []string{"", " ", "a b", "x\n", "x\u007f", "文"} {
		if validAPIKey(key) {
			t.Error("accepted invalid API key")
		}
	}
	if !validAPIKey(fixtureKey) {
		t.Error("rejected synthetic key")
	}
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(403); io.WriteString(w, fixtureKey) }))
	defer s.Close()
	for _, args := range [][]string{{"auth", "login"}, {"spaces", "list"}} {
		got := invokeCLI(t, s, args...)
		if got.code != 1 || got.stdout != "" || got.stderr == "" || strings.Contains(got.stderr, fixtureKey) {
			t.Error("expected safe failure")
		}
	}
	untrusted := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("untrusted request reached handler") }))
	defer untrusted.Close()
	c := cli{http: newHTTPClient(), out: io.Discard, load: func() (credentials, error) { return credentials{BaseURL: untrusted.URL, APIKey: fixtureKey}, nil }}
	if err := c.run(t.Context(), []string{"spaces", "list"}); err == nil || !strings.Contains(err.Error(), "TLS") || strings.Contains(err.Error(), fixtureKey) {
		t.Error("expected safe TLS error")
	}
}

func TestLiveCREvent_REQ_004(t *testing.T) {
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	done := make(chan error, 1)
	go func() { done <- streamEvents(reader, io.Discard, false) }()
	if _, err := io.WriteString(writer, "data: [DONE]\r\r"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Error("waited for EOF after a complete CR-delimited event")
	}
}

func TestEventFraming_REQ_004(t *testing.T) {
	for _, tc := range []struct {
		body string
		code int
	}{
		{"\ufeffdata: {\"type\":\"error\"}\n\ndata: [DONE]\n\n", 1},
		{"\ufeffdata: [DONE]\n\n", 0},
		{"data: [DONE]\r\r", 0},
		{"data: [DONE]\r\n\r\n", 0},
		{"data: {\"type\":\r\ndata: \"interrupt\"}\r\n\r\n", 0},
	} {
		s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", eventType)
			io.WriteString(w, tc.body)
		}))
		got := invokeCLI(t, s, "workflow", "run", "--form", "encoded_flow=e30=")
		s.Close()
		if got.code != tc.code || tc.code == 0 && got.stdout != tc.body {
			t.Errorf("event %q: %+v", tc.body, got)
		}
	}
	err := streamEvents(strings.NewReader(strings.Repeat("x", maxInputSize+1)), io.Discard, false)
	if err == nil || !strings.Contains(err.Error(), "16 MiB") {
		t.Error("missing line size diagnostic")
	}
}
