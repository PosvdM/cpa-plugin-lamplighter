package engine

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/PosvdM/cpa-plugin-lamplighter/internal/failure"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/notify"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/providers"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/quota"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/redact"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/store"
)

// MCPBackend exposes a separate, model-safe view of the engine.
type MCPBackend struct {
	engine      *Engine
	mu          sync.Mutex
	nextRefresh time.Time
}

func NewMCPBackend(e *Engine) *MCPBackend { return &MCPBackend{engine: e} }

type modelTime struct {
	ISO      string `json:"iso"`
	Relative string `json:"relative"`
}

func describeTime(t, now time.Time) *modelTime {
	if t.IsZero() {
		return nil
	}
	d := t.Sub(now).Round(time.Second)
	relative := "in " + d.String()
	if d < 0 {
		relative = (-d).String() + " ago"
	}
	return &modelTime{t.UTC().Format(time.RFC3339), relative}
}

// maskEmail keeps the last two characters of the email local part
// (redact.Email).
func maskEmail(email string) string { return redact.Email(email) }

// noteEmail matches entire non-whitespace fragments containing @, including
// quoted local parts and domain literals. Unicode whitespace also separates fragments.
var noteEmail = regexp.MustCompile(`[^\s\p{Z}\x{0085}\x{000B}]*@[^\s\p{Z}\x{0085}\x{000B}]*`)

const retiredAccountLabel = "retired account"

func accountEmailReplacer(accounts []AccountStatus) *strings.Replacer {
	emails := make([]string, 0, len(accounts))
	for _, a := range accounts {
		if a.Email != "" {
			emails = append(emails, a.Email)
		}
	}
	// Prefer a full address over another address that is its prefix.
	sort.SliceStable(emails, func(i, j int) bool { return len(emails[i]) > len(emails[j]) })
	pairs := make([]string, 0, 2*len(emails))
	for _, email := range emails {
		pairs = append(pairs, email, maskEmail(email))
	}
	return strings.NewReplacer(pairs...)
}

func accountNoteName(a AccountStatus) string {
	return strings.TrimSpace(strings.SplitN(a.Note, "\n", 2)[0])
}

// baseAccountLabel names an account by the first line of its note with
// embedded emails masked, else by its masked email, else by its position.
func baseAccountLabel(a AccountStatus, index int, emails *strings.Replacer) string {
	if name := accountNoteName(a); name != "" {
		// Known addresses can contain spaces, so replace them before fragments.
		name = emails.Replace(name)
		return noteEmail.ReplaceAllStringFunc(name, maskEmail)
	}
	if a.Email != "" {
		return maskEmail(a.Email)
	}
	return fmt.Sprintf("account-%d", index+1)
}

// accountLabels returns the label of each account. Accounts whose base
// labels are equal or reserved get "#1", "#2" and so on, so that every label
// names one current account and cannot identify retired accounts.
func accountLabels(accounts []AccountStatus) []string {
	emails := accountEmailReplacer(accounts)
	base := make([]string, len(accounts))
	count := map[string]int{}
	for i, a := range accounts {
		base[i] = baseAccountLabel(a, i, emails)
		count[base[i]]++
	}
	taken := map[string]bool{retiredAccountLabel: true}
	// Reserve every base, including duplicated ones, so a generated label
	// cannot shadow another account's shared base filter.
	for _, label := range base {
		taken[label] = true
	}
	out := make([]string, len(accounts))
	next := map[string]int{}
	for i, label := range base {
		if count[label] == 1 && label != retiredAccountLabel {
			out[i] = label
			continue
		}
		for {
			next[label]++
			candidate := label + "#" + strconv.Itoa(next[label])
			if !taken[candidate] {
				out[i] = candidate
				taken[candidate] = true
				break
			}
		}
	}
	return out
}

// matchesAccount also accepts the original note name and full email, which
// only the caller can know. selectedAccounts gives exact labels priority.
func matchesAccount(a AccountStatus, index int, label, filter string, emails *strings.Replacer) bool {
	return filter == "" || filter == label || filter == baseAccountLabel(a, index, emails) ||
		filter == accountNoteName(a) || a.Email != "" && filter == a.Email
}

// credentialInvalid reports whether the provider rejects the account's
// credential: a confirmed problem, or a failed query that says so.
func credentialInvalid(a AccountStatus) bool {
	return a.CredentialProblem == failure.ReasonAuth || safeQueryError(a) == "credential authentication failed"
}

// safeQueryError sorts the account's query error without its text. The
// HTTP status and error code failure.Diagnose reads from it ("HTTP 401",
// "status 429", a JSON status or code such as invalid_grant) decide; other
// digits, such as a port, a request ID or a number of seconds, do not.
func safeQueryError(a AccountStatus) string {
	if a.Error == "" {
		return ""
	}
	d := failure.Diagnose(errors.New(a.Error))
	switch {
	case d.Reason == failure.ReasonAuth || d.Status == 401:
		return "credential authentication failed"
	case d.Reason == failure.ReasonRateLimited:
		return "quota query rate limited"
	}
	return "quota query failed"
}

func selectedAccounts(s Status, args map[string]string) map[string]string {
	out := map[string]string{}
	if args["account"] == retiredAccountLabel {
		return out
	}
	labels := accountLabels(s.Accounts)
	emails := accountEmailReplacer(s.Accounts)
	// A returned label always identifies exactly one account, even if it
	// also happens to be another account's original (unmasked) note name.
	for i, label := range labels {
		if args["account"] != "" && args["account"] == label {
			a := s.Accounts[i]
			if args["provider"] == "" || args["provider"] == a.Provider {
				out[a.AuthIndex] = label
			}
			return out
		}
	}
	for i, a := range s.Accounts {
		if (args["provider"] == "" || args["provider"] == a.Provider) && matchesAccount(a, i, labels[i], args["account"], emails) {
			out[a.AuthIndex] = labels[i]
		}
	}
	return out
}

// startupRetrySeconds is the retry delay reported while the engine starts.
// The engine waits startupDelay before it runs and then polls every account
// once.
const startupRetrySeconds = 30

// notReady returns the result for a tool call that arrives before the
// engine has quota data: while it waits after CPA starts, before its first
// full poll, and while the plugin is disabled. Empty lists at that time
// would read as accounts without quota. nil means the engine is ready. A
// failed credential listing counts as ready; list_quotas then shows no
// accounts.
func (b *MCPBackend) notReady(needPoll bool) map[string]any {
	e := b.engine
	e.mu.Lock()
	defer e.mu.Unlock()
	return b.notReadyLocked(needPoll)
}

// notReadyLocked requires engine.mu; refresh keeps this check and the
// rate-limit reservation atomic with respect to engine shutdown.
func (b *MCPBackend) notReadyLocked(needPoll bool) map[string]any {
	e := b.engine
	polled := !e.lastPoll.IsZero() || e.pollErrs[""] != ""
	switch {
	case !e.enabled:
		return map[string]any{"ready": false, "state": "disabled", "certain": false, "note": "Lamplighter is disabled in the CPA config and reports no quota data."}
	case !e.running || e.stopped || needPoll && !polled:
		return map[string]any{"ready": false, "state": "starting", "certain": false, "retry_after_seconds": startupRetrySeconds, "note": "Lamplighter is starting and has not loaded quota data yet; this is not an empty quota list. Retry after retry_after_seconds."}
	}
	return nil
}

func (b *MCPBackend) CallTool(ctx context.Context, name string, args map[string]string) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	switch name {
	case "list_quotas", "get_quota_history", "get_quota_events":
		if result := b.notReady(true); result != nil {
			return result, nil
		}
	}
	switch name {
	case "list_quotas":
		return b.listContext(ctx, args)
	case "get_quota_history":
		return b.history(ctx, args)
	case "refresh_quotas":
		return b.refresh(ctx, args)
	case "get_quota_events":
		return b.events(ctx, args)
	}
	return nil, errors.New("Unknown tool")
}

type quotaWindowDTO struct {
	ID          string     `json:"window"`
	Kind        string     `json:"kind,omitempty"`
	Remaining   float64    `json:"remaining_percent"`
	Reset       *modelTime `json:"reset"`
	Started     *bool      `json:"started"`
	Rate        *float64   `json:"consumption_percent_per_hour"`
	Exhaustion  *modelTime `json:"estimated_exhaustion"`
	BeforeReset *bool      `json:"exhausts_before_reset"`
	Pace        any        `json:"seven_day_pace,omitempty"`
	Updated     *modelTime `json:"updated"`
	AgeSeconds  int64      `json:"age_seconds"`
	Stale       bool       `json:"stale"`
	Source      string     `json:"source"`
}

// suspensionNote tells how the suspended mark of an Antigravity account ends,
// empty for any other account. It names the page's button only while the page
// shows one: ignition is on and the account has an ignition target.
func suspensionNote(s Status, a AccountStatus) string {
	if a.Provider != "antigravity" || a.CredentialProblem != failure.ReasonSuspended {
		return ""
	}
	hasButton := s.Config.Ignition.Enabled && slices.ContainsFunc(s.Targets, func(t TargetView) bool { return t.AuthIndex == a.AuthIndex })
	switch {
	case !a.CredentialBlocked && a.CredentialIgnited:
		return "The sign-in changed. The suspension flag no longer blocks scheduled ignition. A successful ignition will clear it."
	case !a.CredentialBlocked:
		return "The sign-in changed. The suspension flag no longer blocks scheduled ignition. The next successful quota query will clear it."
	case !a.CredentialIgnited:
		return "A quota query found this suspension. After the suspension is lifted, the next successful quota query clears this flag."
	case hasButton:
		return "An ignition confirmed this suspension. After the suspension is lifted, a successful manual ignition on the Lamplighter page clears this flag. Refreshing quota alone does not."
	}
	return "An ignition confirmed this suspension. After the suspension is lifted, only a successful ignition clears this flag; refreshing quota alone does not. The Lamplighter page offers manual ignition once automatic ignition is on and a quota group with a 5-hour window is selected for it."
}

type quotaAccountDTO struct {
	SuspensionNote    string           `json:"suspension_note,omitempty"`
	Account           string           `json:"account"`
	Plan              string           `json:"plan"`
	Weight            float64          `json:"weight"`
	Unavailable       bool             `json:"unavailable"`
	CredentialInvalid bool             `json:"credential_invalid"`
	Suspended         bool             `json:"account_suspended"`
	Error             string           `json:"recent_error,omitempty"`
	Cooldown          *modelTime       `json:"cooldown_until"`
	NextIgnition      *modelTime       `json:"next_ignition"`
	Windows           []quotaWindowDTO `json:"windows"`
}
type aggregateDTO struct {
	Window       string     `json:"window"`
	Remaining    float64    `json:"weighted_remaining_percent"`
	FirstAccount string     `json:"first_exhausting_account,omitempty"`
	Exhaustion   *modelTime `json:"earliest_estimated_exhaustion"`
	weight       float64
	earliest     time.Time
}
type quotaGroupDTO struct {
	Provider string            `json:"provider"`
	Group    string            `json:"group"`
	Accounts []quotaAccountDTO `json:"accounts"`
	Totals   []*aggregateDTO   `json:"totals"`
	byWindow map[string]*aggregateDTO
	// byAccount holds the index in Accounts of each account's entry, by
	// auth index, and next its earliest next ignition.
	byAccount map[string]int
	next      map[string]time.Time
}

// listHistoryHook, nil but in tests, runs as list_quotas starts reading
// the history, after it took the status. An error it returns stands for a
// history that cannot be read.
var listHistoryHook func() error

// listSeriesBuckets is how many buckets list_quotas lets the series it
// fits take, under the 20000 of store.History.QuerySampled: the rest is
// for the bucket a series' samples can straddle and its sample before the
// span.
const listSeriesBuckets = 18000

// fitStart returns the start of the cycle of w when its forecast fits the
// samples of the cycle (forecastWindowContext): a window of another kind
// than 7d (whose rate is the cycle's average) that has started, with a
// reading that is not stale. false means the forecast needs no history.
func fitStart(w WindowStatus, rolling bool, now time.Time, poll time.Duration) (time.Time, bool) {
	if w.Kind == quota.KindSevenDay || w.Kind == quota.KindFiveHour && rolling || w.Reset.IsZero() {
		return time.Time{}, false
	}
	period := time.Duration(w.PeriodSeconds * float64(time.Second))
	if w.Kind == quota.KindFiveHour {
		period = quota.FiveHours
	}
	seen := w.ObservedAt
	start := w.Reset.Add(-period)
	if period == 0 || !now.After(start) || !now.Before(w.Reset) || seen.IsZero() || now.Sub(seen) > max(15*time.Minute, 3*poll) {
		return time.Time{}, false
	}
	return start, true
}

func (b *MCPBackend) list(args map[string]string) (any, error) {
	return b.listContext(context.Background(), args)
}

func (b *MCPBackend) listContext(ctx context.Context, args map[string]string) (any, error) {
	e := b.engine
	s := e.Status()
	selected := selectedAccounts(s, args)
	// Only the forecasts of windows other than 7d read samples, those of
	// the current cycle: the history is read from the earliest start of
	// such a cycle, in buckets that keep the series within the limit of
	// store.History.QuerySampled.
	// fitted holds, by window, when the status observed it: a later sample
	// is not of this snapshot, and in the bucket of an earlier one it would
	// replace a sample the forecast needs.
	fitted := map[string]int64{}
	var earliest time.Time
	for _, account := range s.Accounts {
		if _, ok := selected[account.AuthIndex]; !ok {
			continue
		}
		for _, group := range account.Groups {
			for _, window := range group.Windows {
				start, ok := fitStart(window, s.starts[group.Key][1], s.Now, s.Config.PollInterval())
				if !ok || window.Kind == quota.KindFiveHour && !s.starts[group.Key][0] {
					continue
				}
				fitted[group.Key+"|"+window.ID] = window.ObservedAt.Unix()
				if earliest.IsZero() || start.Before(earliest) {
					earliest = start
				}
			}
		}
	}
	var historyErr error
	if listHistoryHook != nil {
		historyErr = listHistoryHook()
	}
	samples := map[string][][3]float64{}
	if len(fitted) > 0 && historyErr == nil {
		span := e.now().Sub(earliest) + time.Minute
		bucket := max(1, int64(math.Ceil(span.Seconds()*float64(len(fitted))/listSeriesBuckets)))
		var history HistoryResponse
		history, historyErr = e.historyContext(ctx, span, "", historyMode{bounded: true, bucket: bucket, noLead: true}, func(record store.Record) bool {
			observed, ok := fitted[record.Group+"|"+record.Window]
			return ok && record.Time <= observed
		})
		for _, series := range history.Series {
			samples[series.Group+"|"+series.Window] = series.Points
		}
	}
	if historyErr != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	targets := map[string]TargetView{}
	for _, t := range s.Targets {
		targets[t.Key] = t
	}
	// Taken with the status, one snapshot: the history read in between
	// may take a while, and a new reading meanwhile could otherwise pair
	// old windows with a new start state.
	startStates := s.starts
	groups := []*quotaGroupDTO{}
	withoutWindows := []any{}
	byGroup := map[string]*quotaGroupDTO{}
	for _, a := range s.Accounts {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		label, ok := selected[a.AuthIndex]
		if !ok {
			continue
		}
		weight := s.Config.AccountWeights[a.Name]
		if weight <= 0 {
			weight = a.DefaultWeight
		}
		if weight <= 0 {
			weight = 1
		}
		hasWindows := false
		for _, g := range a.Groups {
			if len(g.Windows) == 0 {
				continue
			}
			hasWindows = true
			// CPA applies aliases, request affinity and per-model credential cooldowns
			// during live selection. No SDK callback exposes that decision here, so
			// a model query retains every candidate instead of guessing from its name.
			key := a.Provider + "|" + g.SourceLabel
			group := byGroup[key]
			if group == nil {
				group = &quotaGroupDTO{Provider: a.Provider, Group: g.SourceLabel, Totals: []*aggregateDTO{}, byWindow: map[string]*aggregateDTO{},
					byAccount: map[string]int{}, next: map[string]time.Time{}}
				byGroup[key] = group
				groups = append(groups, group)
			}
			// Groups of one account with the same source label, such as
			// Claude's main group and its Opus and Sonnet groups, make one
			// entry: their windows and the earliest next ignition.
			index, ok := group.byAccount[a.AuthIndex]
			if !ok {
				index = len(group.Accounts)
				group.byAccount[a.AuthIndex] = index
				group.Accounts = append(group.Accounts, quotaAccountDTO{Account: label, Plan: a.Plan, Weight: weight, Unavailable: a.Unavailable, CredentialInvalid: credentialInvalid(a),
					Suspended: a.CredentialProblem == failure.ReasonSuspended, SuspensionNote: suspensionNote(s, a), Error: safeQueryError(a), Cooldown: describeTime(a.CooldownUntil, s.Now), Windows: []quotaWindowDTO{}})
			}
			account := &group.Accounts[index]
			if due := targets[g.Key].NextDue; !due.IsZero() && (group.next[a.AuthIndex].IsZero() || due.Before(group.next[a.AuthIndex])) {
				group.next[a.AuthIndex] = due
				account.NextIgnition = describeTime(due, s.Now)
			}
			for _, w := range g.Windows {
				target := targets[g.Key]
				target.Rolling = startStates[g.Key][1]
				dto, err := forecastWindowContext(ctx, w, target, samples[g.Key+"|"+w.ID], s.Now, s.Config.PollInterval())
				if err != nil {
					return nil, err
				}
				if w.Kind == quota.KindFiveHour && !startStates[g.Key][0] {
					dto.Started = nil
					dto.Rate = nil
					dto.Exhaustion = nil
					dto.BeforeReset = nil
				}
				account.Windows = append(account.Windows, dto)
				total := group.byWindow[w.ID]
				if total == nil {
					total = &aggregateDTO{Window: w.ID}
					group.byWindow[w.ID] = total
					group.Totals = append(group.Totals, total)
				}
				total.Remaining += weight * w.Remaining
				total.weight += weight
				if dto.Exhaustion != nil {
					t, _ := time.Parse(time.RFC3339, dto.Exhaustion.ISO)
					if total.earliest.IsZero() || t.Before(total.earliest) {
						total.earliest = t
						total.FirstAccount = label
						total.Exhaustion = dto.Exhaustion
					}
				}
			}
		}
		if !hasWindows {
			row := map[string]any{"account": label, "provider": a.Provider, "plan": a.Plan, "weight": weight, "unavailable": a.Unavailable, "credential_invalid": credentialInvalid(a), "account_suspended": a.CredentialProblem == failure.ReasonSuspended, "recent_error": safeQueryError(a)}
			if note := suspensionNote(s, a); note != "" {
				row["suspension_note"] = note
			}
			withoutWindows = append(withoutWindows, row)
		}
	}
	for _, g := range groups {
		for _, total := range g.Totals {
			total.Remaining /= total.weight
		}
	}
	out := map[string]any{"as_of": describeTime(s.Now, s.Now), "model": args["model"], "certain": args["model"] == "", "routing_note": "Model requests list conservative candidate pools: CPA aliases, affinity, exclusions and live credential selection cannot be resolved through the plugin SDK.", "forecast_note": "Rates are percentage points/hour. Forecasts assume unchanged consumption; null means unknown or stale. Seven-day rate is this cycle's average; five-hour rate is a recent piecewise linear fit.", "groups": groups, "accounts_without_windows": withoutWindows}
	if historyErr != nil {
		// The current quota stands without the history; only the
		// forecasts that fit its samples are unknown.
		e.logf("warn", "list_quotas 读取历史失败，预测留空：%v", historyErr)
		out["history_unavailable"] = true
		out["forecast_note"] = out["forecast_note"].(string) + " The quota history could not be read, so rates and exhaustion estimates other than seven-day ones are null."
	}
	return out, nil
}

func forecastWindow(w WindowStatus, target TargetView, points [][3]float64, now time.Time, poll time.Duration) quotaWindowDTO {
	dto, _ := forecastWindowContext(context.Background(), w, target, points, now, poll)
	return dto
}

func forecastWindowContext(ctx context.Context, w WindowStatus, target TargetView, points [][3]float64, now time.Time, poll time.Duration) (quotaWindowDTO, error) {
	if err := ctx.Err(); err != nil {
		return quotaWindowDTO{}, err
	}
	seen := w.ObservedAt
	age := max(int64(0), int64(now.Sub(seen).Seconds()))
	freshLimit := max(15*time.Minute, 3*poll)
	dto := quotaWindowDTO{ID: w.ID, Kind: w.Kind, Remaining: w.Remaining, Reset: describeTime(w.Reset, now), Updated: describeTime(seen, now), AgeSeconds: age, Stale: seen.IsZero() || now.Sub(seen) > freshLimit, Source: w.Source}
	period := time.Duration(w.PeriodSeconds * float64(time.Second))
	if w.Kind == quota.KindFiveHour {
		period = quota.FiveHours
	}
	if w.Kind == quota.KindSevenDay {
		period = quota.SevenDays
	}
	if w.Kind == quota.KindFiveHour && target.Rolling {
		started := false
		dto.Started = &started
		return dto, nil
	}
	if period == 0 || w.Reset.IsZero() {
		return dto, nil
	}
	start := w.Reset.Add(-period)
	started := now.After(start) && now.Before(w.Reset)
	dto.Started = &started
	if !started {
		return dto, nil
	}
	if w.Kind == quota.KindSevenDay {
		expected := min(100.0, max(0.0, 100*w.Reset.Sub(now).Seconds()/period.Seconds()))
		dto.Pace = map[string]float64{"expected_remaining_percent": expected, "actual_remaining_percent": w.Remaining, "difference_percent": w.Remaining - expected, "even_budget_percent_per_day": 100.0 / 7, "remaining_budget_percent_per_day": w.Remaining / (w.Reset.Sub(now).Hours() / 24)}
	}
	if dto.Stale {
		return dto, nil
	}
	if w.Remaining <= notify.ExhaustedRemaining {
		dto.Exhaustion = describeTime(now, now)
		before := true
		dto.BeforeReset = &before
	}
	rate := 0.0
	base := now
	if w.Kind == quota.KindSevenDay {
		rate = max(0.0, (100-w.Remaining)/now.Sub(start).Hours())
	} else {
		var floor [][3]float64
		for _, p := range points {
			if err := ctx.Err(); err != nil {
				return dto, err
			}
			if p[0] < float64(start.Unix()) || p[0] > float64(w.ObservedAt.Unix()) {
				continue
			}
			if len(floor) > 0 {
				prev := floor[len(floor)-1][1]
				if p[1] >= prev+5 {
					floor = nil
				} else {
					p[1] = min(prev, p[1])
				}
			}
			floor = append(floor, p)
		}
		if len(floor) < 2 {
			return dto, nil
		}
		// Bound the piecewise fit independently of the retained history size.
		if len(floor) > 256 {
			floor = downsample(floor, 256)
		}
		last := floor[len(floor)-1]
		hold := max(2*time.Minute, poll*3/2)
		if last[2] == 1 {
			hold = 2 * time.Minute
		}
		base = time.Unix(int64(last[0]), 0)
		if now.Sub(base) > hold {
			floor = append(floor, [3]float64{float64(now.Unix()), last[1], last[2]})
			base = now
		}
		slope, err := recentSlopeContext(ctx, floor)
		if err != nil {
			return dto, err
		}
		rate = max(0.0, -slope*3600)
	}
	dto.Rate = &rate
	before := false
	dto.BeforeReset = &before
	if w.Remaining <= notify.ExhaustedRemaining {
		base = now
	} else if rate > 0 {
		seconds := w.Remaining / rate * 3600
		if seconds > float64((365*24*time.Hour)/time.Second) {
			return dto, nil
		}
		base = base.Add(time.Duration(seconds * float64(time.Second)))
	} else {
		return dto, nil
	}
	dto.Exhaustion = describeTime(base, now)
	before = base.Before(w.Reset)
	dto.BeforeReset = &before
	return dto, nil
}

func lineFit(points [][3]float64, a, b int) (float64, float64) {
	n, t0 := float64(b-a+1), points[a][0]
	var st, sv, stt, stv float64
	for i := a; i <= b; i++ {
		t := points[i][0] - t0
		st += t
		sv += points[i][1]
		stt += t * t
		stv += t * points[i][1]
	}
	slope := 0.0
	if d := n*stt - st*st; d != 0 {
		slope = (n*stv - st*sv) / d
	}
	base := (sv - slope*st) / n
	err := 0.0
	for i := a; i <= b; i++ {
		err = max(err, math.Abs(base+slope*(points[i][0]-t0)-points[i][1]))
	}
	return slope, err
}
func recentSlope(points [][3]float64) float64 {
	slope, _ := recentSlopeContext(context.Background(), points)
	return slope
}

func recentSlopeContext(ctx context.Context, points [][3]float64) (float64, error) {
	if len(points) < 2 {
		return 0, ctx.Err()
	}
	pieces := make([][2]int, len(points)-1)
	for i := range pieces {
		pieces[i] = [2]int{i, i + 1}
	}
	for len(pieces) > 1 {
		best, cost := 0, math.Inf(1)
		for i := 0; i < len(pieces)-1; i++ {
			if err := ctx.Err(); err != nil {
				return 0, err
			}
			_, err := lineFit(points, pieces[i][0], pieces[i+1][1])
			if err < cost {
				best, cost = i, err
			}
		}
		if cost > 2 {
			break
		}
		pieces[best][1] = pieces[best+1][1]
		pieces = append(pieces[:best+1], pieces[best+2:]...)
	}
	last := pieces[len(pieces)-1]
	slope, _ := lineFit(points, last[0], last[1])
	return slope, ctx.Err()
}
func downsample(points [][3]float64, limit int) [][3]float64 {
	if len(points) <= limit {
		return points
	}
	out := make([][3]float64, limit)
	for i := range out {
		out[i] = points[i*(len(points)-1)/(limit-1)]
	}
	return out
}

func safeHistoryError(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, store.ErrHistoryLimit) {
		return err
	}
	return errors.New("Quota history is unavailable")
}

func (b *MCPBackend) history(ctx context.Context, args map[string]string) (any, error) {
	if args["range"] != "" {
		if _, ok := historyRanges[args["range"]]; !ok && args["range"] != "1mo" {
			return nil, errors.New("Unsupported history range")
		}
	}
	s := b.engine.Status()
	selected := selectedAccounts(s, args)
	history, err := b.engine.mcpHistoryRange(ctx, args["range"], args["window"], func(record store.Record) bool {
		parts := strings.SplitN(record.Group, ":", 3)
		if len(parts) != 3 || providers.Lookup(parts[0]) == nil || args["provider"] != "" && args["provider"] != parts[0] {
			return false
		}
		window := args["window"]
		if window != "" && window != "5h" && window != "7d" && record.Window != window {
			return false
		}
		if args["account"] == "" {
			return true
		}
		if _, ok := selected[parts[1]]; ok {
			return true
		}
		if args["account"] != retiredAccountLabel {
			return false
		}
		for _, account := range s.Accounts {
			if account.Provider == parts[0] && account.AuthIndex == parts[1] {
				return false
			}
		}
		return true
	})
	if err != nil {
		return nil, safeHistoryError(err)
	}
	// Match historical group keys against known accounts without exposing them.
	type historical struct {
		Account  string `json:"account"`
		Provider string `json:"provider"`
		Group    string `json:"group"`
		Window   string `json:"window"`
		Points   []any  `json:"points"`
	}
	out := []historical{}
	remaining := 2000
	for _, series := range history.Series {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		label, ok := selected[series.AuthIndex]
		provider := series.Provider
		groupLabel := series.SourceLabel
		if !ok {
			for _, a := range s.Accounts {
				if candidate, exists := selected[a.AuthIndex]; exists && strings.HasPrefix(series.Group, a.Provider+":"+a.AuthIndex+":") {
					label, ok, provider = candidate, true, a.Provider
					groupLabel = "retired quota pool"
					break
				}
			}
		}
		if !ok && (args["account"] == "" || args["account"] == retiredAccountLabel) {
			parts := strings.SplitN(series.Group, ":", 3)
			if len(parts) == 3 && providers.Lookup(parts[0]) != nil && (args["provider"] == "" || args["provider"] == parts[0]) {
				known := false
				for _, a := range s.Accounts {
					if a.Provider == parts[0] && a.AuthIndex == parts[1] {
						known = true
						break
					}
				}
				if !known {
					label, provider, groupLabel, ok = retiredAccountLabel, parts[0], "retired quota pool", true
				}
			}
		}
		if groupLabel == "" {
			groupLabel = "retired quota pool"
		}
		if !ok || remaining < 2 || (args["window"] != "" && args["window"] != "5h" && args["window"] != "7d" && series.Window != args["window"]) {
			continue
		}
		points := downsample(series.Points, min(200, remaining))
		remaining -= len(points)
		row := historical{Account: label, Provider: provider, Group: groupLabel, Window: series.Window, Points: []any{}}
		for _, p := range points {
			source := "active"
			if p[2] == 1 {
				source = "passive"
			}
			row.Points = append(row.Points, map[string]any{"time": describeTime(time.Unix(int64(p[0]), 0), s.Now), "remaining_percent": p[1], "source": source})
		}
		out = append(out, row)
	}
	return map[string]any{"from": describeTime(history.From, s.Now), "to": describeTime(history.To, s.Now), "max_points": 2000, "series": out}, nil
}
func (b *MCPBackend) refresh(ctx context.Context, args map[string]string) (any, error) {
	// A refresh only needs the running engine; it is itself a poll.
	if result := b.notReady(false); result != nil {
		return result, nil
	}
	s := b.engine.Status()
	auth := ""
	if args["account"] != "" {
		selected := selectedAccounts(s, args)
		if len(selected) != 1 {
			return nil, errors.New("Account must match exactly one account label or email")
		}
		for id := range selected {
			auth = id
		}
	}
	b.mu.Lock()
	e := b.engine
	e.mu.Lock()
	if result := b.notReadyLocked(false); result != nil {
		e.mu.Unlock()
		b.mu.Unlock()
		return result, nil
	}
	now := e.now()
	if b.nextRefresh.After(now) {
		seconds := int(math.Ceil(b.nextRefresh.Sub(now).Seconds()))
		e.mu.Unlock()
		b.mu.Unlock()
		return map[string]any{"ok": false, "retry_after_seconds": seconds, "retry_at": describeTime(now.Add(time.Duration(seconds)*time.Second), now)}, nil
	}
	b.nextRefresh = now.Add(time.Minute)
	commands, runDone := e.cmdCh, e.runDone
	e.mu.Unlock()
	b.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	cmd := command{kind: "refresh", arg: auth, reply: make(chan commandReply, 1)}
	select {
	case commands <- cmd:
	case <-runDone:
		return nil, errors.New("Quota engine restarting")
	case <-ctx.Done():
		return nil, errors.New("Refresh wait timed out or was canceled")
	case <-e.stopCh:
		return nil, errors.New("Quota engine stopped")
	}
	select {
	case result := <-cmd.reply:
		if result.err != nil {
			return nil, errors.New("Quota refresh failed; read list_quotas for per-account state")
		}
		return map[string]any{"ok": true, "as_of": describeTime(result.asOf, result.asOf)}, nil
	case <-ctx.Done():
		return nil, errors.New("Refresh wait timed out or was canceled; queued work may still complete")
	case <-e.stopCh:
		return nil, errors.New("Quota engine stopped")
	}
}
func (b *MCPBackend) events(ctx context.Context, args map[string]string) (any, error) {
	since := time.Time{}
	if args["since"] != "" {
		var err error
		since, err = time.Parse(time.RFC3339, args["since"])
		if err != nil {
			return nil, errors.New("since must be an RFC3339 timestamp")
		}
	}
	limit := 50
	if args["limit"] != "" {
		n, err := strconv.Atoi(args["limit"])
		if err != nil || n < 1 || n > 100 {
			return nil, errors.New("limit must be 1-100")
		}
		limit = n
	}
	s := b.engine.Status()
	labels := map[string][2]string{}
	accounts := map[string]string{}
	accountNames := accountLabels(s.Accounts)
	for i, a := range s.Accounts {
		accounts[a.AuthIndex] = accountNames[i]
		for _, g := range a.Groups {
			labels[g.Key] = [2]string{accountNames[i], g.SourceLabel}
		}
	}
	out := []any{}
	// Return typed events without titles, raw errors or arbitrary event text.
	b.engine.mu.Lock()
	events := append([]Event(nil), b.engine.events...)
	b.engine.mu.Unlock()
	sort.SliceStable(events, func(i, j int) bool { return events[i].Time.After(events[j].Time) })
	for _, event := range events {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if event.Time.Before(since) {
			continue
		}
		switch event.Kind {
		case "reset", "exhausted", "ignite", "ignite_manual", "ignite_failed", "ignite_paused", "credential_invalid", "credential_restored":
		default:
			continue
		}
		label, ok := labels[event.Group]
		if !ok && event.Account != "" {
			// An account event, such as a credential problem found
			// before the account had a quota group.
			label[0], ok = accounts[event.Account]
		}
		if !ok {
			continue
		}
		item := map[string]any{"time": describeTime(event.Time, s.Now), "kind": event.Kind, "account": label[0], "group": label[1], "level": event.Level, "window": event.Params["window"], "reset": describeTime(quota.ParseTime(event.Params["reset"]), s.Now)}
		// Only the fixed reason and source values; summaries and errors
		// are provider text.
		switch event.Params["reason"] {
		case failure.ReasonAuth, failure.ReasonSuspended, failure.ReasonRateLimited:
			item["reason"] = event.Params["reason"]
		}
		if event.Kind == "credential_invalid" || event.Kind == "credential_restored" {
			switch event.Params["source"] {
			case sourceIgnite, sourceQuery:
				item["source"] = event.Params["source"]
			}
		}
		out = append(out, item)
		if len(out) >= limit {
			break
		}
	}
	return map[string]any{"events": out, "retention_note": "At most 200 recent engine events of all kinds are retained."}, nil
}

// windowKind returns "7d" for a window the recovery and reminder settings
// treat as a 7-day window, "5h" for a 5-hour window and "" otherwise.
func windowKind(w quota.Window, ws *store.WindowState) string {
	switch {
	case notify.SevenDayClass(w, ws):
		return quota.KindSevenDay
	case quota.IsFiveHour(w):
		return quota.KindFiveHour
	}
	return ""
}

// recordQuotaTransitions is independent of notification delivery. Missing or
// rebased windows produce no transitions when a subscription changes. It
// runs before the alerts, so the stored baseline still describes the last
// reading the alerts accepted. A reading that bounced back to the cycle
// that ended (notify.Bounced) records nothing, and the reading after it is
// compared with that baseline instead of the bounced reading.
func (e *Engine) recordQuotaTransitions(group *GroupView, previous []WindowView, now time.Time) {
	for _, w := range group.Windows {
		if !w.ObservedAt.Equal(now) {
			continue
		}
		var ws *store.WindowState
		if e.state != nil {
			if stored := e.state.Groups[group.Key]; stored != nil {
				ws = stored.Windows[w.ID]
			}
		}
		if ws != nil && ws.Rebase || notify.Bounced(ws, w.Window) {
			continue
		}
		for _, old := range previous {
			if old.ID != w.ID {
				continue
			}
			if notify.Bounced(ws, old.Window) {
				old.Remaining, old.Reset = ws.Remaining, quota.ParseTime(ws.Reset)
			}
			kind := ""
			rise := w.Remaining-old.Remaining >= notify.RecoveryJump
			resetMoved := !old.Reset.IsZero() && !w.Reset.IsZero() && !notify.SameResetCycle(eventTime(old.Reset), eventTime(w.Reset))
			if rise || resetMoved && !old.Reset.After(now) {
				kind = "reset"
			} else if old.Remaining > notify.ExhaustedRemaining && w.Remaining <= notify.ExhaustedRemaining {
				kind = "exhausted"
			}
			if kind != "" {
				description := "额度重置"
				if kind == "exhausted" {
					description = "额度耗尽"
				}
				detail := w.ID + " " + description
				params := map[string]string{"window": w.ID, "remaining": strconv.FormatFloat(w.Remaining, 'f', 2, 64),
					"kind": windowKind(w.Window, ws), "label": quota.ShortLabel(w.Label)}
				if !w.Reset.IsZero() {
					params["reset"] = eventTime(w.Reset)
				}
				e.addEventDetail("info", kind, group.Key, group.Label, detail, group.Label+" "+detail, params)
			}
			break
		}
	}
}
