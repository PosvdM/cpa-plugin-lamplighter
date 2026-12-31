package engine

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/PosvdM/cpa-plugin-lamplighter/internal/config"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/failure"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/host"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/ignite"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

const (
	agyGemini     = "antigravity:4:antigravity:gemini-models"
	agyThirdParty = "antigravity:4:antigravity:claude-and-gpt-models"
)

// agyModels is CPA's model list, with an alias whose name tells no family.
var agyModels = []string{"gemini-3.8-flash-high", "claude-sonnet-4-6", "gemini-claude-opus-4-5", "gpt-oss-120b", "team/gemini-3.8-flash-high", "nightly"}

// agyModelTarget returns an engine whose Antigravity account 4 has both
// quota groups, each ignited with the settings p changes, and the target of
// the group key. The model list can be read when listed is set.
func agyModelTarget(t *testing.T, key string, listed bool, change func(p *config.Provider)) (*Engine, *fakeHost, target) {
	t.Helper()
	old := confirmDelays
	confirmDelays = []time.Duration{time.Millisecond}
	t.Cleanup(func() { confirmDelays = old })
	c := &clock{t: slotDay(12, 0, 0, 0)}
	h := standardHost(c)
	base := h.http
	reset := c.t.Add(-time.Minute)
	h.http = func(req pluginapi.HTTPRequest) pluginapi.HTTPResponse {
		if strings.Contains(req.URL, "retrieveUserQuotaSummary") {
			window := `"buckets":[{"window":"5h","remainingFraction":1,"resetTime":"` + reset.UTC().Format(time.RFC3339) + `"}]`
			return pluginapi.HTTPResponse{StatusCode: 200, Body: []byte(`{"groups":[{"displayName":"Gemini Models",` + window + `},{"displayName":"Claude and GPT Models",` + window + `}]}`)}
		}
		return base(req)
	}
	h.execute = func(pluginapi.HostModelExecutionRequest) (pluginapi.HostModelExecutionResponse, error) {
		reset = c.t.Add(4 * time.Hour)
		return pluginapi.HostModelExecutionResponse{StatusCode: 200}, nil
	}
	h.models = func(w http.ResponseWriter) {
		if !listed {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		writeModels(w, agyModels...)
	}
	e, _ := newTestEngine(t, h, c)
	cfg := e.config()
	p := cfg.Provider("antigravity")
	p.Ignite, p.Groups = true, []string{"Gemini", "Claude / GPT"}
	change(&p)
	cfg.Providers["antigravity"] = p
	e.Configure(cfg, nil)
	e.poll(context.Background(), cfg, c.t, "", false)
	for _, candidate := range e.collectTargets(cfg) {
		if candidate.group.Key == key {
			return e, h, candidate
		}
	}
	t.Fatalf("missing the target %s", key)
	return nil, nil, target{}
}

// A configured model is sent only for the quota group its family counts
// against, whether or not the model list can be read. An alias that tells
// no family is sent as configured.
func TestModelOverrideStaysInItsQuotaGroup(t *testing.T) {
	perGroup := func(group, model string) func(*config.Provider) {
		return func(p *config.Provider) { p.Models = map[string]string{group: model} }
	}
	for _, tc := range []struct {
		name, key string
		change    func(*config.Provider)
		// sent is the model of the request, empty when none may go out.
		sent string
	}{
		{"Claude model for Gemini", agyGemini, perGroup("Gemini", "claude-sonnet-4-6"), ""},
		{"Claude model with a Gemini prefix for Gemini", agyGemini, perGroup("Gemini", "gemini-claude-opus-4-5"), ""},
		{"GPT-OSS for Gemini", agyGemini, perGroup("Gemini", "gpt-oss-120b"), ""},
		{"Gemini model for Claude and GPT", agyThirdParty, perGroup("Claude / GPT", "gemini-3.8-flash-high"), ""},
		{"Gemini model for the whole provider", agyThirdParty, func(p *config.Provider) { p.Model = "gemini-3.8-flash-high" }, ""},
		{"Gemini model for Gemini", agyGemini, perGroup("Gemini", "gemini-3.8-flash-high"), "gemini-3.8-flash-high"},
		{"Gemini model with a credential prefix", agyGemini, perGroup("Gemini", "team/gemini-3.8-flash-high"), "team/gemini-3.8-flash-high"},
		{"alias for Gemini", agyGemini, perGroup("Gemini", "nightly"), "nightly"},
		{"Claude model for Claude and GPT", agyThirdParty, perGroup("Claude / GPT", "claude-sonnet-4-6"), "claude-sonnet-4-6"},
		{"Claude model with a Gemini prefix", agyThirdParty, perGroup("Claude / GPT", "gemini-claude-opus-4-5"), "gemini-claude-opus-4-5"},
		{"GPT-OSS for Claude and GPT", agyThirdParty, perGroup("Claude / GPT", "gpt-oss-120b"), "gpt-oss-120b"},
	} {
		for _, listed := range []bool{true, false} {
			for _, manual := range []bool{true, false} {
				t.Run(fmt.Sprintf("%s/listed=%v/manual=%v", tc.name, listed, manual), func(t *testing.T) {
					e, h, chosen := agyModelTarget(t, tc.key, listed, tc.change)
					err := e.igniteTarget(context.Background(), e.config(), chosen, manual)
					if tc.sent == "" {
						if len(h.executed) != 0 || !errors.Is(err, ignite.ErrNoModel) {
							t.Fatalf("executed %+v, error %v", h.executed, err)
						}
						return
					}
					if err != nil || len(h.executed) != 1 || h.executed[0].Model != tc.sent {
						t.Fatalf("executed %+v, error %v", h.executed, err)
					}
				})
			}
		}
	}
}

// Without a model list, the last working model is used only when it counts
// against the target's quota group: state.json can hold one that a
// configured model of another group left there.
func TestModelLastWorkingStaysInItsQuotaGroup(t *testing.T) {
	for _, tc := range []struct {
		key, last string
		sent      bool
	}{
		{agyGemini, "gemini-3.8-flash-high", true},
		{agyGemini, "claude-sonnet-4-6", false},
		{agyThirdParty, "claude-sonnet-4-6", true},
		{agyThirdParty, "gemini-3.8-flash-high", false},
	} {
		t.Run(tc.key+"/"+tc.last, func(t *testing.T) {
			e, h, chosen := agyModelTarget(t, tc.key, false, func(*config.Provider) {})
			e.state.Target(tc.key).LastModel = tc.last
			err := e.igniteTarget(context.Background(), e.config(), chosen, false)
			if !tc.sent {
				if len(h.executed) != 0 || !errors.Is(err, errModelList) {
					t.Fatalf("executed %+v, error %v", h.executed, err)
				}
				return
			}
			if err != nil || len(h.executed) != 1 || h.executed[0].Model != tc.last {
				t.Fatalf("executed %+v, error %v", h.executed, err)
			}
		})
	}
}

// A model list CPA refuses with a hard status pauses the target
// until the next slot, which tries it again, and is no credential problem
// or rate limit of the account.
func TestModelListRefusalWaitsForTheNextSlot(t *testing.T) {
	key := "claude:3:claude:main"
	for _, status := range []int{401, 403, 429} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			c := &clock{t: time.Date(2026, 10, 4, 12, 0, 0, 0, shanghai)}
			h := claudeIgnitionHost(c, nil)
			reads, down := 0, true
			h.models = func(w http.ResponseWriter) {
				reads++
				if down {
					http.Error(w, "refused", status)
					return
				}
				writeModels(w, "claude-haiku-4-5-20251001")
			}
			e, _ := newTestEngine(t, h, c)
			ctx := context.Background()
			cfg := e.config()
			cfg.Providers["codex"] = config.Provider{Monitor: false}
			e.Configure(cfg, nil)
			e.poll(ctx, cfg, c.t, "", false)
			e.performDue(ctx, cfg)
			ts := e.state.Target(key)
			next := time.Date(2026, 10, 4, 17, 0, 0, 0, shanghai)
			if reads != 1 || ts.ConsecutiveFailures != 1 || !epochTime(ts.CircuitOpenUntilEpoch).Equal(next) {
				t.Fatalf("list read %d times, target state %+v", reads, ts)
			}
			if problem := e.state.Credentials["3"]; e.credentialBlocked("3") || problem != nil {
				t.Fatalf("taken as a problem of the account: %+v", problem)
			}
			for _, ev := range e.Status().Events {
				if ev.Kind == "credential_invalid" || ev.Params["reason"] != "" {
					t.Fatalf("event %+v", ev)
				}
			}
			// The rest of the slot sends nothing.
			c.add(5 * time.Minute)
			e.performDue(ctx, cfg)
			if reads != 1 || len(h.executed) != 0 {
				t.Fatalf("retried within the slot: list read %d times, executed %+v", reads, h.executed)
			}
			down = false
			c.t = next
			e.performDue(ctx, cfg)
			if len(h.executed) != 1 || ts.ConsecutiveFailures != 0 {
				t.Fatalf("the next slot: executed %+v, target state %+v", h.executed, ts)
			}
		})
	}
}

// A model disabled in the account is left out for the next candidate and
// does not count as a suspended account; a suspension does, and asks for
// no other model.
func TestModelDisabledInAccountIsNoSuspension(t *testing.T) {
	key := "claude:3:claude:main"
	for _, tc := range []struct {
		name, body string
		suspended  bool
	}{
		{"model", `{"error":{"code":403,"message":"Model claude-haiku-4-5 is disabled in this account.","status":"PERMISSION_DENIED"}}`, false},
		{"TOS code", `{"error":{"code":403,"message":"This service has been disabled in this account.","details":[{"reason":"TOS_VIOLATION"}]}}`, true},
		{"TOS message", `{"error":{"code":403,"message":"This service has been disabled in this account for violation of Terms of Service."}}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &clock{t: time.Date(2026, 10, 4, 12, 0, 0, 0, shanghai)}
			h := claudeIgnitionHost(c, &host.Error{Code: "host_call_failed", Message: tc.body, Status: 403})
			e, _ := newTestEngine(t, h, c)
			cfg := e.config()
			cfg.Providers["codex"] = config.Provider{Monitor: false}
			e.Configure(cfg, nil)
			e.poll(context.Background(), cfg, c.t, "", false)
			e.performDue(context.Background(), cfg)
			ts := e.state.Target(key)
			if tc.suspended {
				if len(h.executed) != 1 || !e.credentialBlocked("3") {
					t.Fatalf("executed %+v, state %+v", h.executed, ts)
				}
				return
			}
			if len(h.executed) != 2 || e.credentialBlocked("3") || ts.ConsecutiveFailures != 0 || ts.LastModel != "claude-3-5-haiku-20241022" {
				t.Fatalf("executed %+v, state %+v", h.executed, ts)
			}
		})
	}
}

// A model disabled in the account is sorted alike when CPA reports
// it in the stream: only the fixed wording is kept, and another status or
// code decides before it.
func TestModelDisabledInStream(t *testing.T) {
	const said = `"message":"SECRET Model x is disabled in this account."`
	for _, tc := range []struct {
		name, detail string
		status       int
		rejected     bool
	}{
		{"status 403", `{"code":403,` + said + `}`, 403, true},
		{"status 400", `{"code":400,` + said + `}`, 400, true},
		{"no status", `{` + said + `}`, 403, true},
		{"generic code", `{"type":"api_error",` + said + `}`, 403, true},
		{"permission code", `{"type":"permission_error",` + said + `}`, 403, true},
		{"rate limit code", `{"type":"rate_limit_error",` + said + `}`, 429, false},
		{"authentication code", `{"type":"authentication_error",` + said + `}`, 401, false},
		{"status 503", `{"code":503,` + said + `}`, 503, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := streamErrorText(`{"error":` + tc.detail + `}`)
			if host.StatusOf(err) != tc.status || ignite.ModelRejected(err) != tc.rejected ||
				failure.Diagnose(err).Reason == failure.ReasonSuspended || strings.Contains(err.Error(), "SECRET") {
				t.Fatalf("error %v, rejected %v, diagnosis %+v", err, ignite.ModelRejected(err), failure.Diagnose(err))
			}
			if kept := strings.Contains(err.Error(), "disabled in this account"); kept != tc.rejected {
				t.Fatalf("error %v", err)
			}
		})
	}
	// Evidence of a suspension decides first.
	for _, detail := range []string{
		`{"code":403,` + said + `,"details":[{"reason":"TOS_VIOLATION"}]}`,
		`{"code":403,"message":"SECRET This service has been disabled in this account for violation of Terms of Service."}`,
	} {
		err := streamErrorText(`{"error":` + detail + `}`)
		if failure.Diagnose(err).Reason != failure.ReasonSuspended || ignite.ModelRejected(err) || strings.Contains(err.Error(), "SECRET") {
			t.Fatalf("error %v, diagnosis %+v", err, failure.Diagnose(err))
		}
	}
}
