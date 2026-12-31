package engine

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/PosvdM/cpa-plugin-lamplighter/internal/config"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/failure"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/providers"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/quota"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

// A window that is not running between slots, as after a restart or once
// CPA lists the account again, is ignited at the next slot: the slot
// that passed is not made up for. next_due names that slot.
func TestIgnitionWaitsForTheNextSlot(t *testing.T) {
	c := &clock{t: time.Date(2026, 12, 1, 13, 25, 0, 0, shanghai)}
	e, h := newClaudeEngine(t, c, time.Time{}, 100)
	ctx := context.Background()
	cfg := e.config()
	e.poll(ctx, cfg, c.t, "", false)
	e.performDue(ctx, cfg)
	if len(h.executed) != 0 {
		t.Fatalf("ignited between slots: %+v", h.executed)
	}
	slot := time.Date(2026, 12, 1, 17, 0, 0, 0, shanghai)
	e.refreshTargets(cfg)
	found := false
	for _, target := range e.Status().Targets {
		if target.AuthIndex == "3" {
			found = true
			if !target.NextDue.Equal(slot.UTC()) {
				t.Fatalf("next due %v", target.NextDue)
			}
		}
	}
	if !found {
		t.Fatal("missing the Claude target")
	}
	if wake := e.nextDue(cfg); !wake.Equal(slot.UTC()) {
		t.Fatalf("wake %v", wake)
	}
	c.t = slot
	e.performDue(ctx, cfg)
	if len(h.executed) != 1 {
		t.Fatalf("at the slot: %+v", h.executed)
	}
}

// An automatic request is admitted only from a slot to the end of its
// tolerance, 10 minutes after it, not between slots: the last slot keeps
// its tolerance after end_hour. Manual ignition is not bound to them.
func TestRequestsAreAdmittedOnlyWithinASlot(t *testing.T) {
	c := &clock{t: time.Date(2026, 12, 1, 22, 5, 0, 0, shanghai)}
	e, h := newClaudeEngine(t, c, time.Time{}, 100)
	ctx := context.Background()
	cfg := e.config()
	e.poll(ctx, cfg, c.t, "", false)
	chosen := claudeTarget(t, e)
	for _, tc := range []struct {
		at   time.Time
		want bool
	}{
		{time.Date(2026, 12, 1, 6, 59, 59, 0, shanghai), false},
		{time.Date(2026, 12, 1, 7, 0, 0, 0, shanghai), true},
		{time.Date(2026, 12, 1, 11, 59, 59, 800000000, shanghai), false},
		{time.Date(2026, 12, 1, 12, 0, 0, 0, shanghai), true},
		{time.Date(2026, 12, 1, 12, 10, 1, 0, shanghai), false},
		{time.Date(2026, 12, 1, 15, 30, 0, 0, shanghai), false},
		{time.Date(2026, 12, 1, 22, 0, 0, 0, shanghai), true},
		{time.Date(2026, 12, 1, 22, 10, 0, 0, shanghai), true},
		{time.Date(2026, 12, 1, 22, 10, 1, 0, shanghai), false},
		{time.Date(2026, 12, 2, 3, 0, 0, 0, shanghai), false},
	} {
		c.t = tc.at
		if got := e.mayIgnite(chosen); got != tc.want {
			t.Errorf("%v: admitted %v, want %v", tc.at, got, tc.want)
		}
	}

	// Within the last slot's tolerance the window is ignited.
	c.t = time.Date(2026, 12, 1, 22, 5, 0, 0, shanghai)
	e.performDue(ctx, cfg)
	if len(h.executed) != 1 {
		t.Fatalf("at 22:05: %+v", h.executed)
	}

	// A manual ignition after the daily hours is sent and ends as one
	// within them does.
	manual := func(at time.Time) (int, int, string) {
		c := &clock{t: at}
		e, h := newClaudeEngine(t, c, time.Time{}, 100)
		cfg := e.config()
		e.poll(ctx, cfg, c.t, "", false)
		e.performDue(ctx, cfg)
		automatic := len(h.executed)
		err := e.igniteTarget(ctx, cfg, claudeTarget(t, e), true)
		msg := ""
		if err != nil {
			msg = err.Error()
		}
		return automatic, len(h.executed) - automatic, msg
	}
	nightAuto, night, nightErr := manual(time.Date(2026, 12, 1, 23, 30, 0, 0, shanghai))
	_, day, dayErr := manual(time.Date(2026, 12, 1, 15, 30, 0, 0, shanghai))
	if nightAuto != 0 || night != 1 || day != 1 || nightErr != dayErr {
		t.Fatalf("automatic at 23:30 %d; manual at 23:30 %d (%q), at 15:30 %d (%q)", nightAuto, night, nightErr, day, dayErr)
	}
}

// An automatic request goes out only within the tolerance of a slot, read
// right before it is sent: a model list that takes the ignition past
// 12:10 sends nothing, records no failure and leaves the target for the
// next slot; so does a refused candidate, whose next one would go out
// after 12:10.
func TestRequestAfterTheToleranceIsNotSent(t *testing.T) {
	ctx := context.Background()
	start := time.Date(2026, 12, 1, 12, 9, 59, 0, shanghai)

	c := &clock{t: start}
	e, h := newClaudeEngine(t, c, time.Time{}, 100)
	cfg := e.config()
	e.poll(ctx, cfg, c.t, "", false)
	h.models = func(w http.ResponseWriter) {
		c.add(3 * time.Second)
		writeModels(w, "claude-haiku-4-5-20251001", "claude-3-5-haiku-20241022")
	}
	e.performDue(ctx, cfg)
	if len(h.executed) != 0 {
		t.Fatalf("sent at 12:10:02: %+v", h.executed)
	}
	ts := e.state.Target("claude:3:claude:main")
	if ts.ConsecutiveFailures != 0 || ts.RetryAtEpoch != 0 {
		t.Fatalf("a request not sent is no failure: %+v", ts)
	}
	e.refreshTargets(cfg)
	if view, _ := statusTarget(e, "claude:3:claude:main"); !view.NextDue.Equal(time.Date(2026, 12, 1, 17, 0, 0, 0, shanghai)) {
		t.Fatalf("next due %v, want 17:00", view.NextDue.In(shanghai))
	}

	c = &clock{t: start}
	e, h = newClaudeEngine(t, c, time.Time{}, 100)
	cfg = e.config()
	e.poll(ctx, cfg, c.t, "", false)
	h.execute = func(req pluginapi.HostModelExecutionRequest) (pluginapi.HostModelExecutionResponse, error) {
		c.add(2 * time.Second)
		return pluginapi.HostModelExecutionResponse{}, errors.New("auth_not_found: " + req.Model)
	}
	e.performDue(ctx, cfg)
	if len(h.executed) != 1 {
		t.Fatalf("the second candidate went out after 12:10: %+v", h.executed)
	}
	if ts := e.state.Target("claude:3:claude:main"); ts.ConsecutiveFailures != 0 || ts.RetryAtEpoch != 0 {
		t.Fatalf("a candidate not sent is no failure: %+v", ts)
	}
}

// The failure event names when the retry runs: a retry within the
// tolerance of the slot after its delay, one past it at the next slot
// (retry_at), as the schedule runs it.
func TestFailureEventNamesTheRetryThatRuns(t *testing.T) {
	ctx := context.Background()
	c := &clock{t: time.Date(2026, 12, 1, 12, 0, 0, 0, shanghai)}
	e, h := newClaudeEngine(t, c, time.Time{}, 100)
	cfg := e.config()
	e.poll(ctx, cfg, c.t, "", false)
	h.execute = func(pluginapi.HostModelExecutionRequest) (pluginapi.HostModelExecutionResponse, error) {
		return pluginapi.HostModelExecutionResponse{}, errors.New("connection reset")
	}
	lastFailure := func() Event {
		t.Helper()
		for _, ev := range e.Status().Events {
			if ev.Kind == "ignite_failed" {
				return ev
			}
		}
		t.Fatal("no ignite_failed event")
		return Event{}
	}
	e.performDue(ctx, cfg)
	if ev := lastFailure(); ev.Params["retry_seconds"] != "300" || ev.Params["retry_at"] != "" {
		t.Fatalf("first failure %+v", ev)
	}
	c.t = time.Date(2026, 12, 1, 12, 5, 0, 0, shanghai)
	e.performDue(ctx, cfg)
	ev := lastFailure()
	want := time.Date(2026, 12, 1, 17, 0, 0, 0, shanghai)
	if at, _ := time.Parse(time.RFC3339, ev.Params["retry_at"]); !at.Equal(want) {
		t.Fatalf("second failure %+v, want retry_at 17:00", ev)
	}
	if !strings.Contains(ev.Message, "下一个点火时刻 12/01 17:00 重试") {
		t.Fatalf("message %q", ev.Message)
	}
	e.refreshTargets(cfg)
	if view, _ := statusTarget(e, "claude:3:claude:main"); !view.NextDue.Equal(want) {
		t.Fatalf("next due %v", view.NextDue.In(shanghai))
	}
}

// claudeSlotEngine is newClaudeEngine whose ignitions show in Claude's
// quota the window they hit: a running window keeps its reset, and after
// its reset the request starts a new one that ends 5 hours later.
func claudeSlotEngine(t *testing.T, c *clock, reset time.Time, remaining float64) (*Engine, *fakeHost) {
	t.Helper()
	e, h := newClaudeEngine(t, c, reset, remaining)
	current := reset
	h.execute = func(pluginapi.HostModelExecutionRequest) (pluginapi.HostModelExecutionResponse, error) {
		if !current.After(c.t) {
			current = c.t.Add(5 * time.Hour)
		}
		setClaudeWindow(h, current, 99)
		return pluginapi.HostModelExecutionResponse{StatusCode: 200}, nil
	}
	return e, h
}

// claudeRequests counts the requests sent to the Claude account 3.
func claudeRequests(h *fakeHost) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for _, req := range h.executed {
		if accountOf(req) == "3" {
			n++
		}
	}
	return n
}

// claudeNextDue is next_due of the Claude target.
func claudeNextDue(t *testing.T, e *Engine) time.Time {
	t.Helper()
	e.refreshTargets(e.config())
	view, ok := statusTarget(e, "claude:3:claude:main")
	if !ok {
		t.Fatal("missing the Claude target")
	}
	return view.NextDue
}

// A slot ignites a target whose window runs across it, once: the request
// leaves the window's reset as it is, and the slot is done.
func TestEverySlotIgnitesARunningWindowOnce(t *testing.T) {
	ctx := context.Background()
	at := func(hour, minute, second int) time.Time {
		return time.Date(2026, 12, 1, hour, minute, second, 0, shanghai)
	}
	c := &clock{t: at(12, 0, 0)}
	e, h := claudeSlotEngine(t, c, at(15, 0, 0), 40)
	cfg := e.config()
	e.poll(ctx, cfg, c.t, "", false)
	if due := claudeNextDue(t, e); !due.Equal(c.t) {
		t.Fatalf("next due %v", due.In(shanghai))
	}
	e.performDue(ctx, cfg)
	if claudeRequests(h) != 1 {
		t.Fatalf("not ignited at the slot: %+v", h.executed)
	}
	if w := statusWindow(e, "3", quota.WindowFiveHour); !w.Reset.Equal(at(15, 0, 0)) {
		t.Fatalf("window %+v", w)
	}
	if ts := e.state.Target("claude:3:claude:main"); ts.LastSuccessEpoch == 0 || ts.ConsecutiveFailures != 0 {
		t.Fatalf("target %+v", ts)
	}
	for _, now := range []time.Time{at(12, 0, 30), at(12, 5, 0), at(12, 10, 0)} {
		c.t = now
		e.performDue(ctx, cfg)
	}
	if claudeRequests(h) != 1 {
		t.Fatalf("ignited again within the slot: %+v", h.executed)
	}
	// The next slot: the window of the success ends at 17:00, within its
	// tolerance; the reset at 15:00 is outside it.
	if due := claudeNextDue(t, e); !due.Equal(at(17, 0, 0)) {
		t.Fatalf("next due %v", due.In(shanghai))
	}
}

// The chain: the window an ignition at a slot started resets grace_seconds
// after the next slot, and that slot waits for its reset plus
// grace_seconds, then starts the next window.
func TestChainWaitsForTheWindowTheLastSlotStarted(t *testing.T) {
	ctx := context.Background()
	at := func(hour, minute, second int) time.Time {
		return time.Date(2026, 12, 1, hour, minute, second, 0, shanghai)
	}
	c := &clock{t: at(6, 50, 0)}
	e, h := claudeSlotEngine(t, c, time.Time{}, 100)
	cfg := e.config()
	cfg.Ignition.GraceSeconds = 3
	e.Configure(cfg, nil)
	cfg = e.config()
	e.poll(ctx, cfg, c.t, "", false)
	if due := claudeNextDue(t, e); !due.Equal(at(7, 0, 3)) {
		t.Fatalf("next due %v", due.In(shanghai))
	}
	c.t = at(7, 0, 3)
	e.performDue(ctx, cfg)
	if claudeRequests(h) != 1 {
		t.Fatalf("not ignited at 07:00: %+v", h.executed)
	}
	if w := statusWindow(e, "3", quota.WindowFiveHour); !w.Reset.Equal(at(12, 0, 3)) {
		t.Fatalf("window %+v", w)
	}
	if due := claudeNextDue(t, e); !due.Equal(at(12, 0, 6)) {
		t.Fatalf("next due %v", due.In(shanghai))
	}
	c.t = at(12, 0, 3)
	e.performDue(ctx, cfg)
	if claudeRequests(h) != 1 {
		t.Fatalf("ignited before the reset plus the grace: %+v", h.executed)
	}
	c.t = at(12, 0, 6)
	e.performDue(ctx, cfg)
	if claudeRequests(h) != 2 {
		t.Fatalf("not ignited after the reset: %+v", h.executed)
	}
	if w := statusWindow(e, "3", quota.WindowFiveHour); !w.Reset.Equal(at(17, 0, 6)) {
		t.Fatalf("window %+v", w)
	}
}

// Whether a slot succeeded is kept in state.json (LastSuccessEpoch): an
// engine restarted within the slot does not ignite it again, and one that
// starts after the tolerance of a slot does not make it up.
func TestRestartWithinTheSlotDoesNotIgniteAgain(t *testing.T) {
	ctx := context.Background()
	at := func(hour, minute, second int) time.Time {
		return time.Date(2026, 12, 1, hour, minute, second, 0, shanghai)
	}
	c := &clock{t: at(12, 0, 0)}
	e, h := claudeSlotEngine(t, c, at(15, 0, 0), 40)
	cfg := e.config()
	e.poll(ctx, cfg, c.t, "", false)
	e.performDue(ctx, cfg)
	if claudeRequests(h) != 1 {
		t.Fatalf("not ignited at the slot: %+v", h.executed)
	}
	e.saveState()
	restart := func(now time.Time) *Engine {
		c.t = now
		r, _ := newTestEngineIn(t, h, c, e.config().DataDir)
		rc := r.config()
		rc.Providers["codex"] = config.Provider{Monitor: true}
		r.Configure(rc, nil)
		r.poll(ctx, r.config(), c.t, "", false)
		return r
	}
	r := restart(at(12, 3, 0))
	r.performDue(ctx, r.config())
	if claudeRequests(h) != 1 {
		t.Fatalf("ignited again after a restart within the slot: %+v", h.executed)
	}
	if due := claudeNextDue(t, r); !due.Equal(at(17, 0, 0)) {
		t.Fatalf("next due after the restart %v", due.In(shanghai))
	}
	// Stopped over the 17:00 slot: not made up at 17:15.
	r = restart(at(17, 15, 0))
	r.performDue(ctx, r.config())
	if claudeRequests(h) != 1 {
		t.Fatalf("a passed slot was made up: %+v", h.executed)
	}
	if due := claudeNextDue(t, r); !due.Equal(at(22, 0, 0)) {
		t.Fatalf("next due %v", due.In(shanghai))
	}
}

// Every slot still skips a target whose credential waits for a new one,
// whatever its window.
func TestEverySlotSkipsBlockedTargets(t *testing.T) {
	ctx := context.Background()
	c := &clock{t: time.Date(2026, 12, 1, 12, 0, 0, 0, shanghai)}
	e, h := claudeSlotEngine(t, c, time.Time{}, 100)
	cfg := e.config()
	e.poll(ctx, cfg, c.t, "", false)
	st := e.state.Credential("3")
	st.Reason, st.Since = failure.ReasonAuth, c.t.Add(-time.Hour).Unix()
	e.publishCredential("3", st.Reason)
	e.performDue(ctx, cfg)
	if claudeRequests(h) != 0 || !claudeNextDue(t, e).IsZero() {
		t.Fatalf("blocked credential: %+v", h.executed)
	}
}

// A Codex window that resets within the tolerance of a slot is ignited
// after its reset within the slot, whether or not a reading has told the
// placeholder of the window that has not started since: the first reading
// after the reset already shows one, about 5 hours ahead, outside the
// tolerance. No second query of the account is needed for it.
func TestCodexResetWithinTheToleranceIsIgnitedAfterIt(t *testing.T) {
	ctx := context.Background()
	c := &clock{t: time.Date(2026, 12, 1, 11, 58, 0, 0, shanghai)}
	h := standardHost(c)
	oldReset := time.Date(2026, 12, 1, 12, 5, 0, 0, shanghai)
	base := h.http
	h.http = func(req pluginapi.HTTPRequest) pluginapi.HTTPResponse {
		if req.URL != providers.CodexUsageURL || req.Headers.Get("Authorization") != "Bearer t1" {
			return base(req)
		}
		used, reset := 40, oldReset
		if !c.t.Before(oldReset) {
			// The window reset and has not started: its reset moves with
			// every reading.
			used, reset = 0, c.t.Add(5*time.Hour)
		}
		body := `{"rate_limit":{"primary_window":{"used_percent":` + strconv.Itoa(used) + `,"limit_window_seconds":18000,"reset_at":` +
			strconv.FormatInt(reset.Unix(), 10) + `},"secondary_window":{"used_percent":10,"limit_window_seconds":604800,"reset_after_seconds":86400}}}`
		return pluginapi.HTTPResponse{StatusCode: 200, Body: []byte(body)}
	}
	h.execute = func(pluginapi.HostModelExecutionRequest) (pluginapi.HostModelExecutionResponse, error) {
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
	e.refreshTargets(cfg)
	if view, _ := statusTarget(e, key); !view.NextDue.Equal(oldReset) {
		t.Fatalf("next due %v, want 12:05", view.NextDue.In(shanghai))
	}
	c.t = time.Date(2026, 12, 1, 12, 0, 0, 0, shanghai)
	e.performDue(ctx, cfg)
	if requests() != 0 {
		t.Fatalf("ignited before the reset: %+v", h.executed)
	}
	c.t = oldReset
	e.poll(ctx, cfg, c.t, "", false)
	if e.state.Target(key).RollingReset {
		t.Fatal("one reading told a rolling placeholder")
	}
	e.performDue(ctx, cfg)
	if requests() != 1 {
		t.Fatalf("not ignited after the reset: %+v", h.executed)
	}
	// No query of the account 30 seconds later.
	if due, _ := e.probes(oldReset.Add(30 * time.Second)); len(due) != 0 {
		t.Fatalf("probes %+v", due)
	}
}

// A slot sends nothing to a target whose 5-hour window is used up and
// resets after the slot: no request, failure or notification. The target
// table names the window and the next slot, and the slot after the reset
// ignites.
func TestUsedUpFiveHourWindowSkipsTheSlot(t *testing.T) {
	ctx := context.Background()
	at := func(hour, minute, second int) time.Time {
		return time.Date(2026, 12, 1, hour, minute, second, 0, shanghai)
	}
	c := &clock{t: at(11, 55, 0)}
	e, h := newClaudeEngine(t, c, at(13, 30, 0), 0)
	sender := &fakeSender{}
	e.alerts.Sender = sender
	cfg := e.config()
	e.poll(ctx, cfg, c.t, "", false)
	sender.sent = nil
	for _, now := range []time.Time{at(11, 55, 0), at(12, 0, 0), at(12, 5, 0), at(12, 10, 0)} {
		c.t = now
		e.performDue(ctx, cfg)
		if due := claudeNextDue(t, e); !due.Equal(at(17, 0, 0)) {
			t.Fatalf("%v: next due %v", now, due.In(shanghai))
		}
		if wake := e.nextDue(cfg); !wake.Equal(at(17, 0, 0)) {
			t.Fatalf("%v: wake %v", now, wake.In(shanghai))
		}
	}
	if len(h.executed) != 0 || len(sender.sent) != 0 {
		t.Fatalf("sent %+v, notified %+v", h.executed, sender.sent)
	}
	if ts := e.state.Target("claude:3:claude:main"); ts.ConsecutiveFailures != 0 || ts.RetryAtEpoch != 0 || ts.LastAttemptEpoch != 0 {
		t.Fatalf("a skipped slot is no attempt: %+v", ts)
	}
	c.t = at(12, 5, 0)
	e.refreshTargets(cfg)
	if view, _ := statusTarget(e, "claude:3:claude:main"); view.BlockedWindow != "5h" || !view.BlockedUntil.Equal(at(13, 30, 0)) {
		t.Fatalf("target %+v", view)
	}

	// After the reset nothing holds the next slot back.
	c.t = at(13, 31, 0)
	setClaudeWindow(h, time.Time{}, 100)
	e.poll(ctx, cfg, c.t, "", false)
	e.refreshTargets(cfg)
	if view, _ := statusTarget(e, "claude:3:claude:main"); view.BlockedWindow != "" || !view.NextDue.Equal(at(17, 0, 0)) {
		t.Fatalf("target after the reset %+v", view)
	}
	c.t = at(17, 0, 0)
	e.performDue(ctx, cfg)
	if len(h.executed) != 1 {
		t.Fatalf("at 17:00: %+v", h.executed)
	}
}

// A manual ignition is sent whatever the window has left.
func TestManualIgnitionIgnoresAUsedUpWindow(t *testing.T) {
	c := &clock{t: time.Date(2026, 12, 1, 12, 0, 0, 0, shanghai)}
	e, h := newClaudeEngine(t, c, c.t.Add(90*time.Minute), 0)
	ctx := context.Background()
	cfg := e.config()
	e.poll(ctx, cfg, c.t, "", false)
	_ = e.igniteTarget(ctx, cfg, claudeTarget(t, e), true)
	if len(h.executed) != 1 {
		t.Fatalf("manual ignition: %+v", h.executed)
	}
}

// Only a used-up window with a reset that a 5-hour window can have holds
// the slot back: one with quota left, an unknown reset or one too far ahead
// is ignited, and a reset within the slot is waited for.
func TestSlotIsSkippedOnlyForAKnownReset(t *testing.T) {
	ctx := context.Background()
	at := func(hour, minute, second int) time.Time {
		return time.Date(2026, 12, 1, hour, minute, second, 0, shanghai)
	}
	for _, tc := range []struct {
		name      string
		reset     time.Time
		remaining float64
		want      time.Time
	}{
		{"quota left", at(13, 30, 0), 1, at(12, 0, 0)},
		{"reset unknown", time.Time{}, 0, at(12, 0, 0)},
		{"reset too far ahead", at(23, 0, 0), 0, at(12, 0, 0)},
		{"reset within the slot", at(12, 6, 0), 0, at(12, 6, 0)},
	} {
		c := &clock{t: at(12, 0, 0)}
		e, h := newClaudeEngine(t, c, tc.reset, tc.remaining)
		cfg := e.config()
		e.poll(ctx, cfg, c.t, "", false)
		if due := claudeNextDue(t, e); !due.Equal(tc.want) {
			t.Errorf("%s: next due %v", tc.name, due.In(shanghai))
		}
		if view, _ := statusTarget(e, "claude:3:claude:main"); view.BlockedWindow != "" {
			t.Errorf("%s: blocked by %s", tc.name, view.BlockedWindow)
		}
		e.performDue(ctx, cfg)
		if sent := len(h.executed) == 1; sent != tc.want.Equal(c.t) {
			t.Errorf("%s: sent %+v", tc.name, h.executed)
		}
	}
}

// A reading applied after the round chose the target, as while the model
// list is read, stops the request: the window is used up by then.
func TestUsedUpWindowStopsARequestNotSentYet(t *testing.T) {
	c := &clock{t: time.Date(2026, 12, 1, 12, 0, 0, 0, shanghai)}
	e, h := newClaudeEngine(t, c, c.t.Add(90*time.Minute), 5)
	ctx := context.Background()
	cfg := e.config()
	e.poll(ctx, cfg, c.t, "", false)
	chosen := claudeTarget(t, e)
	if !e.mayIgnite(chosen) {
		t.Fatal("not admitted with quota left")
	}
	c.add(time.Second)
	setClaudeWindow(h, c.t.Add(90*time.Minute), 0)
	e.poll(ctx, cfg, c.t, "", false)
	if err := e.igniteTarget(ctx, cfg, chosen, false); !errors.Is(err, errIgnitionWithdrawn) || errors.Is(err, errSlotClosed) {
		t.Fatalf("error %v", err)
	}
	if len(h.executed) != 0 {
		t.Fatalf("sent %+v", h.executed)
	}
	if ts := e.state.Target("claude:3:claude:main"); ts.ConsecutiveFailures != 0 {
		t.Fatalf("a request not sent is no failure: %+v", ts)
	}
}

// The target names the used-up window for as long as it skips the slot,
// also once the slot is closed, minutes before a reset at its end.
func TestSkippedSlotNamesTheWindowUntilTheReset(t *testing.T) {
	at := func(hour, minute, second int) time.Time {
		return time.Date(2026, 12, 1, hour, minute, second, 0, shanghai)
	}
	c := &clock{t: at(11, 55, 0)}
	e, _ := newClaudeEngine(t, c, at(12, 9, 30), 0)
	e.poll(context.Background(), e.config(), c.t, "", false)
	for _, now := range []time.Time{at(11, 55, 0), at(12, 1, 0), at(12, 9, 20)} {
		c.t = now
		e.refreshTargets(e.config())
		view, _ := statusTarget(e, "claude:3:claude:main")
		if view.BlockedWindow != "5h" || !view.BlockedUntil.Equal(at(12, 9, 30)) || !view.NextDue.Equal(at(17, 0, 0)) {
			t.Errorf("%v: target %+v", now, view)
		}
	}
	if e.state.Target("claude:3:claude:main").ClosedSlotEpoch != float64(at(12, 0, 0).Unix()) {
		t.Fatal("the slot is not closed")
	}
}
