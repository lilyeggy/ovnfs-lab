package rules

// Property for 3348f48/04ea36a ("honor hidden rules in --rev checkouts"): the
// new MatchIndex must be exactly the position of Match's rule, so Checkout's
// Explain can recover the deciding hidden rule from the stored index.

import (
	"math/rand"
	"testing"
)

// TestMatchIndexProperty checks MatchIndex against a scan of Matches and
// against Match over random ordered rule sets, paths and all Facts states.
func TestMatchIndexProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(0x3348f48))
	lines := []string{
		"source *.go",
		"source *",
		"hidden .DS_Store | ._*",
		"hidden ignored & dir",
		"cache dir & (node_modules | __pycache__)",
		"cache cachedir",
		"local secret",
		"local size > 1MB",
		"local ignored",
		"hidden !tracked & venvdir",
		"source dir & docs",
		"local dir & build",
	}
	paths := []string{
		"", "a", "a/b", "a/b/c", "main.go", ".DS_Store", ".env",
		"node_modules/x", "build/out", "docs/readme.md", "secret",
	}
	for round := range 80 {
		n := rng.Intn(6)
		set := Set{Rules: make([]Rule, n)}
		for i := range set.Rules {
			r, err := ParseLine(lines[rng.Intn(len(lines))], "test")
			if err != nil {
				t.Fatal(err)
			}
			set.Rules[i] = r
		}
		for _, p := range paths {
			for state := 0; state < 32; state++ {
				f := testFacts{state: state, size: int64(rng.Intn(1 << 21))}
				want := -1
				for i, r := range set.Rules {
					if r.Matches(p, f) {
						want = i
						break
					}
				}
				if got := set.MatchIndex(p, f); got != want {
					t.Fatalf("round %d: MatchIndex(%q, %d) = %d, want %d", round, p, state, got, want)
				}
				r, ok := set.Match(p, f)
				if (want >= 0) != ok {
					t.Fatalf("round %d: Match(%q, %d) ok = %v, want %v", round, p, state, ok, want >= 0)
				}
				if ok {
					w := set.Rules[want]
					if r.Class != w.Class || r.Text != w.Text || r.Origin != w.Origin {
						t.Fatalf("round %d: Match(%q, %d) = %+v, want rule %d %+v", round, p, state, r, want, w)
					}
				}
			}
		}
	}
	if got := (Set{}).MatchIndex("a", testFacts{}); got != -1 {
		t.Fatalf("empty Set.MatchIndex = %d, want -1", got)
	}
	if _, ok := (Set{}).Match("a", testFacts{}); ok {
		t.Fatal("empty Set.Match matched")
	}
}
