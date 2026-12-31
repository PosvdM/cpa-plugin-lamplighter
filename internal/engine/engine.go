// Package engine runs Lamplighter's background loop: quota polling, passive
// quota updates, ignition, notifications and history.
//
// One goroutine owns the state and performs all network work in order.
// usage.handle and the management API talk to it through channels, so the
// host callbacks never block on upstream requests.
package engine

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"runtime/debug"
	"slices"
	"sync"
	"time"

	"github.com/PosvdM/cpa-plugin-lamplighter/internal/config"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/egress"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/host"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/ignite"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/models"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/notify"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/providers"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/redact"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/release"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/store"
)

// startupDelay gives CPA time to load credentials and executors. Tests that
// run the loop shorten it.
var startupDelay = 20 * time.Second

// restartDelay is the wait before supervise runs the loop again, and
// lockRetryPeriod the wait between tries of the instance lock. Tests
// shorten them.
var (
	restartDelay    = 30 * time.Second
	lockRetryPeriod = 10 * time.Second
)

const (
	enabledCheckPeriod = 30 * time.Second
	pruneInterval      = 6 * time.Hour
	maxEvents          = 200
	maxSleep           = time.Hour
	// The latest release is read again after releaseCheckPeriod, and after
	// releaseRetryPeriod when a read fails.
	releaseCheckPeriod = 6 * time.Hour
	releaseRetryPeriod = 30 * time.Minute
	// Opening the management page reads the latest release unless a read was
	// tried within releaseRecheckPeriod. GitHub allows 60 unauthenticated API
	// requests an hour per address.
	releaseRecheckPeriod = time.Minute
)

// confirmDelays are the waits between ignition confirmation checks.
var confirmDelays = []time.Duration{5 * time.Second, 10 * time.Second, 15 * time.Second, 30 * time.Second, 15 * time.Second}

// Options configures an Engine.
type Options struct {
	Host           host.Host
	Version        string
	DataDir        string
	HostConfigPath string
	// Now and Sleep can be replaced in tests.
	Now func() time.Time
}

// Engine is the Lamplighter background service.
type Engine struct {
	host           host.Host
	version        string
	defaultDataDir string
	hostConfigPath string
	now            func() time.Time

	// mu guards the fields read by the management API and usage.handle.
	mu                 sync.Mutex
	cfg                config.Config
	cfgRevision        uint64
	runtimeRevision    uint64
	runtimeToken       string
	mcpRevision        uint64
	appliedRevision    uint64
	configAppliedToken string
	cfgErr             string
	dataDir            string
	enabled            bool
	running            bool
	lockErr            string
	creds              map[string]*Cred
	// credsListed is true once CPA's credential list has been read
	// (loadCreds): creds then holds every account monitored.
	credsListed bool
	groups      map[string]*GroupView
	targets     map[string]store.TargetState
	events      []Event
	lastPoll    time.Time
	nextPoll    time.Time
	pollErrs    map[string]string
	modelsErr   string
	// hidden lists when each quota group of hidden_groups, by
	// config.GroupID, was hidden and shown again, oldest first; hiddenRead
	// is the last reading of each quota group key the alerts processed.
	// See noteHiddenLocked and hiddenStretch.
	hidden     map[string][]hiddenSpan
	hiddenRead map[string]time.Time
	// notifyErr is the reason the webhook settings were not applied.
	notifyErr string
	lang      string // notification language, a copy of state.Language
	// nextModels is the model automatic selection picks next, per provider.
	nextModels map[string]string
	// latest is the latest release when it is newer than this version.
	latest release.Release
	// 各站点独立缓存管理页面的重置记录，不读写通知状态。
	resetPages map[string]*resetPages
	// releaseMu is held while the latest release is read, and guards
	// releaseTried and releaseAt, when a read was last tried and when one last
	// succeeded.
	releaseMu    sync.Mutex
	releaseTried time.Time
	releaseAt    time.Time
	// plans is the raw plan per auth index, a copy of state.Plans.
	plans map[string]string
	// credProblems is the credential problem and ignition hold per auth index,
	// a copy of state.Credentials.
	credProblems map[string]credentialSnapshot

	// Owned by the loop goroutine.
	state *store.State
	// credNoticeTried is when the credential notification of each account
	// was last sent or tried; flushCredentialNotices skips the ones tried
	// during the same poll.
	credNoticeTried map[string]time.Time
	stateFile       *store.StateFile
	history         *store.History
	dirty           bool
	egress          *egress.Egress
	lister          *models.Lister
	alerts          *notify.Alerts
	// storesErr is the error of the last run that could not open the
	// stores (openStores), "" after one that could; run records an event
	// only for a new one.
	storesErr string
	passiveAt map[string]time.Time
	// fableSeen marks credentials whose passive Fable window was logged.
	fableSeen map[string]bool
	activeAt  map[string]time.Time
	// probed holds the times around resets each credential was queried
	// for, until probeLate after them.
	probed      map[string][]time.Time
	lastSample  map[string]sampleMark
	pendingSamp map[string]store.Record
	lock        *store.Lock
	// modelsSource is the CPA address and models key the model list is read
	// from outside an ignition; modelsTried and modelsOK tell whether it was
	// read and whether that worked.
	modelsSource string
	modelsTried  bool
	modelsOK     bool
	// refused holds when the provider refused a model for a quota group,
	// keyed by group key and model.
	refused map[string]time.Time

	usageCh chan usageEvent
	// 每次重启都更换这两个通道，上一轮还没交给主循环的命令不能在重启后执行。
	cmdCh   chan command
	runDone chan struct{}
	wakeCh  chan struct{}
	stopCh  chan struct{}
	doneCh  chan struct{}
	stopped bool
	started bool
}

// New creates an engine. Start runs it.
func New(opts Options) *Engine {
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	cfg := config.Default()
	e := &Engine{
		host:    opts.Host,
		version: opts.Version,
		resetPages: map[string]*resetPages{
			"codex": newResetPages(notify.DidCodexReset),
			"agy":   newResetPages(notify.AgyReset),
		},
		defaultDataDir: opts.DataDir,
		hostConfigPath: opts.HostConfigPath,
		now:            now,
		cfg:            cfg,
		enabled:        true,
		creds:          map[string]*Cred{},
		groups:         map[string]*GroupView{},
		plans:          map[string]string{},
		pollErrs:       map[string]string{},
		passiveAt:      map[string]time.Time{},
		activeAt:       map[string]time.Time{},
		probed:         map[string][]time.Time{},
		lastSample:     map[string]sampleMark{},
		pendingSamp:    map[string]store.Record{},
		lister:         &models.Lister{},
		usageCh:        make(chan usageEvent, 512),
		cmdCh:          make(chan command),
		runDone:        make(chan struct{}),
		wakeCh:         make(chan struct{}, 1),
		stopCh:         make(chan struct{}),
		doneCh:         make(chan struct{}),
	}
	e.egress = &egress.Egress{Host: opts.Host, Timeout: cfg.RequestTimeout()}
	return e
}

// Configure 接收有效配置并返回实例内接收序号，后台循环负责运行时应用。
// 解析失败时保留上一份配置、记录状态错误并返回 0。
func (e *Engine) Configure(cfg config.Config, parseErr error) uint64 {
	e.mu.Lock()
	if parseErr != nil {
		e.cfgErr = parseErr.Error()
		e.mu.Unlock()
		return 0
	}
	e.noteHiddenLocked(e.cfg.HiddenGroups, cfg.HiddenGroups, e.cfgRevision == 0)
	e.cfgRevision++
	revision := e.cfgRevision
	e.cfg = cfg
	e.cfgErr = ""
	e.mu.Unlock()
	e.wake()
	return revision
}

// hiddenSpan is when a quota group was hidden, zero when it was hidden in
// the first config of the process, and when it was shown again, zero while
// it is hidden.
type hiddenSpan struct {
	from, to time.Time
}

// hiddenKeep is how long a span shown again is kept: longer than a cycle
// of the longest window that has reset reminders.
const hiddenKeep = 8 * 24 * time.Hour

// noteHiddenLocked records when the groups of hidden_groups were hidden
// and shown again, so that the reminders due in between are not sent
// (notify.Group.HiddenSince). The times are taken when the config is
// received, not when a round applies it: passive readings in between use
// the new config already. The groups of the first config are hidden since
// a time unknown.
func (e *Engine) noteHiddenLocked(was, now []string, first bool) {
	if e.hidden == nil {
		e.hidden = map[string][]hiddenSpan{}
	}
	at := e.now()
	for _, id := range now {
		if slices.Contains(was, id) {
			continue
		}
		spans := slices.DeleteFunc(e.hidden[id], func(s hiddenSpan) bool { return !s.to.IsZero() && at.Sub(s.to) > hiddenKeep })
		span := hiddenSpan{from: at}
		if first {
			span.from = time.Time{}
		}
		e.hidden[id] = append(spans, span)
	}
	for _, id := range was {
		if spans := e.hidden[id]; !slices.Contains(now, id) && len(spans) > 0 {
			spans[len(spans)-1].to = at
		}
	}
}

// hiddenStretch returns, for a reading at now of the quota group key, the
// quota group sourceLabel of provider, when it was first hidden since the
// last reading of key the alerts processed, and when it was last shown
// again, zero while it is hidden; ok reports whether it was hidden in that
// time. Shown again in between, it counts as hidden all along: the
// reminders due then are not sent either. The reading is noted as the
// last one.
func (e *Engine) hiddenStretch(provider, sourceLabel, key string, now time.Time) (since, shown time.Time, ok bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	read, seen := e.hiddenRead[key]
	for _, span := range e.hidden[config.GroupID(provider, sourceLabel)] {
		if seen && !span.to.IsZero() && !span.to.After(read) {
			continue
		}
		if !ok {
			since, ok = span.from, true
		}
		shown = span.to
	}
	if e.hiddenRead == nil {
		e.hiddenRead = map[string]time.Time{}
	}
	e.hiddenRead[key] = now
	return since, shown, ok
}

// MCPConfigured 确认该配置已完成监听器配置，包括停用和绑定失败。
func (e *Engine) MCPConfigured(revision uint64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.mcpRevision = max(e.mcpRevision, revision)
	e.confirmConfigLocked()
}

func (e *Engine) confirmRuntimeConfig(revision uint64, token string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if revision < e.runtimeRevision {
		return
	}
	e.runtimeRevision = revision
	e.runtimeToken = token
	e.confirmConfigLocked()
}

func (e *Engine) confirmConfigLocked() {
	// MCP 配置按接收序号串行执行；较新的 MCP 确认也证明较早版本已执行。
	// 后台循环可跳过未应用的中间配置，只发布它实际确认过的版本。
	if e.runtimeRevision > e.appliedRevision && e.mcpRevision >= e.runtimeRevision {
		e.appliedRevision = e.runtimeRevision
		e.configAppliedToken = e.runtimeToken
	}
}

func (e *Engine) configSnapshot() (config.Config, uint64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.cfg, e.cfgRevision
}

func (e *Engine) config() config.Config {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.cfg
}

func (e *Engine) wake() {
	select {
	case e.wakeCh <- struct{}{}:
	default:
	}
}

// Start launches the background loop once.
func (e *Engine) Start() {
	e.mu.Lock()
	if e.started || e.stopped {
		e.mu.Unlock()
		return
	}
	e.started = true
	e.mu.Unlock()
	go e.supervise()
}

// Stop ends the loop and waits up to timeout for it to finish. A stopped
// engine never starts again; CPA loads a new instance instead.
func (e *Engine) Stop(timeout time.Duration) {
	e.mu.Lock()
	if e.stopped {
		e.mu.Unlock()
		return
	}
	e.stopped = true
	started := e.started
	close(e.stopCh)
	e.mu.Unlock()
	if !started {
		return
	}
	select {
	case <-e.doneCh:
	case <-time.After(timeout):
	}
}

func (e *Engine) stopping() bool {
	select {
	case <-e.stopCh:
		return true
	default:
		return false
	}
}

// sleep waits for d or until the engine stops. It returns false when stopping.
func (e *Engine) sleep(d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-e.stopCh:
		return false
	case <-timer.C:
		return true
	}
}

// supervise restarts the loop after a panic. A panic inside the plugin would
// otherwise terminate the whole CPA process.
func (e *Engine) supervise() {
	defer close(e.doneCh)
	defer e.releaseLock()
	for !e.stopping() {
		func() {
			defer func() {
				if r := recover(); r != nil {
					e.logf("error", "后台循环异常，将在 30 秒后重启：%v\n%s", r, debug.Stack())
				}
			}()
			defer e.notRunning()
			e.run()
		}()
		if !e.sleep(restartDelay) {
			return
		}
	}
}

func (e *Engine) releaseLock() {
	if e.lock != nil {
		e.lock.Release()
		e.lock = nil
	}
}

// notRunning marks the loop as not running once it has ended. A loop that
// supervise runs again takes no command of this one and reads the quota
// anew before the tools report it.
func (e *Engine) notRunning() {
	e.mu.Lock()
	e.running = false
	if !e.stopped {
		close(e.runDone)
		e.cmdCh = make(chan command)
		e.runDone = make(chan struct{})
		e.lastPoll, e.nextPoll = time.Time{}, time.Time{}
		delete(e.pollErrs, "")
	}
	e.mu.Unlock()
}

func (e *Engine) logf(level, format string, args ...any) {
	if e.host == nil {
		return
	}
	defer func() { _ = recover() }()
	e.host.Log(level, redact.Text(fmt.Sprintf(format, args...)), nil)
}

func (e *Engine) resolveDataDir(cfg config.Config) string {
	if cfg.DataDir != "" {
		return cfg.DataDir
	}
	if e.defaultDataDir != "" {
		return e.defaultDataDir
	}
	return filepath.Join("plugins", "data", config.PluginID)
}

// checkEnabled reads the CPA config file. When the file cannot be read, the
// plugin assumes it is enabled.
func (e *Engine) checkEnabled() bool {
	enabled := true
	if e.hostConfigPath != "" {
		if raw, err := os.ReadFile(e.hostConfigPath); err == nil {
			if value, err := config.PluginEnabled(raw); err == nil {
				enabled = value
			}
		}
	}
	e.mu.Lock()
	changed := e.enabled != enabled
	e.enabled = enabled
	e.mu.Unlock()
	if changed {
		if enabled {
			e.logf("info", "插件已重新启用")
		} else {
			e.logf("info", "插件已在 CPA 配置中停用，暂停所有后台任务")
		}
	}
	return enabled
}

// loadStateFile reads state.json (store.StateFile Load). Tests replace it.
var loadStateFile = (*store.StateFile).Load

// makeDataDir creates the data directory and has the page read the history
// there, also while the engine waits for the instance lock.
func (e *Engine) makeDataDir(cfg config.Config) (string, error) {
	dir := e.resolveDataDir(cfg)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("创建数据目录 %s 失败: %w", dir, err)
	}
	e.mu.Lock()
	e.dataDir = dir
	e.mu.Unlock()
	return dir, nil
}

// openStores reads state.json and the recent events, and opens the
// history. The caller holds the instance lock: a state.json read before it
// could be older than the one another instance saves last. A state.json
// that exists but cannot be read (store.ErrStateUnreadable, or any other
// error of the store) is an error: the run ends before it saves an empty state over the file, and
// supervise runs it again after restartDelay. One that cannot be parsed
// (store.ErrStateCorrupt), which the store has renamed aside, starts an
// empty state, with an error in the log and an error event that the page
// shows.
func (e *Engine) openStores(cfg config.Config) error {
	dir, err := e.makeDataDir(cfg)
	if err != nil {
		return err
	}
	stateFile := &store.StateFile{Path: filepath.Join(dir, "state.json")}
	state, _, err := loadStateFile(stateFile)
	corrupt := err != nil && errors.Is(err, store.ErrStateCorrupt) && state != nil
	if err != nil && !corrupt || state == nil {
		if err == nil {
			err = store.ErrStateUnreadable
		}
		return fmt.Errorf("读取 state.json 失败，稍后重试：%w", err)
	}
	e.stateFile = stateFile
	e.state = state
	e.closeFailedSlots(cfg)
	e.history = &store.History{Dir: filepath.Join(dir, "history")}
	e.mu.Lock()
	e.lang = notify.NormalizeLang(state.Language)
	e.credProblems = map[string]credentialSnapshot{}
	e.targets = nil
	for authIndex, st := range state.Credentials {
		if st != nil && st.Reason != "" {
			e.credProblems[authIndex] = credentialSnapshot{st.Reason, !st.Changed}
		}
	}
	e.plans = map[string]string{}
	for authIndex, plan := range state.Plans {
		if plan != nil && plan.Plan != "" {
			e.plans[authIndex] = plan.Plan
		}
	}
	e.mu.Unlock()
	if e.alerts != nil {
		e.alerts.Lang = e.language()
	}
	e.loadRecentEvents()
	if corrupt {
		// After the recent events, which would hold this event twice.
		e.addEvent("error", "error", "", fmt.Sprintf("state.json 无法解析，已用空状态重建：%v", err))
		e.dirty = true
	}
	return nil
}

// closeFailedSlots closes to each target the slot a retry recorded in a
// state.json written before closed_slot_epoch gave up
// (ignite.Schedule.CloseFailedSlot).
func (e *Engine) closeFailedSlots(cfg config.Config) {
	schedule, now := e.schedule(cfg), e.now()
	for _, ts := range e.state.Scheduler {
		if ts != nil && schedule.CloseFailedSlot(ts, now) {
			e.dirty = true
		}
	}
}

func (e *Engine) acquireLock(dir string) bool {
	for !e.stopping() {
		lock, ok, err := store.TryLock(filepath.Join(dir, "instance.lock"))
		if err != nil {
			e.mu.Lock()
			e.lockErr = err.Error()
			e.mu.Unlock()
			return false
		}
		if ok {
			e.lock = lock
			e.mu.Lock()
			e.lockErr = ""
			e.mu.Unlock()
			return true
		}
		e.mu.Lock()
		e.lockErr = "另一个 Lamplighter 实例仍在运行，等待它退出"
		e.mu.Unlock()
		if !e.sleep(lockRetryPeriod) {
			return false
		}
	}
	return false
}

func (e *Engine) saveState() {
	if err := e.saveStateErr(); err != nil {
		e.logf("warn", "保存状态失败：%v", err)
	}
}

// saveStateErr saves state.json when it has changed, and returns the
// error of saving it.
func (e *Engine) saveStateErr() error {
	if !e.dirty || e.stateFile == nil {
		return nil
	}
	if err := e.stateFile.Save(e.state); err != nil {
		return err
	}
	e.dirty = false
	return nil
}

func (e *Engine) applyRuntimeConfig(cfg config.Config) {
	e.egress.Timeout = cfg.RequestTimeout()
	userAgent := "cpa-plugin-lamplighter/" + e.version
	client := &http.Client{Timeout: cfg.RequestTimeout()}
	fanout := &notify.Fanout{
		OnChannelError: func(msg notify.Message, err error) { e.notifyFailed("", msg, err) },
	}
	if cfg.BarkURL != "" {
		fanout.Channels = append(fanout.Channels, notify.Channel{Name: "Bark", Sender: &notify.Bark{
			URL:       cfg.BarkURL,
			Group:     cfg.BarkGroup,
			Icon:      cfg.BarkIcon,
			UserAgent: userAgent,
			Client:    client,
		}})
	}
	webhook, err := notify.NewWebhook(cfg.Webhook)
	notifyErr := ""
	if err != nil {
		notifyErr = err.Error()
		fanout.Invalid = fmt.Errorf("Webhook 设置无效：%w", err)
		e.logf("warn", "Webhook 设置无效，未启用：%v", err)
	} else if webhook != nil {
		webhook.UserAgent = userAgent
		webhook.Client = client
		webhook.Loc = cfg.Location()
		webhook.Now = e.now
		fanout.Channels = append(fanout.Channels, notify.Channel{Name: "Webhook", Sender: webhook})
	}
	e.mu.Lock()
	e.notifyErr = notifyErr
	e.mu.Unlock()
	e.alerts = &notify.Alerts{
		Cfg:     cfg,
		Lang:    e.language(),
		Sender:  fanout,
		OnSent:  func(msg notify.Message) { e.notified("", msg) },
		OnError: func(msg notify.Message, err error) { e.notifyFailed("", msg, err) },
	}
}

// applyPendingConfig 在每轮开始确认接收版本，非运行时字段的变化也需要确认。
// 第二个返回值表示要立即开始一轮查询：查询间隔变化，或某个服务的监控开关变化，
// 这时 loadCreds 立即按新配置载入或移除这个服务的账号。
func (e *Engine) applyPendingConfig(applied config.Config) (config.Config, bool) {
	cfg, revision := e.configSnapshot()
	if !sameRuntimeConfig(cfg, applied) {
		e.applyRuntimeConfig(cfg)
	}
	e.confirmRuntimeConfig(revision, cfg.ConfigToken)
	return cfg, cfg.PollIntervalSeconds != applied.PollIntervalSeconds || monitorChanged(cfg, applied)
}

// monitorChanged reports whether a and b monitor different providers.
func monitorChanged(a, b config.Config) bool {
	for _, id := range providers.IDs() {
		if a.Provider(id).Monitor != b.Provider(id).Monitor {
			return true
		}
	}
	return false
}

func alignedAfter(t time.Time, interval time.Duration) time.Time {
	if interval <= 0 {
		interval = 5 * time.Minute
	}
	return t.Truncate(interval).Add(interval)
}

func (e *Engine) run() {
	if !e.sleep(startupDelay) {
		return
	}
	cfg, revision := e.configSnapshot()
	dir, err := e.makeDataDir(cfg)
	if err == nil {
		if !e.acquireLock(dir) {
			return
		}
		// Also after a panic: the next run (supervise) takes the lock again
		// and would wait for this one forever.
		defer e.releaseLock()
		err = e.openStores(cfg)
	}
	if err != nil {
		// supervise runs the loop again after restartDelay: one event for
		// each error in a row, as the log has a line for each try.
		if msg := err.Error(); msg != e.storesErr {
			e.storesErr = msg
			e.addEvent("error", "error", "", msg)
		} else {
			e.logf("error", "%v", err)
		}
		return
	}
	e.storesErr = ""
	// A panic leaves the round before it saved: save what it recorded,
	// such as the notifications it sent, still under the lock, or the next
	// run would send them again.
	finished := false
	defer func() {
		if !finished {
			e.dirty = true
			e.saveState()
		}
	}()
	e.mu.Lock()
	e.running = true
	e.mu.Unlock()
	e.applyRuntimeConfig(cfg)
	e.confirmRuntimeConfig(revision, cfg.ConfigToken)
	e.logf("info", "Lamplighter %s 已启动，数据目录 %s", e.version, e.dataDir)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// Ends with this run too, as supervise runs the loop again after a
	// panic.
	go func() {
		select {
		case <-e.stopCh:
			cancel()
		case <-ctx.Done():
		}
	}()

	now := e.now()
	nextPoll := now
	feeds := resetFeeds(now)
	nextRelease := now
	nextEnabledCheck := now
	nextPrune := now
	appliedCfg := cfg
	for !e.stopping() {
		now = e.now()
		var pollChanged bool
		cfg, pollChanged = e.applyPendingConfig(appliedCfg)
		if pollChanged {
			nextPoll = now
		}
		appliedCfg = cfg
		if !now.Before(nextEnabledCheck) {
			e.checkEnabled()
			nextEnabledCheck = now.Add(enabledCheckPeriod)
		}
		e.mu.Lock()
		enabled := e.enabled
		e.mu.Unlock()

		if enabled {
			e.drainUsage(ctx)
			e.pollResetFeeds(ctx, cfg, feeds, now)
			e.maybeReadModels(ctx, cfg, !now.Before(nextPoll))
			if !now.Before(nextPoll) {
				e.poll(ctx, cfg, nextPoll, "", false)
				nextPoll = alignedAfter(e.now(), cfg.PollInterval())
			}
			e.runProbes(ctx, cfg, e.now())
			if cfg.Ignition.Enabled {
				e.performDue(ctx, cfg)
			}
			if !now.Before(nextPrune) {
				e.history.Prune(e.now(), time.Duration(cfg.HistoryRetentionDays)*24*time.Hour)
				nextPrune = e.now().Add(pruneInterval)
			}
			// Last in the round: queries and ignitions that are due run first.
			// The request still holds the loop for up to the request timeout
			// when GitHub does not answer, like the reset signals (feeds).
			if release.Comparable(e.version) && !now.Before(nextRelease) {
				nextRelease = e.checkRelease(ctx, cfg)
			}
			e.flushSamples(e.now(), false)
			e.refreshTargets(cfg)
			e.saveState()
		}
		e.mu.Lock()
		e.nextPoll = nextPoll
		e.mu.Unlock()

		wakeAt := now.Add(maxSleep)
		if nextEnabledCheck.Before(wakeAt) {
			wakeAt = nextEnabledCheck
		}
		if enabled {
			// While the plugin is disabled these times stay in the past.
			for _, candidate := range []time.Time{e.nextTimedWork(cfg, nextPoll, nextFeed(cfg, feeds), nextRelease), nextPrune} {
				if candidate.Before(wakeAt) {
					wakeAt = candidate
				}
			}
		}
		if len(e.pendingSamp) > 0 {
			if flush := e.now().Add(time.Minute); flush.Before(wakeAt) {
				wakeAt = flush
			}
		}
		wait := wakeAt.Sub(e.now())
		if wait < 0 {
			wait = 0
		}
		timer := time.NewTimer(wait)
		select {
		case <-e.stopCh:
			timer.Stop()
		case <-e.wakeCh:
			timer.Stop()
		case ev := <-e.usageCh:
			timer.Stop()
			if enabled {
				e.applyUsage(ctx, ev)
			}
		case cmd := <-e.cmdCh:
			timer.Stop()
			e.runCommand(ctx, cmd)
		case <-timer.C:
		}
	}
	e.flushSamples(e.now(), true)
	e.saveState()
	finished = true
}

// nextTimedWork is when the loop next has a scheduled round (nextPoll), a
// reading of the reset signals (nextFeed, zero for none), a release check
// (nextRelease), an ignition or a query around a reset (probes) due, as far
// as each is on;
// now when a query around a reset is due already, as one that came due
// while the pass ran. The pruning of the history is left out: it can wait.
func (e *Engine) nextTimedWork(cfg config.Config, nextPoll, nextFeed, nextRelease time.Time) time.Time {
	next := nextPoll
	earlier := func(t time.Time) {
		if !t.IsZero() && (next.IsZero() || t.Before(next)) {
			next = t
		}
	}
	earlier(nextFeed)
	if release.Comparable(e.version) {
		earlier(nextRelease)
	}
	if cfg.Ignition.Enabled {
		earlier(e.nextDue(cfg))
	}
	now := e.now()
	due, probe := e.probes(now)
	if len(due) > 0 {
		earlier(now)
	}
	earlier(probe)
	return next
}

// checkRelease reads the latest release and returns when to read it again.
// It does not wait for a read the page started, and skips the read when one
// succeeded within releaseRecheckPeriod.
func (e *Engine) checkRelease(ctx context.Context, cfg config.Config) time.Time {
	if !e.releaseMu.TryLock() {
		return e.now().Add(releaseRetryPeriod)
	}
	defer e.releaseMu.Unlock()
	if !e.releaseAt.IsZero() && e.now().Sub(e.releaseAt) < releaseRecheckPeriod {
		return e.now().Add(releaseCheckPeriod)
	}
	if e.readRelease(ctx, cfg) != nil {
		return e.now().Add(releaseRetryPeriod)
	}
	return e.now().Add(releaseCheckPeriod)
}

// CheckRelease reads the latest release when the management page opens,
// unless a read is under way or was tried within releaseRecheckPeriod, so
// that page loads do not queue up when GitHub does not answer. Like the
// periodic check, it reads nothing for a development build or while the
// plugin is disabled.
func (e *Engine) CheckRelease() error {
	e.mu.Lock()
	ready := e.running && e.enabled
	e.mu.Unlock()
	if !ready {
		return ErrNotRunning
	}
	if !release.Comparable(e.version) || !e.releaseMu.TryLock() {
		return nil
	}
	defer e.releaseMu.Unlock()
	if !e.releaseTried.IsZero() && e.now().Sub(e.releaseTried) < releaseRecheckPeriod {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		select {
		case <-e.stopCh:
			cancel()
		case <-ctx.Done():
		}
	}()
	return e.readRelease(ctx, e.config())
}

// readRelease reads the latest release and keeps it when it is newer than
// this version. The caller holds releaseMu. A failed read keeps the previous
// result and is only logged at debug level: it does not affect quota
// monitoring.
func (e *Engine) readRelease(ctx context.Context, cfg config.Config) error {
	e.releaseTried = e.now()
	latest, err := release.Latest(ctx, &http.Client{Timeout: cfg.RequestTimeout()}, "cpa-plugin-lamplighter/"+e.version)
	if err != nil {
		e.logf("debug", "检查新版本失败：%v", err)
		return err
	}
	e.releaseAt = e.now()
	if !release.Newer(e.version, latest.Version) {
		latest = release.Release{}
	}
	e.mu.Lock()
	e.latest = latest
	e.mu.Unlock()
	return nil
}

// sameRuntimeConfig reports whether the settings used to build the
// notification channels and HTTP clients are unchanged.
func sameRuntimeConfig(a, b config.Config) bool {
	return a.BarkURL == b.BarkURL && a.BarkGroup == b.BarkGroup && a.BarkIcon == b.BarkIcon &&
		reflect.DeepEqual(a.Webhook, b.Webhook) &&
		a.RequestTimeoutSeconds == b.RequestTimeoutSeconds && a.NoticeThreshold == b.NoticeThreshold &&
		a.LowThreshold == b.LowThreshold && a.CriticalThreshold == b.CriticalThreshold &&
		a.RecoveryNotify == b.RecoveryNotify && a.ResetReminder == b.ResetReminder &&
		reflect.DeepEqual(a.ResetReminderHours, b.ResetReminderHours) &&
		a.Location().String() == b.Location().String() && a.PollIntervalSeconds == b.PollIntervalSeconds
}

// waitWithUsage sleeps for d while applying passive updates as they arrive.
func (e *Engine) waitWithUsage(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	for {
		select {
		case <-e.stopCh:
			return false
		case ev := <-e.usageCh:
			e.applyUsage(ctx, ev)
		case <-timer.C:
			return true
		}
	}
}

func (e *Engine) schedule(cfg config.Config) ignite.Schedule {
	return ignite.Schedule{Cfg: cfg.Ignition, Loc: cfg.Location()}
}

// labelFor returns the display label of a group for cred.
func labelFor(sourceLabel string, cred *Cred) string {
	if cred == nil || cred.Suffix == "" {
		return sourceLabel
	}
	return sourceLabel + cred.Suffix
}
