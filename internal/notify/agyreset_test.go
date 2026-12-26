package notify

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/PosvdM/cpa-plugin-lamplighter/internal/store"
)

// agyRecords answers as agyreset.com did on 2026-12-25, shortened to three
// of its records and to the fields read.
const agyRecords = `{"ok":true,"data":{"items":[
{"id":"2136233307503525904","kind":"reset_completed","resetType":"global","announcedAt":"2026-12-24T22:51:24.000Z","effectiveAt":null,"confidence":0.99,"scope":{"plans":["unknown"],"windows":["weekly"],"modelScope":"gemini","modelIds":[]},"scheduleWindow":null,"scheduleState":null,"completedAt":null},
{"id":"manual:2124968695445553600","kind":"reset_completed","resetType":"global","announcedAt":null,"effectiveAt":"2026-11-23T20:49:00.000Z","confidence":null,"scope":{"plans":["unknown"],"windows":["unknown"],"modelScope":"unknown","modelIds":[]},"scheduleWindow":null,"scheduleState":null,"completedAt":"2026-11-23T20:49:00.000Z"},
{"id":"2118855362518675720","kind":"reset_completed","resetType":"global","announcedAt":"2026-11-06T23:57:39.000Z","effectiveAt":null,"confidence":null,"scope":{"plans":["all"],"windows":["unknown"],"modelScope":"named","modelIds":["gemini","argon"]},"scheduleWindow":null,"scheduleState":null,"completedAt":null}
]}}`

func fetchAgyRecords(t *testing.T) []ResetRecord {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, agyRecords)
	}))
	defer server.Close()
	src := AgyReset
	src.RecordsURL = server.URL
	records, err := FetchResetRecords(context.Background(), src, server.Client(), "x")
	if err != nil || len(records) != 3 {
		t.Fatalf("got %d records, %v", len(records), err)
	}
	return records
}

func TestAgyResetMessage(t *testing.T) {
	records := fetchAgyRecords(t)
	msg := ResetMessage(AgyReset, records[0], time.UTC, LangZH)
	want := Message{
		Kind: KindAgyReset, Title: "✅ Antigravity 全局重置已完成", Level: LevelActive,
		Body:    "时间：12/24 周四 22:51\n置信度：99%\n模型：Gemini",
		JumpURL: "https://agyreset.com/zh/history/1798152684000",
	}
	if msg.Kind != want.Kind || msg.Title != want.Title || msg.Level != want.Level || msg.Body != want.Body || msg.JumpURL != want.JumpURL {
		t.Fatalf("got %+v\nwant %+v", msg, want)
	}
	msg = ResetMessage(AgyReset, records[2], time.UTC, LangEN)
	if msg.Title != "✅ Antigravity global reset done" || !strings.HasSuffix(msg.Body, "Plans: all plans\nModels: Gemini · argon") ||
		msg.JumpURL != "https://agyreset.com/history/1794009459000" {
		t.Fatalf("English message %+v", msg)
	}
	// Plans and models that are not known are left out, and a record without
	// announcedAt has no page to open.
	if msg = ResetMessage(AgyReset, records[1], time.UTC, LangZH); msg.Body != "时间：11/23 周一 20:49" || msg.JumpURL != "" {
		t.Fatalf("message of a manual record %+v", msg)
	}
	if msg = ResetMessage(AgyReset, ResetRecord{"id": "x"}, time.UTC, LangZH); msg.Body != "Agy Reset 发布了新的重置信号" {
		t.Fatalf("message of a record without details %+v", msg)
	}
}

func TestModelsLabel(t *testing.T) {
	for scope, want := range map[string]string{
		`{"modelScope":"all_models","modelIds":[]}`:  "全部模型",
		`{"modelScope":"third_party","modelIds":[]}`: "第三方模型",
		`{"modelScope":"named","modelIds":[]}`:       "",
		`{"modelScope":null}`:                        "",
		`{"plans":["all"]}`:                          "",
		`null`:                                       "",
	} {
		var value any
		if err := json.Unmarshal([]byte(scope), &value); err != nil {
			t.Fatal(err)
		}
		if got := modelsLabel(value, LangZH); got != want {
			t.Errorf("%s: got %q, want %q", scope, got, want)
		}
	}
}

// The first run marks the existing records as seen; one announced later is
// sent once.
func TestAgyResetFirstRunAndNewRecord(t *testing.T) {
	ctx, sender, root := context.Background(), &fakeSender{}, &store.ResetFeedState{}
	records := fetchAgyRecords(t)
	now := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	run := func(records []ResetRecord) int {
		return ProcessResetRecords(ctx, AgyReset, root, records, true, sender, time.UTC, LangZH, now)
	}
	if sent := run(records[1:]); sent != 0 {
		t.Fatalf("the first run sent %d", sent)
	}
	if sent := run(records); sent != 1 || sender.sent[0].Kind != KindAgyReset {
		t.Fatalf("sent %d: %+v", sent, sender.sent)
	}
	if sent := run(records); sent != 0 {
		t.Fatalf("sent %d again", sent)
	}
}

// A later post that only writes the scope of a sent schedule in another way
// is no update, nor is one that repeats a schedule sent by a version before
// 0.1.23, whose content ends with the plans.
func TestScopeWrittenDifferentlyIsNoUpdate(t *testing.T) {
	now := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	post := func(id, announced string, confidence float64, scope map[string]any) ResetRecord {
		return ResetRecord{"id": id, "kind": "reset_scheduled", "scheduleState": "pending", "resetType": "global",
			"effectiveAt": "2026-12-26T08:00:00Z", "announcedAt": announced, "confidence": confidence, "scope": scope}
	}
	named := func(ids ...any) map[string]any {
		return map[string]any{"plans": []any{"all"}, "modelScope": "named", "modelIds": ids}
	}
	process := func(src ResetSource, root *store.ResetFeedState, records ...ResetRecord) []Message {
		sender := &fakeSender{}
		ProcessResetRecords(context.Background(), src, root, records, true, sender, time.UTC, LangZH, now)
		return sender.sent
	}
	root := &store.ResetFeedState{}
	first := post("1", "2026-12-24T01:00:00Z", 0.9, named("gemini", "argon"))
	if sent := process(AgyReset, root, first); len(sent) != 1 {
		t.Fatalf("the schedule was sent %d times", len(sent))
	}
	reordered := post("2", "2026-12-24T02:00:00Z", 0.9, named("Argon", "gemini"))
	if sent := process(AgyReset, root, reordered, first); len(sent) != 0 {
		t.Fatalf("models in another order: %+v", sent)
	}
	surer := post("3", "2026-12-24T03:00:00Z", 0.95, named("argon", "gemini"))
	if sent := process(AgyReset, root, surer, reordered, first); len(sent) != 1 || sent[0].Title != "📅 Antigravity 全局重置排期更新" {
		t.Fatalf("another confidence: %+v", sent)
	}

	unknown := map[string]any{"plans": []any{"unknown"}}
	repeat := post("5", "2026-12-24T02:00:00Z", 0.9, unknown)
	old := &store.ResetFeedState{Initialized: true, SeenKeys: []string{"id:4"}, SentEvents: []store.SentEvent{{
		Key:         "event:global|2026-12-26T08:00:00Z|unknown|",
		AnnouncedAt: time.Date(2026, 12, 24, 1, 0, 0, 0, time.UTC).Unix(),
		Content:     "Expected: 12/26 08:00\nConfidence: 90%\nPlans: unknown",
	}}}
	if sent := process(DidCodexReset, old, repeat); len(sent) != 0 {
		t.Fatalf("a schedule sent by an older version: %+v", sent)
	}
	if sent := process(DidCodexReset, old, post("6", "2026-12-24T03:00:00Z", 0.95, unknown)); len(sent) != 1 {
		t.Fatalf("an update of a schedule sent by an older version was sent %d times", len(sent))
	}
}

// Schedules of different models at one time are different resets. The keys
// of Did Codex Reset, whose records have no models, are those kept in
// state.json by versions that forward it alone.
func TestKeysTellModelsApart(t *testing.T) {
	schedule := func(scope map[string]any) ResetRecord {
		return ResetRecord{"id": "manual:x", "kind": "reset_scheduled", "resetType": "global", "effectiveAt": "2026-12-26T08:00:00Z", "scope": scope}
	}
	gemini := schedule(map[string]any{"plans": []any{"all"}, "modelScope": "gemini"})
	others := schedule(map[string]any{"plans": []any{"all"}, "modelScope": "third_party"})
	if eventKey(gemini) == eventKey(others) || RecordKey(gemini) == RecordKey(others) {
		t.Fatal("the models are not in the keys")
	}
	codex := schedule(map[string]any{"plans": []any{"all"}})
	if got, want := eventKey(codex), "event:global|2026-12-26T08:00:00Z|all|"; got != want {
		t.Fatalf("event key %q, want %q", got, want)
	}
	if got, want := RecordKey(codex), "manual:reset_scheduled|global||2026-12-26T08:00:00Z|||all|"; got != want {
		t.Fatalf("record key %q, want %q", got, want)
	}
}
