// Regression property for upstream fix d8338d7 ("hid cache files the folder
// changed after a checkout opened").
//
// Law: a virtual cache snapshot's cache paths show exactly the folder's
// entries that existed when the checkout opened and that the folder has not
// changed since; entries the folder rewrites, adds or removes afterwards stay
// out of the view, while ordinary local roots keep following the folder. The
// law is exercised over randomized rewrite/add/remove sequences, not one
// fixture.
package base

import (
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"path"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// TestFencedCacheShowsSnapshotProperty walks a fenced virtual snapshot through
// random folder changes and checks each cache entry against the fence while
// the local roots follow the folder live.
func TestFencedCacheShowsSnapshotProperty(t *testing.T) {
	rng := rand.New(rand.NewPCG(83, 5))
	repo, dir := repository(t)
	fencedDirs := []string{"target/a", "target/b", "node_modules/pkg"}
	var cacheFiles []string
	visible := map[string]string{}
	for _, d := range fencedDirs {
		for i := range 5 {
			p := path.Join(d, fmt.Sprintf("f%d.txt", i))
			writeTestFile(t, filepath.Join(dir, filepath.FromSlash(p)), "fence-"+p)
			cacheFiles = append(cacheFiles, p)
			visible[p] = "fence-" + p
		}
	}
	writeTestFile(t, filepath.Join(dir, ".env"), "local-0")
	writeTestFile(t, filepath.Join(dir, ".aws", "token"), "local-0")

	b, _ := createTestBase(t, repo, nil)
	c := b.TakeCaches(VirtualCachesPrefix + "fence")
	c.Wait()
	if c.fence.at == 0 {
		t.Fatal("fixture: virtual snapshot has no fence")
	}
	view := b.Bottom(c)
	time.Sleep(2 * time.Millisecond) // the folder's next writes move past the fence

	var newDirs []string
	check := func(stage string) {
		t.Helper()
		wantNames := map[string][]string{}
		for p, want := range visible {
			_, err := view.Lstat(p)
			if want == "" {
				if !os.IsNotExist(err) {
					t.Fatalf("%s: %s rewritten or added after the fence is visible (%v)", stage, p, err)
				}
				continue
			}
			if err != nil {
				t.Fatalf("%s: unchanged %s is absent: %v", stage, p, err)
			}
			if got := read(t, view, p); got != want {
				t.Fatalf("%s: %s = %q, want %q", stage, p, got, want)
			}
			wantNames[path.Dir(p)] = append(wantNames[path.Dir(p)], path.Base(p))
		}
		for _, d := range fencedDirs {
			want := wantNames[d]
			slices.Sort(want)
			if got := names(t, view, d); !slices.Equal(got, want) {
				t.Fatalf("%s: listing %s = %v, want %v", stage, d, got, want)
			}
		}
		for _, d := range newDirs {
			if _, err := view.Lstat(d); !os.IsNotExist(err) {
				t.Fatalf("%s: directory %s added after the fence is visible (%v)", stage, d, err)
			}
		}
		if got := read(t, view, ".env"); got != currentEnv(t, dir) {
			t.Fatalf("%s: .env = %q, want the folder's %q", stage, got, currentEnv(t, dir))
		}
	}
	check("opened")

	for round := range 40 {
		switch rng.IntN(3) {
		case 0: // rewrite an existing entry in place
			p := cacheFiles[rng.IntN(len(cacheFiles))]
			writeTestFile(t, filepath.Join(dir, filepath.FromSlash(p)), fmt.Sprintf("rewritten-%d-%s", round, p))
			visible[p] = ""
		case 1: // remove an entry
			p := cacheFiles[rng.IntN(len(cacheFiles))]
			if err := os.Remove(filepath.Join(dir, filepath.FromSlash(p))); err != nil && !errors.Is(err, fs.ErrNotExist) {
				t.Fatal(err)
			}
			visible[p] = ""
		default: // add a new entry beside an existing one
			p := path.Join(path.Dir(cacheFiles[rng.IntN(len(cacheFiles))]), fmt.Sprintf("added%d.txt", round))
			writeTestFile(t, filepath.Join(dir, filepath.FromSlash(p)), fmt.Sprintf("added-%d", round))
			visible[p] = ""
		}
		if round%10 == 0 { // a directory the folder made after the fence
			d := fmt.Sprintf("target/new%d", round)
			writeTestFile(t, filepath.Join(dir, filepath.FromSlash(d), "child"), fmt.Sprintf("child-%d", round))
			visible[d+"/child"] = ""
			newDirs = append(newDirs, d)
		}
		writeTestFile(t, filepath.Join(dir, ".env"), fmt.Sprintf("local-%d", round+1))
		writeTestFile(t, filepath.Join(dir, ".aws", fmt.Sprintf("added%d", round)), fmt.Sprintf("local-%d", round))
		check(fmt.Sprintf("round %d", round))
		if got := read(t, view, fmt.Sprintf(".aws/added%d", round)); got != fmt.Sprintf("local-%d", round) {
			t.Fatalf("round %d: added local root file = %q, want the folder's", round, got)
		}
	}
}
