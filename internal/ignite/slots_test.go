package ignite

import (
	"errors"
	"testing"
	"time"

	"github.com/PosvdM/cpa-plugin-lamplighter/internal/config"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/host"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/store"
)

var (
	errTransient = errors.New("connection reset")
	errHard      = &host.Error{Code: "host_call_failed", Message: "upstream rejected", Status: 429}
)

// at is a time on the test day in UTC+8.
func at(hour, minute, second int) time.Time {
	return time.Date(2026, 10, 4, hour, minute, second, 0, shanghai)
}

func nextDay(t time.Time) time.Time { return t.AddDate(0, 0, 1) }

func TestDefaultSlots(t *testing.T) {
	got := schedule().Slots(local(12, 0))
	want := []time.Time{local(7, 0), local(12, 0), local(17, 0), local(22, 0)}
	if len(got) != len(want) {
		t.Fatalf("slots %v", got)
	}
	for i := range want {
		if !got[i].Equal(want[i]) {
			t.Fatalf("slot %d: %v, want %v", i, got[i].In(shanghai), want[i].In(shanghai))
		}
	}
	// The last slot is not after end_hour.
	s := schedule()
	s.Cfg.EndHour = 21
	if got := s.Slots(local(12, 0)); len(got) != 3 || !got[2].Equal(local(17, 0)) {
		t.Fatalf("slots ending at 21:00: %v", got)
	}
}

// Every slot ignites every target, whether its window runs then or not:
// a request into a running window leaves its reset as it is. A reset or
// the end of the window of the last success delays the request only
// when it falls within the tolerance of the slot.
func TestDueAtEverySlot(t *testing.T) {
	s := schedule() // 07, 12, 17, 22; grace 3 s
	for _, c := range []struct {
		name       string
		reset, now time.Time
		want       time.Time
	}{
		{"no reading", time.Time{}, at(9, 0, 0), at(12, 0, 3)},
		{"window running across the slot", at(13, 30, 0), at(9, 0, 0), at(12, 0, 3)},
		// A chain: the window of the 07:00 ignition ends on the next slot.
		{"reset on the slot", at(12, 0, 0), at(9, 0, 0), at(12, 0, 3)},
		{"reset grace seconds after the slot", at(12, 0, 3), at(9, 0, 0), at(12, 0, 6)},
		{"reset within the tolerance", at(12, 6, 0), at(9, 0, 0), at(12, 6, 3)},
		// A reset whose request would go out after sendBy, a minute before
		// the end of the tolerance, is left out, not clamped to the end.
		{"reset plus grace on sendBy", at(12, 8, 57), at(9, 0, 0), at(12, 9, 0)},
		{"reset plus grace past sendBy", at(12, 8, 58), at(9, 0, 0), at(12, 0, 3)},
		{"reset at the end of the tolerance", at(12, 10, 0), at(9, 0, 0), at(12, 0, 3)},
		// Resets outside the tolerance are ignored.
		{"reset passed before the slot", at(11, 0, 0), at(9, 0, 0), at(12, 0, 3)},
		{"old reset", at(3, 0, 0), at(9, 0, 0), at(12, 0, 3)},
		{"placeholder 5 hours ahead", at(17, 2, 0), at(12, 2, 0), at(12, 2, 0)},
		{"reset far ahead", nextDay(at(7, 5, 0)), at(13, 0, 0), at(17, 0, 3)},
		{"reset just past the tolerance", at(12, 10, 1), at(9, 0, 0), at(12, 0, 3)},
		// Within the slot, checked late.
		{"checked within the tolerance", time.Time{}, at(12, 4, 0), at(12, 4, 0)},
		{"checked at the end of the tolerance", time.Time{}, at(12, 10, 0), at(12, 10, 0)},
		{"checked just past the tolerance", time.Time{}, at(12, 10, 1), at(17, 0, 3)},
		// The ends of the daily hours.
		{"before the first slot", time.Time{}, at(5, 0, 0), at(7, 0, 3)},
		{"reset on the last slot", at(22, 0, 0), at(20, 0, 0), at(22, 0, 3)},
		{"after the end", time.Time{}, at(22, 31, 0), nextDay(at(7, 0, 3))},
		{"window running past midnight", at(3, 0, 3), at(1, 0, 0), at(7, 0, 3)},
	} {
		if due := s.Due(&store.TargetState{}, c.reset, c.now); !due.Equal(c.want) {
			t.Errorf("%s: due %v, want %v", c.name, due.In(shanghai), c.want.In(shanghai))
		}
	}
}

// The end of the window the last success started delays the request when
// it falls within the tolerance of the slot, as the window the ignition at
// the previous slot started: no reading is needed for the chain.
func TestLastSuccessEndsWithinTheSlot(t *testing.T) {
	s := schedule()
	for _, c := range []struct {
		name       string
		success    time.Time
		reset, now time.Time
		want       time.Time
	}{
		{"success at the previous slot", at(7, 0, 5), time.Time{}, at(9, 0, 0), at(12, 0, 8)},
		{"success and reset of the previous slot", at(7, 0, 5), at(12, 0, 3), at(9, 0, 0), at(12, 0, 8)},
		{"reset later than the success", at(7, 0, 5), at(12, 0, 9), at(9, 0, 0), at(12, 0, 12)},
		{"success off the slots", at(9, 30, 0), time.Time{}, at(10, 0, 0), at(12, 0, 3)},
		{"manual success before the first slot", at(5, 0, 0), time.Time{}, at(6, 0, 0), at(7, 0, 3)},
		// The hold after a success just before the slot.
		{"hold across the slot", at(11, 59, 30), time.Time{}, at(11, 59, 40), at(12, 0, 30)},
	} {
		ts := &store.TargetState{LastSuccessEpoch: epoch(c.success)}
		if due := s.Due(ts, c.reset, c.now); !due.Equal(c.want) {
			t.Errorf("%s: due %v, want %v", c.name, due.In(shanghai), c.want.In(shanghai))
		}
	}
}

// One success per slot: a slot with a success of the target at or after
// it is done, also after a restart, and a manual success within the slot
// counts.
func TestOneSuccessPerSlot(t *testing.T) {
	s := schedule()
	for _, c := range []struct {
		name         string
		success, now time.Time
		want         time.Time
	}{
		// The next slot waits for the end of the window the success
		// started.
		{"right after the success", at(12, 0, 5), at(12, 0, 6), at(17, 0, 8)},
		{"restart within the slot", at(12, 0, 5), at(12, 3, 0), at(17, 0, 8)},
		{"manual success within the slot", at(12, 4, 0), at(12, 4, 30), at(17, 4, 3)},
		{"success on the slot", at(12, 0, 0), at(12, 1, 0), at(17, 0, 3)},
		{"success before the slot", at(11, 50, 0), at(12, 1, 0), at(12, 1, 0)},
	} {
		ts := &store.TargetState{LastSuccessEpoch: epoch(c.success)}
		if due := s.Due(ts, time.Time{}, c.now); !due.Equal(c.want) {
			t.Errorf("%s: due %v, want %v", c.name, due.In(shanghai), c.want.In(shanghai))
		}
	}
}

// A slot at end_hour keeps its tolerance.
func TestLastSlotKeepsItsTolerance(t *testing.T) {
	s := schedule()
	if due := s.Due(&store.TargetState{}, time.Time{}, at(22, 9, 0)); !due.Equal(at(22, 9, 0)) {
		t.Fatalf("within the tolerance: %v", due.In(shanghai))
	}
	if !s.InSlot(at(22, 9, 0)) {
		t.Fatal("the last slot must keep its tolerance")
	}
	if due := s.Due(&store.TargetState{}, at(22, 8, 0), at(20, 0, 0)); !due.Equal(at(22, 8, 3)) {
		t.Fatalf("reset within the tolerance: %v", due.In(shanghai))
	}
	if due := s.Due(&store.TargetState{}, at(22, 10, 1), at(20, 0, 0)); !due.Equal(at(22, 0, 3)) {
		t.Fatalf("reset past the tolerance: %v", due.In(shanghai))
	}
}

// Slots of hours that cross midnight continue after midnight.
func TestOvernightSlots(t *testing.T) {
	s := schedule()
	s.Cfg.StartHour, s.Cfg.EndHour = 20, 2
	slots := s.Slots(local(12, 0))
	if len(slots) != 2 || !slots[0].Equal(local(20, 0)) || !slots[1].Equal(nextDay(local(1, 0))) {
		t.Fatalf("slots %v", slots)
	}
	// After midnight, in the hours that started yesterday.
	if due := s.Due(&store.TargetState{}, at(1, 0, 0), at(0, 30, 0)); !due.Equal(at(1, 0, 3)) {
		t.Fatalf("after midnight: %v", due.In(shanghai))
	}
	if due := s.Due(&store.TargetState{}, time.Time{}, at(1, 30, 0)); !due.Equal(at(20, 0, 3)) {
		t.Fatalf("after the last slot: %v", due.In(shanghai))
	}
}

// With end_hour equal to start_hour, the slot at end_hour ends one day's
// hours and starts the next; it counts once.
func TestSlotSharedByTwoWindows(t *testing.T) {
	s := schedule()
	s.Cfg.StartHour, s.Cfg.EndHour = 0, 0
	if due := s.Due(&store.TargetState{}, time.Time{}, at(21, 0, 0)); !due.Equal(nextDay(at(0, 0, 3))) {
		t.Fatalf("due %v", due.In(shanghai))
	}
}

// A failed ignition is retried within the tolerance of its slot; a retry
// later than that waits for the next slot.
func TestRetryWithinTheSlot(t *testing.T) {
	s := schedule()
	retry := at(12, 5, 0)
	ts := &store.TargetState{RetryAtEpoch: epoch(retry)}
	if due := s.Due(ts, time.Time{}, at(12, 0, 30)); !due.Equal(retry) {
		t.Fatalf("retry within the tolerance: %v", due.In(shanghai))
	}
	ts.RetryAtEpoch = epoch(at(12, 15, 0))
	if due := s.Due(ts, time.Time{}, at(12, 0, 30)); !due.Equal(at(17, 0, 3)) {
		t.Fatalf("retry past the tolerance: %v", due.In(shanghai))
	}
	// The default retry after a first transient failure, 5 minutes, stays
	// within the slot; the second, 15 minutes later, does not.
	ts = &store.TargetState{}
	s.RecordFailure(ts, at(12, 0, 3), errTransient)
	if due := s.Due(ts, time.Time{}, at(12, 0, 4)); !due.Equal(at(12, 5, 3)) {
		t.Fatalf("first retry: %v", due.In(shanghai))
	}
	s.RecordFailure(ts, at(12, 5, 3), errTransient)
	if due := s.Due(ts, time.Time{}, at(12, 5, 4)); !due.Equal(at(17, 0, 3)) {
		t.Fatalf("second retry: %v", due.In(shanghai))
	}
	// A paused target waits for the next slot.
	ts = &store.TargetState{}
	outcome := s.RecordFailure(ts, at(12, 0, 3), errHard)
	if !outcome.CircuitOpened {
		t.Fatal("hard failure must pause")
	}
	if due := s.Due(ts, time.Time{}, at(12, 0, 4)); !due.Equal(at(17, 0, 3)) {
		t.Fatalf("paused: %v", due.In(shanghai))
	}
}

// A rolling placeholder does not change the schedule: its reset, about 5
// hours ahead, is outside the tolerance of the slot.
func TestRollingPlaceholderIsIgnitedAtEverySlot(t *testing.T) {
	s := schedule()
	ts := &store.TargetState{RollingReset: true}
	for _, c := range []struct{ now, want time.Time }{
		{at(13, 0, 0), at(17, 0, 3)},
		{at(17, 2, 0), at(17, 2, 0)},
		{at(5, 0, 0), at(7, 0, 3)},
	} {
		if due := s.Due(ts, c.now.Add(5*time.Hour), c.now); !due.Equal(c.want) {
			t.Errorf("at %v: due %v, want %v", c.now.In(shanghai), due.In(shanghai), c.want.In(shanghai))
		}
	}
}

// A slot that passed is not made up for: after a restart, or once the
// account is loaded again, the next ignition is at the next slot.
func TestPassedSlotIsNotMadeUp(t *testing.T) {
	s := schedule()
	ts := &store.TargetState{LastSuccessEpoch: epoch(at(7, 0, 5))}
	// The window of the 07:00 ignition ended at 12:00:05; Lamplighter was
	// stopped until 15:25.
	if due := s.Due(ts, at(12, 0, 5), at(15, 25, 3)); !due.Equal(at(17, 0, 3)) {
		t.Fatalf("restart: %v", due.In(shanghai))
	}
	if due := s.Due(ts, time.Time{}, at(15, 25, 3)); !due.Equal(at(17, 0, 3)) {
		t.Fatalf("no reading: %v", due.In(shanghai))
	}
}

// The slots keep their local hours across a daylight saving change.
func TestSlotsKeepLocalHoursAcrossDST(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skip("no time zone database")
	}
	s := Schedule{Cfg: schedule().Cfg, Loc: loc}
	// 2026-03-08: clocks go forward at 02:00.
	slots := s.Slots(time.Date(2026, 3, 8, 12, 0, 0, 0, loc))
	for i, hour := range []int{7, 12, 17, 22} {
		if got := slots[i].In(loc); got.Hour() != hour || got.Minute() != 0 {
			t.Fatalf("slot %d: %v", i, got)
		}
	}
}

// slotHourCases are the hours of the slots for some settings, as the
// settings page lists them too (ignitionSlots in internal/web/page.js,
// whose test page_test.cjs holds the same table).
var slotHourCases = []struct {
	start, end int
	want       []int
}{
	{7, 22, []int{7, 12, 17, 22}},
	{7, 21, []int{7, 12, 17}},
	{1, 2, []int{1}},
	{22, 7, []int{22, 27}},
	{7, 7, []int{7, 12, 17, 22, 27}},
	{0, 23, []int{0, 5, 10, 15, 20}},
	{23, 0, []int{23}},
}

func TestSlotHours(t *testing.T) {
	for _, c := range slotHourCases {
		s := schedule()
		s.Cfg.StartHour, s.Cfg.EndHour = c.start, c.end
		got := s.SlotHours()
		if len(got) != len(c.want) {
			t.Fatalf("%d-%d: %v, want %v", c.start, c.end, got, c.want)
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Fatalf("%d-%d: %v, want %v", c.start, c.end, got, c.want)
			}
		}
	}
}

// A daylight saving change that skips end_hour does not carry the hours
// into the next day: 01:00-02:00 on the day New York skips 02:00 has the
// one slot at 01:00, as every other day.
func TestSkippedEndHourKeepsTheHours(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skip("no time zone database")
	}
	s := Schedule{Cfg: schedule().Cfg, Loc: loc}
	s.Cfg.StartHour, s.Cfg.EndHour = 1, 2
	day := time.Date(2026, 3, 8, 12, 0, 0, 0, loc)
	slots := s.Slots(day)
	if len(slots) != 1 || slots[0].In(loc).Hour() != 1 {
		t.Fatalf("slots %v", slots)
	}
	// The next due time after the slot is the next day's 01:00.
	got := s.Due(&store.TargetState{}, time.Time{}, time.Date(2026, 3, 8, 1, 30, 0, 0, loc)).In(loc)
	if want := time.Date(2026, 3, 9, 1, 0, 3, 0, loc); !got.Equal(want) {
		t.Fatalf("due %v, want %v", got, want)
	}
	if s.InSlot(time.Date(2026, 3, 8, 6, 0, 0, 0, loc)) {
		t.Fatal("06:00 is outside the hours")
	}
}

// A slot whose hour a daylight saving change skips has none that day; the
// other slots keep their hours. One the change repeats has one slot.
func TestSkippedSlotHourHasNoSlot(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skip("no time zone database")
	}
	s := Schedule{Cfg: schedule().Cfg, Loc: loc}
	s.Cfg.StartHour, s.Cfg.EndHour = 2, 23
	hours := func(day time.Time) []int {
		var out []int
		for _, sl := range s.Slots(day) {
			out = append(out, sl.In(loc).Hour())
		}
		return out
	}
	// 2026-03-08: 02:00 does not exist.
	if got := hours(time.Date(2026, 3, 8, 12, 0, 0, 0, loc)); len(got) != 4 || got[0] != 7 || got[3] != 22 {
		t.Fatalf("spring forward: %v", got)
	}
	// 2026-11-01: 01:00 repeats; 2026-11-01 with start 1 keeps one 01:00.
	s.Cfg.StartHour, s.Cfg.EndHour = 1, 23
	if got := hours(time.Date(2026, 11, 1, 12, 0, 0, 0, loc)); len(got) != 5 || got[0] != 1 || got[4] != 21 {
		t.Fatalf("fall back: %v", got)
	}
	// Other days keep every hour.
	if got := hours(time.Date(2026, 3, 9, 12, 0, 0, 0, loc)); len(got) != 5 || got[0] != 1 {
		t.Fatalf("next day: %v", got)
	}
}

// InSlot holds from a slot to the end of its tolerance, and not just
// before the slot or after the tolerance.
func TestInSlot(t *testing.T) {
	s := schedule()
	for _, c := range []struct {
		at   time.Time
		want bool
	}{
		{local(11, 59).Add(59*time.Second + 800*time.Millisecond), false},
		{local(12, 0), true},
		{local(12, 10), true},
		{local(12, 10).Add(time.Second), false},
		{local(14, 0), false},
		{local(22, 10), true},
		{local(22, 11), false},
	} {
		if got := s.InSlot(c.at); got != c.want {
			t.Fatalf("InSlot(%v) = %v", c.at.In(shanghai), got)
		}
	}
	// A slot of the hours that started yesterday.
	s.Cfg.StartHour, s.Cfg.EndHour = 22, 7
	if !s.InSlot(nextDay(local(3, 5))) || s.InSlot(nextDay(local(4, 0))) {
		t.Fatal("overnight slot at 03:00")
	}
}

// A daylight saving change that skips only half an hour also skips the
// slot of that hour: Australia/Lord_Howe goes from 02:00 to 02:30 on
// 2026-10-04, and time.Date gives 02:00 as 02:30, no slot.
func TestHalfHourSkipHasNoSlot(t *testing.T) {
	loc, err := time.LoadLocation("Australia/Lord_Howe")
	if err != nil {
		t.Skip("no time zone database")
	}
	s := Schedule{Cfg: schedule().Cfg, Loc: loc}
	s.Cfg.StartHour, s.Cfg.EndHour = 2, 23
	day := time.Date(2026, 10, 4, 12, 0, 0, 0, loc)
	if skipped := time.Date(2026, 10, 4, 2, 0, 0, 0, loc); skipped.Hour() != 2 || skipped.Minute() != 30 {
		t.Skipf("the time zone database does not skip 02:00-02:30: %v", skipped)
	}
	slots := s.Slots(day)
	if len(slots) != 4 || slots[0].In(loc).Hour() != 7 {
		t.Fatalf("slots %v", slots)
	}
	for _, minute := range []int{30, 35, 40} {
		if now := time.Date(2026, 10, 4, 2, minute, 0, 0, loc); s.InSlot(now) {
			t.Fatalf("02:%d is in no slot", minute)
		}
	}
	got := s.Due(&store.TargetState{}, time.Time{}, time.Date(2026, 10, 4, 1, 0, 0, 0, loc)).In(loc)
	if want := time.Date(2026, 10, 4, 7, 0, 3, 0, loc); !got.Equal(want) {
		t.Fatalf("due %v, want %v", got, want)
	}
	// The next day keeps 02:00.
	if next := s.Slots(day.AddDate(0, 0, 1)); len(next) != 5 || next[0].In(loc).Hour() != 2 || next[0].In(loc).Minute() != 0 {
		t.Fatalf("next day %v", next)
	}
}

// A request is planned by sendBy, a minute before the end of the
// tolerance (SendMargin), never at its very end: the end of the window of
// a success at 07:09:59 plus grace_seconds falls after sendBy, so the
// request goes out at the slot plus grace_seconds. The largest
// grace_seconds allowed still fits; a reset plus it past sendBy is left
// out.
func TestRequestIsPlannedBySendBy(t *testing.T) {
	s := schedule()
	ts := &store.TargetState{LastSuccessEpoch: epoch(at(7, 9, 59))}
	if due := s.Due(ts, time.Time{}, at(9, 0, 0)); !due.Equal(at(12, 0, 3)) {
		t.Fatalf("success at 07:09:59: due %v, want 12:00:03", due.In(shanghai))
	}
	s.Cfg.GraceSeconds = config.MaxGraceSeconds
	for _, c := range []struct {
		name  string
		reset time.Time
		want  time.Time
	}{
		{"no reset", time.Time{}, at(12, 5, 0)},
		{"reset plus grace on sendBy", at(12, 4, 0), at(12, 9, 0)},
		{"reset plus grace past sendBy", at(12, 4, 1), at(12, 5, 0)},
	} {
		if due := s.Due(&store.TargetState{}, c.reset, at(9, 0, 0)); !due.Equal(c.want) {
			t.Errorf("grace %d s, %s: due %v, want %v", s.Cfg.GraceSeconds, c.name, due.In(shanghai), c.want.In(shanghai))
		}
	}
	// A retry that ends after sendBy skips the slot.
	ts = &store.TargetState{RetryAtEpoch: epoch(at(12, 9, 30))}
	if due := s.Due(ts, time.Time{}, at(12, 5, 0)); !due.Equal(at(17, 5, 0)) {
		t.Fatalf("retry past sendBy: due %v", due.In(shanghai))
	}
}

// The time planned within a slot (Plan) is kept or moved later, never
// earlier: once the reset at 12:05 is gone from the reading, as the full
// window that replaces it or Codex's placeholder after it, the request
// still waits for 12:05 plus grace_seconds. The plan holds only for its
// slot.
func TestPlanIsNotMovedEarlier(t *testing.T) {
	s := schedule()
	s.Cfg.GraceSeconds = 60
	ts := &store.TargetState{}
	reset := at(12, 5, 0)
	if due, changed := s.Plan(ts, reset, time.Time{}, at(12, 0, 0)); !due.Equal(at(12, 6, 0)) || !changed {
		t.Fatalf("plan %v, changed %v", due.In(shanghai), changed)
	}
	if _, changed := s.Plan(ts, reset, time.Time{}, at(12, 1, 0)); changed {
		t.Fatal("the same plan changed the state")
	}
	for _, c := range []struct {
		name  string
		reset time.Time
	}{
		{"reset dropped", time.Time{}},
		{"placeholder after the reset", at(17, 5, 10)},
		{"earlier reset", at(12, 2, 0)},
	} {
		if due := s.Due(ts, c.reset, at(12, 5, 10)); !due.Equal(at(12, 6, 0)) {
			t.Errorf("%s: due %v, want 12:06", c.name, due.In(shanghai))
		}
	}
	// A later reset moves it later.
	if due, changed := s.Plan(ts, at(12, 7, 0), time.Time{}, at(12, 5, 10)); !due.Equal(at(12, 8, 0)) || !changed {
		t.Fatalf("later reset: %v, changed %v", due.In(shanghai), changed)
	}
	if due := s.Due(ts, time.Time{}, at(12, 6, 30)); !due.Equal(at(12, 8, 0)) {
		t.Fatalf("after the later reset: %v", due.In(shanghai))
	}
	// The next slot does not follow the plan of this one.
	ts.LastSuccessEpoch = epoch(at(12, 8, 1))
	if due := s.Due(ts, time.Time{}, at(12, 8, 2)); !due.Equal(at(17, 1, 0)) {
		t.Fatalf("next slot: %v", due.In(shanghai))
	}
	if !ClearPlan(ts) || ts.PlanSlotEpoch != 0 || ts.PlanDueEpoch != 0 || ClearPlan(ts) {
		t.Fatalf("clear: %+v", ts)
	}
}

// A slot a retry or a hold gave up stays closed once the hold is over:
// the first transient failure at 12:04:30 retries at 12:09:30, after
// sendBy, so the 12:00 slot is skipped; a wake at 12:09:31 still waits for
// 17:00. So does a manual success at 11:54:30 whose 15-minute hold ends
// at 12:09:30.
func TestSkippedSlotStaysClosed(t *testing.T) {
	s := schedule()
	ts := &store.TargetState{}
	if o := s.RecordFailure(ts, at(12, 4, 30), errTransient); o.RetryIn != 5*time.Minute {
		t.Fatalf("first failure %+v", o)
	}
	if due := s.Due(ts, time.Time{}, at(12, 9, 31)); !due.Equal(at(17, 0, 3)) {
		t.Fatalf("after the retry: due %v, want 17:00:03", due.In(shanghai))
	}
	s.Cfg.PostSuccessHoldSeconds = 900
	ts = &store.TargetState{LastSuccessEpoch: epoch(at(11, 54, 30))}
	if due, changed := s.Plan(ts, time.Time{}, time.Time{}, at(11, 55, 0)); !due.Equal(at(17, 0, 3)) || !changed {
		t.Fatalf("hold: plan %v, changed %v", due.In(shanghai), changed)
	}
	if due := s.Due(ts, time.Time{}, at(12, 9, 31)); !due.Equal(at(17, 0, 3)) {
		t.Fatalf("after the hold: due %v, want 17:00:03", due.In(shanghai))
	}
	// A retry within sendBy closes nothing.
	ts = &store.TargetState{}
	s.RecordFailure(ts, at(12, 0, 3), errTransient)
	if due := s.Due(ts, time.Time{}, at(12, 5, 4)); !due.Equal(at(12, 5, 4)) || ts.ClosedSlotEpoch != 0 {
		t.Fatalf("retry within sendBy: due %v, %+v", due.In(shanghai), ts)
	}
}

// The search for a slot covers a long hold, such as a post-success hold
// of over 7 days: the request is due at the first slot after it, not at
// the next day's start_hour.
func TestDueCoversALongHold(t *testing.T) {
	s := schedule()
	s.Cfg.PostSuccessHoldSeconds = 656100
	now := at(12, 0, 3)
	ts := &store.TargetState{LastSuccessEpoch: epoch(now)}
	// 12:00:03 plus 7 days 14:15 is 02:15:03 eight days later.
	want := at(7, 0, 3).AddDate(0, 0, 8)
	if due := s.Due(ts, time.Time{}, now); !due.Equal(want) {
		t.Fatalf("due %v, want %v", due.In(shanghai), want.In(shanghai))
	}
}

// A state.json written before closed_slot_epoch keeps the slot a retry
// gave up: loaded at 12:09:31 after a failure at 12:04:30 retried at
// 12:09:30, the 12:00 slot is closed and the target waits for 17:00.
// A retry within sendBy, a slot whose tolerance is over, a success within
// the slot, or a slot closed already leave ts as it is.
func TestOldStateClosesTheSlotItGaveUp(t *testing.T) {
	s := schedule()
	old := func(failed time.Time) *store.TargetState {
		ts := &store.TargetState{}
		s.RecordFailure(ts, failed, errTransient)
		ts.ClosedSlotEpoch = 0
		return ts
	}
	ts := old(at(12, 4, 30))
	if !s.CloseFailedSlot(ts, at(12, 9, 31)) || ts.ClosedSlotEpoch != epoch(at(12, 0, 0)) {
		t.Fatalf("not closed: %+v", ts)
	}
	if due := s.Due(ts, time.Time{}, at(12, 9, 31)); !due.Equal(at(17, 0, 3)) {
		t.Fatalf("due %v, want 17:00:03", due.In(shanghai))
	}
	if s.CloseFailedSlot(ts, at(12, 9, 32)) {
		t.Fatal("closed again")
	}
	for name, c := range map[string]struct {
		ts  *store.TargetState
		now time.Time
	}{
		"retry within sendBy": {old(at(12, 0, 3)), at(12, 5, 4)},
		"tolerance over":      {old(at(12, 4, 30)), at(12, 10, 1)},
		"success in the slot": {func() *store.TargetState {
			ts := old(at(12, 4, 30))
			ts.LastSuccessEpoch = epoch(at(12, 0, 3))
			return ts
		}(), at(12, 9, 31)},
		"failure before the slot": {old(at(11, 58, 0)), at(12, 9, 31)},
	} {
		if s.CloseFailedSlot(c.ts, c.now) || c.ts.ClosedSlotEpoch != 0 {
			t.Fatalf("%s: closed %+v", name, c.ts)
		}
	}
}

// A used-up 5-hour window skips the slots before its reset: their requests
// would be rejected. The first slot whose sendBy the reset plus
// grace_seconds does not pass is planned, after the reset when it falls
// within that slot.
func TestUsedUpWindowSkipsSlots(t *testing.T) {
	s := schedule() // 07, 12, 17, 22; grace 3 s
	for _, c := range []struct {
		name        string
		usedUp, now time.Time
		want        time.Time
	}{
		{"reset long after the slot", at(13, 30, 0), at(11, 0, 0), at(17, 0, 3)},
		{"checked within the slot", at(13, 30, 0), at(12, 2, 0), at(17, 0, 3)},
		{"reset before the slot", at(11, 30, 0), at(9, 0, 0), at(12, 0, 3)},
		{"reset within the slot", at(12, 6, 0), at(9, 0, 0), at(12, 6, 3)},
		{"reset plus grace on sendBy", at(12, 8, 57), at(9, 0, 0), at(12, 9, 0)},
		{"reset plus grace past sendBy", at(12, 8, 58), at(9, 0, 0), at(17, 0, 3)},
		{"last slot skipped", nextDay(at(1, 0, 0)), at(21, 0, 0), nextDay(at(7, 0, 3))},
		// The reading is older than its reset: the window has ended.
		{"reset passed", at(11, 30, 0), at(12, 1, 0), at(12, 1, 0)},
		{"grace after the reset", at(12, 1, 0), at(12, 1, 1), at(12, 1, 3)},
	} {
		if due, _ := s.Plan(&store.TargetState{}, c.usedUp, c.usedUp, c.now); !due.Equal(c.want) {
			t.Errorf("%s: due %v, want %v", c.name, due.In(shanghai), c.want.In(shanghai))
		}
	}

	// A quota that comes back within the slot is ignited in it.
	ts := &store.TargetState{}
	if due, _ := s.Plan(ts, at(13, 30, 0), at(13, 30, 0), at(12, 0, 0)); !due.Equal(at(17, 0, 3)) {
		t.Fatalf("due %v", due.In(shanghai))
	}
	if due, _ := s.Plan(ts, time.Time{}, time.Time{}, at(12, 4, 0)); !due.Equal(at(12, 4, 0)) {
		t.Fatalf("due %v after the quota came back", due.In(shanghai))
	}

	// A longer retry decides.
	ts = &store.TargetState{RetryAtEpoch: epoch(at(12, 8, 0))}
	if due, _ := s.Plan(ts, at(12, 6, 0), at(12, 6, 0), at(12, 5, 0)); !due.Equal(at(12, 8, 0)) {
		t.Fatalf("due %v with a retry", due.In(shanghai))
	}
}

// A slot skipped for a reset after its sendBy stays closed once the reset
// has passed within the tolerance, as after a retry. Hours before, the slot
// is not closed: the quota may come back earlier.
func TestUsedUpWindowClosesTheSlotItEndsIn(t *testing.T) {
	s := schedule()
	ts := &store.TargetState{}
	reset := at(12, 9, 30)
	if due, _ := s.Plan(ts, reset, reset, at(9, 0, 0)); !due.Equal(at(17, 0, 3)) || ts.ClosedSlotEpoch != 0 {
		t.Fatalf("at 09:00: due %v, closed %v", due.In(shanghai), ts.ClosedSlotEpoch)
	}
	if due := s.Due(ts, time.Time{}, at(10, 0, 0)); !due.Equal(at(12, 0, 3)) {
		t.Fatalf("due %v after the quota came back early", due.In(shanghai))
	}
	if due, changed := s.Plan(ts, reset, reset, at(12, 1, 0)); !due.Equal(at(17, 0, 3)) || !changed || ts.ClosedSlotEpoch != float64(at(12, 0, 0).Unix()) {
		t.Fatalf("at 12:01: due %v, changed %v, closed %v", due.In(shanghai), changed, ts.ClosedSlotEpoch)
	}
	if due, _ := s.Plan(ts, reset, reset, at(12, 9, 40)); !due.Equal(at(17, 0, 3)) {
		t.Fatalf("due %v after the reset", due.In(shanghai))
	}
}

// The reading after the reset shows quota again before grace_seconds are
// over: a slot skipped for them stays closed also when they end after its
// tolerance, and the request does not go out right after the reset.
func TestSkippedSlotStaysClosedAfterTheReset(t *testing.T) {
	for _, c := range []struct {
		grace      int
		reset, now time.Time
	}{
		{3, at(12, 9, 58), at(12, 9, 59)},
		{3, at(12, 10, 0), at(12, 10, 0)},
		{120, at(12, 8, 30), at(12, 8, 35)},
		{300, at(12, 5, 1), at(12, 5, 2)},
	} {
		s := schedule()
		s.Cfg.GraceSeconds = c.grace
		want := at(17, 0, 0).Add(time.Duration(c.grace) * time.Second)
		ts := &store.TargetState{}
		if due, _ := s.Plan(ts, c.reset, c.reset, at(12, 1, 0)); !due.Equal(want) {
			t.Errorf("grace %d, reset %v: due %v", c.grace, c.reset, due.In(shanghai))
		}
		if due, _ := s.Plan(ts, time.Time{}, time.Time{}, c.now); !due.Equal(want) {
			t.Errorf("grace %d, reset %v: due %v after the reset", c.grace, c.reset, due.In(shanghai))
		}
	}
}
