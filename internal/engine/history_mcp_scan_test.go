package engine

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/PosvdM/cpa-plugin-lamplighter/internal/quota"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/store"
)

// get_quota_history with window=5h or 7d keeps no sample of other windows
// while it scans: they do not count toward the bucket limit. The kind of
// a window that is no longer reported still follows from its ID, that of
// a current one from its length.
func TestQuotaHistoryOfOneKindSparesTheBucketLimit(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	c := &clock{t: now}
	e := codexAccounts(t, c, 10, now.Add(3*time.Hour), now.Add(-24*time.Hour), time.Minute, "active")
	const known = "codex:codex/1:codex:main"
	e.mu.Lock()
	e.groups[known].Windows = append(e.groups[known].Windows, WindowView{Window: quota.Window{ID: "custom", Label: "Custom", Period: quota.FiveHours}})
	e.mu.Unlock()
	at := now.Add(-time.Hour).Unix()
	if err := e.history.Append(
		store.Record{Kind: "s", Time: at, Group: known, Window: "custom", Remaining: 50, Source: "active"},
		store.Record{Kind: "s", Time: at, Group: "antigravity:gone:antigravity:gemini-models", Window: "gemini-5h", Remaining: 50, Source: "active"},
		store.Record{Kind: "s", Time: at, Group: "claude:gone:claude:seven-day-opus", Window: "seven-day-opus", Remaining: 50, Source: "active"},
	); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	backend := NewMCPBackend(e)
	if _, err := backend.CallTool(ctx, "get_quota_history", map[string]string{"range": "24h"}); !errors.Is(err, store.ErrHistoryLimit) {
		t.Fatalf("all windows: err = %v, want the bucket limit", err)
	}
	for kind, want := range map[string]map[string]int{
		quota.KindFiveHour: {quota.WindowFiveHour: 10, "custom": 1, "gemini-5h": 1},
		quota.KindSevenDay: {quota.WindowSevenDay: 10, "seven-day-opus": 1},
	} {
		resp, err := e.mcpHistoryRange(ctx, "24h", kind, nil)
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		got := map[string]int{}
		for _, s := range resp.Series {
			if s.Kind != kind {
				t.Fatalf("%s: series of kind %q", kind, s.Kind)
			}
			got[s.Window]++
		}
		if len(got) != len(want) {
			t.Fatalf("%s: windows %v, want %v", kind, got, want)
		}
		for window, n := range want {
			if got[window] != n {
				t.Fatalf("%s: windows %v, want %v", kind, got, want)
			}
		}
		if _, err := backend.CallTool(ctx, "get_quota_history", map[string]string{"range": "24h", "window": kind}); err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
	}
}

// A reading written after list_quotas took its status, in the same
// bucket as the one the status shows, does not replace it: the forecast
// keeps both of its samples.
func TestListQuotasIgnoresSamplesAfterItsStatus(t *testing.T) {
	// 80 windows over 4 hours make buckets of 65 seconds; now starts one.
	const accounts, bucket = 80, 65
	now := time.Unix(time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC).Unix()/bucket*bucket, 0).UTC()
	c := &clock{t: now}
	e := codexAccounts(t, c, accounts, now.Add(time.Hour), now.Add(-10*time.Minute), 10*time.Minute, "active")
	e.mu.Lock()
	var later []store.Record
	for key, g := range e.groups {
		g.startKnown, g.rolling = true, false
		later = append(later, store.Record{Kind: "s", Time: now.Unix() + 10, Group: key, Window: quota.WindowFiveHour, Remaining: 79, Reset: now.Add(time.Hour).Unix(), Source: "active"})
	}
	e.mu.Unlock()
	listHistoryHook = func() error {
		c.add(10 * time.Second)
		return e.history.Append(later...)
	}
	t.Cleanup(func() { listHistoryHook = nil })
	res, err := NewMCPBackend(e).CallTool(context.Background(), "list_quotas", map[string]string{})
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, account := range res.(map[string]any)["groups"].([]*quotaGroupDTO)[0].Accounts {
		for _, w := range account.Windows {
			if w.Kind != quota.KindFiveHour {
				continue
			}
			seen++
			if w.Rate == nil || w.Remaining != 80 {
				raw, _ := json.Marshal(w)
				t.Fatalf("window %s", raw)
			}
		}
	}
	if seen != accounts {
		t.Fatalf("%d 5h windows", seen)
	}
}
