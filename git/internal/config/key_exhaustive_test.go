package config

// Exhaustive bounded proof for CanonicalKey, the command-line config key
// grammar. Domain: every string of length <= 6 over {a, A, 0, ., -, _, \n}
// (137,257 inputs), which contains every accepted shape (one and two dots),
// empty section/name, non-alphanumeric bytes, and a newline in each position.
//
// Laws proved by exhaustion on that domain: acceptance matches an independent
// model, the result is a fixed point of CanonicalKey and lookupKey, dots keep
// their positions, only the section and variable name are folded, the
// subsection is copied verbatim, and splitKey rebuilds the result.

import (
	"strings"
	"testing"
)

func keyModel(key string) (string, bool) {
	if key == "" {
		return "", false
	}
	first := strings.IndexByte(key, '.')
	last := strings.LastIndexByte(key, '.')
	if first <= 0 || last == len(key)-1 || strings.IndexByte(key, '\n') >= 0 {
		return "", false
	}
	section, name := key[:first], key[last+1:]
	for i := 0; i < len(section); i++ {
		if c := section[i]; !isAlnum(c) && c != '-' {
			return "", false
		}
	}
	if !isAlpha(name[0]) {
		return "", false
	}
	for i := 0; i < len(name); i++ {
		if c := name[i]; !isAlnum(c) && c != '-' {
			return "", false
		}
	}
	return strings.ToLower(section) + key[first:last+1] + strings.ToLower(name), true
}

func TestCanonicalKeyLawsExhaustive(t *testing.T) {
	alphabet := []byte{'a', 'A', '0', '.', '-', '_', '\n'}
	var all []string
	var grow func(string, int)
	grow = func(prefix string, left int) {
		all = append(all, prefix)
		if left == 0 {
			return
		}
		for _, c := range alphabet {
			grow(prefix+string(c), left-1)
		}
	}
	grow("", 6)

	for _, in := range all {
		got, err := CanonicalKey(in)
		want, ok := keyModel(in)
		if (err == nil) != ok {
			t.Fatalf("CanonicalKey(%q): error %v, model accepts %v", in, err, ok)
		}
		if !ok {
			if got != "" {
				t.Fatalf("CanonicalKey(%q) failed but returned %q", in, got)
			}
			continue
		}
		if got != want {
			t.Fatalf("CanonicalKey(%q) = %q, model %q", in, got, want)
		}
		if again, err := CanonicalKey(got); err != nil || again != got {
			t.Fatalf("CanonicalKey not idempotent: %q -> %q -> %q, %v", in, got, again, err)
		}
		if lookupKey(got) != got {
			t.Fatalf("canonical key %q is not a lookup fixed point (%q)", got, lookupKey(got))
		}
		first, last := strings.IndexByte(in, '.'), strings.LastIndexByte(in, '.')
		if strings.IndexByte(got, '.') != first || strings.LastIndexByte(got, '.') != last {
			t.Fatalf("CanonicalKey(%q) = %q moved the dots", in, got)
		}
		if got[:first] != strings.ToLower(in[:first]) || got[last+1:] != strings.ToLower(in[last+1:]) {
			t.Fatalf("CanonicalKey(%q) = %q: section/name not folded", in, got)
		}
		if got[first:last+1] != in[first:last+1] {
			t.Fatalf("CanonicalKey(%q) = %q: subsection changed", in, got)
		}
		section, sub, hasSub, name := splitKey(got)
		rebuilt := section + "." + name
		if hasSub {
			rebuilt = section + "." + sub + "." + name
		}
		if rebuilt != got {
			t.Fatalf("splitKey(%q) rebuilds %q", got, rebuilt)
		}
	}
}
