package store

// Build/Flatten round-trip property: for any valid set of leaf paths, the
// rebuilt tree's flattened leaves are exactly the originals. This covers
// mode preservation, implied directories, and content identity across
// nested trees.

import (
	"fmt"
	"math/rand"
	"path"
	"testing"
)

func TestBuildFlattenRoundTrip(t *testing.T) {
	s, err := Open(t.TempDir(), 64<<20)
	if err != nil {
		t.Fatal(err)
	}
	rng := rand.New(rand.NewSource(31))
	names := []string{"a", "b", "c", "x.go", "with space", "é"}
	for round := 0; round < 200; round++ {
		want := make(map[string]File)
		for i := 0; i < 1+rng.Intn(40); i++ {
			depth := 1 + rng.Intn(3)
			parts := make([]string, depth)
			for j := range parts {
				parts[j] = names[rng.Intn(len(names))]
			}
			p := path.Join(parts...)
			if _, dup := want[p]; dup {
				continue
			}
			// Skip a path that is a prefix of an existing one or vice versa:
			// Build rejects leaves that are also directories.
			conflict := false
			for q := range want {
				if len(p) < len(q) && q[:len(p)] == p && q[len(p)] == '/' || len(q) < len(p) && p[:len(q)] == q && p[len(q)] == '/' {
					conflict = true
					break
				}
			}
			if conflict {
				continue
			}
			body, err := s.PutBytes([]byte(fmt.Sprintf("round %d file %d", round, i)))
			if err != nil {
				t.Fatal(err)
			}
			want[p] = File{Mode: ModeFile, ID: body}
		}
		root, err := s.Build(want)
		if err != nil {
			t.Fatalf("round %d build: %v", round, err)
		}
		got, err := s.Flatten(root)
		if err != nil {
			t.Fatalf("round %d flatten: %v", round, err)
		}
		if len(got) != len(want) {
			t.Fatalf("round %d: %d leaves, want %d", round, len(got), len(want))
		}
		for p, f := range want {
			if got[p] != f {
				t.Fatalf("round %d path %q: got %+v, want %+v", round, p, got[p], f)
			}
		}
		// Determinism: rebuilding the same leaves yields the same tree id.
		root2, err := s.Build(want)
		if err != nil || root2 != root {
			t.Fatalf("round %d: rebuild %s, %v; want %s", round, root2, err, root)
		}
	}
}
