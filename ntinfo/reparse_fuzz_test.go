package ntinfo

// Fuzz the reparse encoder/decoder pair. The pair has one job: a target the
// daemon stores must come back unchanged from the buffer Windows hands back
// on a later FSCTL_GET_REPARSE_POINT. Laws:
//
//   - ParseSymlinkReparse never panics on arbitrary bytes;
//   - an accepted buffer's target is non-empty, NUL-free and canonical (a
//     junction's target is absolute);
//   - SymlinkReparse accepts every valid, NUL-free, non-empty target, and
//     ParseSymlinkReparse(encode(t)) is the device-path canonical form of t;
//   - re-encoding a parsed target reproduces the same parsed target, so the
//     frozen form is stable no matter how many round trips it takes.
//
// The encoder must not emit a buffer its own decoder rejects: that would
// silently turn a stored link into a malformed reparse point on Windows.

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func FuzzReparseRoundTrip(f *testing.F) {
	for _, target := range []string{
		"a/b/c", "../x", ".", "..", "/x", "//srv/share/x", "C:/x", "c:/",
		"//?/C:/x", "//./C:/x", "//?/UNC/srv/share/x", "//?/Volume{abc}/x",
		"a b/c", "x\ny", "日本語/ファイル", "😀/x",
		"", "//?/", "//./", "//?/UNC/", "\x00", "a\x00b", "\xff",
	} {
		f.Add(target)
	}
	f.Fuzz(func(t *testing.T, target string) {
		b, err := SymlinkReparse(target)
		if err != nil {
			if b != nil {
				t.Fatalf("SymlinkReparse(%q) failed but returned %d bytes", target, len(b))
			}
			return
		}
		// The encoder claims it can represent target. It must not have done
		// so by dropping or mangling bytes its decoder then rejects.
		if target == "" || strings.ContainsRune(target, 0) || !utf8.ValidString(target) {
			t.Fatalf("SymlinkReparse(%q) accepted an unrepresentable target", target)
		}
		got, err := ParseSymlinkReparse(b)
		if err != nil {
			t.Fatalf("ParseSymlinkReparse(SymlinkReparse(%q)) = %v", target, err)
		}
		want := reparseCanonical(target)
		if got != want {
			t.Fatalf("round trip %q = %q, want %q", target, got, want)
		}
		// Parsed targets are the values the daemon stores; they must survive
		// any later encode/parse cycle unchanged.
		b2, err := SymlinkReparse(got)
		if err != nil {
			t.Fatalf("re-encode %q: %v", got, err)
		}
		again, err := ParseSymlinkReparse(b2)
		if err != nil || again != got {
			t.Fatalf("parsed %q re-encodes to %q, %v", got, again, err)
		}
	})
}

// reparseRepresentable reports whether target survives a reparse buffer: the
// decoder rejects empty targets, NUL and invalid UTF-8, and a target that
// canonicalizes away is a bare device prefix.
func reparseRepresentable(target string) bool {
	return target != "" && !strings.ContainsRune(target, 0) && utf8.ValidString(target) && reparseCanonical(target) != ""
}

// reparseCanonical is the target a symlink reparse buffer decodes to: Windows
// device prefixes are removed and an NT UNC substitute name becomes its
// ordinary //server/share form. It mirrors ParseSymlinkReparse.
func reparseCanonical(target string) string {
	target = strings.ReplaceAll(target, "\\", "/")
	for {
		next := target
		switch {
		case strings.HasPrefix(next, "/??/UNC/"), strings.HasPrefix(next, "//?/UNC/"), strings.HasPrefix(next, "//./UNC/"):
			next = "//" + next[8:]
		case strings.HasPrefix(next, "/??/"), strings.HasPrefix(next, "//?/"), strings.HasPrefix(next, "//./"):
			next = next[4:]
		}
		if next == target {
			return target
		}
		target = next
	}
}

// TestReparseTargetsRoundTrip pins the counterexamples fuzzing found in the
// encoder/decoder pair: targets the encoder cannot carry (empty, NUL, invalid
// UTF-8, a bare device prefix) are refused, while every accepted target comes
// back canonical and stable from a second encode/parse cycle. Before the fix
// SymlinkReparse("") and SymlinkReparse("//?/") produced buffers
// ParseSymlinkReparse rejected, and a Win32 \\?\ substitute decoded to a
// different target than the equivalent \??\ one.
func TestReparseTargetsRoundTrip(t *testing.T) {
	for _, target := range []string{
		"", "\x00", "a\x00b", "\xff", "//?/", "//./", "/??/", `\??\`, `\\?\`,
		"//?///?/x", `\\?\C:\x`, "/??/C:/x", "//?/C:/x", `a\b`, "//?/UNC/srv/x",
		"//./UNC/srv/x", "/??/UNC/srv/x", "//srv/share/x", "a/b",
	} {
		b, err := SymlinkReparse(target)
		if !reparseRepresentable(target) {
			if err == nil {
				t.Errorf("SymlinkReparse(%q) accepted an unrepresentable target", target)
			}
			continue
		}
		if err != nil {
			t.Errorf("SymlinkReparse(%q): %v", target, err)
			continue
		}
		want, err := ParseSymlinkReparse(b)
		if err != nil {
			t.Errorf("ParseSymlinkReparse(SymlinkReparse(%q)): %v", target, err)
			continue
		}
		if want != reparseCanonical(target) {
			t.Errorf("round trip %q = %q, want %q", target, want, reparseCanonical(target))
		}
		b2, err := SymlinkReparse(want)
		if err != nil {
			t.Errorf("re-encode %q: %v", want, err)
			continue
		}
		if again, err := ParseSymlinkReparse(b2); err != nil || again != want {
			t.Errorf("parsed %q re-encodes to %q, %v", want, again, err)
		}
	}
}

// FuzzParseSymlinkReparse treats the parser as untrusted-input boundary code:
// whatever bytes arrive, it reports an error or a target the encoder can
// represent, never panics.
func FuzzParseSymlinkReparse(f *testing.F) {
	for _, target := range []string{"a/b", "C:/x", "//srv/share/x", "//?/C:/x"} {
		b, err := SymlinkReparse(target)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	if b, err := JunctionReparse("C:/x"); err == nil {
		f.Add(b)
	}
	f.Add([]byte{})
	f.Add([]byte{0, 0, 0, 0})
	f.Add(make([]byte, 20))
	f.Fuzz(func(t *testing.T, b []byte) {
		got, err := ParseSymlinkReparse(b)
		if err != nil {
			return
		}
		if got == "" || strings.ContainsRune(got, 0) || !utf8.ValidString(got) {
			t.Fatalf("ParseSymlinkReparse(%x) = %q", b, got)
		}
		// Every accepted target is storable: the encoder must reproduce it.
		enc, err := SymlinkReparse(got)
		if err != nil {
			t.Fatalf("accepted target %q cannot be encoded: %v", got, err)
		}
		back, err := ParseSymlinkReparse(enc)
		if err != nil || back != got {
			t.Fatalf("accepted %q re-encodes to %q, %v", got, back, err)
		}
	})
}
