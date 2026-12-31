package engine

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestResetPageCache(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		fmt.Fprintf(w, `{"ok":true,"data":{"page":%s,"items":[{"kind":"reset_completed","id":"%d"}],"hasNext":true}}`, r.URL.Query().Get("page"), n)
	}))
	defer srv.Close()
	now := time.Now()
	e := New(Options{Now: func() time.Time { return now }})
	// 未启动后台转发。页面可独立查询，不改变通知或事件。
	for _, site := range e.resetPages {
		site.source.RecordsURL = srv.URL
	}
	read := func(source string, n, fresh int) {
		data, err := e.ResetPage(t.Context(), source, n)
		if err != nil || len(data.Items) != 1 || data.FreshFor != fresh {
			t.Errorf("%s page %d: %+v, %v", source, n, data, err)
		}
	}
	var group sync.WaitGroup
	for range 8 {
		group.Go(func() { read("codex", 1, 300) })
	}
	group.Wait()
	if hits.Load() != 1 {
		t.Fatalf("concurrent requests: %d", hits.Load())
	}
	now = now.Add(4 * time.Minute)
	read("codex", 1, 60)
	read("agy", 1, 300)
	read("codex", 2, 300)
	if hits.Load() != 3 {
		t.Fatalf("after cache hit and two misses: %d", hits.Load())
	}
	now = now.Add(time.Minute)
	read("codex", 1, 300)
	// 首屏改变，第二页即使没有到期也需要重读。
	read("codex", 2, 300)
	read("agy", 1, 240)
	if hits.Load() != 5 || len(e.events) != 0 {
		t.Fatalf("hits %d events %v", hits.Load(), e.events)
	}
}

// A plugin disabled in the CPA config reads nothing from the sites.
func TestResetPageWhileDisabled(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("read a site while disabled")
	}))
	defer srv.Close()
	e := New(Options{})
	e.enabled = false
	e.resetPages["codex"].source.RecordsURL = srv.URL
	if _, err := e.ResetPage(t.Context(), "codex", 1); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("err = %v", err)
	}
}

func TestResetPageBackoff(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			w.Header().Set("Retry-After", "120")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		fmt.Fprintf(w, `{"ok":true,"data":{"page":%s,"items":[],"hasNext":false}}`, r.URL.Query().Get("page"))
	}))
	defer srv.Close()
	now := time.Now()
	e := New(Options{Now: func() time.Time { return now }})
	e.resetPages["agy"].source.RecordsURL = srv.URL
	read := func(page int) error {
		_, err := e.ResetPage(t.Context(), "agy", page)
		return err
	}
	if read(1) == nil {
		t.Fatal("expected 429")
	}
	now = now.Add(time.Minute)
	if read(2) == nil || hits.Load() != 1 {
		t.Fatal("did not wait for Retry-After")
	}
	now = now.Add(time.Minute)
	if err := read(1); err != nil {
		t.Fatal(err)
	}
	for i := range resetPageBudget - 2 {
		if err := read(i + 2); err != nil {
			t.Fatal(err)
		}
	}
	if read(resetPageBudget) == nil || hits.Load() != resetPageBudget {
		t.Fatalf("unexpected hits: %d", hits.Load())
	}
	if err := read(1); err != nil {
		t.Fatalf("cached page: %v", err)
	}
	now = now.Add(time.Hour)
	if err := read(1); err != nil {
		t.Fatal(err)
	}
}

// Stopping the engine ends a waiting and a running read with ErrNotRunning, a
// canceled request with its own error. Neither counts as a failure of the
// site; any other failed read does.
func TestResetPageCancel(t *testing.T) {
	started := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page") == "9" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		started <- struct{}{}
		<-r.Context().Done()
	}))
	defer srv.Close()
	e := New(Options{})
	site := e.resetPages["codex"]
	site.source.RecordsURL = srv.URL
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	read := func(ctx context.Context) chan error {
		done := make(chan error, 1)
		go func() { _, err := e.ResetPage(ctx, "codex", 1); done <- err }()
		return done
	}
	running := func() {
		t.Helper()
		select {
		case <-started:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}

	request, leave := context.WithCancel(ctx)
	done := read(request)
	running()
	waiting, stop := context.WithCancel(ctx)
	stop()
	if _, err := e.ResetPage(waiting, "codex", 1); !errors.Is(err, context.Canceled) {
		t.Fatalf("waiting: %v", err)
	}
	leave()
	if err := <-done; !errors.Is(err, context.Canceled) || errors.Is(err, ErrNotRunning) || !site.retryAt.IsZero() {
		t.Fatalf("canceled during the request: %v, retry at %v", err, site.retryAt)
	}

	if _, err := e.ResetPage(ctx, "codex", 9); err == nil || errors.Is(err, ErrNotRunning) || errors.Is(err, context.Canceled) || site.retryAt.IsZero() {
		t.Fatalf("site error: %v, retry at %v", err, site.retryAt)
	}
	site.retryAt = time.Time{}

	done = read(ctx)
	running()
	queued := read(ctx)
	e.Stop(time.Second)
	for name, result := range map[string]chan error{"running": done, "queued": queued} {
		if err := <-result; !errors.Is(err, ErrNotRunning) {
			t.Fatalf("%s while stopping: %v", name, err)
		}
	}
	if !site.retryAt.IsZero() {
		t.Fatalf("stopping set a retry at %v", site.retryAt)
	}
}
