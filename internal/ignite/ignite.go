// Package ignite decides when to start the next 5-hour quota window and keeps
// the failure protection state.
//
// A 5-hour window starts with the first request after a reset. Lamplighter
// sends a minimal request at fixed slots of the day, every 5 hours from
// start_hour, to every target, whether its window runs then or not: a
// request into a running window leaves its reset as it is, and one after
// the reset starts a new window, so that the windows of all accounts start
// at the same times of day. A target whose window is used up is the
// exception: it skips the slots before its reset, whose requests would be
// rejected.
package ignite

import (
	"errors"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/PosvdM/cpa-plugin-lamplighter/internal/config"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/failure"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/host"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/redact"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/store"
)

// Some providers report an unstarted 5-hour window as a rolling placeholder:
// the reset time stays about 5 hours ahead and moves forward with every
// observation. A started window has a fixed reset time. Two observations tell
// them apart. The schedule does not use it (Due); the confirmation of an
// ignition and the display do.
const (
	rollingWindow            = 5 * time.Hour
	rollingOffsetTolerance   = 120 * time.Second
	rollingMinObservation    = 2 * time.Second
	rollingDriftTolerance    = 3 * time.Second
	rollingMaxDriftTolerance = 10 * time.Second
)

// Schedule computes due times from the ignition settings.
type Schedule struct {
	Cfg config.Ignition
	Loc *time.Location
}

// The ignition slots of a day are SlotInterval apart from start_hour, the
// last one not after end_hour. A target is ignited within SlotTolerance of
// a slot or waits for the next one: the tolerance covers a reset that
// falls a little after the slot, such as the grace seconds an earlier
// ignition added, and a retry after a failure.
const (
	SlotInterval  = 5 * time.Hour
	SlotTolerance = 10 * time.Minute
)

// SendMargin is the last part of a slot's tolerance that the schedule
// leaves to the model list and the request itself: a request is planned
// SendMargin before the end of the tolerance at the latest (sendBy), so a
// timer that wakes a little late or a slow model list still gets it out
// within the tolerance.
const SendMargin = time.Minute

// windowLength is the length of the 5-hour window a successful ignition
// started.
const windowLength = 5 * time.Hour

// endHour is end_hour counted from the start of the day of start_hour:
// end_hour, or end_hour plus 24 when it is not after start_hour, so that
// the hours run on into the next day. The hours, not the times they fall
// at, decide: on a day when a daylight saving change skips end_hour, the
// hours still end on that day.
func (s Schedule) endHour() int {
	if s.Cfg.EndHour <= s.Cfg.StartHour {
		return s.Cfg.EndHour + 24
	}
	return s.Cfg.EndHour
}

// slot is one ignition slot: at is its time, close the end of its
// tolerance and sendBy the latest time a request is planned at
// (SendMargin before close).
type slot struct {
	at, close, sendBy time.Time
}

// SlotHours returns the hours of the slots of a day, counted from the
// start of the day of start_hour: start_hour and every SlotInterval after
// it, not after end_hour (endHour, plus 24 when the hours run into the
// next day) and before the next day's start_hour, which starts the next
// day's slots. An hour of 24 or more is on the next day. The settings
// page lists the same hours (ignitionSlots in internal/web/page.js).
func (s Schedule) SlotHours() []int {
	var out []int
	step := int(SlotInterval / time.Hour)
	for hour := s.Cfg.StartHour; hour <= s.endHour() && hour < s.Cfg.StartHour+24; hour += step {
		out = append(out, hour)
	}
	return out
}

// daySlots returns the slots of the ignition hours that start on the
// local date of day, in order: the local wall-clock hours of SlotHours, so
// a daylight saving change keeps the slots at the same local times. An
// hour the change skips on that date has no slot, also when the change
// skips only half an hour of it (Australia/Lord_Howe goes from 02:00 to
// 02:30): time.Date moves the skipped time later, so a slot is one whose
// time reads its hour and minute 0 on the clock. An hour the change
// repeats has one slot, at the time time.Date gives it.
func (s Schedule) daySlots(day time.Time) []slot {
	var out []slot
	for _, hour := range s.SlotHours() {
		at := time.Date(day.Year(), day.Month(), day.Day(), hour, 0, 0, 0, s.Loc)
		if at.Hour() != hour%24 || at.Minute() != 0 || at.Second() != 0 {
			continue
		}
		if len(out) > 0 && !at.After(out[len(out)-1].at) {
			continue
		}
		out = append(out, slot{at: at, close: at.Add(SlotTolerance), sendBy: at.Add(SlotTolerance - SendMargin)})
	}
	return out
}

// Slots returns the ignition slots of the window that starts on the local
// date of day, in UTC.
func (s Schedule) Slots(day time.Time) []time.Time {
	var out []time.Time
	for _, sl := range s.daySlots(day.In(s.Loc)) {
		out = append(out, sl.at.UTC())
	}
	return out
}

// Due returns when the target ts should be ignited next, with quota left in
// its 5-hour window (Plan takes a used-up one): within the first
// slot whose tolerance has not ended at now and that has no success of the
// target yet (LastSuccessEpoch at or after the slot), however its window
// stands. A slot that passed without an ignition, as while Lamplighter was
// stopped or the account was not loaded, is not made up for. The
// zero time means unknown: no slot found, which the search (up to three
// days after the end of a hold) rules out for any valid setting.
//
// Within the slot the request waits for the latest of the slot, 5 hours
// after the last success and reset, the reset of the 5-hour window when
// known (zero otherwise), the latter two only when they plus grace_seconds
// fall by sendBy (SendMargin before the end of the tolerance), plus
// grace_seconds: so the window an ignition at the previous slot started,
// which resets a few seconds after this slot, is ignited after its reset.
// A later one is left out, not clamped to the end: a reset that is wrong,
// old, a placeholder or far ahead never delays the request past the slot
// plus grace_seconds, nor skips the slot. A hold (HeldUntil: the
// post-success hold, a retry or an open circuit) that ends after sendBy
// skips the slot, and the slot stays closed to the target
// (ClosedSlotEpoch, which Plan and RecordFailure record) when the hold
// ends before its tolerance does.
//
// A time once planned within a slot (PlanSlotEpoch, PlanDueEpoch, which
// Plan records) is kept or moved later, never earlier: a reading that
// drops the reset the plan waited for, as the full window that replaces a
// passed reset or Codex's placeholder after it, does not pull the request
// before that reset plus grace_seconds.
func (s Schedule) Due(ts *store.TargetState, reset, now time.Time) time.Time {
	due, _ := s.due(ts, reset, s.HeldUntil(ts, now), now)
	return due
}

// Plan is Due that records the time planned within its slot in ts, when
// it is still to come, and reports whether ts changed. The engine's loop,
// which owns state.json, calls it.
//
// usedUp is the reset of a used-up 5-hour window, zero while quota is left:
// it holds the target until UsedUntil as a retry does (HeldUntil), so a
// slot whose sendBy it passes is skipped. A slot skipped so whose tolerance
// the reset falls in is closed from SlotTolerance before the reset: the
// reading after the reset shows the quota back before grace_seconds are
// over. A quota that comes back earlier leaves the slot open.
func (s Schedule) Plan(ts *store.TargetState, reset, usedUp, now time.Time) (time.Time, bool) {
	hold := s.HeldUntil(ts, now)
	closed := s.closeHeldSlot(ts, hold, hold, now)
	if used := s.UsedUntil(usedUp, now); used.After(hold) {
		hold = used
		if usedUp.Sub(now) <= SlotTolerance && s.closeHeldSlot(ts, used, usedUp, now) {
			closed = true
		}
	}
	due, at := s.due(ts, reset, hold, now)
	if due.IsZero() || !due.After(now) {
		return due, closed
	}
	slotEpoch, dueEpoch := float64(at.Unix()), epoch(due)
	if ts.PlanSlotEpoch == slotEpoch && math.Abs(ts.PlanDueEpoch-dueEpoch) < 1e-3 {
		return due, closed
	}
	ts.PlanSlotEpoch, ts.PlanDueEpoch = slotEpoch, dueEpoch
	return due, true
}

// ClearPlan drops the time planned within a slot and the slot closed to
// the target, as for a target no longer loaded. It reports whether ts
// changed.
func ClearPlan(ts *store.TargetState) bool {
	if ts.PlanSlotEpoch == 0 && ts.PlanDueEpoch == 0 && ts.ClosedSlotEpoch == 0 {
		return false
	}
	ts.PlanSlotEpoch, ts.PlanDueEpoch, ts.ClosedSlotEpoch = 0, 0, 0
	return true
}

// closeRetrySlot is closeHeldSlot for HeldUntil.
func (s Schedule) closeRetrySlot(ts *store.TargetState, now time.Time) bool {
	hold := s.HeldUntil(ts, now)
	return s.closeHeldSlot(ts, hold, hold, now)
}

// closeHeldSlot records in ClosedSlotEpoch the slot a hold (HeldUntil or
// UsedUntil, zero for none) skips, as it ends after sendBy, although it can
// be gone within the slot's tolerance, from gone on: the end of a retry, or
// the reset of a used-up window, whose next reading shows quota again.
// Once the hold is gone, nothing else would tell that the slot was given
// up, and a wake at, say, 12:09:31 after a retry planned for 12:09:30 would
// send within the 12:00 slot after all. It reports whether ts changed.
func (s Schedule) closeHeldSlot(ts *store.TargetState, hold, gone, now time.Time) bool {
	if hold.IsZero() {
		return false
	}
	last := epochTime(ts.LastSuccessEpoch)
	for _, sl := range s.slotsAround(now, hold) {
		if sl.close.Before(now) || !last.Before(sl.at) || !hold.After(sl.sendBy) || gone.After(sl.close) {
			continue
		}
		if value := float64(sl.at.Unix()); ts.ClosedSlotEpoch != value {
			ts.ClosedSlotEpoch = value
			return true
		}
		return false
	}
	return false
}

// CloseFailedSlot closes to the target the slot that a retry gave up in
// a state.json written before ClosedSlotEpoch was: a failure within the
// slot's tolerance whose retry (RetryEnd) ends after the slot's sendBy
// skipped the slot, and once that retry is over, as after a restart at
// 12:09:31 for a failure at 12:04:30 retried at 12:09:30, nothing else
// tells. The engine calls it once per target when it loads state.json.
// Only the slot in whose tolerance now falls is closed, when the target
// has no success since it began and ts has closed no slot: a state.json
// that records ClosedSlotEpoch closed this slot already (RecordFailure).
// It reports whether ts changed.
func (s Schedule) CloseFailedSlot(ts *store.TargetState, now time.Time) bool {
	if ts.ClosedSlotEpoch != 0 || ts.LastFailureEpoch <= 0 || ts.RetryAtEpoch <= 0 {
		return false
	}
	failed, retry := epochTime(ts.LastFailureEpoch), s.RetryEnd(ts)
	last := epochTime(ts.LastSuccessEpoch)
	for _, sl := range s.slotsAround(now, now) {
		if now.Before(sl.at) || now.After(sl.close) || failed.Before(sl.at) || failed.After(sl.close) {
			continue
		}
		if !last.Before(sl.at) || !retry.After(sl.sendBy) {
			return false
		}
		ts.ClosedSlotEpoch = float64(sl.at.Unix())
		return true
	}
	return false
}

// slotsAround returns the slots from the day before from to the third day
// after until, in order, each once: a slot at end_hour equal to
// start_hour ends one day's hours and starts the next.
func (s Schedule) slotsAround(from, until time.Time) []slot {
	local := from.In(s.Loc)
	days := 3
	if until.After(from) {
		days += int(until.Sub(from) / (24 * time.Hour))
	}
	var out []slot
	var prev time.Time
	for offset := -1; offset <= days; offset++ {
		day := time.Date(local.Year(), local.Month(), local.Day()+offset, 12, 0, 0, 0, s.Loc)
		for _, sl := range s.daySlots(day) {
			if !sl.at.After(prev) {
				continue
			}
			prev = sl.at
			out = append(out, sl)
		}
	}
	return out
}

// nextSlot returns the first slot after t, or the zero time when none is
// found (never for a valid setting).
func (s Schedule) nextSlot(t time.Time) time.Time {
	for _, sl := range s.slotsAround(t, t) {
		if sl.at.After(t) {
			return sl.at.UTC()
		}
	}
	return time.Time{}
}

// due is Due with the slot it falls in, for a target held until hold, zero
// for none.
func (s Schedule) due(ts *store.TargetState, reset, hold, now time.Time) (time.Time, time.Time) {
	last := epochTime(ts.LastSuccessEpoch)
	grace := time.Duration(s.Cfg.GraceSeconds) * time.Second
	var lastEnd time.Time
	if !last.IsZero() {
		lastEnd = last.Add(windowLength)
	}
	// The hours that started yesterday can still run at now; three days
	// after the end of the hold always hold a slot that fits, as every day
	// has one at start_hour but for a daylight saving change that skips it.
	for _, sl := range s.slotsAround(now, hold) {
		if sl.close.Before(now) || !last.Before(sl.at) || ts.ClosedSlotEpoch == float64(sl.at.Unix()) {
			continue
		}
		due := sl.at
		for _, t := range []time.Time{lastEnd, reset} {
			if !t.IsZero() && t.After(due) && !t.Add(grace).After(sl.sendBy) {
				due = t
			}
		}
		due = due.Add(grace)
		if due.After(sl.sendBy) {
			due = sl.sendBy
		}
		if ts.PlanSlotEpoch == float64(sl.at.Unix()) {
			if plan := epochTime(ts.PlanDueEpoch); plan.After(due) && !plan.After(sl.sendBy) {
				due = plan
			}
		}
		if hold.After(due) {
			if hold.After(sl.sendBy) {
				continue
			}
			due = hold
		}
		if due.Before(now) {
			due = now
		}
		return due.UTC(), sl.at
	}
	return time.Time{}, time.Time{}
}

// NextDailyStart returns the next start_hour after now.
func (s Schedule) NextDailyStart(now time.Time) time.Time {
	localNow := now.In(s.Loc)
	start := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), s.Cfg.StartHour, 0, 0, 0, s.Loc)
	if !localNow.Before(start) {
		start = start.AddDate(0, 0, 1)
	}
	return start.UTC()
}

func epochTime(epoch float64) time.Time {
	if epoch <= 0 {
		return time.Time{}
	}
	sec, frac := math.Modf(epoch)
	return time.Unix(int64(sec), int64(frac*1e9)).UTC()
}

func epoch(t time.Time) float64 {
	return float64(t.UnixNano()) / 1e9
}

// InSlot reports whether now lies within the tolerance of a slot: from the
// slot to SlotTolerance after it, both included. An automatic ignition
// sends a request only then, checked right before each request goes out
// (the engine's mayIgnite), after the model list and a refused candidate too.
func (s Schedule) InSlot(now time.Time) bool {
	local := now.In(s.Loc)
	// A slot of the hours that started yesterday can fall today.
	for offset := -1; offset <= 0; offset++ {
		day := time.Date(local.Year(), local.Month(), local.Day()+offset, 12, 0, 0, 0, s.Loc)
		for _, sl := range s.daySlots(day) {
			if !now.Before(sl.at) && !now.After(sl.close) {
				return true
			}
		}
	}
	return false
}

// HeldUntil returns the later end of the post-success hold and of the
// retry delay (RetryEnd) that is still ahead of now, or the zero time when
// the target is not held.
func (s Schedule) HeldUntil(ts *store.TargetState, now time.Time) time.Time {
	var held time.Time
	if ts.LastSuccessEpoch > 0 {
		hold := epochTime(ts.LastSuccessEpoch).Add(time.Duration(s.Cfg.PostSuccessHoldSeconds) * time.Second)
		if now.Before(hold) {
			held = hold
		}
	}
	if retry := s.RetryEnd(ts); retry.After(now) && retry.After(held) {
		held = retry
	}
	return held
}

// UsedUntil returns when a target whose used-up 5-hour window resets at
// usedUp can be ignited again, grace_seconds after the reset, or the zero
// time when that has passed or usedUp is zero.
func (s Schedule) UsedUntil(usedUp, now time.Time) time.Time {
	if usedUp.IsZero() {
		return time.Time{}
	}
	if until := usedUp.Add(time.Duration(s.Cfg.GraceSeconds) * time.Second); until.After(now) {
		return until
	}
	return time.Time{}
}

// RetryEnd returns when the retry delay or the open circuit of ts ends:
// RetryAtEpoch, but not after the first slot after the failure
// (LastFailureEpoch). No failure holds a target past the next slot, which
// tries it again; a state.json written before this rule can hold a pause
// until the next start_hour.
func (s Schedule) RetryEnd(ts *store.TargetState) time.Time {
	return s.capped(ts, epochTime(ts.RetryAtEpoch))
}

// CircuitEnd returns when the open circuit of ts ends, capped as RetryEnd
// is, or the zero time when it was never opened.
func (s Schedule) CircuitEnd(ts *store.TargetState) time.Time {
	return s.capped(ts, epochTime(ts.CircuitOpenUntilEpoch))
}

func (s Schedule) capped(ts *store.TargetState, end time.Time) time.Time {
	if end.IsZero() || ts.LastFailureEpoch <= 0 {
		return end
	}
	if next := s.nextSlot(epochTime(ts.LastFailureEpoch)); !next.IsZero() && end.After(next) {
		return next
	}
	return end
}

// Observe records one 5-hour reset observation and returns whether the
// window is a rolling placeholder. It changes no failure state: a retry
// or an open circuit ends when its time is up or with a success
// (RecordSuccess), whatever the readings show.
func Observe(ts *store.TargetState, reset, now time.Time, passive bool) bool {
	rolling := false
	var resetEpoch *float64
	if !reset.IsZero() {
		value := epoch(reset)
		resetEpoch = &value
		prev := ts.ResetObservation
		offset := reset.Sub(now)
		// Passive observations come from a real request, which always starts
		// the window, so they are never rolling.
		if !passive && prev != nil && prev.ResetEpoch != nil && absDuration(offset-rollingWindow) <= rollingOffsetTolerance {
			elapsed := time.Duration((epoch(now) - prev.SeenEpoch) * float64(time.Second))
			shift := time.Duration((value - *prev.ResetEpoch) * float64(time.Second))
			if elapsed >= rollingMinObservation {
				tolerance := time.Duration(float64(elapsed) * 0.02)
				if tolerance < rollingDriftTolerance {
					tolerance = rollingDriftTolerance
				}
				if tolerance > rollingMaxDriftTolerance {
					tolerance = rollingMaxDriftTolerance
				}
				rolling = absDuration(shift-elapsed) <= tolerance
			}
		}
	}
	ts.RollingReset = rolling
	ts.ResetObservation = &store.Observation{SeenEpoch: epoch(now), ResetEpoch: resetEpoch}
	return rolling
}

func absDuration(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

// ClearFailures resets the failure counter and closes the circuit, after
// a success.
func ClearFailures(ts *store.TargetState) {
	ts.ConsecutiveFailures = 0
	ts.RetryAtEpoch = 0
	ts.CircuitOpenUntilEpoch = 0
	ts.CircuitReason = ""
	ts.CircuitNotifiedUntilEpoch = 0
}

// RecordSuccess stores a confirmed ignition whose request was sent at sent,
// when the window it started began.
func RecordSuccess(ts *store.TargetState, model string, sent time.Time) {
	ts.LastSuccessEpoch = epoch(sent)
	ts.LastModel = model
	ts.LastError = ""
	ClearFailures(ts)
}

// FailureOutcome describes what RecordFailure decided.
type FailureOutcome struct {
	CircuitOpened bool
	// NotifyCircuit is true the first time the circuit opens for a given
	// pause, so that only one notification is sent.
	NotifyCircuit bool
	Until         time.Time
	RetryIn       time.Duration
	// Cooldown is true when the retry waits for a CPA cooldown and the
	// failure was not counted.
	Cooldown bool
	// NextSlot is true when the retry was cut to the next slot.
	NextSlot bool
}

// maxCooldownWait bounds the CPA cooldown that defers a retry. A longer
// cooldown means the quota is still exhausted, which the normal retry and
// failure protection handle.
const maxCooldownWait = 10 * time.Minute

var resetSecondsPattern = regexp.MustCompile(`"reset_seconds"\s*:\s*(\d+)`)

// CooldownWait returns how long CPA keeps the credential in its local
// cooldown, from the reset_seconds of a model_cooldown error. CPA cools a
// credential down after a 429 until the provider's reset plus a margin, so
// an ignition at reset plus grace can arrive a few seconds too early.
func CooldownWait(err error) (time.Duration, bool) {
	if err == nil {
		return 0, false
	}
	text := err.Error()
	if !strings.Contains(text, "model_cooldown") && !strings.Contains(text, "are cooling down") {
		return 0, false
	}
	match := resetSecondsPattern.FindStringSubmatch(text)
	if match == nil {
		return 0, false
	}
	seconds, convErr := strconv.Atoi(match[1])
	if convErr != nil || seconds <= 0 {
		return 0, false
	}
	wait := time.Duration(seconds) * time.Second
	return wait, wait <= maxCooldownWait
}

// RecordFailure updates the failure state. Hard errors and the last allowed
// transient error open the circuit until the next slot; an earlier
// transient error waits failure_retry_seconds, times the backoff
// multiplier for each earlier failure in a row. No failure holds the
// target past the next slot, which tries it once again; the state ends
// only when its time is up or with a success (RecordSuccess), never with a
// reading. The failures in a row are counted until a success, so after
// max_transient_failures every failure opens the circuit until the next
// slot.
//
// Only the first circuit of failures in a row is notified
// (NotifyCircuit, CircuitNotifiedUntilEpoch until a success).
//
// A short CPA cooldown is waited out instead: the retry runs when the
// cooldown ends plus the grace period, and the failure is not counted. Only
// the first of consecutive cooldowns gets this, so a cooldown that keeps
// renewing still reaches the failure protection.
//
// A retry that ends within the tolerance of a slot but after its sendBy
// closes the slot to the target (closeHeldSlot).
func (s Schedule) RecordFailure(ts *store.TargetState, now time.Time, err error) FailureOutcome {
	next := s.nextSlot(now)
	if next.IsZero() {
		next = s.NextDailyStart(now)
	}
	// retryAt is now plus delay, not after the next slot.
	capped := false
	retryAt := func(delay time.Duration) (time.Duration, float64) {
		if at := now.Add(delay); at.After(next) {
			delay, capped = next.Sub(now), true
		}
		return delay, epoch(now.Add(delay))
	}
	if wait, ok := CooldownWait(err); ok && !s.recentCooldown(ts, now) {
		delay := wait + time.Duration(s.Cfg.GraceSeconds)*time.Second
		ts.LastError = truncate(errorText(err), 500)
		ts.LastFailureEpoch = epoch(now)
		delay, ts.RetryAtEpoch = retryAt(delay)
		s.closeRetrySlot(ts, now)
		return FailureOutcome{RetryIn: delay, Cooldown: true, NextSlot: capped}
	}
	ts.ConsecutiveFailures++
	ts.LastError = truncate(errorText(err), 500)
	ts.LastFailureEpoch = epoch(now)
	if Classify(err) == Hard || ts.ConsecutiveFailures >= s.Cfg.MaxTransientFailures {
		untilEpoch := epoch(next)
		ts.CircuitOpenUntilEpoch = untilEpoch
		ts.RetryAtEpoch = untilEpoch
		ts.CircuitReason = truncate(errorText(err), 500)
		notify := ts.CircuitNotifiedUntilEpoch == 0
		if notify {
			ts.CircuitNotifiedUntilEpoch = untilEpoch
		}
		return FailureOutcome{CircuitOpened: true, NotifyCircuit: notify, Until: next}
	}
	delay := time.Duration(s.Cfg.FailureRetrySeconds) * time.Second
	for i := 1; i < ts.ConsecutiveFailures && delay < 24*time.Hour; i++ {
		delay *= time.Duration(s.Cfg.FailureBackoffMultiplier)
	}
	delay, ts.RetryAtEpoch = retryAt(delay)
	s.closeRetrySlot(ts, now)
	return FailureOutcome{RetryIn: delay, NextSlot: capped}
}

// RecordCredentialFailure records a failure caused by the credential: the
// provider rejected it or disabled the account. Retrying cannot help, so no
// retry time is set; the engine skips the target until the credential
// changes or a manual ignition succeeds. summary is the error in one
// sentence, shown as the pause reason.
func RecordCredentialFailure(ts *store.TargetState, now time.Time, err error, summary string) {
	ts.ConsecutiveFailures++
	ts.LastError = truncate(errorText(err), 500)
	ts.LastFailureEpoch = epoch(now)
	ts.RetryAtEpoch = 0
	ts.CircuitOpenUntilEpoch = 0
	ts.CircuitReason = truncate(redact.Text(summary), 500)
}

// recentCooldown reports whether the previous failure, shortly before now,
// was already a CPA cooldown.
func (s Schedule) recentCooldown(ts *store.TargetState, now time.Time) bool {
	if ts.LastFailureEpoch == 0 || now.Sub(epochTime(ts.LastFailureEpoch)) > 2*maxCooldownWait {
		return false
	}
	_, ok := CooldownWait(errors.New(ts.LastError))
	return ok
}

// errorText is the text of err as state.json keeps it, redacted
// (redact.Text). CPA's wording of a cooldown (CooldownWait) survives
// redaction.
func errorText(err error) string {
	if err == nil {
		return ""
	}
	return redact.Text(err.Error())
}

func truncate(text string, n int) string {
	runes := []rune(text)
	if len(runes) <= n {
		return text
	}
	return string(runes[:n])
}

// Kind classifies an ignition error.
type Kind int

const (
	// Transient errors are retried with backoff.
	Transient Kind = iota
	// Hard errors pause the target until the next slot.
	Hard
	// Unsupported means CPA rejected the model for the pinned credential
	// before contacting the provider; the caller tries the next model.
	Unsupported
)

// ErrNotConfirmed means the request returned but no fixed 5-hour reset was
// observed afterwards.
var ErrNotConfirmed = errors.New("点火请求已返回，但未确认到新的固定 5h reset")

// ErrNoModel means CPA rejected every candidate model for the credential.
var ErrNoModel = errors.New("候选点火模型都不能用于该凭证")

var hardStatuses = map[int]bool{400: true, 401: true, 403: true, 404: true, 409: true, 422: true, 429: true}

// Classify sorts an ignition error into Transient, Hard or Unsupported.
func Classify(err error) Kind {
	if err == nil {
		return Transient
	}
	if errors.Is(err, ErrNotConfirmed) || errors.Is(err, ErrNoModel) {
		return Hard
	}
	text := strings.ToLower(err.Error())
	// CPA's scheduler answers "auth_not_found" when the pinned credential
	// does not serve the model, and the handler answers "unknown provider for
	// model" when no credential does. Neither reaches the provider.
	if strings.Contains(text, "auth_not_found") || strings.Contains(text, "unknown provider for model") {
		return Unsupported
	}
	// A local cooldown in CPA is not a provider response; retry later.
	if strings.Contains(text, "are cooling down") || strings.Contains(text, "auth_unavailable") {
		return Transient
	}
	// A status decides alone: a server error is temporary whatever its body
	// says. The wording counts only for an error without a status.
	if status := host.StatusOf(err); status != 0 {
		if hardStatuses[status] {
			return Hard
		}
		return Transient
	}
	for _, marker := range []string{
		"http 400", "http 401", "http 403", "http 404", "http 409", "http 422", "http 429",
		"status 400", "status 401", "status 403", "status 404", "status 409", "status 422", "status 429",
		"not_found", "not found", "unsupported", "invalid model", "credential is unavailable",
	} {
		if strings.Contains(text, marker) {
			return Hard
		}
	}
	return Transient
}

// ModelRejected reports whether the provider refused the model itself, with
// HTTP 400 or 404, or with a 403 that says it is disabled in the account
// (failure.ModelDisabled). CPA lists a model for every credential of a
// provider, so a listed model can still be refused by one account.
// Authentication errors and rate limits concern the account and are not
// model rejections.
func ModelRejected(err error) bool {
	if Classify(err) != Hard || errors.Is(err, ErrNotConfirmed) || errors.Is(err, ErrNoModel) {
		return false
	}
	// A disabled account refuses every model, sometimes with HTTP 400.
	if failure.Diagnose(err).Reason == failure.ReasonSuspended {
		return false
	}
	if failure.ModelDisabled(err) {
		return true
	}
	if status := host.StatusOf(err); status != 0 {
		return status == 400 || status == 404
	}
	text := strings.ToLower(err.Error())
	for _, marker := range []string{"http 400", "http 404", "status 400", "status 404", "not_found", "not found", "invalid model"} {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}
