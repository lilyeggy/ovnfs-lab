package config

// Exhaustive bounded proof for expandPath and expandTilde, git's pathname
// tilde expansion.
//
// Domain: every string of length <= 5 over the 13 bytes
// {~, /, a, ., :, (, ), o, p, t, i, n, l}: 1 + 13 + 13^2 + 13^3 + 13^4 + 13^5
// = 402,234 inputs. The alphabet contains everything needed to write a leading
// "~", "~/" and "~user/" (the only resolvable short user on this host is "lp"),
// plus ":(optional)" as a literal, so prefix handling, slash handling and
// non-expansion are all exercised. HOME is synthetic.
//
// Laws checked on every input: expansion matches an independent model; only a
// leading "~" can change the input; a leading "~/" uses HOME and a leading
// "~user/" a user in the table; ":(optional)" stays literal; an error occurs
// exactly for a leading "~user" naming an unknown user; and expandPath and
// expandTilde agree, returning the input otherwise unchanged (no cleaning).
//
// Bounded exhaustion only: these laws are proved on this finite set of inputs,
// not for every possible string or for hosts with other user databases.

import (
	"os/user"
	"runtime"
	"strings"
	"testing"
)

const (
	tildeGround      = "~/a.:()optinl"
	tildeMaxLen      = 5
	tildeSyntheticHm = "/synthetic/home"
)

// tildeUsers returns the finite user table: the short account names over the
// alphabet that resolve on this host. Git for Windows never expands ~user, so
// the table is empty there.
func tildeUsers(t *testing.T) map[string]string {
	t.Helper()
	users := make(map[string]string)
	if runtime.GOOS == "windows" {
		return users
	}
	for _, name := range []string{"lp"} {
		if u, err := user.Lookup(name); err == nil {
			users[name] = u.HomeDir
		}
	}
	return users
}

// tildeModel is an independent restatement of git's expansion: locate the user
// name after a leading '~' up to the first '/', map "" to HOME and a name
// through the table, and splice the home in front of the untouched remainder.
// unknown reports an error for a non-empty name absent from the table.
func tildeModel(in, home string, users map[string]string) (out string, unknown bool) {
	if !strings.HasPrefix(in, "~") {
		return in, false
	}
	name := in[1:]
	if i := strings.IndexByte(name, '/'); i >= 0 {
		name = name[:i]
	}
	var h string
	if name == "" {
		h = home
	} else {
		var ok bool
		if h, ok = users[name]; !ok {
			return "", true
		}
	}
	return h + in[1+len(name):], false
}

// tildeInputs returns every string of length 0..maxLen over alphabet.
func tildeInputs(alphabet string, maxLen int) []string {
	all := []string{""}
	var grow func(prefix string, left int)
	grow = func(prefix string, left int) {
		if left == 0 {
			return
		}
		for i := 0; i < len(alphabet); i++ {
			next := prefix + alphabet[i:i+1]
			all = append(all, next)
			grow(next, left-1)
		}
	}
	grow("", maxLen)
	return all
}

func TestExpandPathTildeLawsExhaustive(t *testing.T) {
	env := cpLookup(map[string]string{"HOME": tildeSyntheticHm})
	users := tildeUsers(t)
	inputs := tildeInputs(tildeGround, tildeMaxLen)
	if got, want := len(inputs), 402234; got != want {
		t.Fatalf("enumerated %d inputs, want %d", got, want)
	}

	expanded, errored, literal := 0, 0, 0
	for _, in := range inputs {
		// expandPath's result, existence flag and error.
		p, exists, err := expandPath(in, env)
		// expandTilde must make the same decision.
		tp, terr := expandTilde(in, env)
		if p != tp || (err == nil) != (terr == nil) {
			t.Fatalf("expandPath(%q) = %q, %v, %v; expandTilde = %q, %v", in, p, exists, err, tp, terr)
		}

		want, unknown := tildeModel(in, tildeSyntheticHm, users)
		if unknown {
			if err == nil {
				t.Fatalf("expandPath(%q) = %q, nil error; model says unknown user", in, p)
			}
			if p != "" || exists {
				t.Fatalf("expandPath(%q) errored but returned %q, exists=%v", in, p, exists)
			}
			if !strings.HasPrefix(in, "~") || len(in) == 1 {
				t.Fatalf("expandPath(%q) reported an unknown user for a non-~user input", in)
			}
			errored++
			continue
		}
		if err != nil {
			t.Fatalf("expandPath(%q): %v; model accepts it as %q", in, err, want)
		}
		if !exists {
			t.Fatalf("expandPath(%q) = %q, exists=false; model accepts it", in, p)
		}
		if p != want {
			t.Fatalf("expandPath(%q) = %q, model %q", in, p, want)
		}

		if !strings.HasPrefix(in, "~") {
			// Only a leading '~' expands; ":(optional)" and everything else is
			// returned exactly as written.
			if p != in {
				t.Fatalf("expandPath(%q) = %q: changed a non-tilde input", in, p)
			}
			literal++
		} else {
			expanded++
			// The text after the leading "~name" is untouched: no cleaning of
			// ".", "..", "//", or a ":(optional)" suffix.
			name := in[1:]
			if i := strings.IndexByte(name, '/'); i >= 0 {
				name = name[:i]
			}
			home := tildeSyntheticHm
			if name != "" {
				home = users[name]
			}
			if p != home+in[1+len(name):] {
				t.Fatalf("expandPath(%q) = %q, want home %q plus unchanged %q", in, p, home, in[1+len(name):])
			}
			if again, againExists, againErr := expandPath(p, env); againErr != nil || !againExists || again != p {
				t.Fatalf("expandPath not a fixed point on %q: %q -> %q, exists=%v, %v",
					in, p, again, againExists, againErr)
			}
		}

		if strings.Contains(in, ":(optional)") && !strings.HasPrefix(in, "~") {
			if p != in {
				t.Fatalf("expandPath(%q) = %q: path magic was interpreted", in, p)
			}
		}
	}
	total := expanded + errored + literal
	if total != len(inputs) {
		t.Fatalf("classified %d of %d inputs (expanded=%d errored=%d literal=%d)",
			total, len(inputs), expanded, errored, literal)
	}
	t.Logf("%d inputs: %d expanded, %d unknown-user errors, %d literal", total, expanded, errored, literal)
}
