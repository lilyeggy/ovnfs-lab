package git

// Differential test: ovnfs's ignore engine against the real git binary.
//
// The ignore code reimplements git's pattern syntax in process. Every rule it
// gets wrong is a file the agent sees when it should not (or misses when it
// should). Rather than assert on hand-written cases, this test asks git itself:
// for a random .gitignore line, both engines must agree on every candidate path.
//
// Run a longer hunt with:
//   go test ./git -run TestIgnoreAgreesWithGit -count=1 -v -args -n 20000

import (
	"flag"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

var diffN = flag.Int("n", 500, "random .gitignore lines to compare against git")

var diffAlphabet = []string{
	"a", "b", "x", "1", ".", "-",
	"*", "**", "?", "/",
	"[ab]", "[!a]", "[a-c]", "[[:alpha:]]",
	" ", "  ", "\\ ", "\\\\", "\\", "\\*",
	"!", "#",
}

func randomIgnoreLine(r *rand.Rand) string {
	var b strings.Builder
	for range 1 + r.Intn(6) {
		b.WriteString(diffAlphabet[r.Intn(len(diffAlphabet))])
	}
	return b.String()
}

// ignoredWithRules mirrors Ignore.Ignored for a bare rule slice.
func ignoredWithRules(rules []ignoreRule, p string, dir bool) bool {
	match := func(parts []string, d bool) bool {
		for n := len(rules) - 1; n >= 0; n-- {
			if rules[n].matches(parts, d) {
				return !rules[n].include
			}
		}
		return false
	}
	parts := strings.Split(p, "/")
	for n := 1; n < len(parts); n++ {
		if match(parts[:n], true) {
			return true
		}
	}
	return match(parts, dir)
}

func TestIgnoreAgreesWithGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	repo := t.TempDir()
	if out, err := exec.Command("git", "-C", repo, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}

	cands := []string{
		"a", "b", "x", "xy", "a1", "a.b", "a-b", "ab",
		"a ", "a  ", "a   ", "sp ", "sp  ", "x ",
		"d/a", "d/b", "d/a ", "d/n/a", "d/n/m/b",
	}
	for _, c := range cands {
		p := filepath.Join(repo, c)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range cands {
		if err := os.WriteFile(filepath.Join(repo, c), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	rng := rand.New(rand.NewSource(1))
	mismatches := 0
	for i := 0; i < *diffN && mismatches < 25; i++ {
		line := randomIgnoreLine(rng)
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if err := os.WriteFile(filepath.Join(repo, ".gitignore"), []byte(line+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		cmd := exec.Command("git", "-C", repo, "check-ignore", "--no-index", "-z", "--stdin")
		cmd.Stdin = strings.NewReader(strings.Join(cands, "\x00"))
		out, _ := cmd.Output() // exit 1 means "nothing ignored"
		gitIgnored := make(map[string]bool)
		for _, p := range strings.Split(string(out), "\x00") {
			if p != "" {
				gitIgnored[p] = true
			}
		}

		rules, err := parseIgnore(strings.NewReader(line+"\n"), nil, false)
		if err != nil {
			t.Fatalf("parseIgnore(%q): %v", line, err)
		}

		for _, c := range cands {
			got := ignoredWithRules(rules, c, false)
			want := gitIgnored[c]
			if got != want {
				mismatches++
				t.Errorf("line %q path %q: ovnfs=%v git=%v", line, c, got, want)
			}
		}
	}
	if mismatches > 0 {
		t.Logf("%d mismatches found in %d lines", mismatches, *diffN)
	}
}
