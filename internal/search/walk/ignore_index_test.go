package walk

import (
	"context"
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

// parseIgnoreIndexTest compiles lines plus filler rules enough to cross
// indexMinRules, so parseIgnore indexes the list.
func parseIgnoreIndexTest(t *testing.T, lines []string) *ignoreFile {
	t.Helper()
	var b strings.Builder
	for _, line := range lines {
		b.WriteString(line)
		b.WriteByte('\n')
	}
	for n := len(lines); n <= indexMinRules; n++ {
		b.WriteString("filler")
		b.WriteString(strings.Repeat("x", n%3))
		b.WriteString("dir/")
		b.WriteByte('\n')
	}
	return parseIgnore(context.Background(), []byte(b.String()), nil)
}

// TestIgnoreIndexMatchesLinear compares the indexed matcher against the same
// rule list scanned linearly over randomized paths. The rules deliberately
// cover every index bucket plus the forms that must fall back to slow.
func TestIgnoreIndexMatchesLinear(t *testing.T) {
	lines := []string{
		"node_modules/",
		"build/",
		"*.log",
		"!keep.log",
		"*_test.go",
		"?tmp",
		"**/*.tmp",
		"**/build/**",
		"foo/**",
		"foo/bar",
		"/vendor/0/",
		"src/main.go",
		"[ab]*.go",
		"*.{a,b}",
		`\#file`,
		"foo*bar",
		"a/b*c",
		"*",
		"**",
		".env.local",
		"data/**",
	}
	f := parseIgnoreIndexTest(t, lines)
	if f == nil || !f.hasIndex() {
		t.Fatalf("parseIgnore did not build an index: %v", f)
	}
	linear := &ignoreFile{rules: f.rules, anchored: f.anchored}
	if linear.hasIndex() {
		t.Fatal("linear copy unexpectedly has an index")
	}

	components := []string{
		"a", "b", "x", "src", "main.go", "vendor", "0", "build", "node_modules",
		"f.go", "x.log", "keep.log", "important.tmp", "foo", "foobar", "fooXbar",
		"a.b", "file#x", "data", "docs", "WEB", "_test.go",
	}
	rng := rand.New(rand.NewSource(1))
	seen := make(map[string]bool)
	for trial := 0; trial < 20000; trial++ {
		depth := rng.Intn(5)
		parts := make([]string, depth)
		for i := range parts {
			parts[i] = components[rng.Intn(len(components))]
		}
		path := strings.Join(parts, "/")
		if seen[path] {
			continue
		}
		seen[path] = true
		for _, isDir := range []bool{false, true} {
			got, want := f.match(path, isDir), linear.match(path, isDir)
			if got != want {
				t.Fatalf("match(%q, isDir=%v) = %d, linear = %d", path, isDir, got, want)
			}
		}
	}
	if len(seen) < 1000 {
		t.Fatalf("only %d distinct paths exercised", len(seen))
	}
}

// TestIgnoreIndexSkipsSlowHeavy pins that a large rule list whose rules
// cannot be narrowed keeps scanning linearly rather than paying index
// candidate overhead for the same scan.
func TestIgnoreIndexSkipsSlowHeavy(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 200; i++ {
		fmt.Fprintf(&b, "[ab]*.gen%d\n", i)
	}
	f := parseIgnore(context.Background(), []byte(b.String()), nil)
	if f == nil {
		t.Fatal("parseIgnore returned nil")
	}
	if f.hasIndex() {
		t.Fatalf("slow-heavy list of %d rules was indexed", len(f.rules))
	}
	if got := f.match("a.gen7", false); got != matchIgnore {
		t.Fatalf("match = %d, want ignore", got)
	}
}

// TestIgnoreIndexPartitionsRules pins that every rule lands in exactly one
// bucket, so match considers each rule at most once.
func TestIgnoreIndexPartitionsRules(t *testing.T) {
	lines := []string{
		"node_modules/", "*.log", "!keep.log", "**/*.tmp", "foo/bar",
		"/vendor/0/", "[ab]*.go", "*.{a,b}", `\#file`, "foo*bar", "a/b*c", "*", "**",
	}
	f := parseIgnoreIndexTest(t, lines)
	if !f.hasIndex() {
		t.Fatal("parseIgnore did not build an index")
	}
	seen := make(map[int]bool)
	add := func(name string, idxs []int) {
		for _, i := range idxs {
			if seen[i] {
				t.Fatalf("rule %d indexed twice", i)
			}
			seen[i] = true
		}
	}
	for _, idxs := range f.index.literal {
		add("literal", idxs)
	}
	for _, idxs := range f.index.suffix {
		add("suffix", idxs)
	}
	for _, idxs := range f.index.path {
		add("path", idxs)
	}
	for _, idxs := range f.index.anchored {
		add("anchored", idxs)
	}
	add("slow", f.index.slow)
	if len(seen) != len(f.rules) {
		t.Fatalf("indexed %d of %d rules", len(seen), len(f.rules))
	}
}
