package notify

import (
	"context"
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/PosvdM/cpa-plugin-lamplighter/internal/config"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/quota"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/store"
)

// A NaN reading is not the lowest of a cycle: it would stay lowest until
// the cycle ends, and state.json could not be saved meanwhile.
func TestNaNReadingIsNotLowest(t *testing.T) {
	st := store.NewState()
	a := alerts(config.Default(), &fakeSender{})
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	reset := now.Add(2 * time.Hour)
	a.ProcessGroup(context.Background(), st, fiveHour(math.NaN(), reset), now)
	a.ProcessGroup(context.Background(), st, fiveHour(70, reset), now.Add(time.Minute))
	ws := st.Groups["g"].Windows[quota.WindowFiveHour]
	if ws.Lowest == nil || *ws.Lowest != 70 {
		t.Fatalf("lowest %v", ws.Lowest)
	}
	if _, err := json.Marshal(st); err != nil {
		t.Fatal(err)
	}
}
