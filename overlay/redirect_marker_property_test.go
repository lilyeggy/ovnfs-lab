// Regression property for upstream fix 36b4dcd ("marked memory files below a
// redirected directory instead of spilling them").
//
// Law: when a directory that a lower level holds is renamed with a redirect,
// each memory file at or below it that shadows a lower name leaves a deletion
// marker on disk instead of spilling its data. Before it spills, a crash view
// shows neither the lower name nor an empty name under the new path; after
// Flush the memory bytes are there, and no mark survives. A rename that fails
// before the destination's parent exists writes no marker at all. The law is
// exercised over randomized shadow subsets, nested names and new names.
package overlay

import (
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// redirectFixture builds lower files under dir, writes the selected ones into
// memory, and returns the overlay with the lower tree path.
func redirectFixture(t *testing.T, rng *rand.Rand, trial int) (*FS, map[string]string, map[string]string) {
	t.Helper()
	lower := map[string]string{}
	for _, d := range []string{"dir", "dir/sub"} {
		for i := range 4 {
			p := path.Join(d, fmt.Sprintf("f%d", i))
			lower[p] = fmt.Sprintf("lower-%d-%s", trial, p)
		}
	}
	f := memStack(t, lower)

	shadowed := map[string]string{}
	for p := range lower {
		if rng.IntN(2) == 0 {
			shadowed[p] = fmt.Sprintf("mem-%d-%s", trial, p)
			write(t, f, p, shadowed[p], os.O_CREATE|os.O_WRONLY|os.O_TRUNC)
		}
	}
	if rng.IntN(2) == 0 {
		shadowed["dir/new"] = fmt.Sprintf("mem-%d-new", trial)
		write(t, f, "dir/new", shadowed["dir/new"], os.O_CREATE|os.O_WRONLY)
	}
	return f, lower, shadowed
}

// movedName maps a name below dir to the same name below moved.
func movedName(p string) string { return "moved/" + strings.TrimPrefix(p, "dir/") }

// TestRedirectRenameMarksMemoryFilesBelowProperty checks the markers written
// by a redirected directory rename and what a crash view sees before and
// after the memory files spill.
func TestRedirectRenameMarksMemoryFilesBelowProperty(t *testing.T) {
	rng := rand.New(rand.NewPCG(17, 42))
	for trial := range 24 {
		f, lower, shadowed := redirectFixture(t, rng, trial)
		lowerDir := f.bottom.(dirBottom).dir
		before := snapshot(t, lowerDir)

		must(t, f.Rename("dir", "moved"))
		if !f.Unflushed() {
			t.Fatalf("trial %d: rename spilled a memory file under the redirect", trial)
		}
		crash := crashView(t, f)
		assertGone(t, crash, "dir")
		for p := range shadowed {
			moved := movedName(p)
			// No data file reached the upper while the bytes stay in memory.
			if info, err := os.Lstat(filepath.Join(f.upper, moved)); err == nil && info.Mode().IsRegular() {
				t.Fatalf("trial %d: %s spilled to disk before Flush", trial, moved)
			}
			// The shadowed lower name keeps a marker under the new path.
			if _, hadLower := lower[p]; hadLower {
				marker := filepath.Join(f.upper, filepath.FromSlash(path.Dir(moved)), whPrefix+path.Base(moved))
				if _, err := os.Lstat(marker); err != nil {
					t.Fatalf("trial %d: %s has no deletion marker: %v", trial, moved, err)
				}
			}
			// A crash before the spill shows neither the lower entry nor
			// an empty name under the new path.
			assertGone(t, crash, moved)
		}
		for p, want := range lower {
			if _, hidden := shadowed[p]; hidden {
				continue
			}
			if got := read(t, crash, movedName(p)); got != want {
				t.Fatalf("trial %d: untouched %s = %q, want %q", trial, movedName(p), got, want)
			}
		}

		must(t, f.Flush())
		after := crashView(t, f)
		for p, want := range shadowed {
			if got := read(t, after, movedName(p)); got != want {
				t.Fatalf("trial %d: %s after Flush = %q, want %q", trial, movedName(p), got, want)
			}
		}
		for p, want := range lower {
			if _, hidden := shadowed[p]; hidden {
				continue
			}
			if got := read(t, after, movedName(p)); got != want {
				t.Fatalf("trial %d: untouched %s after Flush = %q, want %q", trial, movedName(p), got, want)
			}
		}
		if got := snapshot(t, lowerDir); !slices.Equal(before, got) {
			t.Fatalf("trial %d: rename wrote to the lower tree:\nbefore %v\nafter  %v", trial, before, got)
		}
	}
}

// TestRedirectRenameFailureLeavesNoMarkerProperty renames a shadowed lower
// directory below a parent that does not exist: the rename fails before the
// markers are written, and every memory file still reads at its old name.
func TestRedirectRenameFailureLeavesNoMarkerProperty(t *testing.T) {
	rng := rand.New(rand.NewPCG(23, 9))
	for trial := range 16 {
		f, _, shadowed := redirectFixture(t, rng, trial)
		if err := f.Rename("dir", "missing/child/moved"); err == nil {
			t.Fatalf("trial %d: rename below a missing parent succeeded", trial)
		}
		entries, err := os.ReadDir(filepath.Join(f.upper, "dir"))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(err)
		}
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), whPrefix) {
				t.Fatalf("trial %d: failed rename left marker %q", trial, e.Name())
			}
		}
		for p, want := range shadowed {
			if got := read(t, f, p); got != want {
				t.Fatalf("trial %d: %s after failed rename = %q, want %q", trial, p, got, want)
			}
		}
	}
}
