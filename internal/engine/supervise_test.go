package engine

import (
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/PosvdM/cpa-plugin-lamplighter/internal/store"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/pluginapi"
)

// panicOnceHost panics on the first read of the account list.
type panicOnceHost struct {
	*fakeHost
	calls atomic.Int32
}

func (p *panicOnceHost) AuthList() ([]pluginapi.HostAuthFileEntry, error) {
	if p.calls.Add(1) == 1 {
		panic("boom")
	}
	return p.fakeHost.AuthList()
}

// shortDelays makes the loop start, restart and retry the lock at once.
func shortDelays(t *testing.T) {
	t.Helper()
	startup, restart, retry := startupDelay, restartDelay, lockRetryPeriod
	startupDelay, restartDelay, lockRetryPeriod = time.Millisecond, 10*time.Millisecond, 10*time.Millisecond
	t.Cleanup(func() { startupDelay, restartDelay, lockRetryPeriod = startup, restart, retry })
}

func waitFor(t *testing.T, what string, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !done() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// The loop runs again after a panic: the run that ended releases the
// instance lock, which the next one takes.
func TestSuperviseRunsAgainAfterPanic(t *testing.T) {
	shortDelays(t)
	c := &clock{t: slotDay(12, 30, 0, 0)}
	h := standardHost(c)
	e, _ := newTestEngine(t, h, c)
	cfg := e.config()
	cfg.ModelsAPIKey = ""
	cfg.Ignition.Enabled = false
	e.Configure(cfg, nil)
	host := &panicOnceHost{fakeHost: h}
	e.host = host
	e.Start()
	t.Cleanup(func() { e.Stop(10 * time.Second) })
	waitFor(t, "a query after the panic", func() bool { return host.calls.Load() > 1 })
	if s := e.Status(); s.LockError != "" || !s.Running {
		t.Fatalf("running %v, lock error %q", s.Running, s.LockError)
	}
}

// changePanicHost changes the state and then panics, as a round does that
// panics after it sent a notification.
type changePanicHost struct {
	*fakeHost
	change func()
}

func (p *changePanicHost) AuthList() ([]pluginapi.HostAuthFileEntry, error) {
	p.change()
	panic("boom")
}

// A run that panics saves what it has recorded, so the next one does not
// send the same notifications again.
func TestRunPanicSavesTheState(t *testing.T) {
	shortDelays(t)
	c := &clock{t: slotDay(12, 30, 0, 0)}
	h := standardHost(c)
	e, _ := newTestEngine(t, h, c)
	cfg := e.config()
	cfg.ModelsAPIKey = ""
	cfg.Ignition.Enabled = false
	e.Configure(cfg, nil)
	e.host = &changePanicHost{fakeHost: h, change: func() { e.state.Target("claude:x:y").LastSuccessEpoch = 200 }}
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("no panic")
			}
		}()
		e.run()
	}()
	state, _, err := (&store.StateFile{Path: filepath.Join(e.resolveDataDir(cfg), "state.json")}).Load()
	if err != nil {
		t.Fatal(err)
	}
	if got := state.Target("claude:x:y").LastSuccessEpoch; got != 200 {
		t.Fatalf("last success %v, want the 200 recorded before the panic", got)
	}
}

// An engine that waits for the instance lock reads state.json only once it
// has it, so it does not save an older state over what the holder saved
// meanwhile.
func TestStateIsReadUnderTheInstanceLock(t *testing.T) {
	shortDelays(t)
	c := &clock{t: slotDay(12, 30, 0, 0)}
	h := standardHost(c)
	e, _ := newTestEngine(t, h, c)
	cfg := e.config()
	cfg.ModelsAPIKey = ""
	cfg.Ignition.Enabled = false
	e.Configure(cfg, nil)
	dir := e.resolveDataDir(cfg)
	lock, ok, err := store.TryLock(filepath.Join(dir, "instance.lock"))
	if err != nil || !ok {
		t.Fatalf("lock: %v %v", ok, err)
	}
	file := &store.StateFile{Path: filepath.Join(dir, "state.json")}
	save := func(epoch float64) {
		t.Helper()
		state, _, err := file.Load()
		if err != nil {
			t.Fatal(err)
		}
		state.Target("claude:x:y").LastSuccessEpoch = epoch
		if err := file.Save(state); err != nil {
			t.Fatal(err)
		}
	}
	save(100)
	e.Start()
	t.Cleanup(func() { e.Stop(10 * time.Second) })
	waitFor(t, "the engine to wait for the lock", func() bool { return e.Status().LockError != "" })
	save(200)
	lock.Release()
	waitFor(t, "the engine to run", func() bool { return !e.Status().LastPoll.IsZero() })
	e.Stop(10 * time.Second)
	state, _, err := file.Load()
	if err != nil {
		t.Fatal(err)
	}
	if got := state.Target("claude:x:y").LastSuccessEpoch; got != 200 {
		t.Fatalf("last success %v, want the 200 the holder saved", got)
	}
}
