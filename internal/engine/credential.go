package engine

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/PosvdM/cpa-plugin-lamplighter/internal/failure"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/notify"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/providers"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/redact"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/store"
)

// Sources of a credential problem, the source param of its events.
const (
	sourceIgnite = "ignite"
	sourceQuery  = "query"
)

// A quota query answers HTTP 401 when CPA has not refreshed an expired
// access token yet, which its next refresh fixes. CPA refreshes credentials
// every 15 minutes, so a rejection that lasts queryProblemAge and
// queryProblemCount queries in a row is no expired token. A suspended
// account is reported with the first query.
const (
	queryProblemAge   = 30 * time.Minute
	queryProblemCount = 3
)

// credentialNoticeAge is how long an undelivered credential notification is
// retried with every poll.
const credentialNoticeAge = time.Hour

// Notice values of store.CredentialState.
const (
	noticeProblem  = "problem"
	noticeRestored = "restored"
)

func accountLabel(cred *Cred) string {
	return labelFor(providers.Title(cred.Provider), cred)
}

// accountGroup returns the key of the first quota group of the account, so
// that account events can be matched to the account; empty when the account
// has no group yet.
func (e *Engine) accountGroup(authIndex string) string {
	e.mu.Lock()
	var groups []*GroupView
	for _, g := range e.groups {
		if g.AuthIndex == authIndex {
			groups = append(groups, g)
		}
	}
	e.mu.Unlock()
	sort.SliceStable(groups, func(i, j int) bool {
		if ri, rj := providers.GroupRank(groups[i].SourceLabel), providers.GroupRank(groups[j].SourceLabel); ri != rj {
			return ri < rj
		}
		return groups[i].Key < groups[j].Key
	})
	if len(groups) > 0 {
		return groups[0].Key
	}
	return ""
}

// credentialBlocked reports whether ignition of the account waits for a new
// credential: the provider rejected it or disabled the account, and the
// credential has not changed since.
func (e *Engine) credentialBlocked(authIndex string) bool {
	if e.state == nil {
		return false
	}
	st := e.state.Credentials[authIndex]
	return st != nil && st.Reason != "" && !st.Changed
}

// credentialProblem returns the reason of the account's credential problem,
// empty when there is none.
func (e *Engine) credentialProblem(authIndex string) string {
	if e.state == nil {
		return ""
	}
	if st := e.state.Credentials[authIndex]; st != nil {
		return st.Reason
	}
	return ""
}

// credentialSnapshot 是 Status 使用的凭证问题：原因、是否暂停自动点火，
// 以及是否要等点火成功才能结束（ignitionConfirmed）。
type credentialSnapshot struct {
	reason  string
	blocked bool
	ignited bool
}

func snapshotCredential(st *store.CredentialState) credentialSnapshot {
	return credentialSnapshot{reason: st.Reason, blocked: !st.Changed, ignited: ignitionConfirmed(st)}
}

// publishCredential 发布 state.Credentials 中这个账号的凭证问题。更换凭证后
// 问题仍在，允许按日程重试。
func (e *Engine) publishCredential(authIndex string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.credProblems == nil {
		e.credProblems = map[string]credentialSnapshot{}
	}
	if st := e.state.Credentials[authIndex]; st != nil && st.Reason != "" {
		e.credProblems[authIndex] = snapshotCredential(st)
	} else {
		delete(e.credProblems, authIndex)
	}
}

// noteFingerprint marks the credential problem of cred as changed when the
// credential file holds another login than the one the problem was found
// with. Ignition then tries again. A problem recorded while the file could
// not be read has no fingerprint to compare; the first readable file counts
// as changed, so that ignition tries once and records the fingerprint if it
// fails again. Rejected queries counted before do not count for the new
// credential (noteQueryFailure).
func (e *Engine) noteFingerprint(cred *Cred, fingerprint string) {
	if e.state == nil {
		return
	}
	st := e.state.Credentials[cred.AuthIndex]
	if st == nil || fingerprint == "" {
		return
	}
	if st.QueryReason != "" && st.QueryFingerprint != fingerprint {
		clearQueryFailures(st)
		e.dirty = true
	}
	changed := fingerprint != st.Fingerprint
	if st.Reason == "" || st.Changed == changed {
		return
	}
	st.Changed = changed
	clearQueryFailures(st)
	e.dirty = true
	e.publishCredential(cred.AuthIndex)
	if !st.Changed {
		return
	}
	if st.Fingerprint == "" {
		e.logf("info", "%s 的凭证在出现问题时无法读取，现在可以读取，恢复自动点火", accountLabel(cred))
		return
	}
	e.logf("info", "%s 的凭证已更新，恢复自动点火", accountLabel(cred))
}

// credentialFingerprint reads the fingerprint of cred's credential file, ""
// when it cannot be read.
func (e *Engine) credentialFingerprint(cred *Cred) string {
	raw, err := e.host.AuthGet(cred.AuthIndex)
	if err != nil {
		return ""
	}
	return providers.Fingerprint(raw)
}

func clearQueryFailures(st *store.CredentialState) {
	st.QueryFingerprint, st.QueryReason, st.QuerySince, st.QueryCount = "", "", 0, 0
}

// noteQueryFailure handles a failed quota query of cred. A suspended account
// is a problem right away, a rejected credential once it lasts; see
// queryProblemAge. A problem of the same reason already recorded is left
// as it is, unless the credential has changed since (Changed): the same
// problem found on the new credential, once confirmed as above, records
// its fingerprint and holds ignition again, without another
// notification (noteCredentialProblem).
func (e *Engine) noteQueryFailure(ctx context.Context, cred *Cred, fingerprint string, err error) {
	if e.state == nil {
		return
	}
	d := failure.Diagnose(err)
	st := e.state.Credential(cred.AuthIndex)
	now := e.now()
	if d.Reason != failure.ReasonAuth && d.Reason != failure.ReasonSuspended {
		if st.QueryReason != "" {
			clearQueryFailures(st)
			e.dirty = true
		}
		e.forgetEmptyCredential(cred.AuthIndex)
		return
	}
	if st.Reason == d.Reason && !st.Changed {
		return
	}
	if st.QueryReason != d.Reason || st.QueryFingerprint != fingerprint {
		st.QueryFingerprint = fingerprint
		st.QueryReason, st.QuerySince, st.QueryCount = d.Reason, now.Unix(), 0
	}
	st.QueryCount++
	e.dirty = true
	if d.Reason == failure.ReasonAuth && (st.QueryCount < queryProblemCount || now.Sub(time.Unix(st.QuerySince, 0)) < queryProblemAge) {
		return
	}
	e.noteCredentialProblem(ctx, cred, e.accountGroup(cred.AuthIndex), d, sourceQuery, fingerprint)
}

// noteCredentialProblem records that the provider rejected cred or disabled
// its account, records a credential_invalid event and sends one
// notification. The same problem found again, by ignition or by a query,
// only updates the fingerprint and clears the count of rejected queries,
// which a later credential counts from the start. A problem ignition found or confirmed stays
// ignition-confirmed (Ignited), also when a problem of another reason
// replaces it, until the credential changes; see ignitionConfirmed.
func (e *Engine) noteCredentialProblem(ctx context.Context, cred *Cred, group string, d failure.Diagnosis, source, fingerprint string) {
	st := e.state.Credential(cred.AuthIndex)
	e.dirty = true
	if st.Reason == d.Reason {
		// An unknown fingerprint stays unknown; see noteFingerprint.
		st.Fingerprint = fingerprint
		if source == sourceIgnite {
			st.Ignited = true
		}
		st.Changed = false
		e.publishCredential(cred.AuthIndex)
		clearQueryFailures(st)
		return
	}
	ignited := source == sourceIgnite || st.Reason != "" && !st.Changed && ignitionConfirmed(st)
	now := e.now()
	*st = store.CredentialState{
		Reason: d.Reason, Status: d.StatusText(), Code: credentialCode(d), Summary: credentialSummary(d), AppealURL: redact.Text(d.AppealURL),
		Source: source, Group: group, Since: now.Unix(), Fingerprint: fingerprint, Ignited: ignited,
		Notice: noticeProblem, NoticeAt: now.Unix(),
	}
	e.publishCredential(cred.AuthIndex)
	e.credentialEvent(cred, group, d, source, time.Time{})
	e.sendCredentialNotice(ctx, cred, st, now)
}

// ignitionConfirmed reports whether an ignition found or confirmed the
// problem of st, which a working query then does not end. State saved
// before Ignited existed has only Source.
func ignitionConfirmed(st *store.CredentialState) bool {
	return st.Ignited || st.Source == sourceIgnite
}

// credentialEvent records a credential_invalid event. until is the end of
// the ignition pause of a rate limit, zero otherwise.
func (e *Engine) credentialEvent(cred *Cred, group string, d failure.Diagnosis, source string, until time.Time) {
	label := accountLabel(cred)
	description := map[string]string{
		failure.ReasonAuth:        "凭证失效",
		failure.ReasonSuspended:   "账号已停用",
		failure.ReasonRateLimited: "被限流",
	}[d.Reason]
	detail := joinParts(" · ", d.StatusText(), credentialCode(d), description)
	if summary := credentialSummary(d); summary != "" {
		detail += "：" + summary
	}
	params := map[string]string{
		"reason": d.Reason, "status": d.StatusText(), "code": credentialCode(d), "summary": credentialSummary(d),
		"appeal_url": d.AppealURL, "source": source,
	}
	if !until.IsZero() {
		params["until"] = eventTime(until)
	}
	e.addAccountEvent(cred.AuthIndex, "error", "credential_invalid", group, label, detail, label+" "+detail, params)
}

// credentialCodeLimit bounds the code of a credential problem
// (credentialCode).
const credentialCodeLimit = 80

// credentialCode returns the code of d for state.json, credential events
// and notifications: redacted, as the provider's error body may put an
// email or a token in it, and cut to credentialCodeLimit characters, with
// "…" for the rest.
func credentialCode(d failure.Diagnosis) string {
	code := redact.Text(strings.TrimSpace(d.Code))
	if runes := []rune(code); len(runes) > credentialCodeLimit {
		code = string(runes[:credentialCodeLimit]) + "…"
	}
	return code
}

// credentialSummary returns the summary of d for credential events and
// notifications, which show the status and code next to it: empty when the
// summary only repeats them.
func credentialSummary(d failure.Diagnosis) string {
	if d.SummaryFallback {
		return ""
	}
	return redact.Text(d.Summary)
}

// noteCredentialOK records that cred worked for source. A working quota
// query ends the problems queries found; it does not show that the
// provider lifted a suspension found by ignition. A successful ignition ends
// every problem. The end is recorded as a credential_restored event and
// notified when the problem was.
func (e *Engine) noteCredentialOK(ctx context.Context, cred *Cred, source string) {
	if e.state == nil {
		return
	}
	st := e.state.Credentials[cred.AuthIndex]
	if st == nil {
		return
	}
	if source == sourceQuery && st.QueryReason != "" {
		clearQueryFailures(st)
		e.dirty = true
	}
	if st.Reason == "" || source == sourceQuery && ignitionConfirmed(st) {
		e.forgetEmptyCredential(cred.AuthIndex)
		return
	}
	notified := st.Notified
	now := e.now()
	*st = store.CredentialState{}
	e.dirty = true
	e.publishCredential(cred.AuthIndex)
	label := accountLabel(cred)
	detail := map[string]string{sourceIgnite: "点火成功", sourceQuery: "额度查询恢复正常"}[source]
	group := e.accountGroup(cred.AuthIndex)
	e.addAccountEvent(cred.AuthIndex, "info", "credential_restored", group, label, detail,
		label+" 凭证已恢复："+detail, map[string]string{"source": source})
	if !notified {
		e.forgetEmptyCredential(cred.AuthIndex)
		return
	}
	st.Notice, st.NoticeAt, st.Source, st.Group = noticeRestored, now.Unix(), source, group
	e.sendCredentialNotice(ctx, cred, st, now)
}

// forgetEmptyCredential removes the state of an account without problem,
// counter or pending notification.
func (e *Engine) forgetEmptyCredential(authIndex string) {
	if st := e.state.Credentials[authIndex]; st != nil && st.Reason == "" && st.QueryReason == "" && st.Notice == "" {
		delete(e.state.Credentials, authIndex)
		e.dirty = true
	}
}

// sendCredentialNotice sends the pending notification of st. A failed one
// stays pending and is retried with every poll for credentialNoticeAge.
func (e *Engine) sendCredentialNotice(ctx context.Context, cred *Cred, st *store.CredentialState, now time.Time) {
	if st.Notice == "" {
		return
	}
	if now.Sub(time.Unix(st.NoticeAt, 0)) > credentialNoticeAge || e.alerts == nil || e.alerts.Sender == nil {
		st.Notice = ""
		e.dirty = true
		e.forgetEmptyCredential(cred.AuthIndex)
		return
	}
	lang := e.language()
	label := accountLabel(cred)
	var msg notify.Message
	if st.Notice == noticeRestored {
		msg = notify.CredentialOKMessage(lang, label, st.Source == sourceIgnite)
	} else {
		kind := notify.KindCredential
		if st.Reason == failure.ReasonSuspended {
			kind = notify.KindSuspended
		}
		msg = notify.CredentialMessage(lang, label, notify.Problem{
			Kind: kind, Status: st.Status, Code: st.Code, Summary: st.Summary, AppealURL: st.AppealURL,
			Ignition: st.Source == sourceIgnite,
		}, e.config().Location())
	}
	msg.Group = st.Group
	if msg.Group == "" {
		msg.Group = e.accountGroup(cred.AuthIndex)
	}
	if e.credNoticeTried == nil {
		e.credNoticeTried = map[string]time.Time{}
	}
	e.credNoticeTried[cred.AuthIndex] = e.now()
	switch err := e.alerts.Sender.Send(ctx, msg); {
	case errors.Is(err, notify.ErrNotConfigured):
		// Notifications are off; the problem counts as not notified.
	case err != nil:
		e.notifyFailed("", msg, err)
		return
	default:
		e.notified("", msg)
		if st.Notice == noticeProblem {
			st.Notified = true
		}
	}
	st.Notice = ""
	e.dirty = true
	e.forgetEmptyCredential(cred.AuthIndex)
}

// flushCredentialNotices retries the pending credential notifications. A
// notification already sent or tried since start, the start of this poll,
// waits for the next poll: a problem found by a query of this poll tries its
// notification right away, and a second try would only repeat it.
func (e *Engine) flushCredentialNotices(ctx context.Context, start time.Time) {
	if e.state == nil {
		return
	}
	now := e.now()
	for authIndex, st := range e.state.Credentials {
		if st == nil || st.Notice == "" {
			continue
		}
		if tried, ok := e.credNoticeTried[authIndex]; ok && !tried.Before(start) {
			continue
		}
		e.mu.Lock()
		cred := e.creds[authIndex]
		e.mu.Unlock()
		if cred != nil {
			e.sendCredentialNotice(ctx, cred, st, now)
		}
	}
}

func joinParts(sep string, parts ...string) string {
	var kept []string
	for _, part := range parts {
		if part = strings.TrimSpace(part); part != "" {
			kept = append(kept, part)
		}
	}
	return strings.Join(kept, sep)
}

// rateLimitedNotice returns the notification of an ignition paused by a
// rate limit until the next slot.
func rateLimitedNotice(lang, label string, d failure.Diagnosis, until time.Time, loc *time.Location) notify.Message {
	return notify.CredentialMessage(lang, label, notify.Problem{
		Kind: notify.KindRateLimited, Status: d.StatusText(), Code: credentialCode(d), Summary: credentialSummary(d),
		Ignition: true, Until: until,
	}, loc)
}
