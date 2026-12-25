package engine

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/PosvdM/cpa-plugin-lamplighter/internal/config"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/providers"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

// logHost records the log lines of the engine.
type logHost struct {
	*fakeHost
	mu    sync.Mutex
	lines []string
}

func (h *logHost) Log(level, message string, fields map[string]any) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.lines = append(h.lines, fmt.Sprint(level, " ", message, " ", fields))
}

func (h *logHost) text() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return strings.Join(h.lines, "\n")
}

// accountOf returns the auth_index of the standardHost account that req is
// pinned to.
func accountOf(req pluginapi.HostModelExecutionRequest) string {
	switch req.AuthID {
	case "codex-a.json":
		return "1"
	case "codex-b.json":
		return "2"
	case "claude.json":
		return "3"
	case "ag.json":
		return "4"
	}
	return ""
}

// setClaudeWindow has Claude's quota query answer with a 5-hour window that
// has remaining left and ends at reset, or has no reset when it is zero.
func setClaudeWindow(h *fakeHost, reset time.Time, remaining float64) {
	resetsAt := "null"
	if !reset.IsZero() {
		resetsAt = `"` + reset.UTC().Format(time.RFC3339) + `"`
	}
	body := `{"five_hour":{"utilization":` + strconv.FormatFloat(100-remaining, 'f', -1, 64) + `,"resets_at":` + resetsAt + `}}`
	base := h.http
	h.http = func(req pluginapi.HTTPRequest) pluginapi.HTTPResponse {
		if req.URL == providers.ClaudeUsageURL {
			return pluginapi.HTTPResponse{StatusCode: 200, Body: []byte(body)}
		}
		return base(req)
	}
}

// newClaudeEngine returns an engine whose Claude account 3 has a 5-hour
// window with remaining left that ends at reset, and that ignites Claude
// and Antigravity only.
func newClaudeEngine(t *testing.T, c *clock, reset time.Time, remaining float64) (*Engine, *fakeHost) {
	t.Helper()
	old := confirmDelays
	confirmDelays = []time.Duration{time.Millisecond}
	t.Cleanup(func() { confirmDelays = old })
	h := claudeIgnitionHost(c, nil)
	setClaudeWindow(h, reset, remaining)
	e, _ := newTestEngine(t, h, c)
	cfg := e.config()
	cfg.Providers["codex"] = config.Provider{Monitor: true}
	e.Configure(cfg, nil)
	return e, h
}

// statusTarget returns the ignition target key as the page shows it.
func statusTarget(e *Engine, key string) (TargetView, bool) {
	for _, view := range e.Status().Targets {
		if view.Key == key {
			return view, true
		}
	}
	return TargetView{}, false
}

// statusWindow returns the window id of the account authIndex as the page
// shows it.
func statusWindow(e *Engine, authIndex, id string) WindowStatus {
	for _, account := range e.Status().Accounts {
		if account.AuthIndex != authIndex {
			continue
		}
		for _, group := range account.Groups {
			for _, w := range group.Windows {
				if w.ID == id {
					return w
				}
			}
		}
	}
	return WindowStatus{}
}

// writeModels answers a model list request with ids.
func writeModels(w http.ResponseWriter, ids ...string) {
	fmt.Fprint(w, `{"data":[`)
	for i, id := range ids {
		if i > 0 {
			fmt.Fprint(w, ",")
		}
		fmt.Fprintf(w, `{"id":%q}`, id)
	}
	fmt.Fprint(w, `]}`)
}
