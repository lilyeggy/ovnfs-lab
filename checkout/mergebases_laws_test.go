package checkout

// Bounded exhaustive proof of the merge-base state machine fixed by b50a1ab
// ("merged later applies against what the folder took"). folderBases records,
// for each path, which side last took which version; afterApply, afterPull,
// advance and over are the only transitions. Enumerating every membership
// pattern, every file shape and every outcome proves the transitions match
// their documented model without any I/O:
//
//   - afterApply records the checkout's version as applied, or as marked when
//     the apply left conflict markers; conflict/unresolved changes nothing.
//   - afterPull records the folder's version as pulled/markedHere and forgets
//     what applies recorded for the path.
//   - a path whose pull markers kept it out of applies becomes pulled once an
//     apply settles it, so the pull is never merged again.
//   - over() consults only the layers it is documented to consult.
//   - advance() takes theirs as the base only after a settled non-conflict,
//     and never invents a base for a path that had none.
//   - clone() is a deep copy, so a trial merge cannot mutate the real bases.
//
// These are finite-domain laws, not a proof over arbitrary programs.

import (
	"reflect"
	"testing"

	"github.com/stencil-hq/ovnfs/store"
)

var (
	testAbsent  = store.File{}
	testGone    = store.File{Mode: store.ModeDir, ID: store.EmptyTree}
	testRegular = store.File{Mode: store.ModeFile, ID: "theirs-file"}
	testSymlink = store.File{Mode: store.ModeSymlink, ID: "theirs-link"}
)

func testBases() folderBases {
	return folderBases{
		marked:     map[string]store.File{"p": {Mode: store.ModeFile, ID: "marked"}},
		applied:    map[string]store.File{"p": {Mode: store.ModeFile, ID: "applied"}},
		markedHere: map[string]store.File{"p": {Mode: store.ModeFile, ID: "marked-here"}},
		pulled:     map[string]store.File{"p": {Mode: store.ModeFile, ID: "pulled"}},
	}
}

// membership enumerates all 16 subsets of the four maps. folderBases from
// folderBases() always holds four non-nil maps, which the transitions rely on.
func membership(n int) folderBases {
	full := testBases()
	b := folderBases{
		marked:     map[string]store.File{},
		applied:    map[string]store.File{},
		markedHere: map[string]store.File{},
		pulled:     map[string]store.File{},
	}
	put := func(dst *map[string]store.File, src map[string]store.File, bit int) {
		if n&bit == 0 {
			return
		}
		m := map[string]store.File{}
		for p, f := range src {
			m[p] = f
		}
		*dst = m
	}
	put(&b.marked, full.marked, 1)
	put(&b.applied, full.applied, 2)
	put(&b.markedHere, full.markedHere, 4)
	put(&b.pulled, full.pulled, 8)
	return b
}

func normalized(f store.File) store.File {
	if f.ID == "" || f.Mode == store.ModeDir {
		return testGone
	}
	return f
}

func TestFolderBasesTransitionsExhaustive(t *testing.T) {
	outcomes := []outcome{skipped, applied, merged, marked, unresolved, conflict}
	theirs := []store.File{testAbsent, testGone, testRegular, testSymlink}
	for mask := 0; mask < 16; mask++ {
		for _, o := range outcomes {
			for _, f := range theirs {
				// afterApply, against an independent model.
				got := membership(mask)
				want := membership(mask)
				got.afterApply("p", f, o)
				switch o {
				case conflict, unresolved:
				case marked:
					setBase(want.marked, "p", f)
					delete(want.applied, "p")
					if h, ok := want.markedHere["p"]; ok {
						want.pulled["p"] = h
						delete(want.markedHere, "p")
					}
				default:
					setBase(want.applied, "p", f)
					delete(want.marked, "p")
					if h, ok := want.markedHere["p"]; ok {
						want.pulled["p"] = h
						delete(want.markedHere, "p")
					}
				}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("afterApply(mask=%04b, %v, %v) = %+v, want %+v", mask, o, f, got, want)
				}

				// afterPull, against an independent model.
				got = membership(mask)
				want = membership(mask)
				got.afterPull("p", f, o)
				switch o {
				case conflict, unresolved:
				case marked:
					setBase(want.markedHere, "p", f)
					delete(want.pulled, "p")
					delete(want.marked, "p")
					delete(want.applied, "p")
				default:
					setBase(want.pulled, "p", f)
					delete(want.markedHere, "p")
					delete(want.marked, "p")
					delete(want.applied, "p")
				}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("afterPull(mask=%04b, %v, %v) = %+v, want %+v", mask, o, f, got, want)
				}
			}
		}
	}
}

func TestFolderBasesOverExhaustive(t *testing.T) {
	froms := []map[string]store.File{
		{},
		{"p": {Mode: store.ModeFile, ID: "from-file"}},
		{"p": {Mode: store.ModeDir, ID: "from-dir"}},
		{"p": {Mode: store.ModeExec, ID: "from-exec"}},
	}
	for mask := 0; mask < 16; mask++ {
		for _, applied := range []bool{false, true} {
			for fi, from := range froms {
				b := membership(mask)
				got := make(map[string]store.File, len(from))
				for p, f := range from {
					got[p] = f
				}
				want := make(map[string]store.File, len(from))
				for p, f := range from {
					want[p] = f
				}
				b.over(got, applied)
				layers := []map[string]store.File{b.pulled, b.markedHere}
				if applied {
					layers = append(layers, b.applied, b.marked)
				}
				for _, layer := range layers {
					for p, f := range layer {
						if f.Mode == store.ModeDir {
							delete(want, p)
						} else {
							want[p] = f
						}
					}
				}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("over(mask=%04b, applied=%v, from#%d) = %+v, want %+v", mask, applied, fi, got, want)
				}
			}
		}
	}
}

func TestAdvanceExhaustive(t *testing.T) {
	theirs := []store.File{testAbsent, testGone, testRegular, testSymlink}
	for _, based := range []bool{false, true} {
		for _, existed := range []bool{false, true} {
			for _, o := range []outcome{skipped, applied, merged, marked, unresolved, conflict} {
				for _, f := range theirs {
					bases := map[string]store.File{}
					if based {
						bases["p"] = store.File{Mode: store.ModeFile, ID: "old"}
					}
					want := map[string]store.File{}
					if based {
						want["p"] = store.File{Mode: store.ModeFile, ID: "old"}
					}
					if existed {
						// A real existing path in the folder need not be in the
						// bases; the law is about the bases map only.
						bases["q"] = store.File{Mode: store.ModeFile, ID: "other"}
						want["q"] = store.File{Mode: store.ModeFile, ID: "other"}
					}
					advance(bases, "p", f, o)

					switch {
					case o == conflict || o == unresolved || !based && o != marked:
					case f.ID == "" || f.Mode == store.ModeDir:
						delete(want, "p")
					default:
						want["p"] = f
					}
					if !reflect.DeepEqual(bases, want) {
						t.Fatalf("advance(based=%v, o=%v, f=%v) = %+v, want %+v", based, o, f, bases, want)
					}
					if existed && bases["q"] != want["q"] {
						t.Fatalf("advance touched another path: %+v", bases)
					}
				}
			}
		}
	}
}

func TestFolderBasesCloneIsDeep(t *testing.T) {
	b := testBases()
	c := b.clone()
	for _, s := range c.sources() {
		for p := range *s.bases {
			(*s.bases)[p] = store.File{Mode: store.ModeFile, ID: "mutated"}
		}
	}
	for _, s := range b.sources() {
		for _, f := range *s.bases {
			if f.ID == "mutated" {
				t.Fatalf("mutating clone changed original %s: %+v", s.source, b)
			}
		}
	}
}
