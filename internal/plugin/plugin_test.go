package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/PosvdM/cpa-plugin-lamplighter/internal/host"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

type nopHost struct{}

func (nopHost) AuthList() ([]pluginapi.HostAuthFileEntry, error) { return nil, nil }
func (nopHost) AuthGet(string) (json.RawMessage, error)          { return nil, nil }
func (nopHost) ModelExecuteStream(pluginapi.HostModelExecutionRequest) (pluginapi.HostModelStreamResponse, error) {
	return pluginapi.HostModelStreamResponse{}, nil
}
func (nopHost) ModelStreamRead(string) (pluginapi.HostModelStreamReadResponse, error) {
	return pluginapi.HostModelStreamReadResponse{Done: true}, nil
}
func (nopHost) ModelStreamClose(string) error { return nil }
func (nopHost) HTTPDo(context.Context, pluginapi.HTTPRequest, time.Duration) (pluginapi.HTTPResponse, error) {
	return pluginapi.HTTPResponse{}, nil
}
func (nopHost) Log(string, string, map[string]any) {}

var _ host.Host = nopHost{}

func result(t *testing.T, raw []byte) json.RawMessage {
	t.Helper()
	var env struct {
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
		Error  *struct{ Message string }
	}
	if err := json.Unmarshal(raw, &env); err != nil || !env.OK {
		t.Fatalf("bad envelope %s", raw)
	}
	return env.Result
}

func TestRegisterDeclaresCapabilities(t *testing.T) {
	p := New(nopHost{}, "1.2.3", t.TempDir(), "")
	defer p.Shutdown()
	req, _ := json.Marshal(map[string]any{"config_yaml": []byte("enabled: true\nbark_url: https://api.day.app/k\n"), "schema_version": 6})
	var reg struct {
		SchemaVersion int `json:"schema_version"`
		Metadata      struct {
			Name    string
			Version string
		} `json:"metadata"`
		Capabilities map[string]bool `json:"capabilities"`
	}
	json.Unmarshal(result(t, p.Handle("plugin.register", req)), &reg)
	if reg.SchemaVersion != 6 || reg.Metadata.Name != "Lamplighter" || reg.Metadata.Version != "1.2.3" {
		t.Fatalf("registration %+v", reg)
	}
	if !reg.Capabilities["management_api"] || !reg.Capabilities["usage_plugin"] {
		t.Fatalf("capabilities %+v", reg.Capabilities)
	}
}

func TestManagementRoutesAndPage(t *testing.T) {
	p := New(nopHost{}, "1.2.3", t.TempDir(), "")
	defer p.Shutdown()
	var reg struct {
		Routes    []struct{ Method, Path string } `json:"routes"`
		Resources []struct{ Path, Menu string }   `json:"resources"`
	}
	json.Unmarshal(result(t, p.Handle("management.register", nil)), &reg)
	if len(reg.Routes) != 8 || reg.Resources[0].Path != "/page" || reg.Resources[0].Menu != "Lamplighter" {
		t.Fatalf("registration %+v", reg)
	}

	req, _ := json.Marshal(pluginapi.ManagementRequest{Method: "GET", Path: "/v0/resource/plugins/lamplighter/page"})
	var resp pluginapi.ManagementResponse
	json.Unmarshal(result(t, p.Handle("management.handle", req)), &resp)
	if resp.StatusCode != 200 || !strings.Contains(string(resp.Body), "<title>Lamplighter</title>") || strings.Contains(string(resp.Body), "/*JS*/") {
		t.Fatalf("page response %d", resp.StatusCode)
	}

	req, _ = json.Marshal(pluginapi.ManagementRequest{Method: "GET", Path: "/v0/management/lamplighter/status"})
	json.Unmarshal(result(t, p.Handle("management.handle", req)), &resp)
	var status struct {
		Version string
		Config  struct {
			BarkURL string `json:"bark_url"`
		} `json:"config"`
	}
	json.Unmarshal(resp.Body, &status)
	if resp.StatusCode != 200 || status.Version != "1.2.3" {
		t.Fatalf("status %d %s", resp.StatusCode, resp.Body)
	}

	// The range sets the bucket length, so swapped query parameters would
	// answer with the 24-hour default and no buckets.
	req, _ = json.Marshal(pluginapi.ManagementRequest{Method: "GET", Path: "/v0/management/lamplighter/history",
		Query: map[string][]string{"range": {"8d"}, "window": {"7d"}}})
	json.Unmarshal(result(t, p.Handle("management.handle", req)), &resp)
	var history struct {
		Bucket int64 `json:"bucket_seconds"`
	}
	json.Unmarshal(resp.Body, &history)
	if resp.StatusCode != 200 || history.Bucket != 900 {
		t.Fatalf("history %d %s", resp.StatusCode, resp.Body)
	}

	for _, path := range []string{"refresh", "check-update"} {
		req, _ = json.Marshal(pluginapi.ManagementRequest{Method: "POST", Path: "/v0/management/lamplighter/" + path})
		json.Unmarshal(result(t, p.Handle("management.handle", req)), &resp)
		if resp.StatusCode != 503 {
			t.Fatalf("%s before the loop starts must answer 503, got %d", path, resp.StatusCode)
		}
	}
}

// The reset pages come through the management API, which CPA authenticates.
// An unknown site or page is refused before any request, and a stopped
// plugin reads nothing.
func TestResetPagesRoute(t *testing.T) {
	p := New(nopHost{}, "1.2.3", t.TempDir(), "")
	defer p.Shutdown()
	get := func(source, page string) int {
		t.Helper()
		req, _ := json.Marshal(pluginapi.ManagementRequest{Method: "GET", Path: "/v0/management/lamplighter/resets",
			Query: map[string][]string{"source": {source}, "page": {page}}})
		var resp pluginapi.ManagementResponse
		json.Unmarshal(result(t, p.Handle("management.handle", req)), &resp)
		return resp.StatusCode
	}
	for _, query := range [][2]string{{"other", "1"}, {"", "1"}, {"codex", "-1"}, {"agy", "0"}, {"agy", ""}, {"codex", "x"}} {
		if code := get(query[0], query[1]); code != http.StatusBadRequest {
			t.Errorf("%v: %d", query, code)
		}
	}
	p.Shutdown()
	if code := get("codex", "1"); code != http.StatusServiceUnavailable {
		t.Fatalf("stopped: %d", code)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// A site that fails answers 502, a read the stopping plugin cuts off 503.
func TestResetPagesRouteTellsSiteErrorsFromStopping(t *testing.T) {
	started := make(chan struct{})
	transport := http.DefaultClient.Transport
	t.Cleanup(func() { http.DefaultClient.Transport = transport })
	http.DefaultClient.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if strings.Contains(r.URL.Host, "agyreset") {
			return nil, errors.New("site down")
		}
		close(started)
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	p := New(nopHost{}, "1.2.3", t.TempDir(), "")
	defer p.Shutdown()
	get := func(source string) int {
		req, _ := json.Marshal(pluginapi.ManagementRequest{Method: "GET", Path: "/v0/management/lamplighter/resets",
			Query: map[string][]string{"source": {source}, "page": {"1"}}})
		var resp pluginapi.ManagementResponse
		json.Unmarshal(result(t, p.Handle("management.handle", req)), &resp)
		return resp.StatusCode
	}
	if code := get("agy"); code != http.StatusBadGateway {
		t.Fatalf("site error: %d", code)
	}
	done := make(chan int, 1)
	go func() { done <- get("codex") }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("no request")
	}
	p.Shutdown()
	if code := <-done; code != http.StatusServiceUnavailable {
		t.Fatalf("stopping: %d", code)
	}
}

func TestStatusHidesSecrets(t *testing.T) {
	p := New(nopHost{}, "1", t.TempDir(), "")
	defer p.Shutdown()
	req, _ := json.Marshal(map[string]any{"config_yaml": []byte("bark_url: https://api.day.app/secret\nmodels_api_key: sk-secret\n" +
		"webhook:\n  url: https://example.com/hook/secret\n  headers:\n    Authorization: Bearer secret\n  body: '{\"topic\":\"secret\",\"message\":\"{{text}}\"}'\n")})
	p.Handle("plugin.register", req)
	req, _ = json.Marshal(pluginapi.ManagementRequest{Method: "GET", Path: "/v0/management/lamplighter/status"})
	var resp pluginapi.ManagementResponse
	json.Unmarshal(result(t, p.Handle("management.handle", req)), &resp)
	if strings.Contains(string(resp.Body), "secret") {
		t.Fatalf("status leaks secrets: %s", resp.Body)
	}
}

func TestUnknownMethodAndUsage(t *testing.T) {
	p := New(nopHost{}, "1", t.TempDir(), "")
	defer p.Shutdown()
	if !strings.Contains(string(p.Handle("nope", nil)), "unknown_method") {
		t.Fatal("unknown methods must return an error envelope")
	}
	record, _ := json.Marshal(pluginapi.UsageRecord{Provider: "claude", AuthIndex: "1"})
	result(t, p.Handle("usage.handle", record))
}

// The error of an operation leaves the management API and the RPC envelope
// without account emails, URL queries and tokens.
func TestErrorsAreRedacted(t *testing.T) {
	p := New(nopHost{}, "1.2.3", t.TempDir(), "")
	defer p.Shutdown()
	leaky := errors.New("carol.secret@corp.example at https://vendor.example/v1?user=carol: Bearer ya29.A0b1C2d3E4f5G6h7I8j9K0l1M2n3O4p5Q6r7S8t9")
	for name, text := range map[string]string{
		"error":    string(errorResponse(500, leaky).Body),
		"action":   string(actionResponse(leaky, p).Body),
		"envelope": string(ErrorEnvelope("plugin_error", leaky.Error())),
	} {
		for _, part := range []string{"carol.secret", "corp.example", "user=", "A0b1C2d3E4f5G6h7I8j9"} {
			if strings.Contains(text, part) {
				t.Errorf("%s: %q shows %q", name, text, part)
			}
		}
	}
}
