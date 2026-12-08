package git

// Exhaustive properties for ignore-rule preprocessing, over every string
// up to length 6 from the alphabet that matters to gitignore line endings.
// These are proofs by exhaustion for that finite domain, not samples.

import (
	"testing"
)

func TestTrimTrailingSpacesLawsExhaustive(t *testing.T) {
	alphabet := []byte{'a', ' ', '\\'}
	var all []string
	all = append(all, "")
	for length := 1; length <= 6; length++ {
		var grow func(prefix string, left int)
		grow = func(prefix string, left int) {
			if left == 0 {
				all = append(all, prefix)
				return
			}
			for _, c := range alphabet {
				grow(prefix+string(c), left-1)
			}
		}
		grow("", length)
	}
	for _, in := range all {
		out := trimTrailingSpaces(in)
		if len(out) > len(in) {
			t.Fatalf("grew: %q -> %q", in, out)
		}
		if in[:len(out)] != out {
			t.Fatalf("not a prefix: %q -> %q", in, out)
		}
		if out != trimTrailingSpaces(out) {
			t.Fatalf("not idempotent: %q -> %q -> %q", in, out, trimTrailingSpaces(out))
		}
		// A remaining trailing space must be quoted by an immediately
		// preceding backslash; otherwise trimming was incomplete.
		if len(out) > 0 && out[len(out)-1] == ' ' {
			if len(out) < 2 || out[len(out)-2] != '\\' {
				t.Fatalf("unquoted trailing space: %q -> %q", in, out)
			}
		}
	}
}
