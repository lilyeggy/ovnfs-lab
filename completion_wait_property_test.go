package main

// Property for fix 043d0f4 ("bounded completion's wait for a loading
// daemon"): a shell completion call must return within completeWait whether a
// daemon is absent or is listening but still loading its state; it must never
// block for the load and must report no result in either case. A call that
// finds no daemon must not wait at all.

import (
	"os"
	"testing"
	"time"

	"github.com/stencil-hq/ovnfs/admin"
	"github.com/stencil-hq/ovnfs/api"
)

func TestCompleteCallWaitBoundProperty(t *testing.T) {
	t.Run("absent daemon", func(t *testing.T) {
		state, err := os.MkdirTemp("", "ovnfs")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.RemoveAll(state) })
		c := &cli{state: state}
		start := time.Now()
		reply, ok := c.completeCall("ls", api.LsArgs{})
		if ok || reply != nil {
			t.Fatalf("completion from an absent daemon = %q, %v", reply, ok)
		}
		if waited := time.Since(start); waited > 100*time.Millisecond {
			t.Fatalf("absent daemon waited %s", waited)
		}
	})

	t.Run("loading daemon", func(t *testing.T) {
		state, err := os.MkdirTemp("", "ovnfs")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.RemoveAll(state) })
		l, err := admin.Listen(socketPath(state))
		if err != nil {
			t.Fatal(err)
		}
		go admin.NewServer().Serve(l)
		t.Cleanup(func() { l.Close() })
		c := &cli{state: state}
		start := time.Now()
		reply, ok := c.completeCall("ls", api.LsArgs{})
		waited := time.Since(start)
		if ok || reply != nil {
			t.Fatalf("completion from a loading daemon = %q, %v", reply, ok)
		}
		// The hello is never answered: the call must stop at completeWait,
		// not wait for the daemon to finish loading.
		if waited < completeWait {
			t.Fatalf("loading daemon returned after %s, want at least %s", waited, completeWait)
		}
		if waited > completeWait+2*time.Second {
			t.Fatalf("loading daemon waited %s, want about %s", waited, completeWait)
		}
	})
}
