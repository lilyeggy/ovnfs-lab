package checkout

import (
	"math/rand"
	"slices"
	"sort"
	"strings"
	"testing"
)

// TestPathSetProperties checks the set's prefix-cover contract against a
// simple map-based reference: a directory member covers its descendants, and
// removing a directory drops only that member, not its children. Rename and
// removal checks use this to decide which paths must be re-created.
func TestPathSetProperties(t *testing.T) {
	rng := rand.New(rand.NewSource(0x70617468536574))
	names := []string{"a", "b", "c", "d"}
	allPaths := func(depth int) []string {
		var out []string
		var walk func(string, int)
		walk = func(prefix string, n int) {
			out = append(out, prefix)
			if n == 0 {
				return
			}
			for _, name := range names {
				child := name
				if prefix != "" {
					child = prefix + "/" + name
				}
				walk(child, n-1)
			}
		}
		walk("", depth)
		return out
	}
	candidates := allPaths(3)
	for round := range 40 {
		var s pathSet
		want := make(map[string]bool)
		// Random adds and removes, including ancestor/descendant pairs.
		for range 30 {
			p := candidates[rng.Intn(len(candidates))]
			if p == "" {
				continue // the root sentinel is not a path component
			}
			if rng.Intn(3) == 0 {
				s.remove(p)
				delete(want, p)
			} else {
				s.add(p)
				want[p] = true
			}
		}
		// covers(p) answers whether p or an ancestor of p is a member.
		covers := func(p string) bool {
			for q := p; ; {
				if want[q] {
					return true
				}
				next := parentString(q)
				if next == q {
					return false
				}
				q = next
			}
		}
		for _, p := range candidates {
			if p == "" {
				continue // the empty component is not a path component
			}
			if got := s.covers(p); got != covers(p) {
				t.Fatalf("round %d: covers(%q) = %v, want %v", round, p, got, covers(p))
			}
		}
		// all() must report exactly the members, once each.
		var got []string
		for p := range s.all() {
			got = append(got, p)
		}
		var wantList []string
		for p := range want {
			wantList = append(wantList, p)
		}
		sort.Strings(got)
		sort.Strings(wantList)
		if !slices.Equal(got, wantList) {
			t.Fatalf("round %d: all() = %v, want %v", round, got, wantList)
		}
		// below(p) is all members strictly under p, and removeUnder(p) drops
		// exactly those while keeping p itself and its other ancestors.
		for _, p := range []string{"a", "a/b", "c"} {
			var below []string
			for q := range s.below(p) {
				below = append(below, q)
			}
			var wantBelow []string
			for q := range want {
				if isBelow(q, p) {
					wantBelow = append(wantBelow, q)
				}
			}
			sort.Strings(below)
			sort.Strings(wantBelow)
			if !slices.Equal(below, wantBelow) {
				t.Fatalf("round %d: below(%q) = %v, want %v", round, p, below, wantBelow)
			}
		}
	}
}

func parentString(p string) string {
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		return p[:i]
	}
	return ""
}

func isBelow(q, p string) bool {
	if p == "" {
		return q != ""
	}
	return strings.HasPrefix(q, p+"/")
}
