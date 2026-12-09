package smb

// Fuzz companion to TestSMBPathLawsExhaustive: the bounded proof covers paths
// of up to four components; the fuzzer explores longer and stranger ones
// against the same independent model and the same canonical-form laws.

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func FuzzSMBPathMatchesModel(f *testing.F) {
	for _, in := range []string{
		"a", "a/b", "a\\b", "a/./b", "a/../b", "a//b", ":$DATA", "a:$DATA",
		"a::$DATA", "a:stream", "a b", "*", "\x01", "\xff", "",
	} {
		f.Add(in)
	}
	for _, in := range []string{"/", "\\", "a/b/c/d/e/f/g", strings.Repeat("a/", 400), "a\x00b", "\xff\xfe"} {
		f.Add(in)
	}
	f.Fuzz(func(t *testing.T, in string) {
		got, st := smbPath(in)
		want, wantSt := smbPathModel(in)
		if st != wantSt {
			t.Fatalf("smbPath(%q) status %#x, model %#x", in, st, wantSt)
		}
		if st != statusSuccess {
			if got != "" {
				t.Fatalf("smbPath(%q) refused with %#x but returned %q", in, st, got)
			}
			return
		}
		if got != want {
			t.Fatalf("smbPath(%q) = %q, model %q", in, got, want)
		}
		if !utf8.ValidString(got) {
			t.Fatalf("smbPath(%q) = %q: invalid UTF-8", in, got)
		}
		if strings.ContainsAny(got, "\\\"<>|*?:") {
			t.Fatalf("smbPath(%q) = %q: keeps a refused byte", in, got)
		}
		if got != "" {
			if got[0] == '/' || got[len(got)-1] == '/' || strings.Contains(got, "//") {
				t.Fatalf("smbPath(%q) = %q: not slash-canonical", in, got)
			}
			for _, r := range got {
				if r < 32 {
					t.Fatalf("smbPath(%q) = %q: keeps control rune %#x", in, got, r)
				}
			}
		}
		if again, st2 := smbPath(got); st2 != statusSuccess || again != got {
			t.Fatalf("smbPath not idempotent on %q: %q -> %q, %#x", in, got, again, st2)
		}
	})
}
