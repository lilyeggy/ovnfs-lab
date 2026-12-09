package walk

// Exhaustive bounded proof of ruleIndex's equivalence to the linear scan over a
// finite domain.
//
// Rule domain: 19 hand-written ignore rules, covering every index bucket
// (keyLiteral, keySuffix, keyPath, keyAnchored) and every form that must fall
// back to keySlow (`**`, `{}`, `[]`, and backslash escapes), plus dirOnly and
// whitelist rules. Each subset of those 19 rules of size <= 3 (1,160 subsets,
// in source order) is padded with 70 non-matching literal filler rules, so
// every list crosses indexMinRules and every list has more non-slow rules than
// slow ones, which is what makes parseIgnore call buildIndex.
//
// Path domain: every path over the component alphabet
// {src, foo, bar, build, x.log} of depth 0..3 (1 + 5 + 25 + 125 = 156 paths),
// with isDir in {false, true}: 312 (path, isDir) pairs per subset.
//
// Checked: 1,160 * 312 = 361,920 (path, isDir, subset) pairs, each comparing
// the indexed matcher with a linear scan of the identical rule list. The bucket
// partition and last-match-wins are also pinned on a hand-built list.
//
// This is bounded exhaustion, not a general proof: it says nothing about paths
// with other components or about rule sets outside the 19-rule set.

import (
	"fmt"
	"testing"
)

// exhaustiveRuleLines is the finite rule set. Its keys use the path alphabet
// below so matches and near misses both occur.
var exhaustiveRuleLines = []string{
	"build/",      // keyLiteral, dirOnly
	"*.log",       // keySuffix
	"foo",         // keyLiteral
	"src",         // keyLiteral
	"/src/x.log",  // keyPath
	"/foo",        // keyPath
	"foo/bar",     // keyPath
	"src/*.log",   // keyAnchored (src)
	"foo/**",      // keyAnchored (foo)
	"foo*bar",     // keySlow (basename glob, lone '*' not a suffix)
	"?tmp",        // keySlow (basename '?')
	"[sb]*",       // keySlow (bracket class)
	"*.{a,b}",     // keySlow (alternation)
	`foo\*bar`,    // keySlow (escape)
	"**",          // keySlow (all)
	"**/build/**", // keySlow (leading **/)
	"*/bar",       // keySlow (first component wildcard)
	"!foo",        // whitelist keyLiteral
	"!x.log",      // whitelist keyLiteral
}

// exhaustiveFillerRules is how many literal rules pad every subset. With 70
// filler rules plus at most 3 selected rules, every list is larger than
// indexMinRules and has more non-slow rules than slow ones.
const exhaustiveFillerRules = 70

// exhaustiveRules compiles lines and appends the non-matching filler rules.
func exhaustiveRules(t *testing.T, lines []string) []rule {
	t.Helper()
	rules := make([]rule, 0, len(lines)+exhaustiveFillerRules)
	for _, line := range lines {
		r, ok := parseRule(line)
		if !ok {
			t.Fatalf("parseRule(%q) rejected", line)
		}
		rules = append(rules, r)
	}
	for i := 0; i < exhaustiveFillerRules; i++ {
		line := fmt.Sprintf("zz-no-match-%02d", i)
		r, ok := parseRule(line)
		if !ok {
			t.Fatalf("parseRule(%q) rejected", line)
		}
		rules = append(rules, r)
	}
	return rules
}

// exhaustivePathComponents is the finite component alphabet. Depth is bounded
// at 3, so no filler rule (whose key starts "zz-no-match-") can match.
var exhaustivePathComponents = []string{"src", "foo", "bar", "build", "x.log"}

// exhaustivePaths returns every '/'-joined path of depth 0..maxDepth over
// exhaustivePathComponents.
func exhaustivePaths(maxDepth int) []string {
	paths := []string{""}
	level := []string{""}
	for depth := 0; depth < maxDepth; depth++ {
		var next []string
		for _, prefix := range level {
			for _, component := range exhaustivePathComponents {
				if prefix == "" {
					next = append(next, component)
				} else {
					next = append(next, prefix+"/"+component)
				}
			}
		}
		paths = append(paths, next...)
		level = next
	}
	return paths
}

// exhaustiveSubsets returns the masks of subsets of n items with at most k
// members, including the empty subset.
func exhaustiveSubsets(n, k int) []uint32 {
	var masks []uint32
	for mask := uint32(0); mask < 1<<n; mask++ {
		if bitsSet(mask) <= k {
			masks = append(masks, mask)
		}
	}
	return masks
}

func bitsSet(mask uint32) int {
	n := 0
	for ; mask != 0; mask &= mask - 1 {
		n++
	}
	return n
}

func TestIgnoreIndexMatchesLinearExhaustive(t *testing.T) {
	rules := exhaustiveRuleLines
	subsets := exhaustiveSubsets(len(rules), 3)
	paths := exhaustivePaths(3)

	if got, want := len(subsets), 1+len(rules)+len(rules)*(len(rules)-1)/2+
		len(rules)*(len(rules)-1)*(len(rules)-2)/6; got != want {
		t.Fatalf("enumerated %d subsets, want %d", got, want)
	}
	if got, want := len(paths), 156; got != want {
		t.Fatalf("enumerated %d paths, want %d", got, want)
	}

	checks := 0
	for _, mask := range subsets {
		var lines []string
		for i, line := range rules {
			if mask&(1<<i) != 0 {
				lines = append(lines, line)
			}
		}
		all := exhaustiveRules(t, lines)

		indexed := &ignoreFile{}
		for _, r := range all {
			indexed.add(r)
		}
		indexed.buildIndex()
		if !indexed.hasIndex() {
			t.Fatalf("subset %#x did not build an index", mask)
		}
		linear := &ignoreFile{rules: indexed.rules, anchored: indexed.anchored}
		if linear.hasIndex() {
			t.Fatalf("linear copy of subset %#x has an index", mask)
		}

		for _, path := range paths {
			for _, isDir := range []bool{false, true} {
				got, want := indexed.match(path, isDir), linear.match(path, isDir)
				if got != want {
					t.Fatalf("subset %#x: match(%q, isDir=%v) = %d, linear = %d (rules %q)",
						mask, path, isDir, got, want, lines)
				}
				checks++
			}
		}
	}
	if checks != len(subsets)*len(paths)*2 {
		t.Fatalf("ran %d checks, want %d", checks, len(subsets)*len(paths)*2)
	}
	if checks >= 1e6 {
		t.Fatalf("ran %d checks, want < 1e6", checks)
	}
	t.Logf("checked %d (subset, path, isDir) triples", checks)
}

// TestIgnoreIndexPartitionExhaustive pins that buildIndex places every rule in
// exactly the bucket indexKey chose for it, and that no rule lands elsewhere.
func TestIgnoreIndexPartitionExhaustive(t *testing.T) {
	f := &ignoreFile{}
	for _, r := range exhaustiveRules(t, exhaustiveRuleLines) {
		f.add(r)
	}
	f.buildIndex()

	seen := make([]int, len(f.rules))
	check := func(bucket string, kind ruleKeyKind, key string, idxs []int) {
		for _, i := range idxs {
			if seen[i] != 0 {
				t.Fatalf("rule %d (%v) indexed twice", i, f.rules[i].glob)
			}
			seen[i] = 1
			if got := f.rules[i].keyKind; got != kind {
				t.Fatalf("rule %d in %s bucket but keyKind %d", i, bucket, got)
			}
			if got := f.rules[i].key; got != key {
				t.Fatalf("rule %d in %s[%q] but key %q", i, bucket, key, got)
			}
		}
	}
	for key, idxs := range f.index.literal {
		check("literal", keyLiteral, key, idxs)
	}
	for key, idxs := range f.index.suffix {
		check("suffix", keySuffix, key, idxs)
	}
	for key, idxs := range f.index.path {
		check("path", keyPath, key, idxs)
	}
	for key, idxs := range f.index.anchored {
		check("anchored", keyAnchored, key, idxs)
	}
	check("slow", keySlow, "", f.index.slow)
	for i, placed := range seen {
		if placed == 0 {
			t.Fatalf("rule %d (%q, kind %d) not indexed", i, f.rules[i].key, f.rules[i].keyKind)
		}
	}
}

// TestIgnoreIndexLastMatchWinsExhaustive pins ordering on hand-built lists:
// in every positional permutation of an ignore and a whitelist rule that both
// match, the later rule decides, with and without the index.
func TestIgnoreIndexLastMatchWinsExhaustive(t *testing.T) {
	cases := [][]string{
		{"*.log", "!x.log"},
		{"!x.log", "*.log"},
		{"foo", "!foo", "*.log"},
		{"*.log", "!foo", "foo"},
		{"foo", "!foo", "foo"},
		{"!foo", "foo", "!foo"},
	}
	for _, lines := range cases {
		rules := exhaustiveRules(t, lines)
		indexed := &ignoreFile{}
		for _, r := range rules {
			indexed.add(r)
		}
		indexed.buildIndex()
		linear := &ignoreFile{rules: rules, anchored: indexed.anchored}
		for _, path := range []string{"x.log", "foo", "a/foo", "a/x.log"} {
			for _, isDir := range []bool{false, true} {
				got, want := indexed.match(path, isDir), linear.match(path, isDir)
				if got != want {
					t.Fatalf("rules %q: match(%q, %v) = %d, linear %d", lines, path, isDir, got, want)
				}
				// Independently: the last rule in lines that matches decides.
				decide := matchNone
				for i := len(lines) - 1; i >= 0 && decide == matchNone; i-- {
					r, _ := parseRule(lines[i])
					if r.dirOnly && !isDir {
						continue
					}
					if r.glob.Match(path) {
						if r.whitelist {
							decide = matchWhitelist
						} else {
							decide = matchIgnore
						}
					}
				}
				if got != decide {
					t.Fatalf("rules %q: match(%q, %v) = %d, last matching rule gives %d", lines, path, isDir, got, decide)
				}
			}
		}
	}
}

// TestIgnoreIndexEveryBucketExhaustive pins that the rule set above exercises
// each bucket, so the equivalence test is not vacuous for a bucket.
func TestIgnoreIndexEveryBucketExhaustive(t *testing.T) {
	f := &ignoreFile{}
	for _, r := range exhaustiveRules(t, exhaustiveRuleLines) {
		f.add(r)
	}
	f.buildIndex()
	if len(f.index.literal) == 0 || len(f.index.suffix) == 0 ||
		len(f.index.path) == 0 || len(f.index.anchored) == 0 || len(f.index.slow) == 0 {
		t.Fatalf("bucket sizes literal=%d suffix=%d path=%d anchored=%d slow=%d",
			len(f.index.literal), len(f.index.suffix), len(f.index.path),
			len(f.index.anchored), len(f.index.slow))
	}
	var got []string
	for key := range f.index.literal {
		got = append(got, "literal:"+key)
	}
	for key := range f.index.suffix {
		got = append(got, "suffix:"+key)
	}
	for key := range f.index.path {
		got = append(got, "path:"+key)
	}
	for key := range f.index.anchored {
		got = append(got, "anchored:"+key)
	}
	for _, required := range []string{
		"literal:build", "literal:foo", "literal:src", "literal:x.log",
		"suffix:.log", "path:src/x.log", "path:foo", "path:foo/bar",
		"anchored:src", "anchored:foo",
	} {
		if !stringsSliceContains(got, required) {
			t.Fatalf("bucket list %v missing %q", got, required)
		}
	}
}

func stringsSliceContains(values []string, want string) bool {
	for _, v := range values {
		if v == want {
			return true
		}
	}
	return false
}
