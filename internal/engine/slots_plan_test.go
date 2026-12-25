package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/PosvdM/cpa-plugin-lamplighter/internal/config"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/host"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/providers"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/quota"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/store"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

// slotDay is a time on 2026-12-01 in Shanghai.
func slotDay(hour, minute, second, nano int) time.Time {
	return time.Date(2026, 12, 1, hour, minute, second, nano, shanghai)
}

// A Codex window that runs until 15:00 and a 429 at the 12:00 slot that
// pauses the target: the query at 12:05 shows the same 15:00, the same
// window, which neither ends the pause nor ignites the target again.
func TestSameResetKeepsThePauseOfA429(t *testing.T) {
	ctx := context.Background()
	c := &clock{t: slotDay(11, 58, 0, 0)}
	h := standardHost(c)
	reset := slotDay(15, 0, 0, 0)
	base := h.http
	h.http = func(req pluginapi.HTTPRequest) pluginapi.HTTPResponse {
		if req.URL != providers.CodexUsageURL || req.Headers.Get("Authorization") != "Bearer t1" {
			return base(req)
		}
		body := `{"rate_limit":{"primary_window":{"used_percent":40,"limit_window_seconds":18000,"reset_at":` +
			strconv.FormatInt(reset.Unix(), 10) + `},"secondary_window":{"used_percent":10,"limit_window_seconds":604800,"reset_after_seconds":86400}}}`
		return pluginapi.HTTPResponse{StatusCode: 200, Body: []byte(body)}
	}
	h.execute = func(req pluginapi.HostModelExecutionRequest) (pluginapi.HostModelExecutionResponse, error) {
		if accountOf(req) == "1" {
			return pluginapi.HostModelExecutionResponse{StatusCode: 429}, &host.Error{Code: "host_call_failed", Message: "upstream rejected", Status: 429}
		}
		return pluginapi.HostModelExecutionResponse{StatusCode: 200}, nil
	}
	e, _ := newTestEngine(t, h, c)
	cfg := e.config()
	key := "codex:1:codex:main"
	requests := func() int {
		n := 0
		for _, req := range h.executed {
			if accountOf(req) == "1" {
				n++
			}
		}
		return n
	}
	e.poll(ctx, cfg, c.t, "", false)
	c.t = slotDay(12, 0, 3, 0)
	e.performDue(ctx, cfg)
	if requests() != 1 {
		t.Fatalf("not ignited at the slot: %+v", h.executed)
	}
	if ts := e.state.Target(key); ts.CircuitOpenUntilEpoch == 0 {
		t.Fatalf("429 did not pause: %+v", ts)
	}
	for _, now := range []time.Time{slotDay(12, 5, 0, 0), slotDay(12, 8, 0, 0)} {
		c.t = now
		e.poll(ctx, cfg, c.t, "", false)
		e.performDue(ctx, cfg)
	}
	if requests() != 1 {
		t.Fatalf("sent again within the pause: %d requests", requests())
	}
	if ts := e.state.Target(key); ts.CircuitOpenUntilEpoch == 0 || ts.RetryAtEpoch == 0 {
		t.Fatalf("the reading ended the pause: %+v", ts)
	}
}

// The time planned within a slot does not move earlier: a Claude window
// that resets at 12:05 with grace_seconds 60 is planned at 12:06; at
// 12:05:10 the full window that replaces the passed reset a
// query shows then has no reset, and the request still waits for 12:06.
func TestRenewedWindowDoesNotPullThePlanEarlier(t *testing.T) {
	ctx := context.Background()
	c := &clock{t: slotDay(11, 58, 0, 0)}
	e, h := newClaudeEngine(t, c, slotDay(12, 5, 0, 0), 40)
	cfg := e.config()
	cfg.Ignition.GraceSeconds = 60
	e.Configure(cfg, nil)
	cfg = e.config()
	e.poll(ctx, cfg, c.t, "", false)
	if due := claudeNextDue(t, e); !due.Equal(slotDay(12, 6, 0, 0)) {
		t.Fatalf("next due %v", due.In(shanghai))
	}
	c.t = slotDay(12, 5, 10, 0)
	setClaudeWindow(h, time.Time{}, 100)
	e.poll(ctx, cfg, c.t, "", false)
	if w := statusWindow(e, "3", quota.WindowFiveHour); !w.Reset.IsZero() || w.Remaining != 100 {
		t.Fatalf("window not renewed: %+v", w)
	}
	e.performDue(ctx, cfg)
	if claudeRequests(h) != 0 {
		t.Fatalf("sent before the reset plus the grace: %+v", h.executed)
	}
	if due := claudeNextDue(t, e); !due.Equal(slotDay(12, 6, 0, 0)) {
		t.Fatalf("next due after the renewal %v", due.In(shanghai))
	}
	c.t = slotDay(12, 6, 0, 0)
	e.performDue(ctx, cfg)
	if claudeRequests(h) != 1 {
		t.Fatalf("not sent at 12:06: %+v", h.executed)
	}
}

// The end of the window of a success at 07:09:59, plus grace_seconds,
// falls after 12:09, a minute before the end of the tolerance: the
// request goes out at the slot plus grace_seconds, not at 12:10:00, which
// a timer a moment late would miss.
func TestRequestIsNotPlannedAtTheEndOfTheTolerance(t *testing.T) {
	ctx := context.Background()
	c := &clock{t: slotDay(9, 0, 0, 0)}
	e, _ := newClaudeEngine(t, c, time.Time{}, 100)
	cfg := e.config()
	cfg.Ignition.GraceSeconds = 3
	e.Configure(cfg, nil)
	e.poll(ctx, e.config(), c.t, "", false)
	e.state.Target("claude:3:claude:main").LastSuccessEpoch = float64(slotDay(7, 9, 59, 0).Unix())
	if due := claudeNextDue(t, e); !due.Equal(slotDay(12, 0, 3, 0)) {
		t.Fatalf("next due %v, want 12:00:03", due.In(shanghai))
	}
}

// No request goes out before the time planned, not even a moment before:
// at 12:04:59.8 the window that resets at 12:05 still runs.
func TestNoRequestBeforeTheTimePlanned(t *testing.T) {
	ctx := context.Background()
	c := &clock{t: slotDay(11, 58, 0, 0)}
	e, h := newClaudeEngine(t, c, slotDay(12, 5, 0, 0), 40)
	cfg := e.config()
	e.poll(ctx, cfg, c.t, "", false)
	c.t = slotDay(12, 4, 59, 800000000)
	e.performDue(ctx, cfg)
	if claudeRequests(h) != 0 {
		t.Fatalf("sent 200 ms early: %+v", h.executed)
	}
	c.t = slotDay(12, 5, 0, 0)
	e.performDue(ctx, cfg)
	if claudeRequests(h) != 1 {
		t.Fatalf("not sent at 12:05: %+v", h.executed)
	}
}

// Each success is saved to state.json before the next target of the round
// is ignited: a crash while the second one confirms does not lose the
// first, which a restart within the slot would ignite again.
func TestEachSuccessIsSavedBeforeTheNextTarget(t *testing.T) {
	ctx := context.Background()
	c := &clock{t: slotDay(12, 0, 0, 0)}
	h := standardHost(c)
	var e *Engine
	var firstAccount string
	saved := -1.0
	h.execute = func(req pluginapi.HostModelExecutionRequest) (pluginapi.HostModelExecutionResponse, error) {
		if accountOf(req) != "1" && accountOf(req) != "2" {
			return pluginapi.HostModelExecutionResponse{StatusCode: 200}, nil
		}
		if firstAccount == "" {
			firstAccount = accountOf(req)
		} else if saved < 0 {
			state, _, err := e.stateFile.Load()
			if err != nil {
				t.Errorf("load: %v", err)
			}
			saved = 0
			if ts := state.Scheduler["codex:"+firstAccount+":codex:main"]; ts != nil {
				saved = ts.LastSuccessEpoch
			}
		}
		return pluginapi.HostModelExecutionResponse{StatusCode: 200}, nil
	}
	e, _ = newTestEngine(t, h, c)
	cfg := e.config()
	e.poll(ctx, cfg, c.t, "", false)
	e.performDue(ctx, cfg)
	if firstAccount == "" || saved < 0 {
		t.Fatalf("both Codex accounts not ignited: %+v", h.executed)
	}
	if ts := e.state.Target("codex:" + firstAccount + ":codex:main"); ts.LastSuccessEpoch == 0 {
		t.Fatalf("the first ignition did not succeed: %+v", ts)
	}
	if saved == 0 {
		t.Fatal("the first success was not in state.json while the second target was ignited")
	}
}

// Each target is taken afresh right before it is ignited: a reading
// applied while an earlier target was ignited, such as a used-up 7-day
// window or a reset within the tolerance of the slot, counts.
func TestEachTargetIsCheckedAfresh(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(g *GroupView)
	}{
		{"7-day window used up", func(g *GroupView) {
			for i := range g.Windows {
				if !quota.IsFiveHour(g.Windows[i].Window) {
					g.Windows[i].Remaining = 0
				}
			}
		}},
		{"reset within the tolerance", func(g *GroupView) {
			for i := range g.Windows {
				if quota.IsFiveHour(g.Windows[i].Window) {
					g.Windows[i].Reset = slotDay(12, 6, 0, 0)
				}
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			c := &clock{t: slotDay(12, 0, 0, 0)}
			h := standardHost(c)
			var e *Engine
			var accounts []string
			h.execute = func(req pluginapi.HostModelExecutionRequest) (pluginapi.HostModelExecutionResponse, error) {
				if accountOf(req) == "1" || accountOf(req) == "2" {
					accounts = append(accounts, accountOf(req))
					if len(accounts) == 1 {
						other := "2"
						if accountOf(req) == "2" {
							other = "1"
						}
						e.mu.Lock()
						tc.change(e.groups["codex:"+other+":codex:main"])
						e.mu.Unlock()
					}
				}
				return pluginapi.HostModelExecutionResponse{StatusCode: 200}, nil
			}
			e, _ = newTestEngine(t, h, c)
			cfg := e.config()
			e.poll(ctx, cfg, c.t, "", false)
			e.performDue(ctx, cfg)
			if len(accounts) != 1 {
				t.Fatalf("the other account was ignited on its old reading: %v", accounts)
			}
		})
	}
}

// No failure holds a target past the next slot: the eighth transient
// failure that max_transient_failures 10 allows, which used to wait 656100
// seconds, is retried at the next slot, 17:00, which the failure event and
// next_due name.
func TestLongRetryWaitsForTheNextSlot(t *testing.T) {
	ctx := context.Background()
	c := &clock{t: slotDay(12, 0, 3, 0)}
	e, _ := newClaudeEngine(t, c, time.Time{}, 100)
	cfg := e.config()
	cfg.Ignition.MaxTransientFailures = 10
	e.Configure(cfg, nil)
	cfg = e.config()
	e.poll(ctx, cfg, c.t, "", false)
	key := "claude:3:claude:main"
	e.state.Target(key).ConsecutiveFailures = 7
	h := e.host.(*fakeHost)
	h.execute = func(pluginapi.HostModelExecutionRequest) (pluginapi.HostModelExecutionResponse, error) {
		return pluginapi.HostModelExecutionResponse{}, errors.New("connection reset")
	}
	e.performDue(ctx, cfg)
	if ts := e.state.Target(key); ts.ConsecutiveFailures != 8 || ts.CircuitOpenUntilEpoch != 0 {
		t.Fatalf("target %+v", ts)
	}
	want := slotDay(17, 0, 0, 0)
	var ev Event
	for _, candidate := range e.Status().Events {
		if candidate.Kind == "ignite_failed" {
			ev = candidate
			break
		}
	}
	if at, _ := time.Parse(time.RFC3339, ev.Params["retry_at"]); !at.Equal(want) {
		t.Fatalf("event %+v, want retry_at %v", ev, want)
	}
	if due := claudeNextDue(t, e); !due.Equal(want) {
		t.Fatalf("next due %v, want %v", due.In(shanghai), want.In(shanghai))
	}
}

// The plan and the known reset of a target whose group is no longer
// loaded are dropped; those of a loaded one stay.
func TestPlansOfUnloadedTargetsAreDropped(t *testing.T) {
	ctx := context.Background()
	c := &clock{t: slotDay(11, 58, 0, 0)}
	e, _ := newClaudeEngine(t, c, slotDay(12, 5, 0, 0), 40)
	cfg := e.config()
	e.poll(ctx, cfg, c.t, "", false)
	gone := "claude:9:claude:main"
	e.state.Scheduler[gone] = &store.TargetState{LastSuccessEpoch: 1, ClosedSlotEpoch: 2, PlanSlotEpoch: 3, PlanDueEpoch: 4}
	e.refreshTargets(cfg)
	if ts := e.state.Scheduler[gone]; ts.ClosedSlotEpoch != 0 || ts.PlanSlotEpoch != 0 || ts.PlanDueEpoch != 0 || ts.LastSuccessEpoch != 1 {
		t.Fatalf("unloaded target %+v", ts)
	}
	if ts := e.state.Target("claude:3:claude:main"); ts.PlanDueEpoch == 0 {
		t.Fatalf("loaded target %+v", ts)
	}
}

// codexPauseEngine is a test engine whose Codex account 1 reports a
// 5-hour window resetting at *reset and answers every ignition with a 429.
// requests counts the ignitions of account 1.
func codexPauseEngine(t *testing.T, c *clock, reset *time.Time) (*Engine, func() int) {
	h := standardHost(c)
	base := h.http
	h.http = func(req pluginapi.HTTPRequest) pluginapi.HTTPResponse {
		if req.URL != providers.CodexUsageURL || req.Headers.Get("Authorization") != "Bearer t1" {
			return base(req)
		}
		body := `{"rate_limit":{"primary_window":{"used_percent":40,"limit_window_seconds":18000,"reset_at":` +
			strconv.FormatInt(reset.Unix(), 10) + `},"secondary_window":{"used_percent":10,"limit_window_seconds":604800,"reset_after_seconds":86400}}}`
		return pluginapi.HTTPResponse{StatusCode: 200, Body: []byte(body)}
	}
	h.execute = func(req pluginapi.HostModelExecutionRequest) (pluginapi.HostModelExecutionResponse, error) {
		if accountOf(req) == "1" {
			return pluginapi.HostModelExecutionResponse{StatusCode: 429}, &host.Error{Code: "host_call_failed", Message: "upstream rejected", Status: 429}
		}
		return pluginapi.HostModelExecutionResponse{StatusCode: 200}, nil
	}
	e, _ := newTestEngine(t, h, c)
	return e, func() int {
		n := 0
		for _, req := range h.executed {
			if accountOf(req) == "1" {
				n++
			}
		}
		return n
	}
}

// A 429 at 12:00:03 pauses the Codex target until the next slot, and no
// reading ends the pause early: the reset 12:09:05 read again at 12:08:35,
// then the first placeholder of the idle window after it, 17:09:35, at
// 12:09:35, which the new-window rule took for a new window and ignited
// again within the slot. At 17:00 the pause is over and the target is
// tried again.
func TestNoReadingEndsThePauseOfA429(t *testing.T) {
	ctx := context.Background()
	c := &clock{t: slotDay(11, 58, 0, 0)}
	reset := slotDay(12, 9, 5, 0)
	e, requests := codexPauseEngine(t, c, &reset)
	cfg := e.config()
	cfg.Ignition.GraceSeconds = 3
	e.Configure(cfg, nil)
	cfg = e.config()
	key := "codex:1:codex:main"
	e.poll(ctx, cfg, c.t, "", false)
	c.t = slotDay(12, 0, 3, 0)
	e.performDue(ctx, cfg)
	if requests() != 1 {
		t.Fatalf("not ignited at the slot: %d", requests())
	}
	for _, step := range []struct {
		now, reset time.Time
	}{
		{slotDay(12, 8, 35, 0), reset},
		{slotDay(12, 9, 35, 0), slotDay(17, 9, 35, 0)},
		{slotDay(12, 9, 40, 0), slotDay(17, 9, 40, 0)},
	} {
		c.t, reset = step.now, step.reset
		e.poll(ctx, cfg, c.t, "", false)
		e.performDue(ctx, cfg)
	}
	if requests() != 1 {
		t.Fatalf("sent again within the pause: %d requests", requests())
	}
	ts := e.state.Target(key)
	if until := epochTime(ts.CircuitOpenUntilEpoch); !until.Equal(slotDay(17, 0, 0, 0)) || ts.ConsecutiveFailures != 1 {
		t.Fatalf("pause %v, target %+v", until.In(shanghai), ts)
	}
	c.t = slotDay(17, 0, 3, 0)
	reset = slotDay(22, 0, 0, 0)
	e.poll(ctx, cfg, c.t, "", false)
	e.performDue(ctx, cfg)
	if requests() != 2 {
		t.Fatalf("not tried again at the next slot: %d requests", requests())
	}
}

// The first transient failure at 12:04:30 retries at 12:09:30, after
// 12:09, so the 12:00 slot is given up for the target: a wake at 12:09:31,
// with the retry over and the tolerance still running, sends nothing, and
// the target waits for 17:00.
func TestGivenUpSlotSendsNothingAfterTheRetry(t *testing.T) {
	ctx := context.Background()
	c := &clock{t: slotDay(11, 58, 0, 0)}
	e, h := newClaudeEngine(t, c, time.Time{}, 100)
	cfg := e.config()
	e.poll(ctx, cfg, c.t, "", false)
	h.execute = func(pluginapi.HostModelExecutionRequest) (pluginapi.HostModelExecutionResponse, error) {
		return pluginapi.HostModelExecutionResponse{}, errors.New("connection reset")
	}
	c.t = slotDay(12, 4, 30, 0)
	e.performDue(ctx, cfg)
	if claudeRequests(h) != 1 {
		t.Fatalf("not ignited at 12:04:30: %+v", h.executed)
	}
	c.t = slotDay(12, 9, 31, 0)
	e.refreshTargets(cfg)
	e.performDue(ctx, cfg)
	if claudeRequests(h) != 1 {
		t.Fatalf("sent within the slot given up: %+v", h.executed)
	}
	if due := claudeNextDue(t, e); !due.Equal(slotDay(17, 0, 0, 0)) {
		t.Fatalf("next due %v, want 17:00", due.In(shanghai))
	}
}

// The plans of a target stay while its account is in CPA's credential
// list, even with no reading, as when the first query after a restart
// fails; they are dropped once the list no longer has the account, also
// when it has no account at all, and not before the list has been read.
func TestPlansGoOnlyWithTheAccount(t *testing.T) {
	ctx := context.Background()
	c := &clock{t: slotDay(11, 58, 0, 0)}
	h := standardHost(c)
	base := h.http
	h.http = func(req pluginapi.HTTPRequest) pluginapi.HTTPResponse {
		if req.URL == providers.CodexUsageURL && req.Headers.Get("Authorization") == "Bearer t1" {
			return pluginapi.HTTPResponse{StatusCode: 500}
		}
		return base(req)
	}
	e, _ := newTestEngine(t, h, c)
	cfg := e.config()
	key := "codex:1:codex:main"
	plan := func() *store.TargetState {
		return &store.TargetState{LastSuccessEpoch: 1, PlanSlotEpoch: float64(slotDay(12, 0, 0, 0).Unix()), PlanDueEpoch: float64(slotDay(12, 6, 0, 0).Unix()), ClosedSlotEpoch: 2}
	}
	e.state.Scheduler[key] = plan()
	e.state.Scheduler["claude:9:claude:main"] = plan()
	e.refreshTargets(cfg)
	if ts := e.state.Scheduler[key]; ts.PlanDueEpoch == 0 {
		t.Fatalf("dropped before the account list was read: %+v", ts)
	}
	e.poll(ctx, cfg, c.t, "", false)
	e.refreshTargets(cfg)
	if _, ok := e.group(key); ok {
		t.Fatal("the failed query gave the group a reading")
	}
	if ts := e.state.Scheduler[key]; ts.PlanDueEpoch == 0 || ts.PlanSlotEpoch == 0 || ts.ClosedSlotEpoch == 0 {
		t.Fatalf("plan of a listed account without a reading dropped: %+v", ts)
	}
	if ts := e.state.Scheduler["claude:9:claude:main"]; ts.PlanDueEpoch != 0 || ts.ClosedSlotEpoch != 0 || ts.LastSuccessEpoch != 1 {
		t.Fatalf("plan of an account not listed kept: %+v", ts)
	}
	// CPA lists no account at all.
	h.mu.Lock()
	h.auths = nil
	h.mu.Unlock()
	e.poll(ctx, cfg, c.t, "", false)
	e.refreshTargets(cfg)
	for k, ts := range e.state.Scheduler {
		if ts.PlanDueEpoch != 0 || ts.PlanSlotEpoch != 0 || ts.ClosedSlotEpoch != 0 {
			t.Fatalf("%s kept its plan with no account listed: %+v", k, ts)
		}
	}
}

// A state.json of a version before closed_slot_epoch with a failure at
// 12:04:30 whose retry at 12:09:30 gave up the 12:00 slot, loaded at
// 12:09:31: the slot stays given up, and the target waits for 17:00.
func TestOldStateKeepsTheSlotItGaveUp(t *testing.T) {
	old := confirmDelays
	confirmDelays = []time.Duration{time.Millisecond}
	t.Cleanup(func() { confirmDelays = old })
	ctx := context.Background()
	c := &clock{t: slotDay(12, 9, 31, 0)}
	h := claudeIgnitionHost(c, nil)
	setClaudeWindow(h, time.Time{}, 100)
	dir := t.TempDir()
	epochOf := func(t time.Time) string { return strconv.FormatInt(t.Unix(), 10) }
	state := `{"scheduler":{"claude:3:claude:main":{"last_attempt_epoch":` + epochOf(slotDay(12, 4, 30, 0)) +
		`,"last_error":"connection reset","last_failure_epoch":` + epochOf(slotDay(12, 4, 30, 0)) +
		`,"consecutive_failures":1,"retry_at_epoch":` + epochOf(slotDay(12, 9, 30, 0)) +
		`,"plan_slot_epoch":` + epochOf(slotDay(17, 0, 0, 0)) + `,"plan_due_epoch":` + epochOf(slotDay(17, 0, 0, 0)) + `}}}`
	if err := os.WriteFile(filepath.Join(dir, "state.json"), []byte(state), 0o600); err != nil {
		t.Fatal(err)
	}
	e, _ := newTestEngineIn(t, h, c, dir)
	cfg := e.config()
	cfg.Providers["codex"] = config.Provider{Monitor: true}
	e.Configure(cfg, nil)
	cfg = e.config()
	e.poll(ctx, cfg, c.t, "", false)
	e.performDue(ctx, cfg)
	if n := claudeRequests(h); n != 0 {
		t.Fatalf("sent within the slot given up: %d requests", n)
	}
	if due := claudeNextDue(t, e); !due.Equal(slotDay(17, 0, 0, 0)) {
		t.Fatalf("next due %v, want 17:00", due.In(shanghai))
	}
	if ts := e.state.Target("claude:3:claude:main"); ts.ClosedSlotEpoch != float64(slotDay(12, 0, 0, 0).Unix()) {
		t.Fatalf("target %+v", ts)
	}
}
