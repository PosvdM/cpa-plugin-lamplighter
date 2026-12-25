package engine

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/PosvdM/cpa-plugin-lamplighter/internal/config"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/host"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/providers"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/quota"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

// pinUnservedErr is CPA's local refusal of a candidate model for the
// account, which makes an ignition try the next candidate.
var pinUnservedErr = &host.Error{Code: "auth_not_found", Message: "no auth available"}

// twoTargetHost is claudeIgnitionHost with the 5-hour window of Codex
// account 1 ended too, so that one round of ignitions has a second target
// after Claude.
func twoTargetHost(c *clock) *fakeHost {
	h := claudeIgnitionHost(c, nil)
	base := h.http
	h.http = func(req pluginapi.HTTPRequest) pluginapi.HTTPResponse {
		if req.URL == providers.CodexUsageURL && req.Headers.Get("Authorization") == "Bearer t1" {
			ended := c.t.Add(-time.Minute).Unix()
			return pluginapi.HTTPResponse{StatusCode: 200, Body: []byte(`{"rate_limit":{"primary_window":{"used_percent":0,"limit_window_seconds":18000,"reset_at":` +
				strconv.FormatInt(ended, 10) + `}}}`)}
		}
		return base(req)
	}
	return h
}

// Settings changed while a round of automatic ignitions runs apply to the
// next request: the remaining candidate models and targets are dropped, and
// the drop is no failure.
func TestAutomaticIgnitionRechecksSettingsBeforeEachRequest(t *testing.T) {
	old := confirmDelays
	confirmDelays = []time.Duration{time.Millisecond}
	defer func() { confirmDelays = old }()
	for _, tc := range []struct {
		name   string
		change func(c *clock, cfg *config.Config)
	}{
		{"unchanged", nil},
		{"ignition off", func(_ *clock, cfg *config.Config) { cfg.Ignition.Enabled = false }},
		{"provider off", func(_ *clock, cfg *config.Config) {
			for _, id := range []string{"claude", "codex"} {
				p := cfg.Providers[id]
				p.Ignite = false
				cfg.Providers[id] = p
			}
		}},
		{"group deselected", func(_ *clock, cfg *config.Config) {
			for _, id := range []string{"claude", "codex"} {
				p := cfg.Providers[id]
				p.Groups = []string{"Some other group"}
				cfg.Providers[id] = p
			}
		}},
		{"past the ignition hours", func(c *clock, _ *config.Config) {
			c.t = time.Date(2026, 10, 4, 22, 31, 0, 0, shanghai)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &clock{t: time.Date(2026, 10, 4, 12, 0, 0, 0, shanghai)}
			h := twoTargetHost(c)
			e, _ := newTestEngine(t, h, c)
			ctx := context.Background()
			e.poll(ctx, e.config(), c.t, "", false)
			key := claudeTarget(t, e).group.Key
			if n := len(e.collectTargets(e.config())); n < 2 {
				t.Fatalf("want two targets, got %d", n)
			}
			next := h.execute
			h.execute = func(req pluginapi.HostModelExecutionRequest) (pluginapi.HostModelExecutionResponse, error) {
				if len(h.executed) == 1 {
					if tc.change != nil {
						cfg := e.config()
						tc.change(c, &cfg)
						e.Configure(cfg, nil)
					}
					// CPA refuses the first candidate: the next one would follow.
					return pluginapi.HostModelExecutionResponse{}, pinUnservedErr
				}
				return next(req)
			}
			e.performDue(ctx, e.config())
			if tc.change == nil {
				// Without a change, the second candidate and the Codex target follow.
				if len(h.executed) < 3 || !slices.ContainsFunc(h.executed, func(r pluginapi.HostModelExecutionRequest) bool { return accountOf(r) == "1" }) {
					t.Fatalf("executed %+v", h.executed)
				}
				return
			}
			if len(h.executed) != 1 {
				t.Fatalf("requests after the change: %+v", h.executed[1:])
			}
			ts := e.state.Target(key)
			if ts.ConsecutiveFailures != 0 || ts.LastError != "" || ts.RetryAtEpoch != 0 || ts.CircuitOpenUntilEpoch != 0 {
				t.Fatalf("a dropped ignition was recorded as a failure: %+v", ts)
			}
		})
	}
}

// A manual ignition finds its target by key with ignition.enabled off and
// tries every candidate.
func TestManualIgnitionIgnoresIgnitionEnabled(t *testing.T) {
	old := confirmDelays
	confirmDelays = []time.Duration{time.Millisecond}
	defer func() { confirmDelays = old }()
	c := &clock{t: time.Date(2026, 10, 4, 12, 0, 0, 0, shanghai)}
	h := claudeIgnitionHost(c, pinUnservedErr)
	e, _ := newTestEngine(t, h, c)
	ctx := context.Background()
	cfg := e.config()
	cfg.Ignition.Enabled = false
	e.Configure(cfg, nil)
	e.poll(ctx, cfg, c.t, "", false)
	key := claudeTarget(t, e).group.Key
	cmd := command{kind: "ignite", arg: key, reply: make(chan commandReply, 1)}
	e.runCommand(ctx, cmd)
	if err := (<-cmd.reply).err; err != nil || len(h.executed) != 2 {
		t.Fatalf("err=%v executed=%+v", err, h.executed)
	}
	cmd = command{kind: "ignite", arg: key + "x", reply: make(chan commandReply, 1)}
	e.runCommand(ctx, cmd)
	if err := (<-cmd.reply).err; !errors.Is(err, errNoTarget) {
		t.Fatalf("a key that is no exact match: %v", err)
	}
}

// A reading after the ignition that still carries the reset of the window
// the ignition was meant to replace does not confirm it.
func TestConfirmationKeepsTheResetBeforeIgnition(t *testing.T) {
	c := &clock{t: time.Date(2026, 10, 4, 12, 0, 0, 0, shanghai)}
	e, _ := newTestEngine(t, standardHost(c), c)
	e.poll(context.Background(), e.config(), c.t, "", false)
	chosen := claudeTarget(t, e)
	key := chosen.group.Key
	reset := c.t.Add(4 * time.Hour)
	setWindow := func(readAt, reset time.Time) {
		e.mu.Lock()
		defer e.mu.Unlock()
		for i, w := range e.groups[key].Windows {
			if quota.IsFiveHour(w.Window) {
				e.groups[key].Windows[i].Reset, e.groups[key].Windows[i].ReadAt = reset, readAt
			}
		}
	}
	setWindow(c.t.Add(-time.Minute), reset)
	e.state.Target(key).RollingReset = true
	start := c.t
	base := e.ignitionBase(key, start)
	e.state.Target(key).RollingReset = false
	setWindow(start.Add(time.Second), reset)
	if e.confirmed(key, base, c.t) {
		t.Fatal("the reset from before the ignition confirmed it")
	}
	setWindow(start.Add(time.Second), reset.Add(time.Minute))
	if !e.confirmed(key, base, c.t) {
		t.Fatal("a new reset read after the ignition must confirm it")
	}
	// A window that was running before is no old window: a manual ignition
	// on it is confirmed by its reset.
	setWindow(c.t.Add(-time.Minute), reset)
	running := e.ignitionBase(key, start)
	setWindow(start.Add(time.Second), reset)
	if !running.oldReset.IsZero() || !e.confirmed(key, running, c.t) {
		t.Fatalf("running window %+v", running)
	}
}
