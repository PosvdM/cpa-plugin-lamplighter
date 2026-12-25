package engine

import (
	"context"
	"strconv"
	"sync"
	"testing"
	"time"
)

// Status and the MCP tools run outside the loop, which owns e.state: they
// never read e.state, whose maps the loop writes meanwhile. Run
// with -race, as CI does; without it, a write to e.state.Scheduler from a
// reader can still crash the test with Go's concurrent map check.
func TestStatusAndToolsDoNotTouchTheLoopsState(t *testing.T) {
	c := &clock{t: time.Date(2026, 12, 14, 16, 40, 0, 0, shanghai)}
	e, _ := newTestEngine(t, standardHost(c), c)
	ctx := context.Background()
	e.poll(ctx, e.config(), c.t, "", false)
	const key = "claude:3:claude:main"
	e.refreshTargets(e.config())
	e.mu.Lock()
	e.running, e.lastPoll = true, c.t
	e.mu.Unlock()
	b := NewMCPBackend(e)

	stop := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				_ = e.Status()
				if _, err := b.CallTool(context.Background(), "list_quotas", map[string]string{}); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	// The loop's own work on e.state: targets come and go.
	for i := 0; i < 2000; i++ {
		delete(e.state.Scheduler, key)
		e.state.Target("loop:" + strconv.Itoa(i%50)).LastAttemptEpoch = float64(i)
		e.state.Target(key)
		if i%100 == 0 {
			e.refreshTargets(e.config())
		}
	}
	close(stop)
	wg.Wait()
}
