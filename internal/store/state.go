// Package store persists Lamplighter state and quota history in the plugin
// data directory.
package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/PosvdM/cpa-plugin-lamplighter/internal/quota"
)

// WindowState is the notification baseline of one quota window.
type WindowState struct {
	Severity         string  `json:"severity,omitempty"`
	NotifiedSeverity string  `json:"notified_severity,omitempty"`
	Remaining        float64 `json:"remaining"`
	Reset            string  `json:"reset,omitempty"`
	LastSeen         int64   `json:"last_seen,omitempty"`
	// ResetNotices maps a reminder lead, the hours before the reset written
	// by ReminderKey, to the reset time of the cycle whose reset reminder
	// for that lead was sent.
	ResetNotices map[string]string `json:"reset_notices,omitempty"`
	// Lowest is the lowest remaining percentage read in the current cycle
	// before its reset time, nil while there is none. It is written as null
	// rather than left out: a state without the key comes from an older
	// version, see UnmarshalJSON.
	Lowest *float64 `json:"lowest"`
	// Long is set once the window was seen more than a day before its
	// reset, which makes a window of unknown kind count as a 7-day window.
	Long bool `json:"long,omitempty"`
	// CycleReset, CycleRemaining and CycleSeen are the last reading taken
	// before the reset time it reported, kept to tell what was left when
	// that cycle ended.
	CycleReset     string  `json:"cycle_reset,omitempty"`
	CycleRemaining float64 `json:"cycle_remaining,omitempty"`
	CycleSeen      int64   `json:"cycle_seen,omitempty"`
	// EndedReset is the reset time of the last cycle that ended. Readings
	// that still report it arrive late and are ignored.
	EndedReset string `json:"ended_reset,omitempty"`
	// BounceSince and BounceReadings count the readings in a row that report
	// EndedReset as a future reset, from when the first one was seen, in Unix
	// seconds; see notify.Bounced.
	BounceSince    int64 `json:"bounce_since,omitempty"`
	BounceReadings int   `json:"bounce_readings,omitempty"`
	// PendingRecovery is a recovery notification not delivered yet.
	PendingRecovery *PendingRecovery `json:"pending_recovery,omitempty"`
	// Rebase 表示套餐变化或主动查询确认窗口缺席；窗口返回后的首次读数
	// 只记录新基线。窗口是否允许被动更新由 GroupState.ActiveWindows 决定。
	Rebase bool `json:"rebase,omitempty"`
}

// ReminderKey returns the ResetNotices key of a reminder sent hours before
// the reset, such as "24" or "0.5".
func ReminderKey(hours float64) string {
	return strconv.FormatFloat(hours, 'f', -1, 64)
}

// UnmarshalJSON reads a window state. The reset_notice_1h_for and
// reset_notice_1d_for keys of older states hold the reminders sent 1 and 24
// hours before a reset; they are read into ResetNotices, so that a reminder
// already sent is not sent again. Older states have no lowest key; see
// legacyLowest.
func (ws *WindowState) UnmarshalJSON(data []byte) error {
	type plain WindowState
	var aux struct {
		*plain
		Notice1hFor string `json:"reset_notice_1h_for"`
		Notice1dFor string `json:"reset_notice_1d_for"`
		Exhausted   bool   `json:"exhausted"`
		// Lowest shadows WindowState.Lowest to tell a missing key from null.
		Lowest json.RawMessage `json:"lowest"`
	}
	aux.plain = (*plain)(ws)
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	if aux.Lowest == nil {
		ws.Lowest = ws.legacyLowest(aux.Exhausted)
	} else if err := json.Unmarshal(aux.Lowest, &ws.Lowest); err != nil {
		return err
	}
	for key, reset := range map[string]string{ReminderKey(1): aux.Notice1hFor, ReminderKey(24): aux.Notice1dFor} {
		if reset == "" || ws.ResetNotices[key] != "" {
			continue
		}
		if ws.ResetNotices == nil {
			ws.ResetNotices = map[string]string{}
		}
		ws.ResetNotices[key] = reset
	}
	return nil
}

// PendingRecovery is a detected reset of one window, kept until its
// notification is delivered.
type PendingRecovery struct {
	// At is when the reset was detected, in Unix seconds.
	At int64 `json:"at"`
	// Previous is the last remaining percentage of the ended cycle, or nil
	// when no reading close enough to the reset exists.
	Previous *float64 `json:"previous,omitempty"`
	// Lowest is the lowest remaining percentage seen in the ended cycle, or
	// nil when unknown. Whether the cycle fell to the critical threshold is
	// decided when the notification is sent, with the threshold of that time.
	// Like WindowState.Lowest it is written as null rather than left out.
	Lowest *float64 `json:"lowest"`
}

// UnmarshalJSON reads a pending recovery. Older states have no lowest key,
// only exhausted, set when the ended cycle was used up: such a cycle is
// read as having fallen to 0%, and another one as having fallen to its
// last reading, Previous, when it is known.
func (p *PendingRecovery) UnmarshalJSON(data []byte) error {
	type plain PendingRecovery
	var aux struct {
		*plain
		Exhausted bool `json:"exhausted"`
		// Lowest shadows PendingRecovery.Lowest to tell a missing key from
		// null.
		Lowest json.RawMessage `json:"lowest"`
	}
	aux.plain = (*plain)(p)
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	switch {
	case aux.Lowest != nil:
		return json.Unmarshal(aux.Lowest, &p.Lowest)
	case aux.Exhausted:
		p.Lowest = percent(0)
	case p.Previous != nil:
		p.Lowest = percent(*p.Previous)
	}
	return nil
}

// legacyResetTolerance treats two reset times as the same cycle when they
// differ by at most this much, as notify.SameResetCycle does.
const legacyResetTolerance = 10 * time.Second

// legacyLowest returns the lowest remaining percentage of the current
// cycle of ws, read from a state written before it was kept, or nil when
// unknown. A cycle seen used up (exhausted) fell to 0%. Otherwise the last
// reading of the cycle taken before its reset stands for the lowest one,
// as the quota of a cycle seldom rises before its reset. After a reset a
// provider may report the new cycle's value with the passed reset time;
// when the last reading is such a one, cycle_remaining, the last reading
// before the reset, is used if it belongs to the same cycle.
func (ws *WindowState) legacyLowest(exhausted bool) *float64 {
	if exhausted {
		return percent(0)
	}
	reset := quota.ParseTime(ws.Reset)
	if reset.IsZero() || ws.LastSeen < reset.Unix() {
		return percent(ws.Remaining)
	}
	cycle := quota.ParseTime(ws.CycleReset)
	if ws.CycleSeen == 0 || cycle.IsZero() || cycle.Sub(reset).Abs() > legacyResetTolerance {
		return nil
	}
	return percent(ws.CycleRemaining)
}

func percent(v float64) *float64 {
	return &v
}

// GroupState holds the notification baselines of one quota group.
type GroupState struct {
	// ActiveWindows 保存最近一次成功主动查询确认的窗口；nil 表示尚未确认。
	ActiveWindows []string `json:"active_windows"`
	// LegacyUnconfirmed 限制磁盘中已有但缺少可靠主动确认信息的组；不持久化。
	LegacyUnconfirmed bool                    `json:"-"`
	Label             string                  `json:"label,omitempty"`
	LastSeen          int64                   `json:"last_seen,omitempty"`
	Windows           map[string]*WindowState `json:"windows"`
}

// Observation is the last observed 5-hour reset of an ignition target.
type Observation struct {
	SeenEpoch  float64  `json:"seen_epoch"`
	ResetEpoch *float64 `json:"reset_epoch,omitempty"`
}

// TargetState is the ignition schedule and failure protection state of one
// ignition target.
type TargetState struct {
	RollingReset              bool         `json:"rolling_reset,omitempty"`
	ResetObservation          *Observation `json:"reset_observation,omitempty"`
	LastSuccessEpoch          float64      `json:"last_success_epoch,omitempty"`
	LastAttemptEpoch          float64      `json:"last_attempt_epoch,omitempty"`
	LastModel                 string       `json:"last_model,omitempty"`
	LastError                 string       `json:"last_error,omitempty"`
	LastFailureEpoch          float64      `json:"last_failure_epoch,omitempty"`
	ConsecutiveFailures       int          `json:"consecutive_failures,omitempty"`
	RetryAtEpoch              float64      `json:"retry_at_epoch,omitempty"`
	CircuitOpenUntilEpoch     float64      `json:"circuit_open_until_epoch,omitempty"`
	CircuitReason             string       `json:"circuit_reason,omitempty"`
	CircuitNotifiedUntilEpoch float64      `json:"circuit_notified_until_epoch,omitempty"`
	// PlanSlotEpoch and PlanDueEpoch are the slot an automatic ignition is
	// planned in and the time planned (ignite.Schedule.Plan), which a
	// later reading may move later within the slot but not earlier.
	PlanSlotEpoch float64 `json:"plan_slot_epoch,omitempty"`
	PlanDueEpoch  float64 `json:"plan_due_epoch,omitempty"`
	// ClosedSlotEpoch is a slot given up for the target: a retry or hold
	// ended after its sendBy (ignite.Schedule.Plan, RecordFailure), so
	// the target waits for the next slot even when the hold is over
	// within the tolerance.
	ClosedSlotEpoch float64 `json:"closed_slot_epoch,omitempty"`
}

// SentEvent is the last notification sent for one scheduled reset.
type SentEvent struct {
	Key string `json:"key"`
	// AnnouncedAt is the announcedAt of the sent post, in Unix seconds.
	AnnouncedAt int64 `json:"announced_at,omitempty"`
	// Content is the notification body in UTC and English without the plans
	// and models, which Key holds, used to tell whether a later post changes
	// anything.
	Content string `json:"content"`
}

// ResetFeedState deduplicates the records of one site that publishes reset
// signals.
type ResetFeedState struct {
	Initialized bool     `json:"initialized,omitempty"`
	SeenKeys    []string `json:"seen_keys,omitempty"`
	// SentEvents lists the scheduled resets already notified, newest first.
	SentEvents     []SentEvent `json:"sent_events,omitempty"`
	LastCheckEpoch int64       `json:"last_check_epoch,omitempty"`
}

// State is the content of state.json.
type State struct {
	// AbsentSince 记录自哪次成功列出账号起不再包含该 auth_index（Unix 秒）。
	AbsentSince map[string]int64        `json:"absent_since,omitempty"`
	Version     int                     `json:"version"`
	Groups      map[string]*GroupState  `json:"groups"`
	Scheduler   map[string]*TargetState `json:"scheduler"`
	// CodexReset is of Did Codex Reset, AgyReset of Agy Reset.
	CodexReset *ResetFeedState `json:"codex_reset_updates,omitempty"`
	AgyReset   *ResetFeedState `json:"agy_reset_updates,omitempty"`
	// CooldownNotices maps an auth index to the end of the stale CPA
	// cooldown that was already notified, in Unix seconds.
	CooldownNotices map[string]int64 `json:"cooldown_notices,omitempty"`
	// Language is the notification language, the Management Center language
	// last reported by the management page.
	Language string `json:"language,omitempty"`
	// Plans maps an auth index to the plan last read for the account.
	Plans map[string]*PlanState `json:"plans,omitempty"`
	// Credentials maps an auth index to the credential problem of the
	// account, see CredentialState.
	Credentials map[string]*CredentialState `json:"credentials,omitempty"`
}

// CredentialState is a credential problem of one account: the provider
// rejected the credential (reason "auth") or disabled the account
// ("suspended"). Ignition stays paused while it lasts, and it is notified
// once. See internal/engine/credential.go.
type CredentialState struct {
	// Reason is "auth" or "suspended", empty when the account has no
	// problem.
	Reason    string `json:"reason,omitempty"`
	Status    string `json:"status,omitempty"`
	Code      string `json:"code,omitempty"`
	Summary   string `json:"summary,omitempty"`
	AppealURL string `json:"appeal_url,omitempty"`
	// Source is "ignite" or "query", whichever found the problem, and
	// Group the quota group key of its event, which its notification
	// carries too.
	Source string `json:"source,omitempty"`
	Group  string `json:"group,omitempty"`
	// Since is when the problem was found, in Unix seconds.
	Since int64 `json:"since,omitempty"`
	// Fingerprint identifies the credential the problem was found with; a
	// different one, after logging in again, lets ignition try again.
	Fingerprint string `json:"fingerprint,omitempty"`
	// Changed is set when the credential differs from Fingerprint.
	Changed bool `json:"changed,omitempty"`
	// Ignited is set when an ignition failed with a problem of this
	// credential, also one a query found first. Only a successful ignition
	// ends such a problem, not a working query; a problem of another reason
	// that replaces it keeps the flag until the credential changes.
	Ignited bool `json:"ignited,omitempty"`
	// Notice is the notification still to send: "problem" or "restored",
	// empty when there is none. NoticeAt is when it became due, and
	// Notified tells whether the problem notification was delivered.
	Notice   string `json:"notice,omitempty"`
	NoticeAt int64  `json:"notice_at,omitempty"`
	Notified bool   `json:"notified,omitempty"`
	// QueryReason, QuerySince and QueryCount count the quota queries in a
	// row that failed with a credential problem not confirmed yet.
	QueryFingerprint string `json:"query_fingerprint,omitempty"`
	QueryReason      string `json:"query_reason,omitempty"`
	QuerySince       int64  `json:"query_since,omitempty"`
	QueryCount       int    `json:"query_count,omitempty"`
}

// Credential returns the credential state of authIndex, creating it when
// missing.
func (s *State) Credential(authIndex string) *CredentialState {
	if s.Credentials == nil {
		s.Credentials = map[string]*CredentialState{}
	}
	c, ok := s.Credentials[authIndex]
	if !ok || c == nil {
		c = &CredentialState{}
		s.Credentials[authIndex] = c
	}
	return c
}

// PlanState is the raw plan value of one account, see providers.PlanOf.
type PlanState struct {
	Plan string `json:"plan,omitempty"`
	// Checked is when the plan was last requested on its own, in Unix
	// seconds, for providers whose usage response does not state it. A
	// failed recheck is kept earlier than it was sent, so that the next
	// request follows sooner than a day later.
	Checked int64 `json:"checked,omitempty"`
	// Windows lists the quota windows of the last active query.
	Windows string `json:"windows,omitempty"`
	// RecheckUntil is when the plan stops being requested with every active
	// query after the windows changed, in Unix seconds.
	RecheckUntil int64 `json:"recheck_until,omitempty"`
	// Notice is a plan change notification not delivered yet.
	Notice *PlanNotice `json:"notice,omitempty"`
}

// PlanNotice is a plan change, kept until its notification is delivered.
type PlanNotice struct {
	From string `json:"from"`
	To   string `json:"to"`
	// At is when the change was seen, in Unix seconds.
	At int64 `json:"at"`
}

// PlanFor returns the plan state of authIndex, creating it when missing.
func (s *State) PlanFor(authIndex string) *PlanState {
	if s.Plans == nil {
		s.Plans = map[string]*PlanState{}
	}
	plan, ok := s.Plans[authIndex]
	if !ok || plan == nil {
		plan = &PlanState{}
		s.Plans[authIndex] = plan
	}
	return plan
}

// CooldownNotice records that the stale cooldown of authIndex ending at
// until was notified.
func (s *State) CooldownNotice(authIndex string, until int64) {
	if s.CooldownNotices == nil {
		s.CooldownNotices = map[string]int64{}
	}
	s.CooldownNotices[authIndex] = until
}

// NewState returns an empty state.
func NewState() *State {
	return &State{
		Version:   1,
		Groups:    map[string]*GroupState{},
		Scheduler: map[string]*TargetState{},
	}
}

func (s *State) ensure() {
	if s.Version == 0 {
		s.Version = 1
	}
	if s.Groups == nil {
		s.Groups = map[string]*GroupState{}
	}
	if s.Scheduler == nil {
		s.Scheduler = map[string]*TargetState{}
	}
	for key, group := range s.Groups {
		if group == nil {
			s.Groups[key] = &GroupState{Windows: map[string]*WindowState{}}
		} else if group.Windows == nil {
			group.Windows = map[string]*WindowState{}
		}
	}
}

// Group returns the state of group key, creating it when missing.
func (s *State) Group(key string) *GroupState {
	s.ensure()
	group, ok := s.Groups[key]
	if !ok {
		group = &GroupState{Windows: map[string]*WindowState{}}
		s.Groups[key] = group
	}
	return group
}

// Target returns the state of ignition target id, creating it when missing.
func (s *State) Target(id string) *TargetState {
	s.ensure()
	target, ok := s.Scheduler[id]
	if !ok || target == nil {
		target = &TargetState{}
		s.Scheduler[id] = target
	}
	return target
}

// StateFile reads and writes state.json. Writes go to a synced temporary file
// that replaces the old file, so a crash never leaves a partly written state.
type StateFile struct {
	Path string
	mu   sync.Mutex
}

// renameFile is os.Rename; tests replace it to make moving a corrupt file fail.
var renameFile = os.Rename

// Load reads the state. A missing file yields an empty state and fresh=true.
// A file that cannot be read yields a nil state and an error wrapping
// ErrStateUnreadable: the caller must not save over it. A file that cannot be
// parsed is renamed to <path>.corrupt-<YYYYMMDD-HHMMSS> and yields an empty
// state, fresh=true and an error wrapping ErrStateCorrupt that names the
// copy; when the rename fails the file is left in place and the error wraps
// ErrStateUnreadable.
func (f *StateFile) Load() (state *State, fresh bool, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	raw, err := os.ReadFile(f.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return NewState(), true, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("读取状态文件失败: %w: %w", ErrStateUnreadable, err)
	}
	state = NewState()
	if err := json.Unmarshal(raw, state); err != nil {
		backup := f.Path + ".corrupt-" + time.Now().Format("20060102-150405")
		if renameErr := renameFile(f.Path, backup); renameErr != nil {
			return nil, false, fmt.Errorf("状态文件无法解析（%v），改名为 %s 也失败: %w: %w", err, backup, ErrStateUnreadable, renameErr)
		}
		return NewState(), true, fmt.Errorf("状态文件无法解析，原文件已改名为 %s，已重建: %w: %w", backup, ErrStateCorrupt, err)
	}
	state.ensure()
	state.restoreActiveWindows()
	return state, false, nil
}

// restoreActiveWindows 只信任成功主动查询写入的非空 plans.windows。
// 通知基线、Rebase 和点火观测都不能证明当前窗口仍然存在。
func (s *State) restoreActiveWindows() {
	for key, group := range s.Groups {
		if group.ActiveWindows != nil {
			continue
		}
		group.LegacyUnconfirmed = true
		parts := strings.SplitN(key, ":", 3)
		if len(parts) != 3 {
			continue
		}
		plan := s.Plans[parts[1]]
		if plan == nil || plan.Windows == "" {
			continue
		}
		windows := []string{}
		valid := true
		for _, entry := range strings.Split(plan.Windows, "\n") {
			name, id, ok := strings.Cut(entry, "|")
			if !ok || name == "" || id == "" || strings.Contains(id, "|") {
				valid = false
				break
			}
			if name == parts[2] {
				windows = append(windows, id)
			}
		}
		if valid {
			group.ActiveWindows = windows
			group.LegacyUnconfirmed = false
			for id, ws := range group.Windows {
				if ws != nil && !slices.Contains(windows, id) {
					ws.Rebase = true
				}
			}
		}
	}
}

// Save writes state atomically.
func (f *StateFile) Save(state *State) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	raw, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(f.Path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".state-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), f.Path)
}
