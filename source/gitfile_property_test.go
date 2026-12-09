package source

// Properties for the private nested-repository directory names (bb7bc07:
// "privatize external nested gitdirs"). An external nested repository's .git
// is mapped to one name below the root's private git directory. The name must
// be stable, fixed-width, free of separators, and one-to-one across distinct
// paths, so no two modules nest or collide only by case.

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
)

// TestExternalModuleNameProperty checks externalModule over a finite domain of
// awkward paths: determinism, the fixed format, no path syntax, and injectivity.
func TestExternalModuleNameProperty(t *testing.T) {
	inputs := []string{
		"", ".", "..", "a", "A", "a/b", "a/b/c", "A/B", "a\\b", "a//b",
		"nested/.git", "nested/.git/modules", "pkg/mod", "pkg_mod", "pkg-mod",
		"é", "été", "UPPER/lower", strings.Repeat("x/", 100),
	}
	seen := make(map[string]string, len(inputs))
	const hexLen = 2 * sha256.Size
	for _, p := range inputs {
		got := externalModule(p)
		if !strings.HasPrefix(got, externalModules) {
			t.Fatalf("externalModule(%q) = %q, want prefix %q", p, got, externalModules)
		}
		suffix := strings.TrimPrefix(got, externalModules)
		if len(suffix) != hexLen {
			t.Fatalf("externalModule(%q) suffix %q has length %d, want %d", p, suffix, len(suffix), hexLen)
		}
		if strings.ContainsAny(suffix, `/\`) {
			t.Fatalf("externalModule(%q) = %q contains a path separator", p, got)
		}
		if _, err := hex.DecodeString(suffix); err != nil {
			t.Fatalf("externalModule(%q) suffix %q is not hex: %v", p, suffix, err)
		}
		// Stable: the name is persisted in module metadata.
		if again := externalModule(p); again != got {
			t.Fatalf("externalModule(%q) is not deterministic: %q then %q", p, got, again)
		}
		// Distinct paths (including case variants) must not share a name: a
		// case-folding volume would merge those directories.
		if prev, ok := seen[suffix]; ok {
			t.Fatalf("paths %q and %q share the module name %q", prev, p, got)
		}
		seen[suffix] = p
		// Independent oracle: the suffix is the SHA-256 of the slash path.
		sum := sha256.Sum256([]byte(p))
		if want := hex.EncodeToString(sum[:]); suffix != want {
			t.Fatalf("externalModule(%q) = %q, want suffix %q", p, got, want)
		}
	}
}

// TestExternalModuleGolden pins the hashed-name format for a known path. The
// name is written into checkouts' git directories; changing it would leave
// existing modules' metadata pointing at a missing directory.
func TestExternalModuleGolden(t *testing.T) {
	// sha256("a/b"), computed independently of the implementation.
	const want = externalModules + "c14cddc033f64b9dea80ea675cf280a015e672516090a5626781153dc68fea11"
	if got := externalModule("a/b"); got != want {
		t.Fatalf("externalModule(%q) = %q, want %q", "a/b", got, want)
	}
}
