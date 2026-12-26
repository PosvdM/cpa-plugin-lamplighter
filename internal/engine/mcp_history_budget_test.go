package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/PosvdM/cpa-plugin-lamplighter/internal/quota"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/store"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

// codexAccounts returns an engine with n Codex accounts, each with a 5h
// window that resets at reset5 and a 7d window, and history samples every
// step from since to now for both windows.
func codexAccounts(t *testing.T, c *clock, n int, reset5 time.Time, since time.Time, step time.Duration, source string) *Engine {
	t.Helper()
	now := c.t
	auths := make([]pluginapi.HostAuthFileEntry, n)
	for i := range auths {
		pin := fmt.Sprintf("codex/%d", i+1)
		auths[i] = pluginapi.HostAuthFileEntry{ID: pin, AuthIndex: pin, Name: pin, Provider: "codex", Email: fmt.Sprintf("u%d@example.com", i+1)}
	}
	e, _ := newTestEngine(t, &fakeHost{auths: auths}, c)
	cfg := e.config()
	if _, err := e.loadCreds(cfg); err != nil {
		t.Fatal(err)
	}
	reset7 := now.Add(4 * 24 * time.Hour)
	var batch []store.Record
	for i := range auths {
		pin := auths[i].AuthIndex
		key := "codex:" + pin + ":codex:main"
		e.applyGroups(context.Background(), cfg, e.creds[pin], []quota.RawGroup{{
			Key: "codex:main", SourceLabel: "GPT",
			Windows: []quota.Window{
				{ID: quota.WindowFiveHour, Label: "5h", Remaining: 80, Reset: reset5},
				{ID: quota.WindowSevenDay, Label: "7d", Remaining: 70, Reset: reset7},
			},
		}}, quota.SourceActive, now, now, false)
		for at := since; !at.After(now); at = at.Add(step) {
			batch = append(batch,
				store.Record{Kind: "s", Time: at.Unix(), Group: key, Window: quota.WindowFiveHour, Remaining: 80, Reset: reset5.Unix(), Source: source},
				store.Record{Kind: "s", Time: at.Unix(), Group: key, Window: quota.WindowSevenDay, Remaining: 70, Reset: reset7.Unix(), Source: source},
			)
		}
	}
	if err := e.history.Append(batch...); err != nil {
		t.Fatal(err)
	}
	e.mu.Lock()
	e.running, e.lastPoll = true, now
	e.mu.Unlock()
	return e
}

// list_quotas reads only the history its forecasts fit: not that of 7d
// windows, nor days before the 5-hour windows started. Twelve accounts
// with nine days of history stay within the bucket limit.
func TestListQuotasReadsOnlyTheHistoryItFits(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	c := &clock{t: now}
	e := codexAccounts(t, c, 12, now.Add(3*time.Hour), now.Add(-9*24*time.Hour), 15*time.Minute, "active")
	res, err := NewMCPBackend(e).CallTool(context.Background(), "list_quotas", map[string]string{})
	if err != nil {
		t.Fatal(err)
	}
	if groups := res.(map[string]any)["groups"].([]*quotaGroupDTO); len(groups) != 1 || len(groups[0].Accounts) != 12 {
		t.Fatalf("groups %+v", groups)
	}
	// Many more accounts sampled every minute still fit: the bucket
	// grows with the number of series.
	c = &clock{t: now}
	e = codexAccounts(t, c, 80, now.Add(time.Hour), now.Add(-6*time.Hour), time.Minute, "passive")
	if _, err := NewMCPBackend(e).CallTool(context.Background(), "list_quotas", map[string]string{}); err != nil {
		t.Fatal(err)
	}
}

// Readings a few minutes apart at the start of a 5-hour window give a
// rate: they are not merged into one bucket of a long range.
func TestListQuotasFitsReadingsMinutesApart(t *testing.T) {
	base := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	now := base.Add(12 * time.Minute)
	c := &clock{t: now}
	h := &fakeHost{auths: []pluginapi.HostAuthFileEntry{{ID: "codex/1", AuthIndex: "codex/1", Name: "codex/1", Provider: "codex", Email: "a@example.com"}}}
	e, _ := newTestEngine(t, h, c)
	cfg := e.config()
	if _, err := e.loadCreds(cfg); err != nil {
		t.Fatal(err)
	}
	reset := base.Add(5 * time.Hour)
	key := "codex:codex/1:codex:main"
	for i, remaining := range []float64{100, 80, 60, 40} {
		at := base.Add(time.Duration([]int{1, 4, 8, 12}[i]) * time.Minute)
		if err := e.history.Append(store.Record{Kind: "s", Time: at.Unix(), Group: key, Window: quota.WindowFiveHour, Remaining: remaining, Reset: reset.Unix(), Source: "active"}); err != nil {
			t.Fatal(err)
		}
	}
	e.applyGroups(context.Background(), cfg, e.creds["codex/1"], []quota.RawGroup{{
		Key: "codex:main", SourceLabel: "GPT",
		Windows: []quota.Window{{ID: quota.WindowFiveHour, Label: "5h", Remaining: 40, Reset: reset}},
	}}, quota.SourceActive, now, now, false)
	e.mu.Lock()
	e.groups[key].startKnown = true
	e.groups[key].rolling = false
	e.running, e.lastPoll = true, now
	e.mu.Unlock()
	res, err := NewMCPBackend(e).CallTool(context.Background(), "list_quotas", map[string]string{})
	if err != nil {
		t.Fatal(err)
	}
	w := res.(map[string]any)["groups"].([]*quotaGroupDTO)[0].Accounts[0].Windows[0]
	if w.Rate == nil || *w.Rate < 200 || w.Exhaustion == nil {
		raw, _ := json.Marshal(w)
		t.Fatalf("window %s", raw)
	}
}

// A history that cannot be read leaves the forecasts that need it
// unknown; the current quota is still listed.
func TestListQuotasWithoutHistory(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	c := &clock{t: now}
	e := codexAccounts(t, c, 2, now.Add(3*time.Hour), now.Add(-time.Hour), 5*time.Minute, "active")
	listHistoryHook = func() error { return errors.New("history unreadable") }
	t.Cleanup(func() { listHistoryHook = nil })
	res, err := NewMCPBackend(e).CallTool(context.Background(), "list_quotas", map[string]string{})
	if err != nil {
		t.Fatal(err)
	}
	out := res.(map[string]any)
	accounts := out["groups"].([]*quotaGroupDTO)[0].Accounts
	if len(accounts) != 2 || len(accounts[0].Windows) != 2 {
		t.Fatalf("accounts %+v", accounts)
	}
	for _, w := range accounts[0].Windows {
		if w.Kind == quota.KindFiveHour && (w.Rate != nil || w.Exhaustion != nil) {
			t.Fatalf("5h forecast without history: %+v", w)
		}
		if w.Kind == quota.KindSevenDay && w.Rate == nil {
			t.Fatalf("7d rate needs no history: %+v", w)
		}
	}
	if out["history_unavailable"] != true {
		t.Fatalf("no note of the missing history: %v", out)
	}
}

// The samples before a short range take one slot per series, not one per
// bucket: an hour of history of busy accounts stays within the limit.
func TestShortHistoryRangeFoldsTheSamplesBeforeIt(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	c := &clock{t: now}
	e := codexAccounts(t, c, 7, now.Add(3*time.Hour), now.Add(-25*time.Hour), time.Minute, "passive")
	res, err := NewMCPBackend(e).CallTool(context.Background(), "get_quota_history", map[string]string{"range": "1h"})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(res)
	var out struct {
		Series []struct {
			Points []struct {
				Timestamp struct{ ISO string } `json:"timestamp"`
			} `json:"points"`
		} `json:"series"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || len(out.Series) != 14 {
		t.Fatalf("%d series, %v: %.300s", len(out.Series), err, raw)
	}
}
