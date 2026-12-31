package ignite

import (
	"errors"
	"testing"
	"time"

	"github.com/PosvdM/cpa-plugin-lamplighter/internal/config"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/host"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/store"
)

var shanghai = time.FixedZone("UTC+8", 8*3600)

func schedule() Schedule {
	return Schedule{Cfg: config.Default().Ignition, Loc: shanghai}
}

func local(hour, minute int) time.Time {
	return time.Date(2026, 10, 4, hour, minute, 0, 0, shanghai)
}

func TestWaitsForDailyStart(t *testing.T) {
	due := schedule().Due(&store.TargetState{}, time.Time{}, local(5, 0))
	if !due.Equal(local(7, 0).Add(3 * time.Second)) {
		t.Fatalf("due %v", due.In(shanghai))
	}
}

func TestRollingResetIsDetectedFromTwoObservations(t *testing.T) {
	ts := &store.TargetState{}
	first := local(9, 0)
	if Observe(ts, first.Add(5*time.Hour), first, false) {
		t.Fatal("one observation cannot be rolling")
	}
	second := first.Add(5 * time.Minute)
	if !Observe(ts, second.Add(5*time.Hour), second, false) {
		t.Fatal("reset moving with time must be rolling")
	}
	if due := schedule().Due(ts, second.Add(5*time.Hour), second); !due.Equal(local(12, 0).Add(3 * time.Second)) {
		t.Fatalf("rolling window should be due at the next slot, got %v", due.In(shanghai))
	}
}

func TestFixedResetIsNotRolling(t *testing.T) {
	ts := &store.TargetState{}
	first := local(9, 0)
	reset := first.Add(5 * time.Hour)
	Observe(ts, reset, first, false)
	if Observe(ts, reset, first.Add(5*time.Minute), false) {
		t.Fatal("a fixed reset is a started window")
	}
}

func TestPassiveObservationIsNeverRolling(t *testing.T) {
	ts := &store.TargetState{}
	first := local(9, 0)
	Observe(ts, first.Add(5*time.Hour), first, false)
	second := first.Add(5 * time.Minute)
	if Observe(ts, second.Add(5*time.Hour), second, true) {
		t.Fatal("passive data comes from a real request, which starts the window")
	}
}

func TestHardFailureOpensCircuitImmediately(t *testing.T) {
	ts := &store.TargetState{}
	now := local(10, 0)
	err := &host.Error{Code: "host_call_failed", Message: "upstream rejected", Status: 429}
	outcome := schedule().RecordFailure(ts, now, err)
	if !outcome.CircuitOpened || !outcome.NotifyCircuit || !outcome.Until.Equal(local(12, 0)) {
		t.Fatalf("outcome %+v", outcome)
	}
	again := schedule().RecordFailure(ts, now.Add(time.Minute), err)
	if again.NotifyCircuit {
		t.Fatal("the pause must be notified only once")
	}
	// Failures in a row are notified once, also when a later slot fails
	// again; a success starts the count afresh.
	later := schedule().RecordFailure(ts, local(12, 0).Add(3*time.Second), err)
	if !later.CircuitOpened || later.NotifyCircuit || !later.Until.Equal(local(17, 0)) {
		t.Fatalf("the failure at the next slot: %+v", later)
	}
	RecordSuccess(ts, "m", local(17, 0).Add(3*time.Second))
	if o := schedule().RecordFailure(ts, local(22, 0).Add(3*time.Second), err); !o.NotifyCircuit {
		t.Fatalf("the first pause after a success: %+v", o)
	}
}

func TestTransientFailureBacksOffThenOpensCircuit(t *testing.T) {
	ts := &store.TargetState{}
	now := local(10, 0)
	err := errors.New("connection reset")
	if o := schedule().RecordFailure(ts, now, err); o.CircuitOpened || o.RetryIn != 5*time.Minute {
		t.Fatalf("first failure %+v", o)
	}
	if o := schedule().RecordFailure(ts, now, err); o.CircuitOpened || o.RetryIn != 15*time.Minute {
		t.Fatalf("second failure %+v", o)
	}
	if o := schedule().RecordFailure(ts, now, err); !o.CircuitOpened {
		t.Fatalf("third failure must pause, got %+v", o)
	}
}

func TestClassify(t *testing.T) {
	cases := []struct {
		err  error
		want Kind
	}{
		{&host.Error{Code: "host_call_failed", Message: "auth_not_found: no auth available", Status: 503}, Unsupported},
		{&host.Error{Code: "host_call_failed", Message: "unknown provider for model x", Status: 400}, Unsupported},
		{&host.Error{Code: "host_call_failed", Message: "All credentials for model x are cooling down", Status: 429}, Transient},
		{&host.Error{Code: "host_call_failed", Message: "upstream error", Status: 401}, Hard},
		{&host.Error{Code: "host_call_failed", Message: "upstream error", Status: 502}, Transient},
		// A server error is temporary whatever its body says.
		{&host.Error{Code: "gateway_http_error", Message: "upstream connect error: route not found", Status: 503}, Transient},
		{&host.Error{Code: "gateway_http_error", Message: "temporarily unsupported, try later", Status: 503}, Transient},
		{&host.Error{Code: "gateway_http_error", Message: `{"error":{"message":"backend status 404 from pool"}}`, Status: 502}, Transient},
		// Without a status the text decides.
		{errors.New("upstream returned HTTP 404"), Hard},
		{errors.New("model not found"), Hard},
		{ErrNotConfirmed, Hard},
		{errors.Join(ErrNoModel, errors.New("auth_not_found")), Hard},
	}
	for _, c := range cases {
		if got := Classify(c.err); got != c.want {
			t.Errorf("%v: got %v want %v", c.err, got, c.want)
		}
	}
}

func TestModelRejected(t *testing.T) {
	cases := []struct {
		err  error
		want bool
	}{
		{&host.Error{Code: "model_execution_failed", Message: `{"type":"error","error":{"type":"not_found_error","message":"model: claude-haiku-5-5"}}`, Status: 404}, true},
		{&host.Error{Code: "model_execution_failed", Message: "invalid_request_error", Status: 400}, true},
		{errors.New("upstream returned HTTP 404"), true},
		{&host.Error{Code: "model_execution_failed", Message: "model not found", Status: 401}, false},
		{&host.Error{Code: "model_execution_failed", Message: "upstream error", Status: 403}, false},
		{&host.Error{Code: "model_execution_failed", Message: "rate_limit_error", Status: 429}, false},
		{&host.Error{Code: "host_call_failed", Message: "auth_not_found: no auth available", Status: 503}, false},
		{&host.Error{Code: "host_call_failed", Message: "upstream error", Status: 502}, false},
		// A disabled account refuses every model; it is no model rejection.
		{&host.Error{Code: "host_call_failed", Message: `{"error":{"code":400,"message":"This service has been disabled in this account for violation of Terms of Service.","status":"FAILED_PRECONDITION"}}`, Status: 400}, false},
		{&host.Error{Code: "host_call_failed", Message: `{"error":{"code":403,"message":"This service has been disabled in this account.","details":[{"reason":"TOS_VIOLATION"}]}}`, Status: 403}, false},
		// A model disabled in the account is one, also with HTTP 403.
		{&host.Error{Code: "host_call_failed", Message: `{"error":{"code":403,"message":"Model x is disabled in this account.","status":"PERMISSION_DENIED"}}`, Status: 403}, true},
		{&host.Error{Code: "host_call_failed", Message: `{"error":{"message":"Your account has been deactivated.","type":"invalid_request_error","code":"account_deactivated"}}`, Status: 400}, false},
		{ErrNotConfirmed, false},
		{errors.Join(ErrNoModel, errors.New("not found")), false},
	}
	for _, c := range cases {
		if got := ModelRejected(c.err); got != c.want {
			t.Errorf("%v: got %v want %v", c.err, got, c.want)
		}
	}
}

// cooldownError is the error CPA returned at 22:00:01 on 2026-10-04, when the
// credential was still cooling down 16 seconds after the 5-hour reset.
func cooldownError() error {
	return &host.Error{Code: "host_call_failed", Status: 429, Message: `{"error":{"code":"model_cooldown","last_upstream_error":"rate_limit_error: This request would exceed your account's rate limit. Please try again later.","message":"All credentials for model claude-sonnet-4-6 are cooling down via provider claude","model":"claude-sonnet-4-6","provider":"claude","reset_seconds":17,"reset_time":"16s"}}`}
}

func TestCooldownRetriesWhenItEnds(t *testing.T) {
	ts := &store.TargetState{}
	now := local(22, 0)
	o := schedule().RecordFailure(ts, now, cooldownError())
	if o.CircuitOpened || !o.Cooldown || o.RetryIn != 20*time.Second {
		t.Fatalf("outcome %+v", o)
	}
	if ts.ConsecutiveFailures != 0 {
		t.Fatalf("a cooldown must not count as a failure, got %d", ts.ConsecutiveFailures)
	}
	if held := schedule().HeldUntil(ts, now); !held.Equal(now.Add(20 * time.Second)) {
		t.Fatalf("held until %v", held)
	}
}

func TestRepeatedCooldownCountsAsFailure(t *testing.T) {
	ts := &store.TargetState{}
	now := local(22, 0)
	schedule().RecordFailure(ts, now, cooldownError())
	o := schedule().RecordFailure(ts, now.Add(20*time.Second), cooldownError())
	if o.Cooldown || ts.ConsecutiveFailures != 1 || o.RetryIn != 5*time.Minute {
		t.Fatalf("second cooldown %+v, failures %d", o, ts.ConsecutiveFailures)
	}
}

func TestLongCooldownIsNotWaitedOut(t *testing.T) {
	if _, ok := CooldownWait(errors.New(`model_cooldown "reset_seconds":3600`)); ok {
		t.Fatal("an hour-long cooldown must use the normal retry")
	}
	if _, ok := CooldownWait(errors.New("connection reset")); ok {
		t.Fatal("other errors are not cooldowns")
	}
}

// No reading ends the failure state: a running Codex window that resets
// at 15:00 and the 429 at 12:00:03 that paused the target stay paused
// whatever the readings show: the same reset, a new window, the first
// placeholder after a reset (12:09:05 read at 12:08:35, then 17:09:35 at
// 12:09:35), or an old reading of 09:00 with the reset 10:00
// before 15:00 again. The pause ends at the next slot, 17:00, or with a
// success.
func TestReadingsNeverClearFailures(t *testing.T) {
	reset := local(15, 0)
	type reading struct{ reset, seen time.Time }
	for _, c := range []struct {
		name string
		read []reading
	}{
		{"same reset", []reading{{reset, local(12, 5)}}},
		{"new window", []reading{{reset, local(12, 5)}, {reset.Add(5 * time.Hour), local(12, 6)}}},
		{"no reset in between", []reading{{reset, local(12, 5)}, {time.Time{}, local(12, 6)}, {reset, local(12, 7)}}},
		{"first placeholder", []reading{{local(12, 9).Add(5 * time.Second), local(12, 8).Add(35 * time.Second)}, {local(17, 9).Add(35 * time.Second), local(12, 9).Add(35 * time.Second)}}},
		{"old reading", []reading{{reset, local(11, 0)}, {local(10, 0), local(9, 0)}, {reset, local(12, 6)}}},
	} {
		ts := &store.TargetState{}
		o := schedule().RecordFailure(ts, local(12, 0).Add(3*time.Second), errHard429())
		if !o.CircuitOpened || !o.Until.Equal(local(17, 0)) {
			t.Fatalf("429: %+v", o)
		}
		for _, r := range c.read {
			Observe(ts, r.reset, r.seen, false)
		}
		if ts.CircuitOpenUntilEpoch == 0 || ts.RetryAtEpoch == 0 || ts.ConsecutiveFailures != 1 || ts.CircuitNotifiedUntilEpoch == 0 {
			t.Errorf("%s: failure state cleared: %+v", c.name, ts)
		}
		if due := schedule().Due(ts, time.Time{}, local(12, 9)); !due.Equal(local(17, 0).Add(3 * time.Second)) {
			t.Errorf("%s: due %v", c.name, due.In(shanghai))
		}
	}
	// A transient retry is not ended early either.
	ts := &store.TargetState{}
	schedule().RecordFailure(ts, local(12, 0), errors.New("connection reset"))
	Observe(ts, reset.Add(5*time.Hour), local(12, 1), false)
	if ts.RetryAtEpoch == 0 || ts.ConsecutiveFailures != 1 {
		t.Fatalf("retry cleared: %+v", ts)
	}
}

// No failure holds the target past the next slot: a transient retry,
// however many failures came before, and a pause that a state.json from
// before the rule set until the next start_hour.
func TestFailureHoldsAtMostUntilTheNextSlot(t *testing.T) {
	s := schedule()
	s.Cfg.MaxTransientFailures = 10
	ts := &store.TargetState{}
	now := local(12, 0).Add(3 * time.Second)
	var o FailureOutcome
	for i := 0; i < 8; i++ {
		o = s.RecordFailure(ts, now, errors.New("connection reset"))
	}
	if o.CircuitOpened || !now.Add(o.RetryIn).Equal(local(17, 0)) || ts.ConsecutiveFailures != 8 {
		t.Fatalf("eighth failure %+v, %+v", o, ts)
	}
	if due := s.Due(ts, time.Time{}, now); !due.Equal(local(17, 0).Add(3 * time.Second)) {
		t.Fatalf("due %v", due.In(shanghai))
	}
	// Past max_transient_failures every failure opens the circuit until
	// the next slot.
	s.Cfg.MaxTransientFailures = 3
	if o := s.RecordFailure(ts, local(17, 0).Add(3*time.Second), errors.New("connection reset")); !o.CircuitOpened || !o.Until.Equal(local(22, 0)) {
		t.Fatalf("failure past the limit %+v", o)
	}
	// A pause until the next start_hour, as state.json kept it before.
	old := &store.TargetState{
		LastFailureEpoch:      epoch(now),
		RetryAtEpoch:          epoch(local(7, 0).AddDate(0, 0, 1)),
		CircuitOpenUntilEpoch: epoch(local(7, 0).AddDate(0, 0, 1)),
	}
	if end := s.CircuitEnd(old); !end.Equal(local(17, 0)) {
		t.Fatalf("old pause ends %v", end.In(shanghai))
	}
	if due := s.Due(old, time.Time{}, local(12, 5)); !due.Equal(local(17, 0).Add(3 * time.Second)) {
		t.Fatalf("old pause: due %v", due.In(shanghai))
	}
}

func errHard429() error {
	return &host.Error{Code: "host_call_failed", Message: "upstream rejected", Status: 429}
}

// A post-success hold and a later retry or circuit at once hold the target
// until the later of the two.
func TestHeldUntilTakesTheLaterHold(t *testing.T) {
	s := schedule()
	ts := &store.TargetState{}
	RecordSuccess(ts, "m", local(11, 59).Add(10*time.Second))
	if o := s.RecordFailure(ts, local(12, 0).Add(15*time.Second), errHard429()); !o.CircuitOpened {
		t.Fatalf("429: %+v", o)
	}
	s.Cfg.PostSuccessHoldSeconds = 300
	now := local(12, 1)
	if held := s.HeldUntil(ts, now); !held.Equal(local(17, 0)) {
		t.Fatalf("held until %v", held.In(shanghai))
	}
	if due := s.Due(ts, time.Time{}, now); !due.Equal(local(17, 0).Add(3 * time.Second)) {
		t.Fatalf("due %v", due.In(shanghai))
	}
	// The hold alone still counts when it ends later.
	ts = &store.TargetState{}
	RecordSuccess(ts, "m", local(12, 0))
	ts.RetryAtEpoch, ts.LastFailureEpoch = epoch(local(12, 2)), epoch(local(12, 0))
	if held := s.HeldUntil(ts, now); !held.Equal(local(12, 5)) {
		t.Fatalf("hold %v", held.In(shanghai))
	}
}
