package engine

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/PosvdM/cpa-plugin-lamplighter/internal/config"
	"github.com/PosvdM/cpa-plugin-lamplighter/internal/notify"
)

type resetSender struct{ sent []notify.Message }

func (s *resetSender) Send(_ context.Context, msg notify.Message) error {
	s.sent = append(s.sent, msg)
	return nil
}

func TestNextFeedOfTheSitesThatAreOn(t *testing.T) {
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	feeds := resetFeeds(now)
	feeds[1].next = now.Add(-time.Minute)
	cfg := config.Default()
	if got := nextFeed(cfg, feeds); !got.IsZero() {
		t.Fatalf("both off: %v", got)
	}
	cfg.CodexResetUpdates.Enabled = true
	if got := nextFeed(cfg, feeds); !got.Equal(now) {
		t.Fatalf("Did Codex Reset on: %v", got)
	}
	cfg.AgyResetUpdates.Enabled = true
	if got := nextFeed(cfg, feeds); !got.Equal(now.Add(-time.Minute)) {
		t.Fatalf("both on: %v", got)
	}
}

// Each site keeps its own records: the same ID on both is news on both, and
// each records an event of its own. Sites due together are read together.
func TestResetFeedsAreKeptApart(t *testing.T) {
	c := &clock{t: time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)}
	e, _ := newTestEngine(t, standardHost(c), c)
	sender := &resetSender{}
	e.alerts = &notify.Alerts{Sender: sender}
	items := ""
	// Each answer waits for the request of the other site.
	var both sync.WaitGroup
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		both.Done()
		both.Wait()
		io.WriteString(w, `{"ok":true,"data":{"items":[`+items+`]}}`)
	}))
	defer server.Close()
	feeds := resetFeeds(c.t)
	for _, feed := range feeds {
		feed.source.RecordsURL = server.URL
	}
	cfg := e.config()
	cfg.CodexResetUpdates.Enabled, cfg.AgyResetUpdates.Enabled = true, true
	poll := func() {
		both.Add(2)
		e.pollResetFeeds(context.Background(), cfg, feeds, c.t)
		for _, feed := range feeds {
			if !feed.next.After(c.t) {
				t.Fatalf("%s is still due", feed.source.Name)
			}
		}
		c.t = c.t.Add(5 * time.Minute)
	}
	poll()
	items = `{"id":"1","kind":"reset_completed","resetType":"global","announcedAt":"2026-12-25T11:00:00Z"}`
	poll()
	poll()
	if len(sender.sent) != 2 || sender.sent[0].Kind != notify.KindCodexReset || sender.sent[1].Kind != notify.KindAgyReset {
		t.Fatalf("sent %+v", sender.sent)
	}
	if e.state.CodexReset == nil || e.state.AgyReset == nil || e.state.CodexReset == e.state.AgyReset ||
		len(e.state.CodexReset.SeenKeys) != 1 || len(e.state.AgyReset.SeenKeys) != 1 {
		t.Fatalf("state %+v, %+v", e.state.CodexReset, e.state.AgyReset)
	}
	var signals []string
	for _, ev := range e.events {
		if ev.Kind != "notify" {
			signals = append(signals, ev.Kind+" "+ev.Label+" "+ev.Params["count"])
		}
	}
	slices.Sort(signals)
	if want := []string{"agy_reset Agy Reset 1", "codex_reset Did Codex Reset 1"}; !slices.Equal(signals, want) {
		t.Fatalf("events %q, want %q", signals, want)
	}

	// Only the site that is on is read.
	cfg.CodexResetUpdates.Enabled = false
	both.Add(1)
	codexNext := feeds[0].next
	e.pollResetFeeds(context.Background(), cfg, feeds, c.t)
	if !feeds[0].next.Equal(codexNext) || !feeds[1].next.After(c.t) {
		t.Fatalf("next %v, %v", feeds[0].next, feeds[1].next)
	}
}
