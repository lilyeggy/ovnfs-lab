package source

import (
	"fmt"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/stencil-hq/ovnfs/store"
)

// TestStatCacheRacyCutoffProperty generalizes the git racy-clean boundary:
// an entry is remembered iff its mtime is strictly older than cutoff-2s,
// whatever the path, size, inode or time. The cache reloads only the entries
// whose blob and mode still match the capture's tree.
func TestStatCacheRacyCutoffProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(0x52616379))
	st, err := store.Open(t.TempDir(), 0)
	if err != nil {
		t.Fatal(err)
	}
	paths := []string{"a", "dir/ü.txt", "dir/日本.md", "deep/dir/leaf", "z", "numbers/123"}
	tree, files := storedTree(t, st, paths...)
	cutoff := time.Unix(1_700_000_000, 700_000_000)
	for round := range 60 {
		entries := make(map[string]statEntry, len(paths))
		want := make(map[string]statEntry, len(paths))
		for _, p := range paths {
			// Straddle the cutoff-2s boundary to the nanosecond.
			delta := []int64{-2_000_000_001, -2_000_000_000, -1_999_999_999, 0}[rng.Intn(4)]
			e := statEntry{
				Size:  rng.Int63n(1 << 40),
				Mtime: cutoff.UnixNano() + delta,
				Ctime: rng.Int63n(1 << 30),
				Ino:   uint64(rng.Int63n(math.MaxInt64)),
				Mode:  files[p].Mode,
				OID:   files[p].ID,
			}
			entries[p] = e
			if delta < -2_000_000_000 {
				want[p] = e
			}
		}
		name := filepath.Join(t.TempDir(), fmt.Sprintf("stat-%d", round), "cache")
		if err := saveStatCache(name, tree, files, entries, cutoff, fmt.Sprintf("e-%d", round)); err != nil {
			t.Fatal(err)
		}
		got := loadStatCache(name, st)
		if got.Epoch != fmt.Sprintf("e-%d", round) || !reflect.DeepEqual(got.Entries, want) {
			t.Fatalf("round %d: loaded %+v, want %+v", round, got, want)
		}
	}
}

// TestStatCacheSaveIsolationProperty pins the fix that gave each cache save
// its own temp file: concurrent writers of the same path must each publish a
// complete cache, never ENOENT or a torn mix of two writers.
func TestStatCacheSaveIsolationProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(0x54656d70))
	const writers = 24
	st, err := store.Open(t.TempDir(), 0)
	if err != nil {
		t.Fatal(err)
	}
	paths := make([]string, 12)
	for i := range paths {
		paths[i] = fmt.Sprintf("file-%02d", i)
	}
	tree, files := storedTree(t, st, paths...)
	cutoff := time.Unix(1_700_000_000, 0)
	for round := range 12 {
		dir := t.TempDir()
		name := filepath.Join(dir, "cache")
		type result struct {
			epoch string
			err   error
		}
		results := make(chan result, writers)
		for w := range writers {
			epoch := fmt.Sprintf("w-%d-%d", round, w)
			entries := make(map[string]statEntry, len(paths))
			for _, p := range paths {
				entries[p] = statEntry{
					Size:  rng.Int63n(1 << 30),
					Mtime: cutoff.UnixNano() - 3_000_000_000,
					Ctime: int64(w),
					Ino:   uint64(w + 1),
					Mode:  files[p].Mode,
					OID:   files[p].ID,
				}
			}
			go func() {
				results <- result{epoch: epoch, err: saveStatCache(name, tree, files, entries, cutoff, epoch)}
			}()
		}
		ok := map[string]bool{}
		for range writers {
			r := <-results
			if r.err != nil {
				t.Fatalf("round %d save %s: %v", round, r.epoch, r.err)
			}
			ok[r.epoch] = true
		}
		got := loadStatCache(name, st)
		if !ok[got.Epoch] {
			t.Fatalf("round %d: published epoch %q from no writer", round, got.Epoch)
		}
		// Every entry in a published cache belongs to one writer: its ctime
		// equals that writer's id and its inode is ctime+1.
		for p, e := range got.Entries {
			if e.Ino != uint64(e.Ctime)+1 || e.Ctime < 0 || e.Ctime >= writers {
				t.Fatalf("round %d: %s has mixed writer data %+v", round, p, e)
			}
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), ".tmp") {
				t.Fatalf("round %d: leaked temp file %q", round, e.Name())
			}
		}
	}
}
