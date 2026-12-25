package notify

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/PosvdM/cpa-plugin-lamplighter/internal/config"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/quota"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/store"
)

// recoveriesSent returns the recovery notifications in sent.
func recoveriesSent(sent []Message) []Message {
	var out []Message
	for _, msg := range sent {
		if msg.Kind == KindRecovery {
			out = append(out, msg)
		}
	}
	return out
}

// endCycle reads remaining 30 seconds before reset, then a full window
// after it, and returns the next reset.
func endCycle(a *Alerts, st *store.State, remaining float64, reset time.Time) time.Time {
	a.ProcessGroup(context.Background(), st, fiveHour(remaining, reset), reset.Add(-30*time.Second))
	at := reset.Add(time.Minute)
	next := at.Add(5 * time.Hour)
	a.ProcessGroup(context.Background(), st, fiveHour(100, next), at)
	return next
}

func TestRecoveryAfterCriticalNotifiesCyclesThatFellToCritical(t *testing.T) {
	cfg := config.Default()
	cfg.RecoveryNotify.FiveHour = config.RecoveryAfterCritical
	sender := &fakeSender{}
	st := store.NewState()
	a := alerts(cfg, sender)
	at := time.Date(2026, 10, 4, 1, 0, 0, 0, time.UTC)
	reset := at.Add(time.Hour)
	a.ProcessGroup(context.Background(), st, fiveHour(40, reset), at)

	// A cycle that stays above the critical threshold is not notified.
	reset = endCycle(a, st, 11, reset)
	if got := recoveriesSent(sender.sent); len(got) != 0 {
		t.Fatalf("no recovery after a cycle above the critical threshold: %+v", got)
	}

	// This cycle falls to 8% and is not used up. Its lowest reading counts,
	// though the last one before the reset is higher.
	a.ProcessGroup(context.Background(), st, fiveHour(8, reset), reset.Add(-2*time.Hour))
	reset = endCycle(a, st, 12, reset)
	got := recoveriesSent(sender.sent)
	if len(got) != 1 || !strings.HasPrefix(got[0].Body, "上周期剩余：5h 12%") {
		t.Fatalf("want a recovery after a cycle that fell to 8%%: %+v", got)
	}

	// A cycle at exactly the threshold counts.
	reset = endCycle(a, st, 10, reset)
	if got := recoveriesSent(sender.sent); len(got) != 2 {
		t.Fatalf("want a recovery after a cycle at the critical threshold: %+v", got)
	}

	// A used-up cycle is notified as before.
	reset = endCycle(a, st, 0, reset)
	got = recoveriesSent(sender.sent)
	if len(got) != 3 || !strings.HasPrefix(got[2].Body, "上周期剩余：5h 0%") {
		t.Fatalf("want a recovery after a used-up cycle: %+v", got)
	}

	// The cycle after it starts over and stays above the threshold.
	endCycle(a, st, 50, reset)
	if got := recoveriesSent(sender.sent); len(got) != 3 {
		t.Fatalf("one recovery per critical cycle: %+v", got)
	}
}

func TestRecoveryAfterCriticalUsesTheThresholdAtTheReset(t *testing.T) {
	cfg := config.Default()
	cfg.RecoveryNotify.FiveHour = config.RecoveryAfterCritical
	sender := &fakeSender{}
	st := store.NewState()
	a := alerts(cfg, sender)
	at := time.Date(2026, 10, 4, 1, 0, 0, 0, time.UTC)
	reset := at.Add(time.Hour)
	a.ProcessGroup(context.Background(), st, fiveHour(40, reset), at)

	// 15% is above the threshold of 10% when read; the threshold is raised
	// to 20% before the reset.
	a.ProcessGroup(context.Background(), st, fiveHour(15, reset), reset.Add(-time.Hour))
	a.Cfg.CriticalThreshold = 20
	reset = endCycle(a, st, 15, reset)
	if got := recoveriesSent(sender.sent); len(got) != 1 {
		t.Fatalf("a raised threshold applies to the cycle in progress: %+v", got)
	}

	// 8% is below the threshold of 20% when read; the threshold is lowered
	// to 5% before the reset.
	a.ProcessGroup(context.Background(), st, fiveHour(8, reset), reset.Add(-time.Hour))
	a.Cfg.CriticalThreshold = 5
	endCycle(a, st, 8, reset)
	if got := recoveriesSent(sender.sent); len(got) != 1 {
		t.Fatalf("a lowered threshold applies to the cycle in progress: %+v", got)
	}
}

func TestRecoveryAfterCriticalReadsOlderStates(t *testing.T) {
	at := time.Date(2026, 10, 4, 1, 0, 0, 0, time.UTC)
	reset := at.Add(time.Hour)
	window := func(fields string) string {
		return `{"version":1,"groups":{"g":{"active_windows":null,"windows":{"` + quota.WindowFiveHour + `":{` + fields + `}}}}}`
	}
	r := formatReset(reset)
	seen := jsonInt(reset.Add(-time.Minute).Unix())
	cycle := func(remaining string) string {
		return `"remaining":` + remaining + `,"reset":"` + r + `","last_seen":` + seen +
			`,"cycle_reset":"` + r + `","cycle_remaining":` + remaining + `,"cycle_seen":` + seen
	}
	// The last reading came after the reset, with the new cycle's value and
	// the passed reset time; cycle holds the last reading before the reset.
	afterReset := func(remaining, cycle string) string {
		return `"remaining":` + remaining + `,"reset":"` + r + `","last_seen":` + jsonInt(reset.Add(time.Minute).Unix()) + cycle
	}
	pending := func(fields string) string {
		return window(`"remaining":100,"reset":"` + formatReset(reset.Add(5*time.Hour)) +
			`","pending_recovery":{"at":` + jsonInt(reset.Add(time.Minute).Unix()) + fields + `}`)
	}
	cases := []struct {
		name, raw string
		want      int
	}{
		// Written by earlier versions: the cycle was seen used up, and its
		// last reading is above the threshold.
		{"used-up cycle", window(cycle("30") + `,"exhausted":true`), 1},
		// The last reading stands for the lowest one.
		{"critical cycle", window(cycle("6")), 1},
		{"cycle above the threshold", window(cycle("40")), 0},
		{"critical cycle read after the reset", window(afterReset("100", `,"cycle_reset":"`+r+`","cycle_remaining":8,"cycle_seen":`+seen)), 1},
		{"cycle above the threshold read after the reset", window(afterReset("100", `,"cycle_reset":"`+r+`","cycle_remaining":40,"cycle_seen":`+seen)), 0},
		// The last reading, 8%, is the new cycle's. The last reading before a
		// reset belongs to an earlier cycle, so the cycle has none.
		{"no reading before the reset", window(afterReset("8", `,"cycle_reset":"`+formatReset(reset.Add(-5*time.Hour))+
			`","cycle_remaining":8,"cycle_seen":`+jsonInt(reset.Add(-5*time.Hour-time.Minute).Unix()))), 0},
		// Resets detected before the upgrade and not delivered yet.
		{"pending recovery of a used-up cycle", pending(`,"previous":0,"exhausted":true`), 1},
		{"pending recovery of a critical cycle", pending(`,"previous":6`), 1},
		{"pending recovery above the threshold", pending(`,"previous":40`), 0},
		// Written by this version: null is not read as an older state.
		{"pending recovery with an unknown lowest", pending(`,"previous":6,"lowest":null`), 0},
	}
	for _, c := range cases {
		st := store.NewState()
		if err := json.Unmarshal([]byte(c.raw), st); err != nil {
			t.Fatal(err)
		}
		out, err := json.Marshal(st)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(out), "exhausted") || !strings.Contains(string(out), `"lowest"`) {
			t.Fatalf("%s: older fields are read into lowest: %s", c.name, out)
		}
		// The state is read again as written by this version.
		st = store.NewState()
		if err := json.Unmarshal(out, st); err != nil {
			t.Fatal(err)
		}
		cfg := config.Default()
		cfg.RecoveryNotify.FiveHour = config.RecoveryAfterCritical
		sender := &fakeSender{}
		a := alerts(cfg, sender)
		now := reset.Add(2 * time.Minute)
		a.ProcessGroup(context.Background(), st, fiveHour(100, reset.Add(5*time.Hour)), now)
		if got := recoveriesSent(sender.sent); len(got) != c.want {
			t.Fatalf("%s: want %d recoveries, got %+v", c.name, c.want, got)
		}
	}
}

func jsonInt(v int64) string {
	out, _ := json.Marshal(v)
	return string(out)
}

// After a reset a provider may report the new cycle's quota with the passed
// reset time for a while. Such readings do not count for the cycle that
// ended.
func TestRecoveryAfterCriticalIgnoresReadingsAfterTheReset(t *testing.T) {
	cfg := config.Default()
	cfg.RecoveryNotify.FiveHour = config.RecoveryAfterCritical
	sender := &fakeSender{}
	st := store.NewState()
	a := alerts(cfg, sender)
	r1 := time.Date(2026, 10, 4, 2, 0, 0, 0, time.UTC)
	r2 := r1.Add(5 * time.Hour)
	a.ProcessGroup(context.Background(), st, fiveHour(60, r1), r1.Add(-time.Hour))
	a.ProcessGroup(context.Background(), st, fiveHour(40, r1), r1.Add(-30*time.Second))
	// The new cycle falls to 8% while the old reset time is still reported.
	a.ProcessGroup(context.Background(), st, fiveHour(8, r1), r1.Add(time.Minute))
	a.ProcessGroup(context.Background(), st, fiveHour(8, r2), r1.Add(5*time.Minute))
	if got := recoveriesSent(sender.sent); len(got) != 0 {
		t.Fatalf("the ended cycle never fell below 40%%: %+v", got)
	}
	// The new cycle stays at 8% until its reset and is notified then.
	endCycle(a, st, 8, r2)
	if got := recoveriesSent(sender.sent); len(got) != 1 {
		t.Fatalf("want a recovery after the critical cycle: %+v", got)
	}
}

// A window first seen after the reset time it reports has no reading of
// its cycle, also after the state is saved and read again.
func TestRecoveryAfterCriticalKeepsAnUnknownLowestAcrossARestart(t *testing.T) {
	cfg := config.Default()
	cfg.RecoveryNotify.FiveHour = config.RecoveryAfterCritical
	sender := &fakeSender{}
	a := alerts(cfg, sender)
	r1 := time.Date(2026, 10, 4, 2, 0, 0, 0, time.UTC)
	st := store.NewState()
	a.ProcessGroup(context.Background(), st, fiveHour(8, r1), r1.Add(time.Minute))
	raw, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"lowest":null`) {
		t.Fatalf("an unknown lowest is written as null: %s", raw)
	}
	st = store.NewState()
	if err := json.Unmarshal(raw, st); err != nil {
		t.Fatal(err)
	}
	if ws := st.Groups["g"].Windows[quota.WindowFiveHour]; ws.Lowest != nil {
		t.Fatalf("null is read as unknown, got %v", *ws.Lowest)
	}
	a.ProcessGroup(context.Background(), st, fiveHour(8, r1.Add(5*time.Hour)), r1.Add(5*time.Minute))
	if got := recoveriesSent(sender.sent); len(got) != 0 {
		t.Fatalf("no reading of the ended cycle: %+v", got)
	}
}

// Whether a recovery is sent is decided at each attempt: a retry after a
// failed delivery uses the configuration of the retry.
func TestRecoveryRetryUsesTheConfigurationOfTheRetry(t *testing.T) {
	cases := []struct {
		name   string
		change func(*config.Config)
		want   int
	}{
		{"unchanged", func(*config.Config) {}, 1},
		{"threshold lowered", func(c *config.Config) { c.CriticalThreshold = 10 }, 0},
		{"mode turned off", func(c *config.Config) { c.RecoveryNotify.FiveHour = config.RecoveryOff }, 0},
		{"mode set to all", func(c *config.Config) {
			c.CriticalThreshold = 10
			c.RecoveryNotify.FiveHour = config.RecoveryAll
		}, 1},
	}
	for _, c := range cases {
		cfg := config.Default()
		cfg.CriticalThreshold = 20
		cfg.RecoveryNotify.FiveHour = config.RecoveryAfterCritical
		sender := &fakeSender{}
		st := store.NewState()
		a := alerts(cfg, sender)
		r1 := time.Date(2026, 10, 4, 2, 0, 0, 0, time.UTC)
		a.ProcessGroup(context.Background(), st, fiveHour(40, r1), r1.Add(-time.Hour))
		a.ProcessGroup(context.Background(), st, fiveHour(15, r1), r1.Add(-30*time.Second))
		r2 := r1.Add(5 * time.Hour)
		sender.fail = true
		a.ProcessGroup(context.Background(), st, fiveHour(100, r2), r1.Add(time.Minute))
		if pending := st.Groups["g"].Windows[quota.WindowFiveHour].PendingRecovery; pending == nil {
			t.Fatalf("%s: a failed recovery is kept for a retry", c.name)
		}
		sender.fail = false
		c.change(&a.Cfg)
		a.ProcessGroup(context.Background(), st, fiveHour(100, r2), r1.Add(6*time.Minute))
		if got := recoveriesSent(sender.sent); len(got) != c.want {
			t.Fatalf("%s: want %d recoveries, got %+v", c.name, c.want, got)
		}
		if pending := st.Groups["g"].Windows[quota.WindowFiveHour].PendingRecovery; pending != nil {
			t.Fatalf("%s: the retry settles the recovery", c.name)
		}
	}
}
