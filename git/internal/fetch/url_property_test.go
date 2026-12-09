package fetch

// Deterministic properties for the URL disambiguation helpers behind
// 66c16c5 ("matched git for windows url and helper handling"): drive-prefix
// recognition, Windows path validity, local-vs-scp classification, and
// home-relative path handling. These are the pure parts; running a helper is
// covered by the existing table tests.

import (
	"runtime"
	"strings"
	"testing"
)

// TestDosDrivePrefixProperty checks that exactly one character followed by a
// colon counts as a drive, as connect.c does, including non-ASCII characters
// (Windows may assign any of them with subst).
func TestDosDrivePrefixProperty(t *testing.T) {
	for c := 0x20; c <= 0x7e; c++ {
		s := string(rune(c)) + ":rest"
		if got := dosDrivePrefix(s); got != 2 {
			t.Fatalf("dosDrivePrefix(%q) = %d, want 2", s, got)
		}
	}
	for _, s := range []string{"é:rest", "éé:rest"} {
		want := len(s[:strings.IndexByte(s, ':')]) + 1
		if got := dosDrivePrefix(s); got != want {
			t.Fatalf("dosDrivePrefix(%q) = %d, want %d", s, got, want)
		}
	}
	// The prefix is bounded to the first few bytes, so a longer run of
	// non-ASCII bytes is not a drive.
	for _, s := range []string{"", "abc", "ab:cd", "ééé:rest", "éééé:rest", "a"} {
		if got := dosDrivePrefix(s); got != 0 {
			t.Fatalf("dosDrivePrefix(%q) = %d, want 0", s, got)
		}
	}
}

const safeComponent = "abcXYZ019_-"

// TestValidWin32PathProperty checks the port of is_valid_win32_path: ordinary
// components are valid, while forbidden characters, device names and trailing
// spaces or periods are not.
func TestValidWin32PathProperty(t *testing.T) {
	for _, p := range []string{
		"", "a", "a/b", "a/b/c", "a\\b", "C:foo", ".", "..",
		"a/..", "a/.", "a b", "é/ü", "COM0", "COM10", "LPTA", "NULx",
	} {
		if !validWin32Path(p) {
			t.Fatalf("validWin32Path(%q) = false, want true", p)
		}
	}
	for _, c := range []string{":", "<", ">", `"`, "|", "?", "*", "\x01"} {
		for _, p := range []string{"a/" + c, "a/x" + c + "y", "a/" + c + "x"} {
			if validWin32Path(p) {
				t.Fatalf("validWin32Path(%q) = true, want false (forbidden %q)", p, c)
			}
		}
	}
	for _, tc := range []struct {
		p    string
		want bool
	}{
		{"a/a.", false}, {"a/a ", false}, {"a/. ", false},
		{".", true}, {"..", true}, {"a/..x", true},
	} {
		if got := validWin32Path(tc.p); got != tc.want {
			t.Fatalf("validWin32Path(%q) = %v, want %v", tc.p, got, tc.want)
		}
	}
	// Every case variant of a reserved name is refused, with any of the
	// suffixes Windows ignores.
	for _, name := range []string{
		"CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$",
		"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT0", "LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9",
	} {
		for _, suffix := range []string{"", " ", ".txt", ":x"} {
			for _, variant := range []string{name, strings.ToLower(name), strings.ToUpper(name)} {
				if !reservedName(variant + suffix) {
					t.Fatalf("reservedName(%q) = false, want true", variant+suffix)
				}
				if validWin32Path("dir/" + variant + suffix) {
					t.Fatalf("validWin32Path(%q) = true, want false", "dir/"+variant+suffix)
				}
			}
		}
	}
}

// TestIsLocalPathProperty checks urls.adoc's disambiguation with no git
// subprocess: a colon only makes an address remote when no slash precedes it,
// and (on Windows) when it is not a valid drive path.
func TestIsLocalPathProperty(t *testing.T) {
	for _, p := range []string{"", "a", "a/b", "a/b:c", "/x:y", "./a:b", "foo/bar:baz"} {
		if !isLocalPath(p) {
			t.Fatalf("isLocalPath(%q) = false, want true", p)
		}
	}
	for _, p := range []string{"host:path", "user@host:path", "[::1]:path", "a:b"} {
		if isLocalPath(p) {
			t.Fatalf("isLocalPath(%q) = true, want false", p)
		}
	}
	if runtime.GOOS == "windows" {
		// connect.c treats X: as a drive only when the rest is a valid path;
		// a forbidden character makes it the scp form instead.
		for _, p := range []string{"C:x", `C:\x`, "C:/x"} {
			if !isLocalPath(p) {
				t.Fatalf("isLocalPath(%q) = false on windows, want true", p)
			}
		}
		if isLocalPath(`C:?`) {
			t.Fatalf("isLocalPath(%q) = true on windows, want false", `C:?`)
		}
	}
}

// TestTildePathProperty checks that only the leading slash of "/~user" is
// dropped, and other paths are untouched.
func TestTildePathProperty(t *testing.T) {
	for _, p := range []string{"/~user/repo", "/~", "/~a/b/c"} {
		if got, want := tildePath(p), p[1:]; got != want {
			t.Fatalf("tildePath(%q) = %q, want %q", p, got, want)
		}
	}
	for _, p := range []string{"", "a", "a/~user", "/a", "~user"} {
		if got := tildePath(p); got != p {
			t.Fatalf("tildePath(%q) = %q, want unchanged", p, got)
		}
	}
}
