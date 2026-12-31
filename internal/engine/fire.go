package engine

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/PosvdM/cpa-plugin-lamplighter/internal/config"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/failure"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/host"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/ignite"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/notify"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/providers"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/quota"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/store"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

// maxCandidates limits how many models one ignition tries.
const maxCandidates = 6

// usedUpReset returns the reset of the 5-hour window of g when it is used
// up, zero otherwise. Until then every request is rejected, so automatic
// ignition skips the slots before it (ignite.Schedule.Plan) and sends
// nothing (mayIgniteLocked). A used-up window whose reset is unknown, or
// further ahead than a 5-hour window can reset, holds nothing back: nothing
// tells when its quota returns.
func usedUpReset(g GroupView, now time.Time) time.Time {
	w, ok := g.fiveHour()
	if !ok || w.Remaining > notify.ExhaustedRemaining || w.Reset.After(now.Add(quota.FiveHours+ignite.SlotTolerance)) {
		return time.Time{}
	}
	return w.Reset
}

// TargetView is the ignition status of one quota group.
type TargetView struct {
	Key                 string    `json:"key"`
	Label               string    `json:"label"`
	Provider            string    `json:"provider"`
	AuthIndex           string    `json:"auth_index"`
	NextDue             time.Time `json:"next_due"`
	Reset               time.Time `json:"reset,omitempty"`
	Rolling             bool      `json:"rolling"`
	LastSuccess         time.Time `json:"last_success,omitempty"`
	LastAttempt         time.Time `json:"last_attempt,omitempty"`
	LastModel           string    `json:"last_model,omitempty"`
	LastError           string    `json:"last_error,omitempty"`
	ConsecutiveFailures int       `json:"consecutive_failures"`
	CircuitUntil        time.Time `json:"circuit_until,omitempty"`
	CircuitReason       string    `json:"circuit_reason,omitempty"`
	// BlockedWindow names a used-up window that holds ignition back, and
	// BlockedUntil is its reset, zero when unknown. NextDue is zero then,
	// but for the 5-hour window, named only when it makes the target skip a
	// slot: NextDue is the slot after its reset.
	BlockedWindow string    `json:"blocked_window,omitempty"`
	BlockedUntil  time.Time `json:"blocked_until,omitempty"`
}

type target struct {
	group GroupView
	cred  *Cred
	// reset is the reset of the 5-hour window as read, zero when unknown;
	// ignite.Schedule.Due uses it only when it falls within the tolerance
	// of a slot.
	reset time.Time
	// usedUp is usedUpReset of the group when the target was collected.
	usedUp time.Time
	source string
}

// groupIgnitable reports whether ignition is enabled for the group: its
// provider is monitored and ignited, and the group is selected. For a
// provider with group checkboxes (providers.Ignition.Groups), groups lists
// the checked ones: an empty list selects none, and a list that is absent
// or null selects the default groups. For other providers an empty list
// selects every group.
func groupIgnitable(cfg config.Config, provider, sourceLabel string) bool {
	spec := providers.Lookup(provider)
	if spec == nil || spec.Ignition == nil {
		return false
	}
	p := cfg.Provider(provider)
	if !p.Monitor || !p.Ignite {
		return false
	}
	groups := p.Groups
	if len(spec.Ignition.Groups) > 0 {
		if groups == nil {
			groups = spec.Ignition.DefaultGroups
		}
		if len(groups) == 0 {
			return false
		}
	} else if len(groups) == 0 {
		return true
	}
	label := strings.ToLower(strings.TrimSpace(sourceLabel))
	for _, allowed := range groups {
		if strings.ToLower(strings.TrimSpace(allowed)) == label {
			return true
		}
	}
	return false
}

// ignitionTarget reports whether group is an ignition target under cfg: it
// has a 5-hour window and groupIgnitable accepts it. ignition.enabled is
// checked by the callers: a manual ignition ignores it.
func ignitionTarget(cfg config.Config, group *GroupView) bool {
	if !groupIgnitable(cfg, group.Provider, group.SourceLabel) {
		return false
	}
	_, ok := group.fiveHour()
	return ok
}

// collectTargets returns the groups that are ignition targets
// (ignitionTarget), each with the reset of its 5-hour window as read.
func (e *Engine) collectTargets(cfg config.Config) []target {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.collectTargetsLocked(cfg)
}

func (e *Engine) collectTargetsLocked(cfg config.Config) []target {
	var out []target
	for _, group := range e.groups {
		if t, ok := e.targetLocked(cfg, group); ok {
			out = append(out, t)
		}
	}
	sortTargets(out)
	return out
}

// targetLocked returns group as an ignition target, a snapshot of it as
// it stands, or false when it is none. The caller holds mu.
func (e *Engine) targetLocked(cfg config.Config, group *GroupView) (target, bool) {
	cred := e.creds[group.AuthIndex]
	if cred == nil || !ignitionTarget(cfg, group) {
		return target{}, false
	}
	w, _ := group.fiveHour()
	snapshot := *group
	snapshot.Windows = append([]WindowView(nil), group.Windows...)
	return target{group: snapshot, cred: cred, reset: w.Reset, usedUp: usedUpReset(snapshot, e.now()), source: string(w.Source)}, true
}

// liveTarget returns the target of the group key as it stands now: an
// ignition round takes each target afresh right before igniting it, as
// the confirmation of an earlier one (waitWithUsage) may have applied a
// new reading of it meanwhile.
func (e *Engine) liveTarget(cfg config.Config, key string) (target, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	group := e.groups[key]
	if group == nil {
		return target{}, false
	}
	return e.targetLocked(cfg, group)
}

// dueAt returns when t should be ignited next (ignite.Schedule.Plan): at
// every slot, whether its window runs or not, but for the slots before the
// reset of a used-up window, and never earlier within a slot than once
// planned. Zero means unknown. It runs on the loop, which owns
// e.state, and marks state.json for saving when the plan changed.
func (e *Engine) dueAt(schedule ignite.Schedule, t target, ts *store.TargetState, now time.Time) time.Time {
	due, changed := schedule.Plan(ts, t.reset, t.usedUp, now)
	if changed {
		e.dirty = true
	}
	return due
}

func sortTargets(targets []target) {
	for i := 1; i < len(targets); i++ {
		for j := i; j > 0 && targets[j].group.Label < targets[j-1].group.Label; j-- {
			targets[j], targets[j-1] = targets[j-1], targets[j]
		}
	}
}

func (e *Engine) nextDue(cfg config.Config) time.Time {
	if e.state == nil {
		return time.Time{}
	}
	schedule := e.schedule(cfg)
	now := e.now()
	var next time.Time
	for _, t := range e.collectTargets(cfg) {
		if e.credentialBlocked(t.cred.AuthIndex) {
			continue
		}
		due := e.dueAt(schedule, t, e.state.Target(t.group.Key), now)
		if w, blocked := exhaustedWindow(t.group, now); blocked {
			// Wake at the reset; the next poll shows whether the quota is back.
			if w.Reset.IsZero() {
				continue
			}
			due = w.Reset
		}
		if due.IsZero() {
			continue
		}
		if next.IsZero() || due.Before(next) {
			next = due
		}
	}
	return next
}

// refreshTargets 在主循环中记录点火计划，只发布调度状态的副本。窗口随每次
// 读取更新，展示用的时间由 targetViewsLocked 按状态快照中的窗口计算。
func (e *Engine) refreshTargets(cfg config.Config) {
	if e.state == nil {
		return
	}
	schedule := e.schedule(cfg)
	now := e.now()
	targets := e.collectTargets(cfg)
	e.clearUnloadedPlans()
	states := make(map[string]store.TargetState, len(targets))
	for _, t := range targets {
		ts := e.state.Target(t.group.Key)
		if _, blocked := exhaustedWindow(t.group, now); !blocked && cfg.Ignition.Enabled && !e.credentialBlocked(t.cred.AuthIndex) {
			e.dueAt(schedule, t, ts, now)
		}
		states[t.group.Key] = *ts
	}
	e.mu.Lock()
	e.targets = states
	e.mu.Unlock()
}

// 调用方持有 mu。Plan 只修改局部副本，读取状态不改变实际点火计划。
func (e *Engine) targetViewsLocked(cfg config.Config, now time.Time) []TargetView {
	schedule := e.schedule(cfg)
	views := make([]TargetView, 0, len(e.targets))
	for _, t := range e.collectTargetsLocked(cfg) {
		state, ok := e.targets[t.group.Key]
		if !ok {
			continue
		}
		ts := &state
		view := TargetView{
			Key:                 t.group.Key,
			Label:               t.group.Label,
			Provider:            t.group.Provider,
			AuthIndex:           t.group.AuthIndex,
			Reset:               t.reset,
			Rolling:             ts.RollingReset,
			LastSuccess:         epochTime(ts.LastSuccessEpoch),
			LastAttempt:         epochTime(ts.LastAttemptEpoch),
			LastModel:           ts.LastModel,
			LastError:           ts.LastError,
			ConsecutiveFailures: ts.ConsecutiveFailures,
			CircuitReason:       ts.CircuitReason,
		}
		if until := schedule.CircuitEnd(ts); until.After(now) {
			view.CircuitUntil = until
		}
		if w, blocked := exhaustedWindow(t.group, now); blocked {
			view.BlockedWindow = quota.ShortLabel(w.Label)
			view.BlockedUntil = w.Reset
		} else if cfg.Ignition.Enabled && !e.credProblems[t.cred.AuthIndex].blocked {
			view.NextDue, _ = schedule.Plan(ts, t.reset, t.usedUp, now)
			// The slot skipped may be closed already (ClosedSlotEpoch),
			// which must not hide why.
			open := *ts
			open.ClosedSlotEpoch = 0
			if !schedule.UsedUntil(t.usedUp, now).IsZero() && view.NextDue.After(schedule.Due(&open, t.reset, now)) {
				view.BlockedWindow = "5h"
				view.BlockedUntil = t.usedUp
			}
		}
		views = append(views, view)
	}
	return views
}

func epochTime(epoch float64) time.Time {
	if epoch <= 0 {
		return time.Time{}
	}
	return time.Unix(0, int64(epoch*1e9)).UTC()
}

// clearUnloadedPlans drops the plans and closed slots (ignite.ClearPlan)
// of the targets in state.json whose account is not in CPA's credential
// list as last read (loadCreds): removed, disabled or of a provider not
// monitored. Should it come back, its targets start afresh. A target
// whose account is listed keeps them, with or without a reading, as when
// the first query after a restart fails; an empty list drops them all;
// nothing is dropped before the list has been read.
func (e *Engine) clearUnloadedPlans() {
	e.mu.Lock()
	if !e.credsListed {
		e.mu.Unlock()
		return
	}
	listed := make(map[string]bool, len(e.creds))
	for _, cred := range e.creds {
		listed[cred.Provider+":"+cred.AuthIndex] = true
	}
	e.mu.Unlock()
	for key, ts := range e.state.Scheduler {
		parts := strings.SplitN(key, ":", 3)
		if ts == nil || len(parts) == 3 && listed[parts[0]+":"+parts[1]] {
			continue
		}
		if ignite.ClearPlan(ts) {
			e.dirty = true
		}
	}
}

// performDue ignites every target whose due time has come. Each target is
// taken afresh right before it (liveTarget): the confirmation of an
// earlier target waits with waitWithUsage, which may apply a new reading
// of a later one, such as a used-up 7-day window or a new reset. state.json
// is saved after each ignition, so that a success within the slot survives
// a crash of the round.
func (e *Engine) performDue(ctx context.Context, cfg config.Config) bool {
	schedule := e.schedule(cfg)
	attempted := false
	for _, collected := range e.collectTargets(cfg) {
		if ctx.Err() != nil {
			break
		}
		t, ok := e.liveTarget(cfg, collected.group.Key)
		if !ok {
			continue
		}
		now := e.now()
		// A used-up window, such as the 7-day quota, rejects every request
		// until it resets; scheduled ignition skips the target until then.
		if _, blocked := exhaustedWindow(t.group, now); blocked {
			continue
		}
		// A rejected credential or a disabled account waits for a new
		// credential; see credentialBlocked.
		if e.credentialBlocked(t.cred.AuthIndex) {
			continue
		}
		// Not before the time planned: a request a little early could land
		// in the window that resets then.
		due := e.dueAt(schedule, t, e.state.Target(t.group.Key), now)
		if due.IsZero() || due.After(now) {
			continue
		}
		e.igniteTarget(ctx, cfg, t, false)
		e.saveState()
		attempted = true
	}
	return attempted
}

// errIgnitionWithdrawn ends an automatic ignition whose target stopped
// qualifying before its next request; see mayIgnite.
var errIgnitionWithdrawn = errors.New("点火条件已不满足，未发送的请求已放弃")

// errSlotClosed ends an automatic ignition whose next request would go out
// outside the tolerance of a slot (ignite.Schedule.InSlot), as after a
// slow model list or a refused candidate: the target waits for the next
// slot. It is errIgnitionWithdrawn, no failure.
var errSlotClosed = fmt.Errorf("%w：已过这个点火时刻的 10 分钟容差，等下一个点火时刻", errIgnitionWithdrawn)

// mayIgnite reports whether an automatic ignition of t may start. See
// mayIgniteLocked.
func (e *Engine) mayIgnite(t target) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.mayIgniteLocked(t)
}

// mayIgniteLocked reports whether an automatic ignition of t may send its
// next request under the current settings. The caller holds mu. The
// settings are read again for every request: a round runs for minutes with
// candidate models and confirmations, and the user can turn ignition off
// meanwhile. The target must still qualify: ignition.enabled, the
// tolerance of a slot (ignite.Schedule.InSlot: a request goes out from a
// slot to 10 minutes after it, not before the slot nor after the
// tolerance, however long the model list or a refused candidate took), a
// loaded account, ignitionTarget, which includes monitoring and ignition
// of its provider and the quota group, and no used-up window, the 5-hour
// one included (usedUpReset).
func (e *Engine) mayIgniteLocked(t target) bool {
	cfg := e.cfg
	if !cfg.Ignition.Enabled || !e.schedule(cfg).InSlot(e.now()) {
		return false
	}
	group := e.groups[t.group.Key]
	if group == nil || e.creds[t.cred.AuthIndex] == nil || !ignitionTarget(cfg, group) {
		return false
	}
	now := e.now()
	if _, exhausted := exhaustedWindow(*group, now); exhausted {
		return false
	}
	return e.schedule(cfg).UsedUntil(usedUpReset(*group, now), now).IsZero()
}

// configuredModel returns the model override for the target, if any.
func configuredModel(cfg config.Config, provider, groupLabel string) string {
	p := cfg.Provider(provider)
	for key, value := range p.Models {
		if strings.EqualFold(strings.TrimSpace(key), strings.TrimSpace(groupLabel)) && strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return p.Model
}

// igniteTarget sends the ignition request, confirms it and records the
// outcome. It returns the error shown for a manual ignition.
func (e *Engine) igniteTarget(ctx context.Context, cfg config.Config, t target, manual bool) error {
	ts := e.state.Target(t.group.Key)
	start := e.now()
	ts.LastAttemptEpoch = float64(start.UnixNano()) / 1e9
	e.dirty = true
	// The fingerprint of the credential the request goes out with; a
	// rejection waits for another one. When it cannot be read, a rejection
	// keeps it unknown: the file read after the request may already hold a
	// new login the request did not use. See noteFingerprint.
	fingerprint := ""
	if !manual {
		fingerprint = e.credentialFingerprint(t.cred)
	}
	base := e.ignitionBase(t.group.Key, start)

	model, resp, err := e.execute(ctx, cfg, t, manual)
	if err == nil {
		// Confirmation needs a reading taken after the request that
		// worked was sent; the model list and refused candidates before it
		// can take a while.
		if resp.sentAt.After(base.start) {
			base.start = resp.sentAt
		}
		err = e.confirm(ctx, cfg, t, base, resp.HostModelExecutionResponse, manual)
	}
	return e.finishIgnition(ctx, cfg, t, manual, model, fingerprint, resp.sentAt, err)
}

// finishIgnition records the outcome of the ignition of t: err is the
// error of its request or confirmation, nil for a confirmed window. sent
// is when the request that worked was sent, zero when unknown: a success
// counts from then, when the window started, not from the end of its
// stream and confirmation. It returns the error shown for a manual
// ignition.
func (e *Engine) finishIgnition(ctx context.Context, cfg config.Config, t target, manual bool, model, fingerprint string, sent time.Time, err error) error {
	ts := e.state.Target(t.group.Key)
	schedule := e.schedule(cfg)
	now := e.now()
	if errors.Is(err, errIgnitionWithdrawn) {
		// Not a failure: the target no longer qualifies for automatic
		// ignition, and the next round reads the settings again.
		e.logf("info", "%s：%v", t.group.Label, err)
		return err
	}
	if (e.stopping() || ctx.Err() != nil) && errors.Is(err, context.Canceled) {
		// The plugin stops: the model list, the request, its stream or its
		// confirmation was cut short by the stop and says nothing about the
		// account. An error the provider had already answered is not
		// context.Canceled and is handled below.
		e.logf("info", "%s：退出时取消点火，不计为失败", t.group.Label)
		return err
	}
	if err != nil {
		d := failure.Diagnose(err)
		if errors.Is(err, errModelList) {
			// CPA's answer to Lamplighter, which says nothing of the
			// account's credential or limits.
			d.Reason = ""
		}
		if manual {
			// Keep the automatic retry, circuit and credential state
			// unchanged. manual=1 without retry_seconds tells the page that
			// no retry follows.
			e.addEventDetail("warn", "ignite_failed", t.group.Key, t.group.Label,
				err.Error(), fmt.Sprintf("%s 手动点火失败：%v", t.group.Label, err),
				map[string]string{"manual": "1", "error": err.Error(), "summary": d.Summary})
			return err
		}
		if d.Reason == failure.ReasonAuth || d.Reason == failure.ReasonSuspended {
			// Retrying cannot help: ignition waits for a new credential or a
			// successful manual ignition.
			ignite.RecordCredentialFailure(ts, now, err, d.Summary)
			e.dirty = true
			wait := map[string]string{failure.ReasonAuth: "等待更新凭证", failure.ReasonSuspended: "账号已停用"}[d.Reason]
			e.addEventDetail("error", "ignite_paused", t.group.Key, t.group.Label,
				fmt.Sprintf("暂停，%s：%s", wait, d.Summary),
				fmt.Sprintf("%s 点火失败，暂停，%s：%v", t.group.Label, wait, err),
				map[string]string{"error": err.Error(), "summary": d.Summary, "reason": d.Reason})
			e.noteCredentialProblem(ctx, t.cred, t.group.Key, d, sourceIgnite, fingerprint)
			return err
		}
		outcome := schedule.RecordFailure(ts, now, err)
		e.dirty = true
		if outcome.CircuitOpened {
			until := outcome.Until.In(cfg.Location()).Format("01/02 15:04")
			params := map[string]string{"until": eventTime(outcome.Until), "error": err.Error(), "summary": d.Summary}
			if d.Reason != "" {
				params["reason"] = d.Reason
			}
			e.addEventDetail("error", "ignite_paused", t.group.Key, t.group.Label,
				fmt.Sprintf("暂停到 %s：%s", until, d.Summary),
				fmt.Sprintf("%s 点火失败，暂停到 %s：%v", t.group.Label, until, err), params)
			if d.Reason == failure.ReasonRateLimited && outcome.NotifyCircuit {
				e.credentialEvent(t.cred, t.group.Key, d, sourceIgnite, outcome.Until)
			}
			if outcome.NotifyCircuit && e.alerts != nil && e.alerts.Sender != nil {
				msg := notify.CircuitMessage(e.language(), t.group.Label, outcome.Until, d.Summary, cfg.Location())
				if d.Reason == failure.ReasonRateLimited {
					msg = rateLimitedNotice(e.language(), t.group.Label, d, outcome.Until, cfg.Location())
				}
				switch sendErr := e.alerts.Sender.Send(ctx, msg); {
				case errors.Is(sendErr, notify.ErrNotConfigured):
					// Notifications are off.
				case sendErr != nil:
					e.notifyFailed(t.group.Key, msg, sendErr)
				default:
					e.notified(t.group.Key, msg)
				}
			}
		} else {
			retry := retryText(outcome.RetryIn) + "后重试"
			if outcome.Cooldown {
				retry = "CPA 冷却结束，" + retry
			}
			params := map[string]string{"retry_seconds": strconv.Itoa(int(outcome.RetryIn.Round(time.Second).Seconds())), "error": err.Error(), "summary": d.Summary}
			if outcome.Cooldown {
				params["cooldown"] = "1"
			}
			// A retry runs within the tolerance of a slot like any automatic
			// ignition: one that would come after it, or that was cut to the
			// next slot, waits for the next slot, which the event names
			// instead (retry_at).
			switch next := e.dueAt(schedule, t, ts, now); {
			case next.IsZero():
				// No slot found for the retry (ignite.Schedule.Due).
				retry = "重试时间未知"
				params["retry_unknown"] = "1"
			case outcome.NextSlot || next.After(now.Add(outcome.RetryIn+time.Second)):
				retry = "下一个点火时刻 " + next.In(cfg.Location()).Format("01/02 15:04") + " 重试"
				params["retry_at"] = eventTime(next)
			}
			e.addEventDetail("warn", "ignite_failed", t.group.Key, t.group.Label,
				fmt.Sprintf("%s：%v", retry, err),
				fmt.Sprintf("%s 点火失败，%s：%v", t.group.Label, retry, err), params)
		}
		return err
	}
	succeeded := now
	if !sent.IsZero() && sent.Before(now) {
		succeeded = sent
	}
	ignite.RecordSuccess(ts, model, succeeded)
	e.dirty = true
	e.noteCredentialOK(ctx, t.cred, sourceIgnite)
	kind := "ignite"
	if manual {
		kind = "ignite_manual"
	}
	params := map[string]string{"model": model}
	resetText := "未知"
	if group, ok := e.group(t.group.Key); ok {
		if w, ok := group.fiveHour(); ok && !w.Reset.IsZero() {
			resetText = w.Reset.In(cfg.Location()).Format("01/02 15:04:05")
			params["reset"] = eventTime(w.Reset)
		}
	}
	e.addEventDetail("info", kind, t.group.Key, t.group.Label,
		fmt.Sprintf("%s · 下次重置 %s", model, resetText),
		fmt.Sprintf("%s 点火成功（%s），下次重置 %s", t.group.Label, model, resetText), params)
	return nil
}

func (e *Engine) group(key string) (GroupView, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	group, ok := e.groups[key]
	if !ok {
		return GroupView{}, false
	}
	snapshot := *group
	snapshot.Windows = append([]WindowView(nil), group.Windows...)
	return snapshot, true
}

// errModelList wraps the error of a model list that could not be read
// when no model was left to try: a problem between Lamplighter and CPA,
// which finishIgnition does not take as the account's credential problem
// or rate limit.
var errModelList = errors.New("读取模型列表失败")

// execute sends the ignition request with the newest candidate model. It
// tries the next candidate when CPA rejects a model for the pinned
// credential, and once per ignition when the provider refuses a model.
//
// Before each request of an automatic ignition mayIgnite checks that the
// target still qualifies; otherwise the requests not sent yet are dropped
// with errIgnitionWithdrawn, or errSlotClosed past the tolerance of the
// slot. A request already handed to CPA is not taken back: until CPA
// returns the stream ID there is no way to cancel it.
//
// Without a model list, the configured model or the last working one is
// sent. Neither may belong to another quota group of the provider
// (providers.CheckGroup): such a configured model returns ErrNoModel, as
// with a list, and such a last working model is not used.
//
// A model list that fails because the engine stops or ctx ends returns
// context.Canceled.
func (e *Engine) execute(ctx context.Context, cfg config.Config, t target, manual bool) (string, sentResponse, error) {
	var empty sentResponse
	spec := providers.Lookup(t.group.Provider)
	override := configuredModel(cfg, t.group.Provider, t.group.SourceLabel)
	ts := e.state.Target(t.group.Key)

	available, err := e.lister.List(ctx, cfg.CPABaseURL, cfg.ModelsAPIKey)
	if err != nil && (ctx.Err() != nil || e.stopping()) {
		// The error need not tell that the stop cut the list short.
		return "", empty, context.Canceled
	}
	e.noteModels(available, err)
	var candidates []string
	switch {
	case err != nil && override != "":
		if err := providers.CheckGroup(spec, t.group.SourceLabel, override); err != nil {
			return "", empty, fmt.Errorf("%w: %v", ignite.ErrNoModel, err)
		}
		candidates = []string{override}
	case err != nil && ts.LastModel != "" && providers.CheckGroup(spec, t.group.SourceLabel, ts.LastModel) == nil:
		// Keep igniting with the last working model while the list is unavailable.
		candidates = []string{ts.LastModel}
	case err != nil:
		return "", empty, fmt.Errorf("%w：%w", errModelList, err)
	default:
		candidates, err = providers.Candidates(spec, t.group.SourceLabel, override, available)
		if err != nil {
			return "", empty, fmt.Errorf("%w: %v", ignite.ErrNoModel, err)
		}
	}
	if override == "" {
		candidates = e.skipRefused(t.group.Key, candidates)
	}
	if len(candidates) > maxCandidates {
		candidates = candidates[:maxCandidates]
	}

	var lastErr, refusedErr error
	refused := ""
	for i, model := range candidates {
		if ctx.Err() != nil || e.stopping() {
			return model, empty, context.Canceled
		}
		protocol, body, err := providers.Request(spec, model)
		if err != nil {
			return "", empty, err
		}
		if !manual && !e.mayIgnite(t) {
			if !e.schedule(e.config()).InSlot(e.now()) {
				return model, empty, errSlotClosed
			}
			return model, empty, errIgnitionWithdrawn
		}
		forced := t.cred.HostProvider
		if forced == "" {
			forced = t.group.Provider
		}
		resp, err := e.executeStream(ctx, t, pluginapi.HostModelExecutionRequest{
			EntryProtocol:  protocol,
			ExitProtocol:   protocol,
			Model:          model,
			Stream:         true,
			Body:           body,
			ForcedProvider: forced,
			AuthID:         t.cred.ID,
		}, ignitionOutputWindow)
		if err == nil {
			if refused != "" {
				e.noteRefused(t, refused, model)
			}
			return model, resp, nil
		}
		if ignite.Classify(err) == ignite.Unsupported {
			lastErr = err
			continue
		}
		// CPA lists a new model for every credential of the provider, and one
		// account may not be able to use it yet. A second refusal points at
		// the request or the account, so it ends the ignition.
		if refused == "" && i < len(candidates)-1 && ignite.ModelRejected(err) {
			refused, refusedErr = model, err
			continue
		}
		if refused != "" {
			// Only the status of the refusal is added: its text could carry
			// markers that change how the final error is classified.
			status := ""
			if code := host.StatusOf(refusedErr); code != 0 {
				status = fmt.Sprintf("（状态码 %d）", code)
			}
			err = fmt.Errorf("%w；此前 %s 被上游拒绝%s", err, refused, status)
		}
		return model, resp, err
	}
	if refused != "" {
		return "", empty, fmt.Errorf("%w（%s 被上游拒绝：%v；最后一次：%v）", ignite.ErrNoModel, refused, refusedErr, lastErr)
	}
	return "", empty, fmt.Errorf("%w（最后一次：%v）", ignite.ErrNoModel, lastErr)
}

// refusedFor is how long a model the provider refused for a quota group is
// skipped. A new model can reach accounts in stages, so it is tried again
// after a day instead of being dropped; a day keeps requests for a model the
// account cannot use rare.
const refusedFor = 24 * time.Hour

// noteRefused remembers that the provider refused model for the target while
// fallback worked, which shows the refusal concerns the model.
func (e *Engine) noteRefused(t target, model, fallback string) {
	if e.refused == nil {
		e.refused = map[string]time.Time{}
	}
	e.refused[t.group.Key+"\x00"+model] = e.now()
	hours := strconv.Itoa(int(refusedFor / time.Hour))
	e.addEventDetail("warn", "model_refused", t.group.Key, t.group.Label,
		fmt.Sprintf("%s 被上游拒绝，改用 %s，%s 小时内不再尝试", model, fallback, hours),
		fmt.Sprintf("%s 点火模型 %s 被上游拒绝，改用 %s，%s 小时内不再尝试", t.group.Label, model, fallback, hours),
		map[string]string{"model": model, "fallback": fallback, "hours": hours})
}

// skipRefused drops the candidates refused for the target within refusedFor,
// unless that leaves none, and forgets expired refusals.
func (e *Engine) skipRefused(key string, candidates []string) []string {
	now := e.now()
	for k, at := range e.refused {
		if now.Sub(at) >= refusedFor {
			delete(e.refused, k)
		}
	}
	var out []string
	for _, model := range candidates {
		if _, ok := e.refused[key+"\x00"+model]; !ok {
			out = append(out, model)
		}
	}
	if len(out) == 0 {
		return candidates
	}
	return out
}

// maybeReadModels reads the CPA model list after a start and after a change
// of the CPA address or models key, so that the settings show the next
// automatic model without waiting for an ignition. Otherwise the list is only
// read for an ignition. A failed read is retried with the next poll.
func (e *Engine) maybeReadModels(ctx context.Context, cfg config.Config, pollDue bool) {
	source := ""
	if cfg.ModelsAPIKey != "" {
		source = cfg.CPABaseURL + "\x00" + cfg.ModelsAPIKey
	}
	if source != e.modelsSource {
		// Models and errors of another CPA or key do not describe the next
		// ignition.
		e.modelsSource, e.modelsTried, e.modelsOK = source, false, false
		e.mu.Lock()
		e.nextModels, e.modelsErr = nil, ""
		e.mu.Unlock()
	}
	if source == "" || e.modelsOK || (e.modelsTried && !pollDue) {
		return
	}
	e.modelsTried = true
	available, err := e.lister.List(ctx, cfg.CPABaseURL, cfg.ModelsAPIKey)
	e.noteModels(available, err)
	e.modelsOK = err == nil
}

// noteModels records the result of reading the model list and the first
// automatic candidate of each provider. A failed read keeps the last known
// models.
func (e *Engine) noteModels(available []string, err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err != nil {
		e.modelsErr = err.Error()
		return
	}
	e.modelsErr = ""
	next := map[string]string{}
	for _, p := range providers.All() {
		if p.Ignition == nil {
			continue
		}
		if candidates, err := providers.Candidates(p, p.Ignition.HintGroup, "", available); err == nil {
			next[p.ID] = candidates[0]
		}
	}
	e.nextModels = next
}

func truncateText(text string, n int) string {
	runes := []rune(strings.TrimSpace(text))
	if len(runes) <= n {
		return string(runes)
	}
	return string(runes[:n])
}

// ignitionBase is what confirmation compares with: when the request that
// worked was sent, and the reset of the 5-hour window it is meant to
// replace.
type ignitionBase struct {
	// start is the start of the ignition until execute returns, then when
	// the request that worked was handed to CPA.
	start time.Time
	// oldReset is the reset of a window that had ended or not started at
	// start (a past reset or a rolling placeholder), zero otherwise. A
	// reading with this reset still describes that window.
	oldReset time.Time
}

// ignitionBase records the 5-hour window of key before an ignition at
// start.
func (e *Engine) ignitionBase(key string, start time.Time) ignitionBase {
	base := ignitionBase{start: start}
	group, ok := e.group(key)
	if !ok {
		return base
	}
	if w, ok := group.fiveHour(); ok && (e.state.Target(key).RollingReset || !w.Reset.After(start)) {
		base.oldReset = w.Reset
	}
	return base
}

// confirmed reports whether the target's 5-hour window has a fixed future
// reset read after the ignition request was sent (base.start), other than
// base.oldReset. The time of the reading counts, not when it was applied:
// the usage record of an earlier request can arrive after the ignition.
func (e *Engine) confirmed(key string, base ignitionBase, now time.Time) bool {
	group, ok := e.group(key)
	if !ok {
		return false
	}
	w, ok := group.fiveHour()
	if !ok || w.ReadAt.Before(base.start) || w.Reset.IsZero() || !w.Reset.After(now) {
		return false
	}
	if !base.oldReset.IsZero() && w.Reset.Equal(base.oldReset) {
		return false
	}
	return !e.state.Target(key).RollingReset
}

// confirm checks that the ignition started a window. Claude responses carry
// the new reset in their headers; Codex reports it through the usage record
// of the same request. When neither arrives, and for providers without quota
// in their headers, the credential is queried actively. The queries of a
// manual ignition leave the credential state alone, like its failure. A
// stop or an ended ctx before the window is confirmed returns
// context.Canceled, also when it cuts a query short.
func (e *Engine) confirm(ctx context.Context, cfg config.Config, t target, base ignitionBase, resp pluginapi.HostModelExecutionResponse, manual bool) error {
	start := base.start
	var groups []quota.RawGroup
	if spec := providers.Lookup(t.group.Provider); spec != nil && spec.Headers != nil {
		groups = spec.Headers(resp.Headers, e.now())
	}
	if len(groups) > 0 {
		now := e.now()
		e.passiveAt[t.cred.AuthIndex] = now
		e.notePassiveFable(t.cred, groups)
		e.applyGroups(ctx, cfg, t.cred, groups, quota.SourcePassive, now, start, true)
	}
	if e.confirmed(t.group.Key, base, e.now()) {
		return nil
	}
	for _, delay := range confirmDelays {
		if !e.waitWithUsage(ctx, delay) {
			return context.Canceled
		}
		if e.confirmed(t.group.Key, base, e.now()) {
			return nil
		}
		err := e.queryCred(ctx, cfg, t.cred, !manual)
		if e.confirmed(t.group.Key, base, e.now()) {
			return nil
		}
		if ctx.Err() != nil || e.stopping() {
			// The stop cut the query short, or came before the next one:
			// the window is neither confirmed nor refuted.
			return context.Canceled
		}
		if err != nil {
			e.logf("warn", "点火确认时读取额度失败：%s：%v", t.group.Label, err)
		}
	}
	return ignite.ErrNotConfirmed
}

// retryText formats a retry delay in seconds below one minute, in minutes
// otherwise.
func retryText(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%d 秒", int(d.Round(time.Second).Seconds()))
	}
	return fmt.Sprintf("%d 分钟", int(d.Round(time.Minute).Minutes()))
}
