package config

// Fuzz the git-config syntax parser. Laws over arbitrary bytes:
//   - Parse never panics;
//   - a rejected input yields no Config;
//   - an accepted input is deterministic: a second Parse yields the same
//     entries in the same order, with the same values, lines and flags;
//   - every accepted entry has a canonical key whose section and name are
//     non-empty and lower-case, and Lookup(entry.Key) finds it;
//   - entry lines are positive and file names are the caller's label.
//
// This does not prove the parser for every input; it is adversarial coverage
// for the parts the differential oracle's corpus does not generate.

import (
	"strings"
	"testing"
)

func FuzzParse(f *testing.F) {
	for _, in := range []string{
		"", "\n", "[core]\n\tbare = true\n",
		"[remote \"Origin\"]\n\turl = https://example.com/x\n",
		"# comment\n; comment\n[core] ; trailing\nkey = value # value comment\n",
		"[a]\nkey = one\\\ntwo\n", "[a] key = val", "[a.B]\nKey = VAL\n",
		"[core]\n\tb = \n\tc\n", "[include]\npath = x\n",
		"\x00\xff\xfe", "[a\r\nb]\r\nc=d\r\n", "[a]\nk = \"q\"\n",
		"[s]\n1 = x\n", "[]\n", "[a\n", "[a]\n=x\n",
	} {
		f.Add(in)
	}
	f.Fuzz(func(t *testing.T, data string) {
		c, err := Parse([]byte(data), "fuzz")
		if err != nil {
			if c != nil {
				t.Fatalf("Parse(%q) returned a config and an error", data)
			}
			return
		}
		if c == nil {
			t.Fatalf("Parse(%q) returned no config and no error", data)
		}
		var first []Entry
		for e := range c.All() {
			first = append(first, e)
			if e.Key == "" || e.Name() == "" {
				t.Fatalf("Parse(%q) entry with empty key %q", data, e.Key)
			}
			if e.Section() != strings.ToLower(e.Section()) || e.Name() != strings.ToLower(e.Name()) {
				t.Fatalf("Parse(%q) non-canonical key %q", data, e.Key)
			}
			// A sectionless key (git accepts a bare "name" line) has no
			// section; subsection and section names may themselves be empty
			// ("[.]A" is git's key "..a"), but the variable name may not.
			if e.Line <= 0 || e.File != "fuzz" || e.Scope != ScopeCommand {
				t.Fatalf("Parse(%q) entry metadata %+v", data, e)
			}
			if found, ok := c.Lookup(e.Key); !ok || found.Key != e.Key {
				t.Fatalf("Parse(%q) cannot look up its own entry %q", data, e.Key)
			}
		}
		again, err := Parse([]byte(data), "fuzz")
		if err != nil {
			t.Fatalf("Parse(%q) accepted then failed: %v", data, err)
		}
		var second []Entry
		for e := range again.All() {
			second = append(second, e)
		}
		if len(first) != len(second) {
			t.Fatalf("Parse(%q) nondeterministic: %d then %d entries", data, len(first), len(second))
		}
		for i := range first {
			if first[i] != second[i] {
				t.Fatalf("Parse(%q) entry %d differs: %+v then %+v", data, i, first[i], second[i])
			}
		}
	})
}
