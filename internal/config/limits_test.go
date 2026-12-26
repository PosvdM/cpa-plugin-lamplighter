package config

import (
	"testing"
)

// A NaN or infinite UTC offset is no offset.
func TestTimezoneOffsetMustBeFinite(t *testing.T) {
	for _, v := range []string{".nan", ".inf", "-.inf"} {
		cfg, err := Parse([]byte("timezone_offset_hours: " + v + "\n"))
		if err != nil {
			t.Fatal(err)
		}
		if cfg.TimezoneOffsetHours != nil {
			t.Errorf("%s: offset %v kept", v, *cfg.TimezoneOffsetHours)
		}
	}
}

// The hold after a success and the first retry wait at most a day.
func TestIgnitionWaitsHaveAnUpperLimit(t *testing.T) {
	cfg, err := Parse([]byte("ignition:\n  post_success_hold_seconds: 10000000000\n  failure_retry_seconds: 99999999\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Ignition.PostSuccessHoldSeconds != MaxIgnitionWaitSeconds || cfg.Ignition.FailureRetrySeconds != MaxIgnitionWaitSeconds {
		t.Fatalf("hold %d, retry %d", cfg.Ignition.PostSuccessHoldSeconds, cfg.Ignition.FailureRetrySeconds)
	}
	cfg, _ = Parse([]byte("ignition:\n  post_success_hold_seconds: 86400\n  failure_retry_seconds: 600\n"))
	if cfg.Ignition.PostSuccessHoldSeconds != 86400 || cfg.Ignition.FailureRetrySeconds != 600 {
		t.Fatalf("hold %d, retry %d", cfg.Ignition.PostSuccessHoldSeconds, cfg.Ignition.FailureRetrySeconds)
	}
}
