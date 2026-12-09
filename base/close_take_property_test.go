// Regression property for upstream fix 208984f ("ended a cache snapshot's take
// before closing its files").
//
// Law: Base.Close does not return while a cache snapshot's background take is
// still running, and returns once every take has ended. The law is exercised
// over bounded random snapshot counts and local-root sizes; the take is held
// inside DiscardTree (before it copies) so the invariant is checked without a
// timing race.
package base

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stencil-hq/ovnfs/source"
)

// TestCloseWaitsForTakeProperty blocks each snapshot's take in DiscardTree,
// starts Close, and checks Close stays pending until the takes are released.
func TestCloseWaitsForTakeProperty(t *testing.T) {
	rng := rand.New(rand.NewPCG(97, 3))
	for trial := range 4 {
		repo, dir := repository(t)
		snapshots := 1 + rng.IntN(3)
		for i := range rng.IntN(8) {
			writeTestFile(t, filepath.Join(dir, ".aws", fmt.Sprintf("f%d", i)), fmt.Sprintf("local-%d-%d", trial, i))
		}
		entered := make(chan struct{}, snapshots)
		release := make(chan struct{})
		b, config := createTestBase(t, repo, func(c *Config, _ *source.Options) {
			c.DiscardTree = func(path, _ string) error {
				entered <- struct{}{}
				<-release
				return os.RemoveAll(path)
			}
		})

		ids := make([]string, snapshots)
		for i := range ids {
			ids[i] = fmt.Sprintf("take-%d-%d", trial, i)
			if err := os.MkdirAll(filepath.Join(config.StateDir, cachesDir, ids[i], treeDir), 0o700); err != nil {
				t.Fatal(err)
			}
			b.TakeCaches(ids[i])
		}
		for range ids {
			select {
			case <-entered:
			case <-time.After(5 * time.Second):
				t.Fatalf("trial %d: a take did not reach DiscardTree", trial)
			}
		}

		closed := make(chan error, 1)
		go func() { closed <- b.Close() }()
		select {
		case err := <-closed:
			t.Fatalf("trial %d: Close returned while %d takes were blocked: %v", trial, snapshots, err)
		case <-time.After(150 * time.Millisecond):
		}
		close(release)
		select {
		case err := <-closed:
			if err != nil {
				t.Fatalf("trial %d: Close after the takes ended: %v", trial, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("trial %d: Close did not return after the takes ended", trial)
		}
	}
}
