package engine

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/PosvdM/cpa-plugin-lamplighter/internal/quota"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/store"
)

// A window with no sample in the range has a series on the page when its
// last sample is within historyLead before the range: that sample alone.
// An older sample gives none, and neither do the samples of a group the
// engine does not know. The MCP history has only windows with a sample in
// the range.
func TestPageHistoryReturnsTheLastSampleBeforeTheRange(t *testing.T) {
	c := &clock{t: time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)}
	e, _ := newTestEngine(t, standardHost(c), c)
	knowGroups(e, "g", "old")
	at := c.t.Add(-70 * time.Minute).Unix()
	from := c.t.Add(-time.Hour)
	reset := c.t.Add(time.Hour).Unix()
	if err := e.history.Append(
		store.Record{Kind: "s", Time: at - 600, Group: "g", Window: quota.WindowFiveHour, Remaining: 90, Reset: reset, Source: "active"},
		store.Record{Kind: "s", Time: at, Group: "g", Window: quota.WindowFiveHour, Remaining: 80, Reset: reset, Source: "passive"},
		store.Record{Kind: "s", Time: at, Group: "g", Window: quota.WindowSevenDay, Remaining: 70, Source: "active"},
		store.Record{Kind: "s", Time: at, Group: "unknown", Window: quota.WindowFiveHour, Remaining: 60, Source: "active"},
		store.Record{Kind: "s", Time: from.Add(-historyLead).Unix() - 1, Group: "old", Window: quota.WindowFiveHour, Remaining: 50, Reset: reset, Source: "active"},
	); err != nil {
		t.Fatal(err)
	}
	for kind, want := range map[string][]string{
		"":                 {quota.WindowFiveHour, quota.WindowSevenDay},
		quota.KindFiveHour: {quota.WindowFiveHour},
		quota.KindSevenDay: {quota.WindowSevenDay},
	} {
		resp, err := e.HistoryRange("1h", kind)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, s := range resp.Series {
			if s.Group != "g" || len(s.Points) != 1 || int64(s.Points[0][0]) != at {
				t.Fatalf("%q: series %+v", kind, s)
			}
			if s.Window == quota.WindowFiveHour && (s.Points[0] != [3]float64{float64(at), 80, 1} || !slices.Equal(s.Resets, [][2]int64{{at, reset}})) {
				t.Fatalf("%q: series %+v", kind, s)
			}
			got = append(got, s.Window)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("%q: windows %v, want %v", kind, got, want)
		}
	}
	mcp, err := e.mcpHistoryRange(context.Background(), "1h", "", nil)
	if err != nil || len(mcp.Series) != 0 {
		t.Fatalf("MCP series %+v, %v", mcp.Series, err)
	}
}
