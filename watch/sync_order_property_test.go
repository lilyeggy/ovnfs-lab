//go:build darwin && cgo

package watch

import (
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"
)

// TestSyncReportsEveryEarlierWriteProperty writes a random batch of files and
// calls Sync: every path written before the call must already have reached fn
// when Sync returns. On macOS the marker used to be signalled mid-batch, before
// the batch's earlier events were reported, so Sync could drain without them
// (cb607c7).
func TestSyncReportsEveryEarlierWriteProperty(t *testing.T) {
	var r recorder
	w := start(t, r.fn)
	dir := tempDir(t)
	add(t, w, dir)
	rng := rand.New(rand.NewSource(0x53594e43444152))
	for round := 0; round < 40; round++ {
		if err := w.Sync(); err != nil {
			t.Fatalf("round %d: sync before writes: %v", round, err)
		}
		r.reset()
		var written []string
		for j, n := 0, 1+rng.Intn(3); j < n; j++ {
			p := fmt.Sprintf("%s/round%02d-%d-%08x", dir, round, j, rng.Uint32())
			write(t, p, strings.Repeat("x", 1+rng.Intn(64)))
			written = append(written, p)
		}
		if err := w.Sync(); err != nil {
			t.Fatalf("round %d: sync after writes: %v", round, err)
		}
		got := r.snapshot()
		for _, p := range written {
			if !slices.Contains(got, p) {
				t.Fatalf("round %d: %s written before Sync was not reported; got %q", round, p, got)
			}
		}
	}
}
