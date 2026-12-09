package checkout

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"path"
	"path/filepath"
	"testing"

	"github.com/stencil-hq/ovnfs/api"
)

// TestGitSnapshotKeepsRandomNestedEmptyDirs snapshots checkout git directories
// holding random trees of empty directories, as ref deletion leaves behind, and
// restores each tree from its snapshot. A directory holding only empty
// directories must be their parent, not a leaf that fails the build.
func TestGitSnapshotKeepsRandomNestedEmptyDirs(t *testing.T) {
	f := newFixture(t)
	dir := revisionRepo(t)
	rng := rand.New(rand.NewSource(0x7fa253c))
	const cases = 16
	for c := range cases {
		name := fmt.Sprintf("empty%d", c)
		f.newCheckout(dir, name)
		root := path.Join("refs", "tool", fmt.Sprintf("turns%d", c))
		var dirs []string
		var grow func(p string, depth int)
		grow = func(p string, depth int) {
			dirs = append(dirs, p)
			if depth == 0 {
				return
			}
			// At least one child keeps a nested chain; the others branch.
			kids := 1 + rng.Intn(2)
			for i := range kids {
				grow(path.Join(p, fmt.Sprintf("n%d", i)), depth-1)
			}
		}
		grow(root, 1+rng.Intn(4))
		for _, d := range dirs {
			if err := os.MkdirAll(filepath.Join(f.gitdir(name), filepath.FromSlash(d)), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		id, _ := f.snapGit(name)
		view := fmt.Sprintf("view%d", c)
		if _, err := f.reg.New(context.Background(), api.NewArgs{Snapshot: id, Name: view}); err != nil {
			t.Fatalf("case %d: checkout from snapshot: %v", c, err)
		}
		for _, d := range dirs {
			info, err := os.Stat(filepath.Join(f.gitdir(view), filepath.FromSlash(d)))
			if err != nil || !info.IsDir() {
				t.Fatalf("case %d: restored empty directory %s = %v, %v", c, d, info, err)
			}
		}
	}
}
