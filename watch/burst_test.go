package watch

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestBurstCost reports what a burst of writes costs at the stream's latency:
// how many callbacks it takes and how long the watcher is busy. It is the
// other side of lowering latency, which is what makes Sync fast.
func TestBurstCost(t *testing.T) {
	if testing.Short() {
		t.Skip("writes 2000 files")
	}
	for _, n := range []int{500, 2000} {
		t.Run(fmt.Sprintf("files=%d", n), func(t *testing.T) {
			var batches, changes int
			var busy time.Duration
			w, err := New(func(cs []Change) {
				start := time.Now()
				batches++
				changes += len(cs)
				busy += time.Since(start)
			})
			if err != nil {
				t.Fatal(err)
			}
			defer w.Close()
			dir := t.TempDir()
			if err := w.Add(dir); err != nil {
				t.Fatal(err)
			}
			if err := w.Sync(); err != nil {
				t.Fatal(err)
			}

			start := time.Now()
			for i := range n {
				if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%d", i)), []byte("x"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if err := w.Sync(); err != nil {
				t.Fatal(err)
			}
			t.Logf("%d files: %v wall, %d callbacks, %d changes, %v in callback",
				n, time.Since(start).Round(time.Millisecond), batches, changes, busy.Round(time.Microsecond))
		})
	}
}
