package refs

// Exhaustive proof by refinement for normalizeSlashes over all strings up to
// length 7 from {a, /}: the result has no leading or repeated slash and is
// idempotent; it is also a projection that never changes non-slash bytes.
// A trailing slash is deliberately preserved: checkRefFormat validates it.

import "testing"

func TestNormalizeSlashesLawsExhaustive(t *testing.T) {
	all := []string{""}
	for n := 1; n <= 7; n++ {
		var grow func(string, int)
		grow = func(p string, left int) {
			if left == 0 {
				all = append(all, p)
				return
			}
			grow(p+"a", left-1)
			grow(p+"/", left-1)
		}
		grow("", n)
	}
	for _, in := range all {
		out := normalizeSlashes(in)
		if len(out) > 0 && out[0] == '/' {
			t.Fatalf("leading slash: %q -> %q", in, out)
		}
		for i := 1; i < len(out); i++ {
			if out[i] == '/' && out[i-1] == '/' {
				t.Fatalf("double slash: %q -> %q", in, out)
			}
		}
		if out2 := normalizeSlashes(out); out2 != out {
			t.Fatalf("not idempotent: %q -> %q -> %q", in, out, out2)
		}
		// Every non-slash byte survives in order, and the only slashes
		// added are the one trailing slash the input already had.
		strip := func(v string) string {
			for len(v) > 0 && v[0] == '/' {
				v = v[1:]
			}
			for i := 1; i < len(v); i++ {
				if v[i] == '/' && v[i-1] == '/' {
					v = v[:i] + v[i+1:]
					i--
				}
			}
			return v
		}
		if strip(in) != strip(out) || out != normalizeSlashes(in) {
			t.Fatalf("changed suffix: %q -> %q", in, out)
		}
	}
}
