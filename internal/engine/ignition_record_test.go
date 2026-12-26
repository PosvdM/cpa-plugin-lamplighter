package engine

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/PosvdM/cpa-plugin-lamplighter/internal/config"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

// A success is recorded at the time its request was sent, when the window
// starts, not when the stream and its confirmation end: the next slot
// waits for that window's reset, not for a later time that moves on with
// every slot.
func TestSuccessIsRecordedWhenTheRequestWasSent(t *testing.T) {
	c := &clock{t: time.Date(2026, 10, 4, 12, 0, 0, 0, shanghai)}
	h := claudeIgnitionHost(c, nil)
	answer := h.execute
	h.execute = func(req pluginapi.HostModelExecutionRequest) (pluginapi.HostModelExecutionResponse, error) {
		resp, err := answer(req)
		// The stream and the confirmation take a while.
		c.add(37 * time.Second)
		return resp, err
	}
	e, _ := newTestEngine(t, h, c)
	ctx := context.Background()
	cfg := e.config()
	cfg.Providers["codex"] = config.Provider{Monitor: false}
	e.Configure(cfg, nil)
	e.poll(ctx, cfg, c.t, "", false)
	sent := c.t
	e.performDue(ctx, cfg)
	ts := e.state.Target("claude:3:claude:main")
	if len(h.executed) != 1 || ts.ConsecutiveFailures != 0 || !epochTime(ts.LastSuccessEpoch).Equal(sent) {
		t.Fatalf("executed %d, last success %v, want %v", len(h.executed), epochTime(ts.LastSuccessEpoch), sent)
	}
	e.refreshTargets(cfg)
	for _, target := range e.Status().Targets {
		if target.Key == "claude:3:claude:main" && !target.NextDue.Equal(sent.Add(5*time.Hour).UTC()) {
			t.Fatalf("next due %v, want %v", target.NextDue, sent.Add(5*time.Hour).UTC())
		}
	}
}

// A model list that fails, even with 401, is a problem between
// Lamplighter and CPA: the account is not marked as having a bad
// credential.
func TestModelListFailureIsNoCredentialProblem(t *testing.T) {
	c := &clock{t: time.Date(2026, 10, 4, 12, 0, 0, 0, shanghai)}
	h := claudeIgnitionHost(c, nil)
	h.models = func(w http.ResponseWriter) {
		http.Error(w, `{"error":{"type":"authentication_error","message":"invalid x-api-key"}}`, http.StatusUnauthorized)
	}
	e, _ := newTestEngine(t, h, c)
	ctx := context.Background()
	cfg := e.config()
	cfg.Providers["codex"] = config.Provider{Monitor: false}
	e.Configure(cfg, nil)
	e.poll(ctx, cfg, c.t, "", false)
	e.performDue(ctx, cfg)
	key := "claude:3:claude:main"
	if len(h.executed) != 0 {
		t.Fatalf("executed %+v", h.executed)
	}
	for _, ev := range e.Status().Events {
		if ev.Group == key && (ev.Params["reason"] == "auth" || ev.Kind == "credential_invalid") {
			t.Fatalf("model list failure taken as a credential problem: %+v", ev)
		}
	}
	if e.credentialBlocked("3") {
		t.Fatal("account blocked as a credential problem")
	}
	if ts := e.state.Target(key); ts.ConsecutiveFailures != 1 || ts.RetryAtEpoch == 0 {
		t.Fatalf("target state %+v", ts)
	}
}

// Stopping the plugin while an automatic ignition runs is no ignition
// failure: no retry, circuit or event, so a restart ignites as planned.
func TestStopDuringIgnitionIsNoFailure(t *testing.T) {
	c := &clock{t: time.Date(2026, 10, 4, 12, 0, 0, 0, shanghai)}
	h := claudeIgnitionHost(c, nil)
	e, _ := newTestEngine(t, h, c)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e.poll(ctx, e.config(), c.t, "", false)
	chosen := claudeTarget(t, e)
	h.execute = func(pluginapi.HostModelExecutionRequest) (pluginapi.HostModelExecutionResponse, error) {
		cancel()
		return pluginapi.HostModelExecutionResponse{StatusCode: 200}, nil
	}
	if err := e.igniteTarget(ctx, e.config(), chosen, false); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	ts := e.state.Target(chosen.group.Key)
	if ts.ConsecutiveFailures != 0 || ts.LastError != "" || ts.RetryAtEpoch != 0 || ts.CircuitOpenUntilEpoch != 0 {
		t.Fatalf("a stop was recorded as a failure: %+v", ts)
	}
	if n := len(eventsOf(e, "ignite_failed")) + len(eventsOf(e, "ignite_paused")); n != 0 {
		t.Fatalf("%d failure events", n)
	}
}
