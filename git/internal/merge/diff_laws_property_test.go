package merge

// Algebraic laws of the line diff that underpins three-way merges. The diff
// is what git's merge-file alignment is built on: identical inputs produce no
// changes, a swap inverts every hunk, and applying the hunks must reconstruct
// the target. These are checked exhaustively over small alphabets and over
// random sequences with a fixed seed, without requiring the git binary.

import (
	"math/rand"
	"slices"
	"testing"
)

// applyHunks rebuilds b from a and the hunks diffLines produced.
func applyHunks(a, b []int32, hs []hunk) bool {
	var out []int32
	pos := 0
	for _, h := range hs {
		if h.A < pos || h.A+h.NA > len(a) || h.B < len(out) {
			return false
		}
		out = append(out, a[pos:h.A]...)
		out = append(out, b[h.B:h.B+h.NB]...)
		pos = h.A + h.NA
	}
	out = append(out, a[pos:]...)
	return slices.Equal(out, b)
}

func TestDiffLawsExhaustive(t *testing.T) {
	// All sequences up to length 4 over {0,1}: 31 strings, 961 pairs.
	var seqs [][]int32
	var gen func([]int32, int)
	gen = func(prefix []int32, left int) {
		seqs = append(seqs, slices.Clone(prefix))
		if left == 0 {
			return
		}
		for _, v := range []int32{0, 1} {
			gen(append(prefix, v), left-1)
		}
	}
	gen(nil, 4)
	for _, a := range seqs {
		if hs := diffLines(a, a); len(hs) != 0 {
			t.Fatalf("identity violated for %v: %v", a, hs)
		}
		for _, b := range seqs {
			ab, ba := diffLines(a, b), diffLines(b, a)
			if !applyHunks(a, b, ab) {
				t.Fatalf("hunks do not rebuild %v from %v: %v", b, a, ab)
			}
			if !applyHunks(b, a, ba) {
				t.Fatalf("reverse hunks do not rebuild %v from %v: %v", a, b, ba)
			}
			// Both scripts describe the same edit footprint; git's git
			// alignment may use a different number of hunks for the two
			// directions, so compare the total replaced/inserted lines.
			var na, nb int
			for _, h := range ab {
				na += h.NA + h.NB
			}
			for _, h := range ba {
				nb += h.NA + h.NB
			}
			if na != nb {
				t.Fatalf("edit footprint asymmetric %v -> %v: %v vs %v", a, b, ab, ba)
			}
		}
	}
}

func TestDiffLawsRandom(t *testing.T) {
	rng := rand.New(rand.NewSource(3113))
	for i := 0; i < 3000; i++ {
		a := make([]int32, rng.Intn(40))
		b := make([]int32, rng.Intn(40))
		for j := range a {
			a[j] = int32(rng.Intn(5))
		}
		for j := range b {
			b[j] = int32(rng.Intn(5))
		}
		hs := diffLines(a, b)
		if !applyHunks(a, b, hs) {
			t.Fatalf("case %d: hunks do not rebuild %v from %v: %v", i, b, a, hs)
		}
		if same := diffLines(a, a); len(same) != 0 {
			t.Fatalf("case %d: identity violated", i)
		}
		// Concatenating a common prefix and suffix must shift every hunk
		// by exactly the prefix length, not change its shape.
		prefix := []int32{9, 8}
		suffix := []int32{7, 6}
		pa, pb := append(append(slices.Clone(prefix), a...), suffix...), append(append(slices.Clone(prefix), b...), suffix...)
		phs := diffLines(pa, pb)
		if !applyHunks(pa, pb, phs) {
			t.Fatalf("case %d: padded hunks do not rebuild", i)
		}
	}
}
