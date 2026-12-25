// Package notify sends notifications for quota changes, ignition pauses and
// reset signals (ResetSource) through Bark and a user-defined webhook.
package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/PosvdM/cpa-plugin-lamplighter/internal/egress"
)

// Levels accepted by Bark.
const (
	LevelActive        = "active"
	LevelTimeSensitive = "timeSensitive"
)

// Message kinds, sent to the webhook as {{kind}}.
const (
	KindQuota      = "quota"
	KindRecovery   = "recovery"
	KindReminder   = "reminder"
	KindCooldown   = "cooldown"
	KindCircuit    = "circuit"
	KindPlan       = "plan"
	KindCodexReset = "codex_reset"
	KindAgyReset   = "agy_reset"
	KindTest       = "test"
	// Credential problems and their end; see CredentialMessage.
	KindCredential   = "credential"
	KindSuspended    = "suspended"
	KindRateLimited  = "rate_limited"
	KindCredentialOK = "credential_ok"
)

// Message is one notification.
type Message struct {
	Kind    string
	Title   string
	Body    string
	Level   string
	JumpURL string
	// Label is the quota group the message is about, for the event log and
	// the webhook. It is not sent to Bark.
	Label string
	// Group is the key of the quota group the message is about, and Windows
	// the IDs of the windows of a recovery, for the event log only.
	Group   string
	Windows []string
}

// Sender delivers a message and reports whether the channel accepted it.
type Sender interface {
	Send(ctx context.Context, msg Message) error
}

// ErrNotConfigured means neither bark_url nor webhook.url is set, which turns
// notifications off: callers drop the message without logging a failure.
var ErrNotConfigured = errors.New("未配置推送渠道（bark_url 或 webhook.url）")

// Bark sends messages to a Bark server.
type Bark struct {
	URL       string
	Group     string
	Icon      string
	UserAgent string
	Client    *http.Client
}

// escape matches Python's urllib.parse.quote(value, safe=""): every byte
// except unreserved characters is percent-encoded, spaces as %20.
func escape(value string) string {
	return strings.ReplaceAll(url.QueryEscape(value), "+", "%20")
}

// Send delivers msg with a GET request: {url}/{title}/{body}?group&level&icon&url.
func (b *Bark) Send(ctx context.Context, msg Message) error {
	base := strings.TrimRight(strings.TrimSpace(b.URL), "/")
	if base == "" {
		return errors.New("未配置 bark_url")
	}
	params := url.Values{}
	if b.Group != "" {
		params.Set("group", b.Group)
	}
	level := msg.Level
	if level == "" {
		level = LevelActive
	}
	params.Set("level", level)
	if b.Icon != "" {
		params.Set("icon", b.Icon)
	}
	if msg.JumpURL != "" {
		params.Set("url", msg.JumpURL)
	}
	target := fmt.Sprintf("%s/%s/%s?%s", base, escape(msg.Title), escape(msg.Body), params.Encode())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return fmt.Errorf("Bark 请求无法创建: %w", unwrapURLError(err))
	}
	if b.UserAgent != "" {
		req.Header.Set("User-Agent", b.UserAgent)
	}
	resp, err := sameHostClient(b.Client, 20*time.Second).Do(req)
	if err != nil {
		// The *url.Error text holds the request URL with the device key.
		return fmt.Errorf("Bark 推送失败: %w", unwrapURLError(err))
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("Bark HTTP %d: %s", resp.StatusCode, truncate(string(raw), 200))
	}
	var payload struct {
		Code *int `json:"code"`
	}
	if json.Unmarshal(raw, &payload) == nil && payload.Code != nil && *payload.Code != 200 {
		return fmt.Errorf("Bark 返回 code=%d: %s", *payload.Code, truncate(string(raw), 200))
	}
	return nil
}

// unwrapURLError drops the request URL that *url.Error adds to the message,
// since push URLs carry keys and tokens.
func unwrapURLError(err error) error {
	var urlErr *url.Error
	for errors.As(err, &urlErr) {
		err = urlErr.Err
	}
	return err
}

func truncate(text string, n int) string {
	runes := []rune(text)
	if len(runes) <= n {
		return text
	}
	return string(runes[:n])
}

// sameHostClient is client, or a client with timeout when nil, that follows
// a redirect only on the same host (egress.SameHostRedirect): a redirect to
// another host would take the custom headers and the key in the URL along.
// A client with its own CheckRedirect is used as it is; client itself does
// not change.
func sameHostClient(client *http.Client, timeout time.Duration) *http.Client {
	if client == nil {
		client = &http.Client{Timeout: timeout}
	}
	if client.CheckRedirect != nil {
		return client
	}
	c := *client
	c.CheckRedirect = egress.SameHostRedirect
	return &c
}
