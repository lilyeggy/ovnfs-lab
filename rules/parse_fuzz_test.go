package rules

// Fuzz the rule parser: every input either fails with an error (no panic) or
// yields a rule whose class is valid, whose Text is non-empty and trimmed, and
// whose String() re-parses to the same class and predicate. Accepted rules
// must evaluate against every Facts state without panicking, and Classify over
// them must return a component-boundary prefix.

import (
	"strings"
	"testing"
)

func FuzzParseLine(f *testing.F) {
	for _, line := range []string{
		"source *", "cache ignored & dir", "local size > 100MB",
		"hidden .DS_Store | ._*", "source !tracked & (venvdir | dir)",
		"source", "", "# comment", "bogus *", "source a#b",
		"cache dir & (node_modules | __pycache__)", "SOURCE *",
		"source (", "source a |", "source size < 1KB", "\xff",
		"source \n#", "source \f#", "source a\n#b",
	} {
		f.Add(line)
	}
	paths := []string{"", "a", "a/b", "a/b/c", ".git", "node_modules/x", "x.go"}
	f.Fuzz(func(t *testing.T, line string) {
		r, err := ParseLine(line, "fuzz")
		if err != nil {
			if err.Error() == "" {
				t.Fatalf("ParseLine(%q) failed with an empty error", line)
			}
			return
		}
		switch r.Class {
		case Source, Cache, Local, Hidden:
		default:
			t.Fatalf("ParseLine(%q) class %q", line, r.Class)
		}
		if r.Text == "" || strings.TrimSpace(r.Text) != r.Text {
			t.Fatalf("ParseLine(%q) text %q", line, r.Text)
		}
		want := string(r.Class) + " " + r.Text
		if r.String() != want {
			t.Fatalf("Rule.String() = %q, want %q", r.String(), want)
		}
		again, err := ParseLine(r.String(), "fuzz2")
		if err != nil || again.Class != r.Class || again.Text != r.Text {
			t.Fatalf("reparse of %q = %+v, %v; want %v %q", r.String(), again, err, r.Class, r.Text)
		}
		for state := 0; state < 32; state++ {
			facts := testFacts{state: state}
			for _, p := range paths {
				_ = r.Matches(p, facts) // must not panic
			}
			set := Set{Rules: []Rule{r, {Class: Source, Text: "*", expr: mustExpr(t)}}}
			d := set.Classify("a/b/c", func(string) Facts { return facts })
			if d.At != "" {
				// At is always a component-boundary prefix of the path.
				const p = "a/b/c"
				if !strings.HasPrefix(p, d.At) || (len(d.At) < len(p) && p[len(d.At)] != '/') {
					t.Fatalf("Classify decided at %q, not a prefix boundary", d.At)
				}
			}
		}
	})
}

func mustExpr(t *testing.T) node {
	t.Helper()
	e, err := parseExpr("*")
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// TestRuleStringRoundTripLaw pins the invariant the fuzzer found broken for
// "source \n#": every accepted rule's String() must parse back to the same
// class and predicate. A predicate whose first character is '#' cannot be
// written after the class word (it reads as a comment), so ParseLine now
// rejects it instead of accepting a rule its own renderer cannot reproduce.
func TestRuleStringRoundTripLaw(t *testing.T) {
	classes := []string{"source", "cache", "local", "hidden"}
	seps := []string{" ", "\t", "\n", "\f", "\v", " ", "\n\n"}
	preds := []string{"*", "a#b", "#", "#x", "a # b", "\n#", "size > 1MB", "(a | b)", "a\t#b"}
	seen := 0
	for _, class := range classes {
		for _, sep := range seps {
			for _, pred := range preds {
				line := class + sep + pred
				r, err := ParseLine(line, "t")
				if err != nil {
					if r != (Rule{}) {
						t.Fatalf("ParseLine(%q) error with %+v", line, r)
					}
					continue
				}
				seen++
				again, err := ParseLine(r.String(), "t2")
				if err != nil || again.Class != r.Class || again.Text != r.Text {
					t.Fatalf("ParseLine(%q) = %v %q, but String() %q reparses to %v %q, %v",
						line, r.Class, r.Text, r.String(), again.Class, again.Text, err)
				}
			}
		}
	}
	if seen == 0 {
		t.Fatal("no line was accepted")
	}
}
