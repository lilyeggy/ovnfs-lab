//go:build darwin || linux

package admin

// Property for fix 7951531 ("serialized listens that replace a stale socket"):
// any number of servers starting together on one stale socket yield exactly
// one listener, and the socket that listener bound stays connectable. The
// bounded domain is a fixed-seed range of concurrent server counts across
// repeated stale-socket rounds.

import (
	"math/rand"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// makeStaleSocket leaves a bound-then-closed unix socket at path that does
// not unlink itself, as a daemon that died leaves one.
func makeStaleSocket(t *testing.T, path string) {
	t.Helper()
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	l.SetUnlinkOnClose(false)
	l.Close()
}

func TestListenConcurrentStaleSocketProperty(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sock")
	rng := rand.New(rand.NewSource(3109))
	makeStaleSocket(t, path)
	for round := 0; round < 100; round++ {
		count := 2 + rng.Intn(7)
		start := make(chan struct{})
		won := make(chan net.Listener, count)
		var wg sync.WaitGroup
		for range count {
			wg.Go(func() {
				<-start
				if l, err := Listen(path); err == nil {
					won <- l
				}
			})
		}
		close(start)
		wg.Wait()
		close(won)

		var listeners []net.Listener
		for l := range won {
			listeners = append(listeners, l)
		}
		if len(listeners) != 1 {
			for _, l := range listeners {
				l.Close()
			}
			t.Fatalf("round %d: %d of %d servers listened on one stale socket, want 1", round, len(listeners), count)
		}
		l := listeners[0]
		if conn, err := net.Dial("unix", path); err != nil {
			l.Close()
			t.Fatalf("round %d: the listening socket is not connectable: %v", round, err)
		} else {
			conn.Close()
		}
		info, err := os.Stat(path + ".lock")
		if err != nil || info.Mode().Perm() != 0o600 {
			l.Close()
			t.Fatalf("round %d: lock file: %v, mode %v; want 0600", round, err, info)
		}
		// Keep the socket for the next round's stale file.
		l.(*net.UnixListener).SetUnlinkOnClose(false)
		l.Close()
	}
}
