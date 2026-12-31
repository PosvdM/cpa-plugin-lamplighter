package notify

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/PosvdM/cpa-plugin-lamplighter/internal/config"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/quota"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/store"
)

// The first reading of a new cycle that is already below a threshold
// notifies for the new cycle, whatever the previous cycle was notified for.
func TestNewCycleStartingLowNotifies(t *testing.T) {
	cfg := config.Default()
	cfg.RecoveryNotify = config.WindowModes{FiveHour: config.RecoveryOff, SevenDay: config.RecoveryOff}
	start := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	r1 := start.Add(2 * time.Hour)
	r2 := r1.Add(5 * time.Hour)
	for _, c := range []struct {
		name  string
		first float64
		emoji string
		want  string
	}{
		{"critical", 5, "🔴", SeverityCritical},
		{"exhausted", 0, "", SeverityExhausted},
		{"low", 18, "🟠", SeverityLow},
	} {
		t.Run(c.name, func(t *testing.T) {
			sender := &fakeSender{}
			st := store.NewState()
			a := alerts(cfg, sender)
			a.ProcessGroup(context.Background(), st, fiveHour(80, r1), start)
			a.ProcessGroup(context.Background(), st, fiveHour(0, r1), start.Add(10*time.Minute))
			if len(sender.sent) != 1 {
				t.Fatalf("want the exhausted alert of the first cycle, got %+v", sender.sent)
			}
			// The new cycle is first seen half an hour after its start; one
			// failed delivery is retried with the next reading.
			sender.fail = true
			a.ProcessGroup(context.Background(), st, fiveHour(c.first, r2), r1.Add(30*time.Minute))
			sender.fail = false
			a.ProcessGroup(context.Background(), st, fiveHour(c.first, r2), r1.Add(35*time.Minute))
			ws := st.Groups["g"].Windows[quota.WindowFiveHour]
			if len(sender.sent) != 2 || ws.NotifiedSeverity != c.want || !strings.HasPrefix(sender.sent[1].Title, c.emoji) {
				t.Fatalf("want one alert for the new cycle at %v%%, notified %q: %+v", c.first, ws.NotifiedSeverity, sender.sent)
			}
			a.ProcessGroup(context.Background(), st, fiveHour(c.first, r2), r1.Add(40*time.Minute))
			if len(sender.sent) != 2 {
				t.Fatalf("the alert is not repeated in the cycle: %+v", sender.sent)
			}
		})
	}
}

// A new cycle that starts high only moves the baseline, as before.
func TestNewCycleStartingHighIsQuiet(t *testing.T) {
	cfg := config.Default()
	cfg.RecoveryNotify = config.WindowModes{FiveHour: config.RecoveryOff, SevenDay: config.RecoveryOff}
	sender := &fakeSender{}
	st := store.NewState()
	a := alerts(cfg, sender)
	start := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	r1 := start.Add(2 * time.Hour)
	a.ProcessGroup(context.Background(), st, fiveHour(80, r1), start)
	a.ProcessGroup(context.Background(), st, fiveHour(0, r1), start.Add(10*time.Minute))
	a.ProcessGroup(context.Background(), st, fiveHour(90, r1.Add(5*time.Hour)), r1.Add(time.Minute))
	if len(sender.sent) != 1 || st.Groups["g"].Windows[quota.WindowFiveHour].NotifiedSeverity != SeverityNormal {
		t.Fatalf("%+v", sender.sent)
	}
}

func TestMinutePrecisionDoesNotRepeatThresholdAlert(t *testing.T) {
	start := time.Date(2026, 12, 30, 13, 0, 0, 0, time.UTC)
	reset := start.Add(2*time.Hour + 59*time.Second)
	rounded := reset.Truncate(time.Minute)
	for _, at := range []time.Time{start, rounded.Add(-5 * time.Second)} {
		sender := &fakeSender{}
		st := store.NewState()
		a := alerts(config.Default(), sender)
		for i, w := range []Group{fiveHour(80, reset), fiveHour(19, reset), fiveHour(21, rounded), fiveHour(19, reset)} {
			a.ProcessGroup(context.Background(), st, w, at.Add(time.Duration(i)*time.Second))
		}
		count := 0
		for _, msg := range sender.sent {
			if msg.Kind == KindQuota {
				count++
			}
		}
		if count != 1 {
			t.Fatalf("at %s: %d quota alerts: %+v", at, count, sender.sent)
		}
	}
}
