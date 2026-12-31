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
)

func TestResetPageHistory(t *testing.T) {
	const records = `{"ok":true,"data":{"page":2,"total":23,"hasNext":true,"items":[
		{"id":"11","signalId":"s","signalVersion":2,"kind":"reset_scheduled","resetType":"global","scheduleState":"pending",
		 "announcedAt":"2026-12-31T04:00:00Z","effectiveAt":"2026-12-31T08:00:00Z","confidence":0,
		 "scheduleWindow":{"startAt":"2026-12-31T08:00:00Z","endAt":"2027-01-01T08:00:00Z"},
		 "text":"<img>","source":{"origin":"x","postId":"11","url":"https://other.example/"},
		 "scope":{"plans":["all"],"modelScope":"gemini","windows":["weekly"]}},
		{"id":"12","kind":"reset_completed","announcedAt":"2025-10-01T00:00:00Z","source":{"origin":"x","postId":"a/b"}},
		{"id":"manual:13","kind":"reset_completed","completedAt":"2025-09-01T00:00:00Z","resetType":"banked"}
	]}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.RawQuery != "kind=all&page=2&pageSize=10" || req.UserAgent() != "test" || req.Header.Get("Authorization") != "" {
			t.Errorf("unexpected request: %v", req)
		}
		io.WriteString(w, records)
	}))
	defer srv.Close()
	src := AgyReset
	src.RecordsURL = srv.URL + "?kind=all&page=1&pageSize=10"
	page, _, err := FetchResetPage(t.Context(), src, 2, srv.Client(), "test")
	if err != nil || !page.More || page.Total != 23 || len(page.Items) != 3 {
		t.Fatalf("page = %+v, err = %v", page, err)
	}
	p := page.Items[0]
	if p.ID != "s" || p.Version != 2 || p.Schedule == "" || p.State != "pending" || p.End.Sub(p.Start) != 24*time.Hour || p.Confidence == nil || *p.Confidence != 0 || p.Text != "<img>" || p.Post != "https://x.com/i/status/11" || p.Scope[LangZH] != "全局重置 · 全部套餐 · Gemini · 周额度" || !strings.Contains(p.Scope[LangEN], "weekly quota") {
		t.Errorf("schedule: %+v", p)
	}
	// 只有公告时刻时，不把它当作确切的完成时刻；没有公告的手动记录使用站点详情页。
	post, manual := page.Items[1], page.Items[2]
	if !post.Start.IsZero() || post.Announced.IsZero() || post.Confidence != nil || post.Post != "" || post.State != "completed" {
		t.Errorf("post: %+v", post)
	}
	if !manual.Banked || manual.Details[LangZH] != "https://agyreset.com/zh/history/1756684800000?event=13" || manual.Scope[LangZH] != "重置卡" {
		t.Errorf("manual: %+v", manual)
	}
	raw, _ := json.Marshal(page)
	if strings.Contains(string(raw), "other.example") || strings.Contains(string(raw), "0001-") {
		t.Errorf("unexpected fields: %s", raw)
	}
}

func TestResetPageStatus(t *testing.T) {
	for _, state := range []string{"pending", "elapsed", "unknown", "fulfilled"} {
		r := ResetRecord{"kind": "reset_scheduled", "id": "a", "scheduleState": state, "scheduleConstraint": "deadline", "effectiveAt": "2026-12-31T00:00:00Z"}
		item := resetItem(DidCodexReset, r)
		if state == "fulfilled" {
			if item.State != "completed" || !item.Start.IsZero() {
				t.Errorf("fulfilled: %+v", item)
			}
		} else if item.State != state || !item.Deadline || !item.End.Equal(item.Start) || item.End.IsZero() {
			t.Errorf("%s: %+v", state, item)
		}
	}
}

func TestResetPageChecksPagination(t *testing.T) {
	for _, data := range []string{`{"page":1,"items":[]}`, `{"page":2,"items":[],"hasNext":false}`, `{"page":1,"items":[],"hasNext":true}`, `{"page":1,"items":[null],"hasNext":false}`} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			io.WriteString(w, `{"ok":true,"data":`+data+`}`)
		}))
		src := DidCodexReset
		src.RecordsURL = srv.URL
		_, _, err := FetchResetPage(context.Background(), src, 1, srv.Client(), "test")
		srv.Close()
		if err == nil {
			t.Errorf("accepted %s", data)
		}
	}
}
