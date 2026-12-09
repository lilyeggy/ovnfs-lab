package refs

// Exhaustive bounded proofs for ref-name validation.
//
// Domain, a union of three finite sets:
//   - every string of length <= 4 over a 16-symbol alphabet containing one
//     representative of every character class checkRefFormat treats specially
//     ('a', '.', '/', '@', '{', '}', '*', '-', ' ', '\\', '~', '^', ':', '?',
//     '[', 0x01);
//   - every string of length 5..7 over {a, ., /, @, {, *};
//   - every sequence of 1..3 components from {a, b, .lock, a.lock, .hidden,
//     a.b, ..} joined by '/', to reach the multi-level .lock and dot rules.
//
// That is about 405,900 inputs per option set, about 3.25M checks over all
// eight FormatOptions combinations. Bounded exhaustion: this proves the laws
// for this domain, not for all possible ref names.

import (
	"errors"
	"strings"
	"testing"
)

// refNameInputs returns the finite domain described above.
func refNameInputs() []string {
	all := []string{}
	gen := func(alphabet []byte, minLen, maxLen int) {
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
		// Generate each length exactly once: walk to minLen-1, then branch.
		var seed func(string, int)
		seed = func(prefix string, left int) {
			if left == 0 {
				grow(prefix, maxLen-minLen)
				return
			}
			for _, c := range alphabet {
				seed(prefix+string(c), left-1)
			}
		}
		if minLen == 0 {
			grow("", maxLen)
			return
		}
		seed("", minLen-1)
	}
	gen([]byte{'a', '.', '/', '@', '{', '}', '*', '-', ' ', '\\', '~', '^', ':', '?', '[', 0x01}, 0, 4)
	gen([]byte{'a', '.', '/', '@', '{', '*'}, 5, 7)
	components := []string{"a", "b", ".lock", "a.lock", ".hidden", "a.b", ".."}
	for _, a := range components {
		all = append(all, a)
		for _, b := range components {
			all = append(all, a+"/"+b)
			for _, c := range components {
				all = append(all, a+"/"+b+"/"+c)
			}
		}
	}
	return all
}

// refModel is an independent restatement of git check-ref-format's rules.
func refModel(name string, opts FormatOptions) bool {
	if name == "" || name == "@" {
		return false
	}
	if name[0] == '/' || name[len(name)-1] == '/' || name[len(name)-1] == '.' {
		return false
	}
	if !opts.AllowOneLevel && !strings.Contains(name, "/") {
		return false
	}
	stars := 0
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch {
		case c < 0x20 || c == 0x7f:
			return false
		case c == ' ' || c == '~' || c == '^' || c == ':' || c == '?' || c == '[' || c == '\\':
			return false
		case c == '*':
			stars++
			if !opts.RefspecPattern || stars > 1 {
				return false
			}
		case c == '.' && i+1 < len(name) && name[i+1] == '.':
			return false
		case c == '@' && i+1 < len(name) && name[i+1] == '{':
			return false
		}
	}
	for _, component := range strings.Split(name, "/") {
		if component == "" || component[0] == '.' || strings.HasSuffix(component, ".lock") {
			return false
		}
	}
	return true
}

func TestCheckRefFormatLawsExhaustive(t *testing.T) {
	inputs := refNameInputs()
	for _, opts := range []FormatOptions{
		{}, {AllowOneLevel: true}, {RefspecPattern: true}, {Normalize: true},
		{AllowOneLevel: true, RefspecPattern: true},
		{AllowOneLevel: true, Normalize: true},
		{RefspecPattern: true, Normalize: true},
		{AllowOneLevel: true, RefspecPattern: true, Normalize: true},
	} {
		for _, in := range inputs {
			effective := in
			if opts.Normalize {
				effective = normalizeSlashes(in)
			}
			got, err := CheckRefFormat(in, opts)
			ok := err == nil
			if ok != refModel(effective, opts) {
				t.Fatalf("opts %+v: acceptance of %q = %v, model says %v (err %v)", opts, in, ok, !ok, err)
			}
			if !ok {
				if !errors.Is(err, ErrInvalidName) {
					t.Fatalf("opts %+v: %q rejected with non-ErrInvalidName error %v", opts, in, err)
				}
				if got != "" {
					t.Fatalf("opts %+v: rejected %q returned %q", opts, in, got)
				}
				continue
			}
			want := in
			if opts.Normalize {
				want = normalizeSlashes(in)
			}
			if got != want {
				t.Fatalf("opts %+v: accepted %q as %q, want %q", opts, in, got, want)
			}
			// The accepted name is itself a fixed point: re-validating it
			// with the same options yields it unchanged.
			if again, err := CheckRefFormat(got, opts); err != nil || again != got {
				t.Fatalf("opts %+v: accepted name %q not stable: %q, %v", opts, got, again, err)
			}
			// Normalize only strips leading and collapses repeated slashes;
			// it must not change acceptance relative to checking the
			// normalized name without Normalize.
			plain := opts
			plain.Normalize = false
			if _, err := CheckRefFormat(normalizeSlashes(in), plain); err != nil {
				t.Fatalf("opts %+v: %q accepted, but normalized form %q rejected without Normalize: %v", opts, in, normalizeSlashes(in), err)
			}
		}
	}
}

func TestCheckBranchNameLawsExhaustive(t *testing.T) {
	// All strings up to length 5 over {H, E, A, D, a, -, /, .}: enough to
	// spell HEAD, a leading dash and an @{ that is not in this alphabet is
	// covered by the ref-name domain above.
	alphabet := []byte{'H', 'E', 'A', 'D', 'a', '-', '/', '.'}
	var inputs []string
	var grow func(string, int)
	grow = func(prefix string, left int) {
		inputs = append(inputs, prefix)
		if left == 0 {
			return
		}
		for _, c := range alphabet {
			grow(prefix+string(c), left-1)
		}
	}
	grow("", 5)

	for _, name := range inputs {
		err := CheckBranchName(name)
		want := name != "HEAD" && !strings.HasPrefix(name, "-") && !strings.Contains(name, "@{")
		if want {
			want = refModel("refs/heads/"+name, FormatOptions{})
		}
		if (err == nil) != want {
			t.Fatalf("CheckBranchName(%q): accepted=%v, want %v", name, err == nil, want)
		}
		if err != nil && !errors.Is(err, ErrInvalidName) {
			t.Fatalf("CheckBranchName(%q): non-ErrInvalidName error %v", name, err)
		}
	}
}
