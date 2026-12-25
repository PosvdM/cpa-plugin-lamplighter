package mcp

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type pingBackend struct{}

func (pingBackend) CallTool(context.Context, string, map[string]string) (any, error) {
	return map[string]any{"ok": true}, nil
}

func ping(s *Server, header http.Header) int {
	req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewBufferString(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	req.Header.Set("Authorization", "Bearer test-mcp-key")
	req.Header.Set("Content-Type", "application/json")
	for name, values := range header {
		req.Header.Del(name)
		for _, value := range values {
			req.Header.Add(name, value)
		}
	}
	rec := httptest.NewRecorder()
	s.serveHTTP(rec, req)
	return rec.Code
}

// Accept is read from every Accept line, with media types in any case;
// a range that covers JSON is accepted too.
func TestAcceptReadsEveryLineInAnyCase(t *testing.T) {
	s := New(pingBackend{}, "test")
	s.key = "test-mcp-key"
	defer s.Close()
	for _, c := range []struct {
		accept []string
		want   int
	}{
		{[]string{"text/event-stream", "application/json"}, 200},
		{[]string{"Application/JSON"}, 200},
		{[]string{"text/event-stream, APPLICATION/*;q=0.5"}, 200},
		{[]string{"*/*"}, 200},
		{nil, 200},
		{[]string{"text/event-stream"}, 406},
		{[]string{"text/html, application/xml"}, 406},
		{[]string{"application/jsonx"}, 406},
	} {
		header := http.Header{}
		for _, value := range c.accept {
			header.Add("Accept", value)
		}
		if got := ping(s, header); got != c.want {
			t.Errorf("Accept %q: %d, want %d", c.accept, got, c.want)
		}
	}
}

// The authentication scheme is case-insensitive (RFC 9110 section 11.1);
// the key is not.
func TestBearerSchemeIsCaseInsensitive(t *testing.T) {
	s := New(pingBackend{}, "test")
	s.key = "test-mcp-key"
	defer s.Close()
	for _, c := range []struct {
		auth string
		want int
	}{
		{"Bearer test-mcp-key", 200},
		{"bearer test-mcp-key", 200},
		{"BEARER test-mcp-key", 200},
		{"Bearer TEST-MCP-KEY", 401},
		{"Basic test-mcp-key", 401},
		{"Bearertest-mcp-key", 401},
		{"test-mcp-key", 401},
		{"", 401},
	} {
		if got := ping(s, http.Header{"Authorization": {c.auth}}); got != c.want {
			t.Errorf("Authorization %q: %d, want %d", c.auth, got, c.want)
		}
	}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "bearer ")
	if bearer(req, "") {
		t.Fatal("an empty key matches nothing")
	}
}

func TestLocalOriginHostInAnyCase(t *testing.T) {
	for _, origin := range []string{"http://LOCALHOST:3000", "https://LocalHost"} {
		if !localOrigin(origin) {
			t.Error(origin)
		}
	}
	if localOrigin("http://LOCALHOST.evil") {
		t.Error("a host under localhost is not local")
	}
}

// list_quotas names history_unavailable, which it sets when the history
// cannot be read.
func TestListQuotasDescriptionNamesHistoryUnavailable(t *testing.T) {
	for _, tool := range toolDefinitions() {
		def := tool.(map[string]any)
		if def["name"] == "list_quotas" {
			if text := def["description"].(string); !strings.Contains(text, "history_unavailable=true") {
				t.Error(text)
			}
			return
		}
	}
	t.Fatal("no list_quotas")
}
