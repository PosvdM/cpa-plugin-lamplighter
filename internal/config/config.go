// Package config parses the plugins.configs.lamplighter subtree of the CPA config.
package config

import (
	// Embedded so that timezone works without tzdata in the container.
	_ "time/tzdata"

	"fmt"
	"log"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/PosvdM/cpa-plugin-lamplighter/internal/providers"
	"gopkg.in/yaml.v3"
)

// PluginID is the CPA plugin ID and the key under plugins.configs.
const PluginID = "lamplighter"

// DefaultBarkIcon is the Lamplighter logo.
const DefaultBarkIcon = "https://raw.githubusercontent.com/PosvdM/cpa-plugin-lamplighter/main/assets/logo.png"

// oldBarkIcon is the CPA Management Center logo, the default before v0.1.17.
// Saved configs that still hold it get the new default.
const oldBarkIcon = "https://raw.githubusercontent.com/router-for-me/Cli-Proxy-API-Management-Center/main/logo.jpg"

// Provider holds the per-provider monitoring and ignition switches.
type Provider struct {
	Monitor bool              `yaml:"monitor" json:"monitor"`
	Ignite  bool              `yaml:"ignite" json:"ignite"`
	Model   string            `yaml:"model" json:"model"`
	Groups  []string          `yaml:"groups,omitempty" json:"groups,omitempty"`
	Models  map[string]string `yaml:"models,omitempty" json:"models,omitempty"`
}

// Ignition holds the daily ignition window and failure protection settings.
type Ignition struct {
	Enabled                  bool `yaml:"enabled" json:"enabled"`
	StartHour                int  `yaml:"start_hour" json:"start_hour"`
	EndHour                  int  `yaml:"end_hour" json:"end_hour"`
	GraceSeconds             int  `yaml:"grace_seconds" json:"grace_seconds"`
	FailureRetrySeconds      int  `yaml:"failure_retry_seconds" json:"failure_retry_seconds"`
	MaxTransientFailures     int  `yaml:"max_transient_failures" json:"max_transient_failures"`
	FailureBackoffMultiplier int  `yaml:"failure_backoff_multiplier" json:"failure_backoff_multiplier"`
	PostSuccessHoldSeconds   int  `yaml:"post_success_hold_seconds" json:"post_success_hold_seconds"`
}

// ResetUpdates controls forwarding of the reset signals of one site.
type ResetUpdates struct {
	Enabled              bool `yaml:"enabled" json:"enabled"`
	PollSeconds          int  `yaml:"poll_seconds" json:"poll_seconds"`
	NotifyCurrentPending bool `yaml:"notify_current_pending" json:"notify_current_pending"`
}

// Recovery notification modes.
const (
	// RecoveryOff sends no recovery notification.
	RecoveryOff = "off"
	// RecoveryAll notifies every time a window resets.
	RecoveryAll = "all"
	// RecoveryAfterCritical notifies when a window resets after its remaining
	// quota fell to critical_threshold in the cycle that ended.
	RecoveryAfterCritical = "after_critical"
	// recoveryAfterExhausted is an older mode, read as RecoveryAfterCritical.
	recoveryAfterExhausted = "after_exhausted"
)

// Reset reminder modes.
const (
	// ReminderOff sends no reminder.
	ReminderOff = "off"
	// ReminderAll reminds before every reset.
	ReminderAll = "all"
	// ReminderHasRemaining reminds only when more than critical_threshold is left.
	ReminderHasRemaining = "has_remaining"
)

// WindowModes holds one notification mode for 5-hour windows and one for
// 7-day windows.
type WindowModes struct {
	FiveHour string `yaml:"five_hour" json:"five_hour"`
	SevenDay string `yaml:"seven_day" json:"seven_day"`
}

// For returns the mode for a 7-day window when sevenDay is true and for a
// 5-hour window otherwise.
func (m WindowModes) For(sevenDay bool) string {
	if sevenDay {
		return m.SevenDay
	}
	return m.FiveHour
}

// WindowHours holds lists of hours for 5-hour windows and for 7-day
// windows.
type WindowHours struct {
	FiveHour []float64 `yaml:"five_hour" json:"five_hour"`
	SevenDay []float64 `yaml:"seven_day" json:"seven_day"`
}

// For returns the hours for a 7-day window when sevenDay is true and for a
// 5-hour window otherwise.
func (h WindowHours) For(sevenDay bool) []float64 {
	if sevenDay {
		return h.SevenDay
	}
	return h.FiveHour
}

// Limits and defaults of reset_reminder_hours. A reminder must come before
// the reset and after the window started, so the hours stay inside the
// window with half an hour or an hour to spare on each side.
const (
	MaxReminderHours = 3
	minFiveHourLead  = 0.5
	maxFiveHourLead  = 4.5
	minSevenDayLead  = 1
	maxSevenDayLead  = 167
)

// DefaultResetReminderHours returns the default of reset_reminder_hours.
func DefaultResetReminderHours() WindowHours {
	return WindowHours{FiveHour: []float64{1}, SevenDay: []float64{24}}
}

// reminderHours limits hours to [minimum, maximum], drops values that are
// not finite and duplicates, and keeps the MaxReminderHours largest, largest
// first. An empty result yields fallback.
func reminderHours(hours []float64, minimum, maximum float64, fallback []float64) []float64 {
	out := make([]float64, 0, len(hours))
	for _, h := range hours {
		if !math.IsNaN(h) && !math.IsInf(h, 0) {
			out = append(out, math.Max(minimum, math.Min(h, maximum)))
		}
	}
	if len(out) == 0 {
		return fallback
	}
	// Sorted first, so that removing duplicates compares neighbors only.
	sort.Sort(sort.Reverse(sort.Float64Slice(out)))
	out = slices.Compact(out)
	if len(out) > MaxReminderHours {
		out = out[:MaxReminderHours]
	}
	return out
}

// Webhook is a user-defined HTTP endpoint that receives every notification.
// Placeholders such as {{title}} in URL, Headers and Body are filled per
// message; package notify lists them and checks the settings.
type Webhook struct {
	URL     string            `yaml:"url" json:"url"`
	Method  string            `yaml:"method" json:"method"`
	Headers map[string]string `yaml:"headers,omitempty" json:"headers,omitempty"`
	// Body is the request body. Empty sends the built-in JSON message.
	Body string `yaml:"body" json:"body"`
	// SuccessJSON lists top-level fields the JSON response must contain for
	// the delivery to count. Empty accepts any 2xx response.
	SuccessJSON map[string]any `yaml:"success_json,omitempty" json:"success_json,omitempty"`
}

// Config is the effective plugin configuration.
type Config struct {
	ConfigToken       string  `yaml:"config_token" json:"config_token"`
	BarkURL           string  `yaml:"bark_url" json:"bark_url"`
	BarkGroup         string  `yaml:"bark_group" json:"bark_group"`
	BarkIcon          string  `yaml:"bark_icon" json:"bark_icon"`
	Webhook           Webhook `yaml:"webhook" json:"webhook"`
	NoticeThreshold   float64 `yaml:"notice_threshold" json:"notice_threshold"`
	LowThreshold      float64 `yaml:"low_threshold" json:"low_threshold"`
	CriticalThreshold float64 `yaml:"critical_threshold" json:"critical_threshold"`
	// RecoveryNotify and ResetReminder hold one mode per window kind.
	RecoveryNotify WindowModes `yaml:"recovery_notify" json:"recovery_notify"`
	ResetReminder  WindowModes `yaml:"reset_reminder" json:"reset_reminder"`
	// LegacyNotifyRecovery and LegacyResetReminders are the switches that
	// RecoveryNotify and ResetReminder replace. Parse maps them when the new
	// key is absent.
	LegacyNotifyRecovery *bool `yaml:"notify_recovery,omitempty" json:"-"`
	LegacyResetReminders *bool `yaml:"notify_reset_reminders,omitempty" json:"-"`
	// ResetReminderHours lists how many hours before a reset the reset
	// reminder is sent, up to MaxReminderHours per window kind.
	ResetReminderHours WindowHours `yaml:"reset_reminder_hours" json:"reset_reminder_hours"`
	// Timezone is an IANA name such as Asia/Shanghai. When both Timezone and
	// TimezoneOffsetHours are empty, the plugin uses the time zone of the CPA
	// process.
	Timezone            string   `yaml:"timezone" json:"timezone"`
	TimezoneOffsetHours *float64 `yaml:"timezone_offset_hours,omitempty" json:"timezone_offset_hours,omitempty"`

	PollIntervalSeconds   int `yaml:"poll_interval_seconds" json:"poll_interval_seconds"`
	RequestTimeoutSeconds int `yaml:"request_timeout_seconds" json:"request_timeout_seconds"`
	PassiveSkipSeconds    int `yaml:"passive_skip_seconds" json:"passive_skip_seconds"`
	PassiveSkipMaxMinutes int `yaml:"passive_skip_max_minutes" json:"passive_skip_max_minutes"`

	CPABaseURL   string `yaml:"cpa_base_url" json:"cpa_base_url"`
	ModelsAPIKey string `yaml:"models_api_key" json:"models_api_key"`

	MCPEnabled bool   `yaml:"mcp_enabled" json:"mcp_enabled"`
	MCPListen  string `yaml:"mcp_listen" json:"mcp_listen"`
	MCPKey     string `yaml:"mcp_key" json:"mcp_key,omitempty"`
	MCPKeySet  bool   `yaml:"-" json:"mcp_key_set"`

	Ignition  Ignition            `yaml:"ignition" json:"ignition"`
	Providers map[string]Provider `yaml:"providers" json:"providers"`
	// CodexResetUpdates forwards Did Codex Reset, AgyResetUpdates Agy Reset.
	CodexResetUpdates ResetUpdates `yaml:"codex_reset_updates" json:"codex_reset_updates"`
	AgyResetUpdates   ResetUpdates `yaml:"agy_reset_updates" json:"agy_reset_updates"`

	HistoryRetentionDays int    `yaml:"history_retention_days" json:"history_retention_days"`
	DataDir              string `yaml:"data_dir" json:"data_dir"`

	// RememberChartFilters makes the page keep the chart's window, range
	// and order in the browser and restore them when it opens.
	RememberChartFilters bool `yaml:"remember_chart_filters" json:"remember_chart_filters"`
	// RememberChartExpanded makes the page keep the expanded multi-account
	// groups of the chart in the browser and restore them when it opens.
	RememberChartExpanded bool `yaml:"remember_chart_expanded" json:"remember_chart_expanded"`

	// HiddenGroups lists the quota groups the page does not show and that
	// send no quota notifications, as GroupID gives them, such as
	// "antigravity|Claude / GPT". They are still queried and recorded.
	HiddenGroups []string `yaml:"hidden_groups,omitempty" json:"hidden_groups,omitempty"`

	// AccountWeights maps a credential file name to the weight of the account
	// in the total of several accounts on the page. Accounts without one use
	// the default of their plan.
	AccountWeights map[string]float64 `yaml:"account_weights,omitempty" json:"account_weights,omitempty"`
	// AccountOrder lists credential file names in display order. Accounts
	// absent from the list follow the provider and account-name order.
	AccountOrder []string `yaml:"account_order" json:"account_order"`
}

// DefaultProvider returns the built-in settings for provider.
func DefaultProvider(provider string) Provider {
	p := providers.Lookup(provider)
	if p == nil {
		return Provider{}
	}
	out := Provider{Monitor: p.Monitor, Ignite: p.Ignite && p.Ignition != nil}
	if p.Ignition != nil {
		out.Groups = append([]string(nil), p.Ignition.DefaultGroups...)
	}
	return out
}

// Default returns the configuration used when a key is absent.
func Default() Config {
	defaults := make(map[string]Provider)
	for _, id := range providers.IDs() {
		defaults[id] = DefaultProvider(id)
	}
	return Config{
		BarkGroup:             "CPA",
		BarkIcon:              DefaultBarkIcon,
		NoticeThreshold:       50,
		LowThreshold:          20,
		CriticalThreshold:     10,
		RecoveryNotify:        WindowModes{FiveHour: RecoveryAfterCritical, SevenDay: RecoveryAll},
		ResetReminder:         WindowModes{FiveHour: ReminderOff, SevenDay: ReminderHasRemaining},
		ResetReminderHours:    DefaultResetReminderHours(),
		PollIntervalSeconds:   300,
		RequestTimeoutSeconds: 20,
		PassiveSkipSeconds:    60,
		PassiveSkipMaxMinutes: 30,
		CPABaseURL:            "http://127.0.0.1:8317",
		MCPListen:             "127.0.0.1:8318",
		Ignition: Ignition{
			Enabled:                  true,
			StartHour:                7,
			EndHour:                  22,
			GraceSeconds:             3,
			FailureRetrySeconds:      300,
			MaxTransientFailures:     3,
			FailureBackoffMultiplier: 3,
			PostSuccessHoldSeconds:   60,
		},
		Providers: defaults,
		CodexResetUpdates: ResetUpdates{
			Enabled:              false,
			PollSeconds:          300,
			NotifyCurrentPending: true,
		},
		AgyResetUpdates: ResetUpdates{
			Enabled:              false,
			PollSeconds:          300,
			NotifyCurrentPending: true,
		},
		HistoryRetentionDays: 40,
	}
}

// Parse reads the plugin YAML subtree on top of the defaults. Keys that CPA
// owns, such as enabled and priority, are ignored.
func Parse(raw []byte) (Config, error) {
	cfg := Default()
	if len(strings.TrimSpace(string(raw))) > 0 {
		if err := yaml.Unmarshal(raw, &cfg); err != nil {
			return Default(), fmt.Errorf("parse plugin config: %w", err)
		}
		var overlay struct {
			Providers      map[string]yaml.Node `yaml:"providers"`
			RecoveryNotify *yaml.Node           `yaml:"recovery_notify"`
			ResetReminder  *yaml.Node           `yaml:"reset_reminder"`
		}
		if err := yaml.Unmarshal(raw, &overlay); err != nil {
			return Default(), fmt.Errorf("parse plugin config: %w", err)
		}
		if overlay.RecoveryNotify == nil && cfg.LegacyNotifyRecovery != nil {
			cfg.RecoveryNotify = WindowModes{FiveHour: RecoveryOff, SevenDay: RecoveryOff}
			if *cfg.LegacyNotifyRecovery {
				cfg.RecoveryNotify = WindowModes{FiveHour: RecoveryAll, SevenDay: RecoveryAll}
			}
		}
		if overlay.ResetReminder == nil && cfg.LegacyResetReminders != nil {
			cfg.ResetReminder = WindowModes{FiveHour: ReminderOff, SevenDay: ReminderOff}
			if *cfg.LegacyResetReminders {
				cfg.ResetReminder = WindowModes{FiveHour: ReminderAll, SevenDay: ReminderAll}
			}
		}
		// Each provider block starts from its own defaults so that a partial
		// block such as {ignite: true} keeps the other keys.
		cfg.Providers = make(map[string]Provider)
		for _, id := range providers.IDs() {
			cfg.Providers[id] = DefaultProvider(id)
		}
		// A key written as the provider ID wins over an alias or another
		// spelling of the same provider, whatever the order in the file.
		names := make([]string, 0, len(overlay.Providers))
		for name := range overlay.Providers {
			names = append(names, name)
		}
		sort.SliceStable(names, func(i, j int) bool {
			return providerKeyRank(names[i]) < providerKeyRank(names[j]) ||
				providerKeyRank(names[i]) == providerKeyRank(names[j]) && names[i] < names[j]
		})
		for _, name := range names {
			node := overlay.Providers[name]
			key := strings.ToLower(strings.TrimSpace(name))
			if p := providers.Lookup(key); p != nil {
				key = p.ID
			}
			provider := DefaultProvider(key)
			if err := node.Decode(&provider); err != nil {
				return Default(), fmt.Errorf("parse providers.%s: %w", name, err)
			}
			cfg.Providers[key] = provider
		}
	}
	cfg.normalize()
	return cfg, nil
}

// providerKeyRank orders provider keys so that exact provider IDs come last.
func providerKeyRank(name string) int {
	if p := providers.Lookup(name); p != nil && p.ID == name {
		return 1
	}
	return 0
}

// MaxGraceSeconds bounds ignition.grace_seconds: an ignition is planned
// at a slot plus grace_seconds, and must go out within the slot's
// tolerance of 10 minutes less the minute left for the request
// (ignite.SendMargin).
const MaxGraceSeconds = 300

// MaxIgnitionWaitSeconds caps post_success_hold_seconds and
// failure_retry_seconds at a day. Ignition fires at most once per slot,
// so a longer wait means nothing, and a very long one would make
// ignite.Schedule walk through years of slots or overflow time.Duration.
const MaxIgnitionWaitSeconds = 86400

func clamp(value, minimum, maximum int) int {
	if value < minimum {
		return minimum
	}
	if maximum > minimum && value > maximum {
		return maximum
	}
	return value
}

// mode returns value when it is one of allowed and allowed[0], the off
// mode, otherwise.
func mode(value string, allowed ...string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	for _, candidate := range allowed {
		if value == candidate {
			return value
		}
	}
	return allowed[0]
}

// recoveryMode returns the recovery notification mode of value, reading
// the older after_exhausted as after_critical.
func recoveryMode(value string) string {
	if strings.EqualFold(strings.TrimSpace(value), recoveryAfterExhausted) {
		return RecoveryAfterCritical
	}
	return mode(value, RecoveryOff, RecoveryAll, RecoveryAfterCritical)
}

func (c *Config) normalize() {
	c.BarkURL = strings.TrimRight(strings.TrimSpace(c.BarkURL), "/")
	c.BarkGroup = strings.TrimSpace(c.BarkGroup)
	c.BarkIcon = strings.TrimSpace(c.BarkIcon)
	if c.BarkIcon == oldBarkIcon {
		c.BarkIcon = DefaultBarkIcon
	}
	c.Webhook.URL = strings.TrimSpace(c.Webhook.URL)
	c.Webhook.Method = strings.ToUpper(strings.TrimSpace(c.Webhook.Method))
	if c.Webhook.Method == "" {
		c.Webhook.Method = "POST"
	}
	c.CPABaseURL = strings.TrimRight(strings.TrimSpace(c.CPABaseURL), "/")
	if c.CPABaseURL == "" {
		c.CPABaseURL = "http://127.0.0.1:8317"
	}
	c.ModelsAPIKey = strings.TrimSpace(c.ModelsAPIKey)
	c.MCPListen = strings.TrimSpace(c.MCPListen)
	if c.MCPListen == "" {
		c.MCPListen = "127.0.0.1:8318"
	}
	c.MCPKey = strings.TrimSpace(c.MCPKey)
	c.MCPKeySet = false
	before := [3]float64{c.NoticeThreshold, c.LowThreshold, c.CriticalThreshold}
	threshold := func(value, fallback, maximum float64) float64 {
		if math.IsNaN(value) {
			value = fallback
		}
		return math.Max(0, math.Min(value, maximum))
	}
	c.NoticeThreshold = threshold(c.NoticeThreshold, 50, 100)
	c.LowThreshold = threshold(c.LowThreshold, 20, c.NoticeThreshold)
	c.CriticalThreshold = threshold(c.CriticalThreshold, 10, c.LowThreshold)
	after := [3]float64{c.NoticeThreshold, c.LowThreshold, c.CriticalThreshold}
	if before != after {
		log.Printf("lamplighter: normalized notice/low/critical thresholds from %v to %v", before, after)
	}
	c.DataDir = strings.TrimSpace(c.DataDir)
	c.Timezone = strings.TrimSpace(c.Timezone)
	if c.TimezoneOffsetHours != nil && !(*c.TimezoneOffsetHours >= -14 && *c.TimezoneOffsetHours <= 14) {
		c.TimezoneOffsetHours = nil
	}
	c.PollIntervalSeconds = clamp(c.PollIntervalSeconds, 60, 0)
	c.RequestTimeoutSeconds = clamp(c.RequestTimeoutSeconds, 5, 120)
	c.PassiveSkipSeconds = clamp(c.PassiveSkipSeconds, 0, 0)
	c.PassiveSkipMaxMinutes = clamp(c.PassiveSkipMaxMinutes, 0, 0)
	c.Ignition.StartHour = clamp(c.Ignition.StartHour, 0, 23)
	c.Ignition.EndHour = clamp(c.Ignition.EndHour, 0, 23)
	if c.Ignition.GraceSeconds > MaxGraceSeconds {
		log.Printf("lamplighter: ignition.grace_seconds %d is above %d, using %d", c.Ignition.GraceSeconds, MaxGraceSeconds, MaxGraceSeconds)
	}
	c.Ignition.GraceSeconds = clamp(c.Ignition.GraceSeconds, 0, MaxGraceSeconds)
	for _, wait := range []struct {
		name  string
		value *int
	}{{"failure_retry_seconds", &c.Ignition.FailureRetrySeconds}, {"post_success_hold_seconds", &c.Ignition.PostSuccessHoldSeconds}} {
		if *wait.value > MaxIgnitionWaitSeconds {
			log.Printf("lamplighter: ignition.%s %d is above %d, using %d", wait.name, *wait.value, MaxIgnitionWaitSeconds, MaxIgnitionWaitSeconds)
		}
	}
	c.Ignition.FailureRetrySeconds = clamp(c.Ignition.FailureRetrySeconds, 60, MaxIgnitionWaitSeconds)
	c.Ignition.MaxTransientFailures = clamp(c.Ignition.MaxTransientFailures, 1, 10)
	c.Ignition.FailureBackoffMultiplier = clamp(c.Ignition.FailureBackoffMultiplier, 1, 10)
	c.Ignition.PostSuccessHoldSeconds = clamp(c.Ignition.PostSuccessHoldSeconds, 15, MaxIgnitionWaitSeconds)
	c.CodexResetUpdates.PollSeconds = clamp(c.CodexResetUpdates.PollSeconds, 300, 0)
	c.AgyResetUpdates.PollSeconds = clamp(c.AgyResetUpdates.PollSeconds, 300, 0)
	c.HistoryRetentionDays = clamp(c.HistoryRetentionDays, 1, 365)
	c.RecoveryNotify.FiveHour = recoveryMode(c.RecoveryNotify.FiveHour)
	c.RecoveryNotify.SevenDay = recoveryMode(c.RecoveryNotify.SevenDay)
	c.ResetReminder.FiveHour = mode(c.ResetReminder.FiveHour, ReminderOff, ReminderAll, ReminderHasRemaining)
	c.ResetReminder.SevenDay = mode(c.ResetReminder.SevenDay, ReminderOff, ReminderAll, ReminderHasRemaining)
	hours := DefaultResetReminderHours()
	c.ResetReminderHours.FiveHour = reminderHours(c.ResetReminderHours.FiveHour, minFiveHourLead, maxFiveHourLead, hours.FiveHour)
	c.ResetReminderHours.SevenDay = reminderHours(c.ResetReminderHours.SevenDay, minSevenDayLead, maxSevenDayLead, hours.SevenDay)
	for name, provider := range c.Providers {
		provider.Model = strings.TrimSpace(provider.Model)
		c.Providers[name] = provider
	}
	c.HiddenGroups = hiddenGroups(c.HiddenGroups)
	// A weight must be a positive finite number; others are dropped, so the
	// account uses the default of its plan.
	for name, weight := range c.AccountWeights {
		if !(weight > 0) || math.IsInf(weight, 0) {
			delete(c.AccountWeights, name)
		}
	}
}

// Location returns the time zone used for display and the ignition window:
// timezone when set, then timezone_offset_hours, then the time zone of the
// CPA process (the official Docker image sets it from TZ).
func (c Config) Location() *time.Location {
	if c.Timezone != "" {
		if loc, err := time.LoadLocation(c.Timezone); err == nil {
			return loc
		}
	}
	if c.TimezoneOffsetHours != nil {
		hours := *c.TimezoneOffsetHours
		return time.FixedZone(fmt.Sprintf("UTC%+g", hours), int(hours*3600))
	}
	return time.Local
}

// GroupID identifies the quota group sourceLabel of provider across its
// accounts, as in hidden_groups and the page's expanded groups, such as
// "antigravity|Claude / GPT".
func GroupID(provider, sourceLabel string) string {
	return provider + "|" + sourceLabel
}

// hiddenGroups trims the entries of hidden_groups and drops empty ones and
// duplicates, keeping the first.
func hiddenGroups(ids []string) []string {
	var out []string
	for _, id := range ids {
		if id = strings.TrimSpace(id); id != "" && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// GroupHidden reports whether hidden_groups lists the quota group
// sourceLabel of provider.
func (c Config) GroupHidden(provider, sourceLabel string) bool {
	return sourceLabel != "" && slices.Contains(c.HiddenGroups, GroupID(provider, sourceLabel))
}

// Provider returns the settings for provider, falling back to its defaults.
func (c Config) Provider(name string) Provider {
	if provider, ok := c.Providers[name]; ok {
		return provider
	}
	return DefaultProvider(name)
}

// PollInterval returns the quota polling interval.
func (c Config) PollInterval() time.Duration {
	return time.Duration(c.PollIntervalSeconds) * time.Second
}

// RequestTimeout returns the timeout for one upstream HTTP request.
func (c Config) RequestTimeout() time.Duration {
	return time.Duration(c.RequestTimeoutSeconds) * time.Second
}
