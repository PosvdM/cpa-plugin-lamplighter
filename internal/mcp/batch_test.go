package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// slowBody delays the first read of the body.
type slowBody struct {
	io.Reader
	delay time.Duration
}

func (b *slowBody) Read(p []byte) (int, error) {
	time.Sleep(b.delay)
	b.delay = 0
	return b.Reader.Read(p)
}

// When the time of a batch is up, the call in progress is canceled, the
// calls after it are not run, and every request still gets its answer.
func TestBatchTimeoutAnswersEveryRequest(t *testing.T) {
	var calls []string
	s := New(backendFunc(func(ctx context.Context, name string, _ map[string]string) (any, error) {
		calls = append(calls, name)
		if name == "list_quotas" {
			return map[string]bool{"ok": true}, nil
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}), "test")
	s.key = "key"
	s.queryTimeout, s.batchTimeout = time.Second, 100*time.Millisecond
	defer s.Close()
	w := recordMCP(s, "["+strings.Join([]string{
		toolMessage(1, "list_quotas"),
		toolMessage(2, "get_quota_events"),
		toolMessage(3, "get_quota_history"),
		toolMessage(4, "refresh_quotas"),
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":5,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":6,"method":"missing"}`,
		toolMessage(7, "unknown_tool"),
		`{"jsonrpc":"1.0","id":8,"method":"ping"}`,
	}, ",")+"]")
	var results []struct {
		ID     *int `json:"id"`
		Result *struct {
			IsError bool `json:"isError"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
		Error *rpcError `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &results); err != nil || w.Code != http.StatusOK || len(results) != 8 {
		t.Fatalf("batch: %d %s", w.Code, w.Body)
	}
	if got := strings.Join(calls, " "); got != "list_quotas get_quota_events" {
		t.Fatalf("calls run: %s", got)
	}
	for i, want := range []string{`{"ok":true}`, context.DeadlineExceeded.Error(), errBatchTimeout.Error(), errBatchTimeout.Error()} {
		r := results[i]
		if r.ID == nil || *r.ID != i+1 || r.Result == nil || r.Result.IsError != (i > 0) || len(r.Result.Content) != 1 || r.Result.Content[0].Text != want {
			t.Errorf("answer %d, want %q: %s", i+1, want, w.Body)
		}
	}
	if r := results[4]; r.ID == nil || *r.ID != 5 || r.Result == nil || r.Error != nil {
		t.Errorf("ping: %s", w.Body)
	}
	for i, want := range []int{-32601, -32602, -32600} {
		if r := results[5+i]; r.Error == nil || r.Error.Code != want {
			t.Errorf("protocol error %d, want %d: %s", 6+i, want, w.Body)
		}
	}
	if len(s.toolSlots) != 0 {
		t.Error("the batch kept a concurrency slot")
	}
}

// The time of a batch includes reading the request, as the write timeout
// of the listener does. A single call is bounded by its own timeout only.
func TestBatchTimeoutCountsReadingTheRequest(t *testing.T) {
	const delay = 300 * time.Millisecond
	for _, batch := range []bool{true, false} {
		var remaining time.Duration
		s := New(backendFunc(func(ctx context.Context, _ string, _ map[string]string) (any, error) {
			deadline, _ := ctx.Deadline()
			remaining = time.Until(deadline)
			return map[string]bool{"ok": true}, nil
		}), "test")
		s.key = "key"
		s.batchTimeout = 10 * time.Second
		body := toolMessage(1, "refresh_quotas")
		if batch {
			body = "[" + body + "]"
		}
		req := httptest.NewRequest(http.MethodPost, "/mcp", &slowBody{strings.NewReader(body), delay})
		req.Header.Set("Authorization", "Bearer key")
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.serveHTTP(w, req)
		s.Close()
		if !bytes.Contains(w.Body.Bytes(), []byte(`"content"`)) {
			t.Fatalf("batch %v: %s", batch, w.Body)
		}
		if batch && (remaining > s.batchTimeout-delay || remaining < s.batchTimeout-5*time.Second) {
			t.Errorf("batch: %s left", remaining)
		}
		if !batch && remaining < s.refreshTimeout-5*time.Second {
			t.Errorf("single call: %s left", remaining)
		}
	}
}

// A refresh in a batch has its full time, and the batch ends in time for
// its answer to be written.
func TestBatchTimeoutFitsTheListener(t *testing.T) {
	s := New(&fakeBackend{}, "test")
	defer s.Close()
	s.Configure(true, "127.0.0.1:0", "key")
	if s.http == nil {
		t.Fatalf("listener failed: %+v", s.State())
	}
	if s.batchTimeout <= s.refreshTimeout || s.batchTimeout >= s.http.WriteTimeout {
		t.Fatalf("batch %s, refresh %s, write %s", s.batchTimeout, s.refreshTimeout, s.http.WriteTimeout)
	}
}
