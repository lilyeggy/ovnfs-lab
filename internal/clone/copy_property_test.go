// Regression: upstream fix 9503ef4 ("fix(git): copied source git files instead
// of cloning them").
//
// Law: for every randomized hierarchy below, clone.CopyTree(src, dst) builds
// exactly the hierarchy clone.Tree(src, dst) does — same relative entry names,
// kinds, regular-file bytes, permission bits, modification times and symlink
// targets, including empty directories. Both leave src's bytes, modes and
// mtimes unchanged, and both refuse a destination that already exists with
// fs.ErrExist. The law is exercised over generated trees, not one fixture.
package clone

import (
	"bytes"
	"errors"
	"io/fs"
	"math/rand"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"testing"
	"time"

	"github.com/stencil-hq/ovnfs/internal/hostfile"
)

// snapEntry is one entry of a copied hierarchy, captured without following
// symlinks so the comparison sees exactly what the copy produced.
type snapEntry struct {
	kind   string // "dir", "file" or "symlink"
	perm   os.FileMode
	mtime  time.Time
	data   []byte
	target string
}

// snapshot walks root and records every entry keyed by its slash-relative path.
// WalkDir visits lexically, so the map contents are independent of walk order.
func snapshot(t *testing.T, root string) map[string]snapEntry {
	t.Helper()
	out := map[string]snapEntry{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		s := snapEntry{perm: info.Mode().Perm(), mtime: info.ModTime()}
		switch {
		case info.IsDir():
			s.kind = "dir"
		case info.Mode()&fs.ModeSymlink != 0:
			s.kind = "symlink"
			s.target, err = os.Readlink(p)
			if err != nil {
				return err
			}
		case info.Mode().IsRegular():
			s.kind = "file"
			s.data, err = os.ReadFile(p)
			if err != nil {
				return err
			}
		default:
			s.kind = "special"
		}
		out[filepath.ToSlash(rel)] = s
		return nil
	})
	if err != nil {
		t.Fatalf("snapshot %s: %v", root, err)
	}
	return out
}

// compareSnapshots asserts two copied hierarchies are identical entry by entry.
func compareSnapshots(t *testing.T, tree, copyTree map[string]snapEntry) {
	t.Helper()
	var missing, extra []string
	for p := range tree {
		if _, ok := copyTree[p]; !ok {
			missing = append(missing, p)
		}
	}
	for p := range copyTree {
		if _, ok := tree[p]; !ok {
			extra = append(extra, p)
		}
	}
	sort.Strings(missing)
	sort.Strings(extra)
	if len(missing) > 0 || len(extra) > 0 {
		t.Fatalf("entry sets differ: missing from CopyTree %v, extra %v", missing, extra)
	}
	for p, want := range tree {
		got := copyTree[p]
		if got.kind != want.kind {
			t.Errorf("%s: kind %q, want %q", p, got.kind, want.kind)
			continue
		}
		if runtime.GOOS != "windows" && got.perm != want.perm {
			t.Errorf("%s: mode %v, want %v", p, got.perm, want.perm)
		}
		if !got.mtime.Equal(want.mtime) {
			t.Errorf("%s: mtime %v, want %v", p, got.mtime, want.mtime)
		}
		if want.kind == "file" && !bytes.Equal(got.data, want.data) {
			t.Errorf("%s: %d bytes differ from Tree copy (want %d)", p, len(got.data), len(want.data))
		}
		if want.kind == "symlink" && got.target != want.target {
			t.Errorf("%s: symlink -> %q, want %q", p, got.target, want.target)
		}
	}
}

// randomHierarchy writes a random tree under root and returns its snapshot, so
// callers can later assert the source was only read. The generator is driven by
// a fixed-seed PRNG: the same seed always yields the same tree on this machine.
func randomHierarchy(t *testing.T, r *rand.Rand, root string) map[string]snapEntry {
	t.Helper()
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	names := []string{"alpha", "beta", "gamma", "delta", "epsilon", "zeta", "eta", "theta"}
	var created []string // paths touched, deepest created last
	mtimes := make(map[string]time.Time)

	nextMtime := func() time.Time {
		// Whole seconds in a quiet historical window, with a random offset so
		// every entry gets a distinct, recognizable time.
		return time.Date(2001+r.Intn(15), time.Month(1+r.Intn(12)), 1+r.Intn(27),
			1+r.Intn(23), r.Intn(60), r.Intn(60), 0, time.UTC)
	}

	var build func(dir string, depth int)
	build = func(dir string, depth int) {
		count := r.Intn(5) // 0..4 entries, so empty directories occur
		perm := r.Perm(len(names))[:count]
		for _, i := range perm {
			name := names[i]
			p := filepath.Join(dir, name)
			switch choice := r.Intn(10); {
			case choice < 4 && depth < 4: // directory
				if err := os.Mkdir(p, 0o755); err != nil {
					t.Fatal(err)
				}
				created = append(created, p)
				mtimes[p] = nextMtime()
				build(p, depth+1)
			case choice < 8: // regular file, sometimes empty
				n := r.Intn(64)
				data := make([]byte, n)
				r.Read(data)
				if err := os.WriteFile(p, data, 0o600); err != nil {
					t.Fatal(err)
				}
				created = append(created, p)
				mtimes[p] = nextMtime()
			default: // symlink, dangling or to a sibling
				if runtime.GOOS == "windows" {
					continue
				}
				target := names[r.Intn(len(names))]
				if r.Intn(3) == 0 {
					target = filepath.Join("..", target)
				}
				if err := os.Symlink(target, p); err != nil {
					t.Fatal(err)
				}
				created = append(created, p)
				mtimes[p] = nextMtime()
			}
		}
	}
	build(root, 0)

	// Modes and times are set after all content exists: writing a child bumps
	// its parent's mtime, and chmod must not race the writes.
	deepestFirst := append([]string(nil), created...)
	sort.Slice(deepestFirst, func(i, j int) bool {
		return len(deepestFirst[i]) > len(deepestFirst[j])
	})
	for _, p := range deepestFirst {
		info, err := os.Lstat(p)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode()&fs.ModeSymlink == 0 {
			mode := os.FileMode(0o644)
			if info.IsDir() {
				mode = 0o755
			} else if r.Intn(2) == 0 {
				mode = 0o600
			}
			if err := os.Chmod(p, mode); err != nil {
				t.Fatal(err)
			}
		}
		mt := mtimes[p]
		if info.Mode()&fs.ModeSymlink != 0 {
			if err := hostfile.Lchtimes(p, mt, mt); err != nil {
				t.Fatal(err)
			}
		} else if err := os.Chtimes(p, mt, mt); err != nil {
			t.Fatal(err)
		}
	}
	rootTime := nextMtime()
	if err := os.Chtimes(root, rootTime, rootTime); err != nil {
		t.Fatal(err)
	}
	return snapshot(t, root)
}

// TestCopyTreeMatchesTreeRandom asserts the CopyTree/Tree equivalence law over
// generated hierarchies and checks the source is unchanged and existing dsts
// are refused.
func TestCopyTreeMatchesTreeRandom(t *testing.T) {
	r := rand.New(rand.NewSource(0xC0FFEE))
	for round := 0; round < 8; round++ {
		t.Run("round", func(t *testing.T) {
			base := t.TempDir()
			src := filepath.Join(base, "src")
			before := randomHierarchy(t, r, src)

			treeDst := filepath.Join(base, "tree-dst")
			if err := Tree(src, treeDst); err != nil {
				t.Fatalf("Tree: %v", err)
			}
			copyDst := filepath.Join(base, "copy-dst")
			if err := CopyTree(src, copyDst); err != nil {
				t.Fatalf("CopyTree: %v", err)
			}

			// The source must be read-only for the caller: a clone must not
			// count as a change to it, which is the point of the fix.
			after := snapshot(t, src)
			if len(after) != len(before) {
				t.Fatalf("source entry count changed: %d -> %d", len(before), len(after))
			}
			for p, want := range before {
				got, ok := after[p]
				if !ok {
					t.Fatalf("source lost %s", p)
				}
				if got.kind != want.kind || got.perm != want.perm || !got.mtime.Equal(want.mtime) {
					t.Errorf("source %s changed: %+v -> %+v", p, want, got)
				}
				if want.kind == "file" && !bytes.Equal(got.data, want.data) {
					t.Errorf("source file %s bytes changed", p)
				}
				if want.kind == "symlink" && got.target != want.target {
					t.Errorf("source symlink %s changed: %q -> %q", p, want.target, got.target)
				}
			}

			treeSnap := snapshot(t, treeDst)
			copySnap := snapshot(t, copyDst)
			compareSnapshots(t, treeSnap, copySnap)
			// Each copy must be complete on its own, and empty directories
			// must survive both routes.
			if len(treeSnap) != len(before) {
				t.Errorf("Tree copied %d entries, want %d", len(treeSnap), len(before))
			}
			for p, e := range before {
				if e.kind == "dir" {
					if _, ok := copySnap[p]; !ok {
						t.Errorf("CopyTree lost directory %q", p)
					}
				}
			}

			// Both routes refuse an existing destination and leave it intact.
			for name, copier := range map[string]func(string, string) error{"Tree": Tree, "CopyTree": CopyTree} {
				dst := filepath.Join(base, "exists-"+name)
				if err := os.Mkdir(dst, 0o755); err != nil {
					t.Fatal(err)
				}
				sentinel := filepath.Join(dst, "sentinel")
				if err := os.WriteFile(sentinel, []byte("keep"), 0o644); err != nil {
					t.Fatal(err)
				}
				if err := copier(src, dst); !errors.Is(err, fs.ErrExist) {
					t.Errorf("%s onto existing dst = %v, want fs.ErrExist", name, err)
				}
				if got, err := os.ReadFile(sentinel); err != nil || string(got) != "keep" {
					t.Errorf("%s damaged existing dst: %q, %v", name, got, err)
				}
			}
		})
	}
}
