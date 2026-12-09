package smb

// Exhaustive bounded proofs for the pure SMB path and UTF-16 codecs.
//
// smbPath domain: every path of 1..4 components from a 16-component universe
// {a, A, ., .., "", :x, :$DATA, ::$DATA, a:$DATA, a:stream, "a b", *, 0x01,
// 0xff (invalid UTF-8), "a.", "a..."} joined by either '/' or '\' at each
// separator: 541,200 inputs. That covers empty and dot components, traversal,
// both accepted stream spellings, refused streams, illegal characters,
// control bytes and invalid UTF-8.
//
// UTF-16 domain: every Unicode code point 0..0x10FFFF (1,114,112), every
// 16-bit code unit alone (65,536), every high/low surrogate pair
// (1,048,576), and every ordered pair from boundary code units (81).
//
// Bounded exhaustion: these laws hold on the enumerated inputs, not for every
// string.

import (
	"encoding/binary"
	"strings"
	"testing"
	"unicode/utf16"
	"unicode/utf8"
)

func smbPathInputs() []string {
	components := []string{
		"a", "A", ".", "..", "",
		":x", ":$DATA", "::$DATA", "a:$DATA", "a:stream",
		"a b", "*", "\x01", "\xff", "a.", "a...",
	}
	var all []string
	var walk func(parts []string, seps []byte)
	walk = func(parts []string, seps []byte) {
		if len(parts) > 0 {
			all = append(all, joinWith(parts, seps))
		}
		if len(parts) == 4 {
			return
		}
		for _, c := range components {
			if len(parts) == 0 {
				walk([]string{c}, nil)
				continue
			}
			for _, sep := range []byte{'/', '\\'} {
				walk(append(append([]string{}, parts...), c), append(append([]byte{}, seps...), sep))
			}
		}
	}
	walk(nil, nil)
	return all
}

func joinWith(parts []string, seps []byte) string {
	var b strings.Builder
	for i, p := range parts {
		if i > 0 {
			b.WriteByte(seps[i-1])
		}
		b.WriteString(p)
	}
	return b.String()
}

// smbPathModel is an independent restatement of smbPath's grammar.
func smbPathModel(name string) (string, uint32) {
	if !utf8.ValidString(name) || strings.ContainsRune(name, 0) {
		return "", statusObjectNameInvalid
	}
	name = strings.ReplaceAll(name, "\\", "/")
	var clean []string
	for _, p := range strings.Split(name, "/") {
		if p == "" || p == "." {
			continue
		}
		if p == ".." {
			return "", statusObjectNameInvalid
		}
		if i := strings.IndexByte(p, ':'); i >= 0 {
			stream := p[i:]
			if !strings.EqualFold(stream, ":$DATA") && !strings.EqualFold(stream, "::$DATA") {
				return "", statusObjectNameNotFound
			}
			p = p[:i]
			if p == "" || p == "." || p == ".." {
				return "", statusObjectNameInvalid
			}
		}
		if strings.ContainsAny(p, "\"<>|*?") {
			return "", statusObjectNameInvalid
		}
		for _, r := range p {
			if r < 32 {
				return "", statusObjectNameInvalid
			}
		}
		clean = append(clean, p)
	}
	return strings.Join(clean, "/"), statusSuccess
}

func TestSMBPathLawsExhaustive(t *testing.T) {
	for _, in := range smbPathInputs() {
		got, st := smbPath(in)
		want, wantSt := smbPathModel(in)
		if st != wantSt {
			t.Fatalf("smbPath(%q) status %#x, model %#x", in, st, wantSt)
		}
		if st != statusSuccess {
			if got != "" {
				t.Fatalf("smbPath(%q) refused with %#x but returned %q", in, st, got)
			}
			if st != statusObjectNameInvalid && st != statusObjectNameNotFound {
				t.Fatalf("smbPath(%q) refused with unexpected status %#x", in, st)
			}
			continue
		}
		if got != want {
			t.Fatalf("smbPath(%q) = %q, model %q", in, got, want)
		}
		// The accepted form is canonical and stable.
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
	}
}

func utf16UnitBytes(u uint16) []byte {
	b := make([]byte, 2)
	binary.LittleEndian.PutUint16(b, u)
	return b
}

func TestUTF16ScalarRoundTripExhaustive(t *testing.T) {
	// Every code point Go can put in a string. Invalid scalar values
	// (surrogates, > U+10FFFF) become U+FFFD in string conversion, which is
	// the replacement utf16Decode also produces, so the round trip must hold.
	for cp := 0; cp <= 0x10FFFF; cp++ {
		s := string(rune(cp))
		b := utf16Append(nil, s)
		if len(b) != utf16Len(s) {
			t.Fatalf("U+%04X: encoded %d bytes, utf16Len %d", cp, len(b), utf16Len(s))
		}
		if len(b)%2 != 0 {
			t.Fatalf("U+%04X: odd UTF-16 length %d", cp, len(b))
		}
		if got := utf16Decode(b); got != s {
			t.Fatalf("U+%04X: decode(encode(%q)) = %q", cp, s, got)
		}
	}
}

func TestUTF16UnitDecodeExhaustive(t *testing.T) {
	// Every 16-bit unit alone: unpaired surrogates are replaced, everything
	// else survives, and re-encoding the decoded string is stable.
	for u := 0; u <= 0xFFFF; u++ {
		s := utf16Decode(utf16UnitBytes(uint16(u)))
		if !utf8.ValidString(s) {
			t.Fatalf("unit %#04x: decoded to invalid UTF-8 %q", u, s)
		}
		b := utf16Append(nil, s)
		if len(b) != utf16Len(s) {
			t.Fatalf("unit %#04x: decoded %q encodes to %d bytes, utf16Len %d", u, s, len(b), utf16Len(s))
		}
		if again := utf16Decode(b); again != s {
			t.Fatalf("unit %#04x: decode/encode not stable: %q -> %q", u, s, again)
		}
	}
}

func TestUTF16SurrogatePairExhaustive(t *testing.T) {
	// Every high surrogate followed by every low surrogate: the only pairs
	// that encode one astral scalar. Decode must yield that scalar and
	// re-encoding it must reproduce the exact two units.
	for hs := 0xD800; hs <= 0xDBFF; hs++ {
		for ls := 0xDC00; ls <= 0xDFFF; ls++ {
			in := append(utf16UnitBytes(uint16(hs)), utf16UnitBytes(uint16(ls))...)
			want := string(utf16.Decode([]uint16{uint16(hs), uint16(ls)}))
			if want == "�" {
				t.Fatalf("pair %#04x %#04x: stdlib did not decode a valid pair", hs, ls)
			}
			got := utf16Decode(in)
			if got != want {
				t.Fatalf("pair %#04x %#04x: %q, want %q", hs, ls, got, want)
			}
			if back := utf16Append(nil, got); string(back) != string(in) {
				t.Fatalf("pair %#04x %#04x: re-encoded %x, want %x", hs, ls, back, in)
			}
			if utf16Len(got) != 4 {
				t.Fatalf("pair %#04x %#04x: utf16Len(%q) = %d, want 4", hs, ls, got, utf16Len(got))
			}
		}
	}
	// Boundary units in every order: malformed pairs must decode to
	// replacement characters and stay stable under re-encoding.
	units := []uint16{0x0000, 0x0041, 0xD7FF, 0xD800, 0xDBFF, 0xDC00, 0xDFFF, 0xE000, 0xFFFF}
	for _, a := range units {
		for _, b := range units {
			in := append(utf16UnitBytes(a), utf16UnitBytes(b)...)
			s := utf16Decode(in)
			if !utf8.ValidString(s) {
				t.Fatalf("pair %#04x %#04x: invalid UTF-8 %q", a, b, s)
			}
			if back := utf16Append(nil, s); utf16Decode(back) != s {
				t.Fatalf("pair %#04x %#04x: not stable", a, b)
			}
			if utf16Len(s) != len(utf16Append(nil, s)) {
				t.Fatalf("pair %#04x %#04x: utf16Len mismatch for %q", a, b, s)
			}
		}
	}
}
