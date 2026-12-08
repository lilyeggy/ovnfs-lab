package git

// The index is an optimization: for any rule set and path it must return what
// the linear scan returns. This checks that directly, over random rules that
// exercise every bucket (literal basenames, glob tails, anchored parts, **,
// bracket classes, escapes, negation, directory-only, several domains). The
// differential fuzzer in ignore_diff_test.go checks the same answers against
// git; this isolates the index from git and from the walk.

import (
	"math/rand"
	"strings"
	"testing"
)

func TestIgnoreIndexMatchesLinear(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	comps := []string{
		"a", "b", "c", "build", "vendor", "d1", "d2", "sub",
		"x.go", "y.log", "z.txt", "a.go", "ab.go", "b.log",
		"*.go", "*.log", "a*", "*b", "?b", "[ab]c", "[!a]b", `\*`, "**",
	}
	domains := []string{"", "d1", "d1/d2", "a", "a/b", "sub"}
	for round := 0; round < 3000; round++ {
		ig, err := NewIgnore(nil)
		if err != nil {
			t.Fatal(err)
		}
		for k := 0; k < 1+rng.Intn(3); k++ {
			var lines []string
			for p := 0; p < 1+rng.Intn(10); p++ {
				var b strings.Builder
				if rng.Intn(4) == 0 {
					b.WriteByte('!')
				}
				if rng.Intn(3) == 0 {
					b.WriteByte('/')
				}
				for j := 0; j < 1+rng.Intn(2); j++ {
					if j > 0 {
						b.WriteByte('/')
					}
					b.WriteString(comps[rng.Intn(len(comps))])
				}
				if rng.Intn(5) == 0 {
					b.WriteByte('/')
				}
				lines = append(lines, b.String())
			}
			if err := ig.Add(domains[rng.Intn(len(domains))], []byte(strings.Join(lines, "\n"))); err != nil {
				t.Fatal(err)
			}
		}
		for k := 0; k < 40; k++ {
			var ps []string
			for j := 0; j < 1+rng.Intn(4); j++ {
				ps = append(ps, comps[rng.Intn(len(comps))])
			}
			parts := strings.Split(strings.Join(ps, "/"), "/")
			dir := rng.Intn(2) == 0
			got := ig.matchIndexed(parts, dir)
			want := ig.match(parts, dir)
			if got != want {
				t.Fatalf("round %d path %q dir=%v: indexed=%v linear=%v rules=%+v",
					round, strings.Join(ps, "/"), dir, got, want, ig.patterns)
			}
		}
	}
}
