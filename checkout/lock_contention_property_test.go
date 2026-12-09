package checkout

// Property for fix 300dd9a ("waited for the state lock and made stop take the
// start lock"): lockState must never hand the state lock to two callers at
// once, must hand it over after the holder releases it, and must give up with
// the documented error once lockWait has passed while the holder keeps it. The
// domain is a deterministic schedule of hold and arrival delays, including a
// waiter that arrives before and after the holder.

import (
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type lockResult struct {
	f   *os.File
	err error
}

func TestLockStateContentionProperty(t *testing.T) {
	saved := lockWait
	lockWait = 5 * time.Second
	t.Cleanup(func() { lockWait = saved })

	schedule := []struct {
		hold    time.Duration
		arrive  time.Duration
		release time.Duration // when the holder releases, from the start
	}{
		{0, 0, 0},
		{10 * time.Millisecond, 0, 10 * time.Millisecond},
		{20 * time.Millisecond, 5 * time.Millisecond, 20 * time.Millisecond},
		{40 * time.Millisecond, 40 * time.Millisecond, 40 * time.Millisecond},
		{50 * time.Millisecond, 5 * time.Millisecond, 50 * time.Millisecond},
		{5 * time.Millisecond, 30 * time.Millisecond, 5 * time.Millisecond},
	}
	for i, sc := range schedule {
		state := t.TempDir()
		var holders atomic.Int32
		var overlap atomic.Bool
		acquire := func() lockResult {
			f, err := lockState(state)
			if err == nil && holders.Add(1) != 1 {
				overlap.Store(true)
			}
			return lockResult{f, err}
		}

		first := acquire()
		if first.err != nil {
			t.Fatalf("case %d: first lockState: %v", i, first.err)
		}
		start := time.Now()
		waiter := make(chan lockResult, 1)
		go func() {
			time.Sleep(sc.arrive)
			waiter <- acquire()
		}()
		time.Sleep(sc.release)
		holders.Add(-1)
		if err := first.f.Close(); err != nil {
			t.Fatalf("case %d: holder close: %v", i, err)
		}
		got := <-waiter
		if got.err != nil {
			t.Fatalf("case %d: waiter lockState: %v", i, got.err)
		}
		holders.Add(-1)
		if err := got.f.Close(); err != nil {
			t.Fatalf("case %d: waiter close: %v", i, err)
		}
		if overlap.Load() {
			t.Fatalf("case %d: two holders at once", i)
		}
		if waited := time.Since(start); waited < sc.release {
			t.Fatalf("case %d: waiter returned after %s, before the holder's %s", i, waited, sc.release)
		}
	}
}

// TestLockStateTimeoutProperty: with the lock held for longer than lockWait,
// every waiter fails at the bound, names the wait, and leaves the holder's
// lock intact and still exclusive.
func TestLockStateTimeoutProperty(t *testing.T) {
	saved := lockWait
	lockWait = 120 * time.Millisecond
	t.Cleanup(func() { lockWait = saved })

	state := t.TempDir()
	holder, err := lockState(state)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Close()
	for i := 0; i < 3; i++ {
		start := time.Now()
		f, err := lockState(state)
		if err == nil {
			f.Close()
			t.Fatalf("round %d: took a held lock", i)
		}
		if waited := time.Since(start); waited < lockWait {
			t.Fatalf("round %d: gave up after %s, want at least %s", i, waited, lockWait)
		}
		msg := err.Error()
		if !strings.Contains(msg, "already open") || !strings.Contains(msg, lockWait.String()) {
			t.Fatalf("round %d: error %q, want already open and waited %s", i, msg, lockWait)
		}
	}
	// The failures did not release or weaken the holder's lock.
	if f, err := lockState(state); err == nil {
		f.Close()
		t.Fatal("holder's lock was released by a waiter's timeout")
	}
}
