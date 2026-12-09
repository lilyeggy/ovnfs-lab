//go:build !windows

package checkout

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"sort"
	"testing"

	"github.com/stencil-hq/ovnfs/api"
	"github.com/stencil-hq/ovnfs/store"
)

// specialPropContent returns a short deterministic file body.
func specialPropContent(rng *rand.Rand) string {
	const letters = "abcdefghijklmnopqrstuvwxyz"
	b := make([]byte, 1+rng.Intn(12))
	for i := range b {
		b[i] = letters[rng.Intn(len(letters))]
	}
	return string(b)
}

// TestSpecialNodesStayOutOfRandomTrees checks, over random sets of sockets,
// FIFOs and regular files made through a checkout, that diff and snapshots
// leave the special nodes out as a whiteout would, including where one
// replaced a captured file.
func TestSpecialNodesStayOutOfRandomTrees(t *testing.T) {
	f := newFixture(t)
	rng := rand.New(rand.NewSource(0xa54345a))
	const cases = 18
	for c := range cases {
		name := fmt.Sprintf("special%d", c)
		base := make(map[string]string)
		n := 2 + rng.Intn(4)
		for i := range n {
			base[fmt.Sprintf("f%d.txt", i)] = specialPropContent(rng)
		}
		base["deleted.txt"] = specialPropContent(rng)
		dir := folder(t, base)
		f.newCheckout(dir, name)
		var s Session
		if err := f.reg.Enter(name, &s); err != nil {
			t.Fatal(err)
		}
		paths := make([]string, 0, len(base))
		for p := range base {
			paths = append(paths, p)
		}
		sort.Strings(paths)
		wantChanges := make([]api.Change, 0, len(paths))
		surviving := make(map[string]string)
		for _, p := range paths {
			switch rng.Intn(4) {
			case 0:
				surviving[p] = base[p]
			case 1:
				data := specialPropContent(rng)
				f.put(name, p, data)
				surviving[p] = data
				wantChanges = append(wantChanges, api.Change{Path: p, Status: "M"})
			case 2:
				if err := s.FS.Remove(p); err != nil {
					t.Fatal(err)
				}
				wantChanges = append(wantChanges, api.Change{Path: p, Status: "D"})
			case 3:
				if err := s.FS.Remove(p); err != nil {
					t.Fatal(err)
				}
				mode := os.ModeSocket | 0o755
				if rng.Intn(2) == 0 {
					mode = os.ModeNamedPipe | 0o644
				}
				if err := s.FS.Mknod(p, mode); err != nil {
					t.Fatal(err)
				}
				wantChanges = append(wantChanges, api.Change{Path: p, Status: "D"})
			}
		}
		// Fresh special nodes at names no file held are invisible to both.
		for i := 0; i < 1+rng.Intn(3); i++ {
			mode := os.ModeSocket | 0o755
			if rng.Intn(2) == 0 {
				mode = os.ModeNamedPipe | 0o644
			}
			if err := s.FS.Mknod(fmt.Sprintf("special-%d-%d", c, i), mode); err != nil {
				t.Fatal(err)
			}
		}
		added := fmt.Sprintf("added-%d.txt", c)
		addedData := specialPropContent(rng)
		f.put(name, added, addedData)
		surviving[added] = addedData
		wantChanges = append(wantChanges, api.Change{Path: added, Status: "A"})
		sort.Slice(wantChanges, func(i, j int) bool { return wantChanges[i].Path < wantChanges[j].Path })
		s.Done()

		diff, err := f.reg.Diff(context.Background(), api.DiffArgs{Checkout: name})
		if err != nil {
			t.Fatalf("case %d: diff: %v", c, err)
		}
		if fmt.Sprint(diff.Changes) != fmt.Sprint(wantChanges) {
			t.Fatalf("case %d: changes = %+v, want %+v", c, diff.Changes, wantChanges)
		}
		reply, err := f.reg.Snap(context.Background(), api.SnapArgs{Checkout: name, Wait: true})
		if err != nil {
			t.Fatalf("case %d: snapshot: %v", c, err)
		}
		files, err := f.reg.store.Flatten(store.OID(reply.Snapshot.Tree))
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for p, leaf := range files {
			if leaf.Mode != store.ModeDir {
				got = append(got, p)
			}
		}
		sort.Strings(got)
		var want []string
		for p := range surviving {
			want = append(want, p)
		}
		sort.Strings(want)
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("case %d: snapshot leaves = %v, want %v", c, got, want)
		}
	}
}
