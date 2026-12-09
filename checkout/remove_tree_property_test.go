//go:build !windows

package checkout

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/stencil-hq/ovnfs/api"
)

// removeTreePropBuild makes a random tree below root and returns its directories
// deepest-last, so a caller can chmod children before parents. outside, when not
// empty, is linked to once from the tree.
func removeTreePropBuild(t *testing.T, rng *rand.Rand, root, outside string) []string {
	t.Helper()
	var dirs []string
	var grow func(p string, depth int)
	grow = func(p string, depth int) {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		dirs = append(dirs, p)
		for i := 0; i < rng.Intn(3); i++ {
			write(t, filepath.Join(p, fmt.Sprintf("f%d.txt", i)), specialPropContent(rng))
		}
		if depth == 0 {
			return
		}
		for i := 0; i < 1+rng.Intn(2); i++ {
			grow(filepath.Join(p, fmt.Sprintf("d%d", i)), depth-1)
		}
	}
	grow(root, 1+rng.Intn(3))
	if outside != "" {
		if err := os.Symlink(outside, filepath.Join(root, "outside")); err != nil {
			t.Fatal(err)
		}
	}
	return dirs
}

// removeTreePropChmod takes random permissions from dirs, deepest first, so
// every restriction is applied after its contents exist.
func removeTreePropChmod(t *testing.T, rng *rand.Rand, dirs []string) {
	t.Helper()
	for i := len(dirs) - 1; i >= 0; i-- {
		mode := os.FileMode(0o755)
		switch rng.Intn(5) {
		case 0:
			mode = 0o555
		case 1, 2:
			mode = 0o500
		case 3:
			mode = 0o000
		}
		if i == len(dirs)-1 && mode == 0o755 {
			mode = 0o500 // every tree has at least one unwritable directory
		}
		if err := os.Chmod(dirs[i], mode); err != nil {
			t.Fatal(err)
		}
	}
}

// TestRemoveTreeRandomUnwritableTrees checks removeTree over random trees whose
// directories are unwritable or unreadable: it restores owner access only below
// the path, removes the tree, and leaves a symlinked target outside untouched.
func TestRemoveTreeRandomUnwritableTrees(t *testing.T) {
	enforcedPerms(t)
	rng := rand.New(rand.NewSource(0xc319541))
	const cases = 24
	for c := range cases {
		tree := filepath.Join(t.TempDir(), "tree")
		outside := ""
		if rng.Intn(2) == 0 {
			outside = filepath.Join(t.TempDir(), "outside")
			write(t, filepath.Join(outside, "keep.txt"), "keep")
			if err := os.Chmod(outside, 0o500); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.Chmod(outside, 0o700) })
		}
		dirs := removeTreePropBuild(t, rng, tree, outside)
		if err := os.Chmod(tree, 0o755); err != nil {
			t.Fatal(err)
		}
		removeTreePropChmod(t, rng, dirs)
		if err := removeTree(tree); err != nil {
			t.Fatalf("case %d: removeTree = %v", c, err)
		}
		if _, err := os.Lstat(tree); !os.IsNotExist(err) {
			t.Fatalf("case %d: tree survived removal: %v", c, err)
		}
		if outside != "" {
			if data, err := os.ReadFile(filepath.Join(outside, "keep.txt")); err != nil || string(data) != "keep" {
				t.Fatalf("case %d: symlink target after removal = %q, %v", c, data, err)
			}
			if info, err := os.Stat(outside); err != nil || info.Mode().Perm() != 0o500 {
				t.Fatalf("case %d: symlink target mode after removal = %v, %v; want 0500", c, info, err)
			}
		}
	}
}

// TestRmRemovesRandomUnwritableUppers checks that rm of checkouts whose uppers
// hold random unwritable directory trees removes each upper and succeeds, rather
// than leaving it as an orphan after the manifest dropped the checkout.
func TestRmRemovesRandomUnwritableUppers(t *testing.T) {
	enforcedPerms(t)
	f := newFixture(t)
	ctx := context.Background()
	rng := rand.New(rand.NewSource(0xc319542))
	const cases = 10
	for c := range cases {
		name := fmt.Sprintf("upper%d", c)
		f.newCheckout(folder(t, map[string]string{"a": specialPropContent(rng)}), name)
		f.reg.mu.RLock()
		dir := f.reg.checkouts[name].meta.dir()
		f.reg.mu.RUnlock()
		upper := f.reg.upperPath(dir)
		depth := 1 + rng.Intn(3)
		var dirs []string
		var grow func(p string, d int)
		grow = func(p string, d int) {
			if err := os.MkdirAll(p, 0o755); err != nil {
				t.Fatal(err)
			}
			dirs = append(dirs, p)
			write(t, filepath.Join(p, fmt.Sprintf("g%d.txt", d)), specialPropContent(rng))
			if d > 0 {
				grow(filepath.Join(p, fmt.Sprintf("s%d", d)), d-1)
			}
		}
		grow(filepath.Join(upper, "locked"), depth)
		removeTreePropChmod(t, rng, dirs)
		t.Cleanup(func() {
			for _, d := range dirs {
				os.Chmod(d, 0o700)
			}
		})
		if err := f.reg.Rm(ctx, api.RmArgs{Checkout: name}); err != nil {
			t.Fatalf("case %d: rm = %v", c, err)
		}
		if _, err := os.Lstat(upper); !os.IsNotExist(err) {
			t.Fatalf("case %d: upper survived rm: %v", c, err)
		}
		// The reaper removes the moved tree with removeTree too, so no
		// unwritable directory is left for the state directory's cleanup.
		f.awaitTrash(fmt.Sprintf("uppers-%s", dir))
		names := make([]string, 0, len(f.ls().Checkouts))
		for _, ck := range f.ls().Checkouts {
			names = append(names, ck.Name)
		}
		sort.Strings(names)
		if len(names) != 0 {
			t.Fatalf("case %d: checkouts after rm = %v", c, names)
		}
	}
}
