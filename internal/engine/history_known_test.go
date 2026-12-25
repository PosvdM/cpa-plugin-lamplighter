package engine

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/PosvdM/cpa-plugin-lamplighter/internal/store"
)

// knowGroups adds quota groups the engine knows, without windows, for
// tests that write samples of them to the history directly: the page's
// history has only the series of the groups the engine knows.
func knowGroups(e *Engine, keys ...string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, key := range keys {
		if e.groups[key] == nil {
			e.groups[key] = &GroupView{Key: key}
		}
	}
}

// The page's history leaves out the quota groups the engine does not
// know, as of an account disabled in CPA; get_quota_history still
// reports them as a retired account. The history files keep the samples:
// the series shows on the page again once the account is back.
func TestPageHistoryLeavesOutGroupsTheEngineDoesNotKnow(t *testing.T) {
	c := &clock{t: time.Date(2026, 10, 4, 12, 0, 0, 0, shanghai)}
	h := standardHost(c)
	e, _ := newTestEngine(t, h, c)
	ctx := context.Background()
	poll := func() {
		t.Helper()
		e.poll(ctx, e.config(), c.t, "", false)
		e.flushSamples(c.t, true)
	}
	poll()
	// The accounts of the page's series, by auth_index of the group key.
	accounts := func() map[string]bool {
		t.Helper()
		out := map[string]bool{}
		for _, history := range []func() (HistoryResponse, error){
			func() (HistoryResponse, error) { return e.History(24*time.Hour, "") },
			func() (HistoryResponse, error) { return e.HistoryRange("24h", "") },
		} {
			resp, err := history()
			if err != nil {
				t.Fatal(err)
			}
			for _, s := range resp.Series {
				if s.Label == s.Group || s.SourceLabel == s.Group || s.Provider == "" || s.AuthIndex == "" {
					t.Fatalf("series without its group's metadata: %+v", s)
				}
				out[strings.SplitN(s.Group, ":", 3)[1]] = true
			}
		}
		return out
	}
	if got := accounts(); !got["1"] || !got["2"] {
		t.Fatalf("before: accounts %v", got)
	}

	c.t = c.t.Add(10 * time.Minute)
	h.auths[1].Disabled = true
	poll()
	for key := range e.groups {
		if strings.HasPrefix(key, "codex:2:") {
			t.Fatalf("group %s of the disabled account is still known", key)
		}
	}
	if got := accounts(); !got["1"] || got["2"] {
		t.Fatalf("disabled: accounts %v", got)
	}
	// The MCP history keeps the group, named by its key.
	mcp, err := e.mcpHistoryRange(ctx, "24h", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	retired := 0
	for _, s := range mcp.Series {
		if strings.HasPrefix(s.Group, "codex:2:") {
			retired++
			if s.Label != s.Group || s.SourceLabel != s.Group || s.Provider != "" {
				t.Fatalf("MCP series of the disabled account: %+v", s)
			}
		}
	}
	if retired == 0 {
		t.Fatalf("MCP history without the disabled account: %+v", mcp.Series)
	}
	e.running, e.lastPoll = true, c.t
	value, err := NewMCPBackend(e).CallTool(ctx, "get_quota_history", map[string]string{"account": retiredAccountLabel, "provider": "codex"})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Series []struct {
			Account string `json:"account"`
			Group   string `json:"group"`
			Points  []any  `json:"points"`
		} `json:"series"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Series) == 0 {
		t.Fatalf("get_quota_history: %s", raw)
	}
	for _, row := range result.Series {
		if row.Account != retiredAccountLabel || row.Group != "retired quota pool" || len(row.Points) == 0 {
			t.Fatalf("get_quota_history: %s", raw)
		}
	}

	c.t = c.t.Add(10 * time.Minute)
	h.auths[1].Disabled = false
	poll()
	if got := accounts(); !got["1"] || !got["2"] {
		t.Fatalf("enabled again: accounts %v", got)
	}
}

// The page's history leaves out the samples of a quota group the engine
// does not know, and still returns its ignition events.
func TestPageHistoryKeepsEventsOfGroupsTheEngineDoesNotKnow(t *testing.T) {
	c := &clock{t: time.Date(2026, 11, 8, 12, 0, 0, 0, time.UTC)}
	e, _ := newTestEngine(t, standardHost(c), c)
	at := c.t.Add(-30 * time.Minute).Unix()
	if err := e.history.Append(
		store.Record{Kind: "s", Time: at, Group: "codex:9:codex:main", Window: "five-hour", Remaining: 70, Source: "active"},
		store.Record{Kind: "e", Time: at + 10, Group: "codex:9:codex:main", Event: "ignite", Level: "info", Message: "event"},
	); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"", "5h"} {
		resp, err := e.History(time.Hour, kind)
		if err != nil {
			t.Fatal(err)
		}
		if len(resp.Series) != 0 {
			t.Fatalf("%q: series %+v", kind, resp.Series)
		}
		if len(resp.Events) != 1 || resp.Events[0].Group != "codex:9:codex:main" || resp.Events[0].Kind != "ignite" {
			t.Fatalf("%q: events %+v", kind, resp.Events)
		}
	}
}
