package engine

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/PosvdM/cpa-plugin-lamplighter/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

// parseConfig parses raw as the configuration file.
func parseConfig(t *testing.T, raw string) config.Config {
	t.Helper()
	cfg, err := config.Parse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

// For a provider with group checkboxes, an empty groups list in the file
// selects no group, and a missing one keeps the default groups. Other
// providers ignite every group with an empty list.
func TestIgnitionGroupsEmptyAndAbsent(t *testing.T) {
	for _, tc := range []struct {
		name, raw          string
		gemini, claudeGPT  bool
		claudeMain, codexs bool
	}{
		{"absent", `{"providers":{"antigravity":{"ignite":true}}}`, true, false, true, true},
		{"empty", `{"providers":{"antigravity":{"ignite":true,"groups":[]}}}`, false, false, true, true},
		{"null", `{"providers":{"antigravity":{"ignite":true,"groups":null}}}`, true, false, true, true},
		{"both", `{"providers":{"antigravity":{"ignite":true,"groups":["Gemini","Claude / GPT"]}}}`, true, true, true, true},
		{"empty for providers without checkboxes", `{"providers":{"antigravity":{"ignite":true,"groups":[]},"claude":{"groups":[]},"codex":{"groups":[]}}}`, false, false, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := parseConfig(t, tc.raw)
			got := []bool{
				groupIgnitable(cfg, "antigravity", "Gemini"),
				groupIgnitable(cfg, "antigravity", "Claude / GPT"),
				groupIgnitable(cfg, "claude", "Claude"),
				groupIgnitable(cfg, "codex", "Codex"),
			}
			if want := []bool{tc.gemini, tc.claudeGPT, tc.claudeMain, tc.codexs}; !slices.Equal(got, want) {
				t.Fatalf("ignitable %v, want %v (groups %#v)", got, want, cfg.Providers["antigravity"].Groups)
			}
		})
	}
}

// antigravityTarget returns the Antigravity target of e, if any.
func antigravityTarget(e *Engine) (target, bool) {
	for _, t := range e.collectTargets(e.config()) {
		if t.group.Provider == "antigravity" {
			return t, true
		}
	}
	return target{}, false
}

// Unchecking the last Antigravity group stops its ignition: no target and
// no request.
func TestUncheckedLastGroupStopsIgnition(t *testing.T) {
	c := &clock{t: time.Date(2026, 10, 4, 12, 0, 0, 0, shanghai)}
	e, _ := newTestEngine(t, standardHost(c), c)
	configure := func(raw string) {
		cfg := parseConfig(t, raw)
		cfg.Timezone = "Asia/Shanghai"
		cfg.Ignition.Enabled = true
		e.Configure(cfg, nil)
	}
	configure(`{"providers":{"antigravity":{"ignite":true}}}`)
	e.poll(context.Background(), e.config(), c.t, "", false)
	chosen, ok := antigravityTarget(e)
	if !ok || !e.mayIgnite(chosen) {
		t.Fatalf("Gemini must be ignited by default: target %v", ok)
	}
	// The page saves the unchecked last group as an empty list.
	configure(`{"providers":{"antigravity":{"ignite":true,"groups":[]}}}`)
	if _, ok := antigravityTarget(e); ok || e.mayIgnite(chosen) {
		t.Fatalf("an unchecked group is still ignited: target %v", ok)
	}
}

// Turning monitoring of a provider off stops its ignition at once, while
// the account and groups of the last poll are still loaded.
func TestMonitorOffStopsIgnition(t *testing.T) {
	c := &clock{t: time.Date(2026, 10, 4, 12, 0, 0, 0, shanghai)}
	e, _ := newTestEngine(t, standardHost(c), c)
	e.poll(context.Background(), e.config(), c.t, "", false)
	chosen := claudeTarget(t, e)
	cfg := e.config()
	claude := cfg.Providers["claude"]
	claude.Monitor = false
	cfg.Providers["claude"] = claude
	e.Configure(cfg, nil)
	if e.creds["3"] == nil {
		t.Fatal("the test needs the account still loaded")
	}
	if e.mayIgnite(chosen) {
		t.Fatal("a provider that is not monitored may still ignite")
	}
	for _, t2 := range e.collectTargets(e.config()) {
		if t2.group.Provider == "claude" {
			t.Fatal("a provider that is not monitored is still a target")
		}
	}
}

// Monitoring turned off during a round drops the requests not sent yet.
func TestMonitorOffDuringARound(t *testing.T) {
	old := confirmDelays
	confirmDelays = []time.Duration{time.Millisecond}
	defer func() { confirmDelays = old }()
	c := &clock{t: time.Date(2026, 10, 4, 12, 0, 0, 0, shanghai)}
	h := twoTargetHost(c)
	e, _ := newTestEngine(t, h, c)
	ctx := context.Background()
	e.poll(ctx, e.config(), c.t, "", false)
	key := claudeTarget(t, e).group.Key
	h.execute = func(req pluginapi.HostModelExecutionRequest) (pluginapi.HostModelExecutionResponse, error) {
		cfg := e.config()
		for _, id := range []string{"claude", "codex"} {
			p := cfg.Providers[id]
			p.Monitor = false
			cfg.Providers[id] = p
		}
		e.Configure(cfg, nil)
		return pluginapi.HostModelExecutionResponse{}, pinUnservedErr
	}
	e.performDue(ctx, e.config())
	if len(h.executed) != 1 {
		t.Fatalf("requests after the change: %+v", h.executed[1:])
	}
	if ts := e.state.Target(key); ts.ConsecutiveFailures != 0 || ts.LastError != "" {
		t.Fatalf("a dropped ignition was recorded as a failure: %+v", ts)
	}
}
