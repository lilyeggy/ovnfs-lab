package refs

// Properties of ref-name validation, the gate every update passes through.
// git check-ref-format is the oracle: for a generated corpus of names with
// each option variant, acceptance must agree, and the normalizing form must
// be a fixed point whose slash runs are collapsed. The generator uses a fixed
// seed so a divergence names a reproducible string.

import (
	"math/rand"
	"os/exec"
	"strings"
	"testing"
)

func refRandomName(rng *rand.Rand) string {
	parts := []string{
		"a", "b", "x1", "HEAD", "main", "feature", "-", "@", "{", "}",
		".", "..", ".lock", ":", "?", "*", "[", "\\", " ", "~", "^",
		"refs", "heads", "tags", "remotes", "a.b", "a-b", "A",
	}
	var b strings.Builder
	for i := 0; i < 1+rng.Intn(5); i++ {
		if i > 0 {
			b.WriteByte('/')
		}
		b.WriteString(parts[rng.Intn(len(parts))])
	}
	return b.String()
}

func TestCheckRefFormatMatchesGitRandom(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir, env := t.TempDir(), isolatedGitEnv(t)
	rng := rand.New(rand.NewSource(3121))
	variants := []struct {
		flags []string
		opts  FormatOptions
	}{
		{nil, FormatOptions{}},
		{[]string{"--allow-onelevel"}, FormatOptions{AllowOneLevel: true}},
		{[]string{"--refspec-pattern"}, FormatOptions{RefspecPattern: true}},
		{[]string{"--normalize"}, FormatOptions{Normalize: true}},
		{[]string{"--normalize", "--allow-onelevel", "--refspec-pattern"}, FormatOptions{Normalize: true, AllowOneLevel: true, RefspecPattern: true}},
	}
	seen := map[string]bool{}
	accepted := 0
	for i := 0; i < 300; i++ {
		name := refRandomName(rng)
		if seen[name] || strings.HasPrefix(name, "-") {
			// A leading dash is parsed by git as an option; the package
			// documents that it accepts such a component.
			continue
		}
		seen[name] = true
		for _, v := range variants {
			_, _, gitErr := runGitIn(dir, env, append(append([]string{"check-ref-format"}, v.flags...), name)...)
			got, err := CheckRefFormat(name, v.opts)
			if (gitErr == nil) != (err == nil) {
				t.Fatalf("CheckRefFormat(%q, %+v) = %v; git accepts: %v", name, v.opts, err, gitErr == nil)
			}
			if err == nil {
				accepted++
				if v.opts.Normalize {
					if again, err := CheckRefFormat(got, v.opts); err != nil || again != got {
						t.Fatalf("normalized name %q -> %q is not a fixed point (%v)", name, got, err)
					}
					if strings.Contains(got, "//") || strings.HasPrefix(got, "/") {
						t.Fatalf("normalized name %q still has a slash run", got)
					}
				} else if got != name {
					t.Fatalf("accepted name changed: %q -> %q", name, got)
				}
			} else if !strings.Contains(err.Error(), "invalid reference name") {
				t.Fatalf("rejection does not name the sentinel: %v", err)
			}
		}
	}
	if accepted == 0 {
		t.Fatal("generator produced no accepted names")
	}
}

func TestNormalizeSlashesFixedPoint(t *testing.T) {
	rng := rand.New(rand.NewSource(3127))
	alphabet := []string{"a", "/", "b", "//"}
	for i := 0; i < 4000; i++ {
		var b strings.Builder
		for j := 0; j < 1+rng.Intn(9); j++ {
			b.WriteString(alphabet[rng.Intn(len(alphabet))])
		}
		in := b.String()
		out := normalizeSlashes(in)
		if again := normalizeSlashes(out); again != out {
			t.Fatalf("case %d: not idempotent %q -> %q -> %q", i, in, out, again)
		}
		if strings.HasPrefix(out, "/") || strings.Contains(out, "//") {
			t.Fatalf("case %d: slash run survived %q -> %q", i, in, out)
		}
		if strings.ReplaceAll(strings.Trim(in, "/"), "/", "") != strings.ReplaceAll(strings.Trim(out, "/"), "/", "") {
			t.Fatalf("case %d: non-slash bytes changed %q -> %q", i, in, out)
		}
	}
}
