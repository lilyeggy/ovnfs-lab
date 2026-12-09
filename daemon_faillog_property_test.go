package main

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stencil-hq/ovnfs/admin"
)

// TestAwaitDaemonQuotesLogProperty holds a hello as a daemon whose state load
// fails does, then drops it: the client that did not start that daemon must
// quote the last log lines (d5b3571). A dial that never reached a daemon is
// not "past the dial" and must not quote the log.
func TestAwaitDaemonQuotesLogProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(0x4441454d4f4e4c))
	for i := 0; i < 10; i++ {
		t.Run(fmt.Sprintf("held-hello-%d", i), func(t *testing.T) {
			// A short path: a Unix socket path is limited to about 100 bytes.
			state, err := os.MkdirTemp("", "ovnfs")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.RemoveAll(state) })
			marker := fmt.Sprintf("load failed: case %d token %08x", i, rng.Uint32())
			lines := make([]string, 0, 30)
			for n := 1 + rng.Intn(30); len(lines) < n; {
				lines = append(lines, fmt.Sprintf("log line %d: detail %d", len(lines), rng.Intn(1<<20)))
			}
			lines = append(lines, marker)
			if err := os.WriteFile(logPath(state), []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			l, err := admin.Listen(socketPath(state))
			if err != nil {
				t.Fatal(err)
			}
			go admin.NewServer().Serve(l)
			time.AfterFunc(100*time.Millisecond, func() { l.Close() })
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			client, err := awaitDaemon(ctx, state, nil)
			if err == nil {
				client.Close()
				t.Fatal("hello answered by a daemon that never loaded")
			}
			text := err.Error()
			if !strings.Contains(text, marker) {
				t.Fatalf("error without the daemon log: %v", err)
			}
			if !strings.Contains(text, socketPath(state)) {
				t.Fatalf("error without the socket: %v", err)
			}
		})
	}

	// A dial error names the socket but not a log the daemon never wrote to.
	t.Run("dial-error", func(t *testing.T) {
		state, err := os.MkdirTemp("", "ovnfs")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.RemoveAll(state) })
		marker := "did not write this: 6e6f6465616d6f6e"
		if err := os.WriteFile(logPath(state), []byte(marker+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := awaitDaemon(ctx, state, nil); err == nil {
			t.Fatal("dial succeeded without a listener")
		} else if strings.Contains(err.Error(), marker) {
			t.Fatalf("dial error quoted a log it never reached: %v", err)
		}
	})
}
