package checkout

// Exhaustive proof, for a finite domain, of the diff relation's algebraic
// laws. compare maps two leaf maps to a change list; this enumerates every
// pair of maps over a small universe, so within that domain it is a proof by
// exhaustion rather than sampling:
//
//   - identity: compare(m, m) is empty
//   - symmetry: compare(a,b) and compare(b,a) name the same paths with
//     inverse Add/Delete statuses (Type/Modify invert to themselves)
//   - determinism: compare(a,b) is stable across repeated calls
//   - directory-invisibility: a ModeDir leaf alone never produces a change

import (
	"testing"

	"github.com/stencil-hq/ovnfs/api"
	"github.com/stencil-hq/ovnfs/store"
)

func TestCompareLawsExhaustive(t *testing.T) {
	// Three states per path: absent, file, symlink. Two paths => 9 maps,
	// 81 ordered pairs. OID values are irrelevant: compare only reads Mode
	// and equality of the whole File value.
	type state uint8
	const (
		absent state = iota
		file
		symlink
	)
	states := []state{absent, file, symlink}
	paths := []string{"a", "b"}

	maps := make([]map[string]store.File, 0, len(states)*len(states))
	for _, sa := range states {
		for _, sb := range states {
			m := map[string]store.File{}
			if sa == file {
				m[paths[0]] = store.File{Mode: store.ModeFile}
			} else if sa == symlink {
				m[paths[0]] = store.File{Mode: store.ModeSymlink}
			}
			if sb == file {
				m[paths[1]] = store.File{Mode: store.ModeFile}
			} else if sb == symlink {
				m[paths[1]] = store.File{Mode: store.ModeSymlink}
			}
			maps = append(maps, m)
		}
	}

	statusOf := func(changes []api.Change) map[string]string {
		out := make(map[string]string, len(changes))
		for _, c := range changes {
			if _, dup := out[c.Path]; dup {
				t.Fatalf("duplicate change for %q: %v", c.Path, changes)
			}
			out[c.Path] = c.Status
		}
		return out
	}
	inverse := func(s string) string {
		switch s {
		case "A":
			return "D"
		case "D":
			return "A"
		default:
			return s
		}
	}

	for i, a := range maps {
		if got := compare(a, a); len(got) != 0 {
			t.Fatalf("identity violated for map %d: %v", i, got)
		}
		for j, b := range maps {
			ab, ba := compare(a, b), compare(b, a)
			ab2 := compare(a, b)
			if len(ab) != len(ab2) {
				t.Fatalf("determinism violated for maps %d,%d", i, j)
			}
			for k := range ab {
				if ab[k] != ab2[k] {
					t.Fatalf("determinism violated for maps %d,%d: %v vs %v", i, j, ab, ab2)
				}
			}
			sab, sba := statusOf(ab), statusOf(ba)
			if len(sab) != len(sba) {
				t.Fatalf("symmetry violated for maps %d,%d: %v vs %v", i, j, ab, ba)
			}
			for p, s := range sab {
				if sba[p] != inverse(s) {
					t.Fatalf("symmetry violated for maps %d,%d at %s: %s vs %s", i, j, p, s, sba[p])
				}
			}
		}
	}

	// Directory leaves are invisible to the diff: an explicit ModeDir entry
	// is an implied directory, not a file to add or delete.
	dir := map[string]store.File{"d": {Mode: store.ModeDir}}
	if got := compare(nil, dir); len(got) != 0 {
		t.Fatalf("ModeDir leaf produced a change: %v", got)
	}
	if got := compare(dir, nil); len(got) != 0 {
		t.Fatalf("removed ModeDir leaf produced a change: %v", got)
	}
}
