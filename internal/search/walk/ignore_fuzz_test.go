package walk

// Fuzz campaign for the ignore-rule index. The exhaustive test proves
// equivalence on a fixed rule set and path alphabet; this fuzz target explores
// arbitrary rule lines and paths against the same law, that the indexed matcher
// returns what a linear scan of the identical rule list returns. It is
// test-only and does not change the exhaustive proofs.

import (
	"strings"
	"testing"
)

func FuzzIgnoreIndexMatchesLinear(f *testing.F) {
	for _, seed := range []string{
		"*.log",
		"!keep.log",
		"build/",
		"src/*.log\nfoo/**",
		"[ab]*.go\n*.{a,b}",
		`foo\*bar`,
		"**\n**/build/**\n*/bar",
		"/src/x.log\n/foo\nfoo/bar",
	} {
		f.Add(seed, "src/x.log", false)
		f.Add(seed, "foo/bar", true)
	}
	f.Fuzz(func(t *testing.T, in, path string, isDir bool) {
		if len(in) > 4096 || len(path) > 4096 {
			return
		}
		var lines []string
		for _, line := range strings.Split(in, "\n") {
			if _, ok := parseRule(line); ok {
				lines = append(lines, line)
			}
			if len(lines) == 200 {
				break
			}
		}
		all := exhaustiveRules(t, lines)

		indexed := &ignoreFile{}
		for _, r := range all {
			indexed.add(r)
		}
		indexed.buildIndex()
		linear := &ignoreFile{rules: indexed.rules, anchored: indexed.anchored}
		if got, want := indexed.match(path, isDir), linear.match(path, isDir); got != want {
			t.Fatalf("indexed match(%q, isDir=%v) = %d, linear = %d (rules %q)", path, isDir, got, want, lines)
		}
	})
}
