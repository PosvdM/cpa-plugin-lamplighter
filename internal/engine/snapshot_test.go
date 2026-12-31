package engine

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/PosvdM/cpa-plugin-lamplighter/internal/config"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/failure"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/notify"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/quota"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/store"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

// The next ignition follows the windows of the same status, also before
// refreshTargets runs at the end of the round.
func TestNextIgnitionReflectsWindowsDuringPoll(t *testing.T) {
	c := &clock{t: slotDay(13, 0, 0, 0)}
	ctx := context.Background()
	e, _ := newTestEngine(t, standardHost(c), c)
	e.poll(ctx, e.config(), c.t, "", false)
	e.refreshTargets(e.config())
	key := claudeTarget(t, e).group.Key
	planned := *e.state.Target(key)
	for _, remaining := range []float64{50, 0, 40} {
		c.add(time.Minute)
		e.applyGroups(ctx, e.config(), e.creds["3"], []quota.RawGroup{{Key: "claude:main", SourceLabel: "Claude", Windows: []quota.Window{
			{ID: quota.WindowFiveHour, Label: quota.LabelFiveHour, Remaining: 70, Reset: c.t.Add(time.Hour)},
			{ID: quota.WindowSevenDay, Label: quota.LabelSevenDay, Remaining: remaining, Reset: c.t.Add(48 * time.Hour)},
		}}}, quota.SourceActive, c.t, c.t, true)
		view, ok := statusTarget(e, key)
		if !ok || view.NextDue.IsZero() != (remaining == 0) || (view.BlockedWindow != "") != (remaining == 0) {
			t.Fatalf("weekly=%v, target=%+v, %v", remaining, view, ok)
		}
		out, err := NewMCPBackend(e).list(map[string]string{"provider": "claude"})
		text, _ := json.Marshal(out)
		if err != nil || strings.Contains(string(text), `"next_ignition":null`) != (remaining == 0) {
			t.Fatalf("weekly=%v, list=%s, err=%v", remaining, text, err)
		}
	}
	if got := *e.state.Target(key); got.PlanSlotEpoch != planned.PlanSlotEpoch || got.PlanDueEpoch != planned.PlanDueEpoch {
		t.Fatalf("reading the status changed the plan: %+v, was %+v", got, planned)
	}
}

// as_of is when the refresh ended, not when the tool read its result.
func TestRefreshAnswersTheTimeOfItsCommand(t *testing.T) {
	c := &clock{t: slotDay(13, 0, 0, 0)}
	e, _ := newTestEngine(t, standardHost(c), c)
	e.running = true
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	b := NewMCPBackend(e)
	done := make(chan any, 1)
	go func() { out, _ := b.refresh(ctx, nil); done <- out }()
	var cmd command
	select {
	case cmd = <-e.cmdCh:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	reply := cmd.reply
	cmd.reply = make(chan commandReply, 1)
	e.runCommand(ctx, cmd)
	want := c.t.UTC().Format(time.RFC3339)
	c.add(time.Minute)
	reply <- <-cmd.reply
	out, _ := (<-done).(map[string]any)
	if at, _ := out["as_of"].(*modelTime); at == nil || at.ISO != want {
		t.Fatalf("answer %+v, want as_of %s", out, want)
	}
}

// An Antigravity account suspended by an ignition tells how to end the
// suspension, with and without quota windows. A new credential ends the
// hold on ignition, and the status and tools say so; the old one restores it.
func TestSuspensionRecoveryHintWithAndWithoutWindows(t *testing.T) {
	c := &clock{t: slotDay(13, 0, 0, 0)}
	h := standardHost(c)
	e, _ := newTestEngine(t, h, c)
	ctx := context.Background()
	if _, err := e.loadCreds(e.config()); err != nil {
		t.Fatal(err)
	}
	const key = "antigravity:4:antigravity:gemini-models"
	e.noteCredentialProblem(ctx, e.creds["4"], key, failure.Diagnosis{Reason: failure.ReasonSuspended}, sourceIgnite, "fp")
	blocked := func() bool {
		for _, a := range e.Status().Accounts {
			if a.AuthIndex == "4" {
				if a.CredentialProblem != failure.ReasonSuspended {
					t.Fatalf("account %+v", a)
				}
				return a.CredentialBlocked
			}
		}
		t.Fatal("no Antigravity account")
		return false
	}
	for _, windows := range []bool{false, true} {
		// The page has no button for the account until its quota group is
		// an ignition target.
		want := "only a successful ignition clears this flag"
		if windows {
			want = "a successful manual ignition on the Lamplighter page"
			cfg := e.config()
			cfg.Providers["antigravity"] = config.Provider{Monitor: true, Ignite: true}
			e.Configure(cfg, nil)
			e.poll(ctx, e.config(), c.t, "", false)
			// The query read another fingerprint than "fp".
			e.noteFingerprint(e.creds["4"], "fp")
			e.refreshTargets(e.config())
		}
		text := mcpText(t, e, "list_quotas", nil)
		if !strings.Contains(text, `"account_suspended":true`) || !strings.Contains(text, want) || !blocked() || !e.credentialBlocked("4") || len(h.executed) != 0 {
			t.Fatalf("windows %v: %s", windows, text)
		}
	}
	e.noteFingerprint(e.creds["4"], "new-sign-in")
	text := mcpText(t, e, "list_quotas", nil)
	if !strings.Contains(text, `"account_suspended":true`) || !strings.Contains(text, "no longer blocks scheduled ignition") || strings.Contains(text, "manual ignition") || blocked() {
		t.Fatalf("changed sign-in: %s", text)
	}
	e.noteFingerprint(e.creds["4"], "fp")
	if !blocked() || !e.credentialBlocked("4") {
		t.Fatal("the refused credential came back and may ignite")
	}
	cfg := e.config()
	cfg.Ignition.Enabled = false
	e.Configure(cfg, nil)
	if text := mcpText(t, e, "list_quotas", nil); !strings.Contains(text, "only a successful ignition clears this flag") {
		t.Fatalf("ignition off: %s", text)
	}
}

// The status and tools tell a suspension only quota queries found, which a
// working query ends, from one an ignition found or confirmed, which it
// does not, through every change between them and across a restart.
func TestSuspensionTellsWhatEndsIt(t *testing.T) {
	const byQuery, byIgnition = "the next successful quota query clears this flag", "An ignition confirmed this suspension"
	ctx := context.Background()
	suspended := failure.Diagnosis{Reason: failure.ReasonSuspended}
	var c *clock
	var h *fakeHost
	var dir string
	rejected := false
	start := func(t *testing.T) *Engine {
		c = &clock{t: slotDay(13, 0, 0, 0)}
		h = standardHost(c)
		h.files["4"] = `{"access_token":"t4","refresh_token":"r4","project_id":"p4"}`
		base := h.http
		h.http = func(req pluginapi.HTTPRequest) pluginapi.HTTPResponse {
			if rejected && strings.Contains(req.URL, "retrieveUserQuotaSummary") {
				return pluginapi.HTTPResponse{StatusCode: 403, Body: []byte(tosBody)}
			}
			return base(req)
		}
		dir = t.TempDir()
		e, _ := newTestEngineIn(t, h, c, dir)
		return e
	}
	poll := func(e *Engine, reject bool) {
		rejected = reject
		c.add(5 * time.Minute)
		e.poll(ctx, e.config(), c.t, "", false)
		e.refreshTargets(e.config())
	}
	expect := func(t *testing.T, e *Engine, step string, problem, blocked, ignited bool, note string) {
		t.Helper()
		for _, a := range e.Status().Accounts {
			if a.AuthIndex != "4" {
				continue
			}
			if (a.CredentialProblem == failure.ReasonSuspended) != problem || a.CredentialBlocked != blocked || a.CredentialIgnited != ignited {
				t.Fatalf("%s: account %+v", step, a)
			}
			text := mcpText(t, e, "list_quotas", map[string]string{"provider": "antigravity"})
			if strings.Contains(text, `"account_suspended":true`) != problem || note == "" && strings.Contains(text, "suspension_note") || !strings.Contains(text, note) {
				t.Fatalf("%s: want %q in %s", step, note, text)
			}
			return
		}
		t.Fatalf("%s: no Antigravity account", step)
	}

	t.Run("query only", func(t *testing.T) {
		e := start(t)
		poll(e, true)
		expect(t, e, "found", true, true, false, byQuery)
		e.saveState()
		e, _ = newTestEngineIn(t, h, c, dir)
		poll(e, true)
		expect(t, e, "after a restart", true, true, false, byQuery)
		poll(e, false)
		expect(t, e, "lifted", false, false, false, "")
		if len(h.executed) != 0 {
			t.Fatalf("%d ignitions", len(h.executed))
		}
	})
	t.Run("confirmed by an ignition", func(t *testing.T) {
		e := start(t)
		poll(e, true)
		cred := e.creds["4"]
		e.noteCredentialProblem(ctx, cred, e.accountGroup("4"), suspended, sourceIgnite, e.credentialFingerprint(cred))
		expect(t, e, "confirmed", true, true, true, byIgnition)
		poll(e, false)
		expect(t, e, "a query works", true, true, true, byIgnition)
		e.noteCredentialOK(ctx, cred, sourceIgnite)
		expect(t, e, "ignited", false, false, false, "")
	})
	t.Run("new sign-in", func(t *testing.T) {
		for _, ignited := range []bool{false, true} {
			e := start(t)
			poll(e, true)
			note := "The next successful quota query will clear it."
			if ignited {
				note = "A successful ignition will clear it."
				e.noteCredentialProblem(ctx, e.creds["4"], e.accountGroup("4"), suspended, sourceIgnite, e.credentialFingerprint(e.creds["4"]))
			}
			e.noteFingerprint(e.creds["4"], "new-sign-in")
			expect(t, e, "signed in", true, false, ignited, note)
			h.files["4"] = `{"access_token":"t4-new","refresh_token":"r4-new","project_id":"p4"}`
			poll(e, false)
			if ignited {
				expect(t, e, "a query works", true, false, true, note)
			} else {
				expect(t, e, "a query works", false, false, false, "")
			}
		}
	})
	t.Run("state without the ignited field", func(t *testing.T) {
		for _, source := range []string{sourceQuery, sourceIgnite} {
			e := start(t)
			e.state.Credentials = map[string]*store.CredentialState{"4": {Reason: failure.ReasonSuspended, Source: source, Fingerprint: e.credentialFingerprint(&Cred{AuthIndex: "4"})}}
			e.dirty = true
			e.saveState()
			e, _ = newTestEngineIn(t, h, c, dir)
			if _, err := e.loadCreds(e.config()); err != nil {
				t.Fatal(err)
			}
			note := byQuery
			if source == sourceIgnite {
				note = byIgnition
			}
			expect(t, e, source+" loaded", true, true, source == sourceIgnite, note)
			poll(e, false)
			if source == sourceIgnite {
				expect(t, e, source+" after a query", true, true, true, note)
			} else {
				expect(t, e, source+" after a query", false, false, false, "")
			}
		}
	})
}

// Rejected queries count for one credential only, also across a restart.
func TestQueryRejectionsDoNotCarryAcrossUnconfirmedCredentials(t *testing.T) {
	c := &clock{t: slotDay(13, 0, 0, 0)}
	ctx := context.Background()
	e, _ := newTestEngine(t, standardHost(c), c)
	cred := &Cred{AuthIndex: "1", Provider: "codex"}
	rejected := &quota.HTTPError{Status: 401}
	for _, blocked := range []bool{false, true} {
		e.state = store.NewState()
		if blocked {
			e.noteCredentialProblem(ctx, cred, "", failure.Diagnosis{Reason: failure.ReasonAuth}, sourceIgnite, "A")
		}
		e.noteFingerprint(cred, "B")
		e.noteQueryFailure(ctx, cred, "B", rejected)
		c.add(queryProblemAge)
		e.noteQueryFailure(ctx, cred, "B", rejected)
		raw, _ := json.Marshal(e.state)
		e.state = store.NewState()
		if err := json.Unmarshal(raw, e.state); err != nil {
			t.Fatal(err)
		}
		e.noteFingerprint(cred, "C")
		e.noteQueryFailure(ctx, cred, "C", rejected)
		if st := e.state.Credentials["1"]; st == nil || st.QueryCount != 1 || st.QuerySince != c.t.Unix() || e.credentialBlocked("1") {
			t.Errorf("previously blocked=%v: %+v", blocked, st)
		}
	}
}

// Monitoring turned off and on again queries the account afresh and
// neither repeats nor invents notifications.
func TestReenabledMonitoringReadsTheAccountAgain(t *testing.T) {
	c := &clock{t: slotDay(13, 0, 0, 0)}
	ctx := context.Background()
	e, sender := newTestEngine(t, standardHost(c), c)
	e.poll(ctx, e.config(), c.t, "", false)
	set := func(on bool) {
		cfg := e.config()
		p := cfg.Provider("antigravity")
		p.Monitor = on
		cfg.Providers["antigravity"] = p
		e.Configure(cfg, nil)
		c.add(time.Minute)
		e.poll(ctx, e.config(), c.t, "", false)
	}
	set(false)
	if slices.ContainsFunc(e.Status().Accounts, func(a AccountStatus) bool { return a.AuthIndex == "4" }) {
		t.Fatal("the account is still shown")
	}
	set(true)
	for _, a := range e.Status().Accounts {
		if a.AuthIndex == "4" && len(a.Groups) == 1 && len(a.Groups[0].Windows) == 1 && a.Groups[0].Windows[0].ObservedAt.Equal(c.t) {
			for _, msg := range sender.sent {
				if strings.HasPrefix(msg.Group, "antigravity:") {
					t.Fatalf("notification %+v", msg)
				}
			}
			return
		}
	}
	t.Fatalf("no fresh reading: %+v", e.Status().Accounts)
}

// panicPollHost holds the first read of the account list until release is
// closed, and then panics.
type panicPollHost struct {
	*fakeHost
	entered, release chan struct{}
}

func (h *panicPollHost) AuthList() ([]pluginapi.HostAuthFileEntry, error) {
	close(h.entered)
	<-h.release
	panic("poll failed")
}

// A command that waits when the loop panics fails at once: it does not run
// after the restart, and the engine is not ready until then.
func TestLoopPanicDropsReadinessBeforeRestart(t *testing.T) {
	old := startupDelay
	startupDelay = 0
	t.Cleanup(func() { startupDelay = old })
	h := &panicPollHost{fakeHost: &fakeHost{}, entered: make(chan struct{}), release: make(chan struct{})}
	e := New(Options{Host: h, DataDir: t.TempDir()})
	e.lastPoll = time.Now()
	e.Start()
	defer e.Stop(3 * time.Second)
	select {
	case <-h.entered:
	case <-time.After(3 * time.Second):
		close(h.release)
		t.Fatal("poll did not start")
	}
	done := make(chan error, 1)
	go func() { done <- e.SetLanguage("en") }()
	time.Sleep(50 * time.Millisecond)
	close(h.release)
	select {
	case err := <-done:
		if !errors.Is(err, ErrNotRunning) {
			t.Fatalf("dispatch: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the command outlived the run")
	}
	if e.Status().Running || !errors.Is(e.CheckRelease(), ErrNotRunning) || !errors.Is(e.Refresh(""), ErrNotRunning) {
		t.Fatal("loop ready during the restart delay")
	}
	out, err := NewMCPBackend(e).CallTool(context.Background(), "list_quotas", nil)
	assertMCPNotReady(t, out, err, "starting")
	if e.lang == notify.LangEN {
		t.Fatal("the dropped command was run")
	}
}
