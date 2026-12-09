package rules

// Bounded exhaustive proof for Set.Classify.
//
// Classify walks a path's prefixes top-down; the first prefix whose class is
// not Source decides the whole path and subtree. The enumerated domain is
// every ordered rule sequence of length 0..2 drawn from eight rules, every
// path of 1..3 components from {a,b} (plus the empty path), and five Facts
// states. That is 73 rule sets x 15 paths x 5 states = 5,475 decisions.
//
// Proved on that domain: the decision equals an independent prefix scan; At is
// a component-boundary prefix of the path; a non-Source decision is made by a
// rule that matches At, and no shorter prefix decides; a Source decision means
// no prefix has a non-Source rule; a slashless path agrees with Match.

import (
	"strings"
	"testing"
)

func classifyRules() []Rule {
	lines := []string{
		"cache a",
		"local b",
		"hidden a/b",
		"source a",
		"hidden a",
		"cache dir & b",
		"local tracked",
		"cache venvdir | secret",
	}
	out := make([]Rule, len(lines))
	for i, line := range lines {
		r, err := ParseLine(line, "exhaustive")
		if err != nil {
			panic(err)
		}
		out[i] = r
	}
	return out
}

func classifyPaths() []string {
	parts := []string{"a", "b"}
	paths := []string{""}
	var walk func(prefix []string)
	walk = func(prefix []string) {
		if len(prefix) > 0 {
			paths = append(paths, strings.Join(prefix, "/"))
		}
		if len(prefix) == 3 {
			return
		}
		for _, p := range parts {
			walk(append(prefix, p))
		}
	}
	walk(nil)
	return paths
}

// classifyModel is an independent restatement of the documented walk: build
// each prefix by joining the first i+1 components, stop at the first
// non-Source decision or at the full path.
func classifyModel(set Set, p string, facts Facts) Decision {
	parts := strings.Split(p, "/")
	for i := range parts {
		at := strings.Join(parts[:i+1], "/")
		d := Decision{Class: Source, At: at}
		if r, ok := set.Match(at, facts); ok {
			d.Class, d.Rule = r.Class, r
		}
		if d.Class != Source || i == len(parts)-1 {
			return d
		}
	}
	return Decision{Class: Source, At: p}
}

func sameDecision(a, b Decision) bool {
	return a.Class == b.Class && a.At == b.At &&
		a.Rule.Class == b.Rule.Class && a.Rule.Text == b.Rule.Text && a.Rule.Origin == b.Rule.Origin
}

func TestClassifyLawsExhaustive(t *testing.T) {
	rules := classifyRules()
	paths := classifyPaths()
	sets := []Set{{}}
	for _, a := range rules {
		sets = append(sets, Set{Rules: []Rule{a}})
		for _, b := range rules {
			sets = append(sets, Set{Rules: []Rule{a, b}})
		}
	}
	if len(sets) != 73 || len(paths) != 15 {
		t.Fatalf("domain: %d sets, %d paths", len(sets), len(paths))
	}
	decisions := 0
	for _, set := range sets {
		for _, p := range paths {
			for _, state := range []int{0, 1, 2, 4, 5} {
				f := testFacts{state: state, size: 2048}
				got := set.Classify(p, func(string) Facts { return f })
				want := classifyModel(set, p, f)
				decisions++
				if !sameDecision(got, want) {
					t.Fatalf("set %v path %q state %d: got %+v, want %+v", set, p, state, got, want)
				}
				// At lies on a component boundary of p.
				if got.At != p && !strings.HasPrefix(p, got.At+"/") {
					t.Fatalf("path %q: At %q is not a prefix at a boundary", p, got.At)
				}
				// No prefix shorter than At may hold a non-Source rule.
				prefixes := classifyPrefixes(got.At)
				for _, shorter := range prefixes[:len(prefixes)-1] {
					if r, ok := set.Match(shorter, f); ok && r.Class != Source {
						t.Fatalf("path %q: shorter prefix %q decided %v, but At is %q", p, shorter, r.Class, got.At)
					}
				}
				if got.Class != Source {
					if got.Rule.Class != got.Class || !got.Rule.Matches(got.At, f) {
						t.Fatalf("path %q: rule %+v does not match At %q", p, got.Rule, got.At)
					}
				}
				if !strings.ContainsRune(p, '/') {
					r, ok := set.Match(p, f)
					if ok != (got.Rule.Text != "") || ok && (r.Class != got.Class || r.Text != got.Rule.Text) {
						t.Fatalf("path %q: Classify %+v disagrees with Match %+v %v", p, got, r, ok)
					}
					if got.At != p {
						t.Fatalf("path %q: slashless At %q", p, got.At)
					}
				}
			}
		}
	}
	if decisions != 73*15*5 {
		t.Fatalf("checked %d decisions, want %d", decisions, 73*15*5)
	}
}

// classifyPrefixes returns every component-boundary prefix of p, shortest
// first, ending with p itself.
func classifyPrefixes(p string) []string {
	out := []string{}
	for i := 0; ; {
		j := strings.IndexByte(p[i:], '/')
		if j < 0 {
			return append(out, p)
		}
		out = append(out, p[:i+j])
		i += j + 1
	}
}
