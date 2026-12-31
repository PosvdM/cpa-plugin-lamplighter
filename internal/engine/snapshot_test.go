package engine

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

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
		if windows {
			e.poll(ctx, e.config(), c.t, "", false)
			// The query read another fingerprint than "fp".
			e.noteFingerprint(e.creds["4"], "fp")
		}
		text := mcpText(t, e, "list_quotas", nil)
		if !strings.Contains(text, `"account_suspended":true`) || !strings.Contains(text, "a successful manual ignition") || !blocked() || !e.credentialBlocked("4") || len(h.executed) != 0 {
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
