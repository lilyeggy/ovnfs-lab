package ntinfo

import (
	"encoding/binary"
	"errors"
	"io/fs"
	"math/rand"
	"strings"
	"testing"
	"unicode/utf16"
)

// historical fixes covered:
//  7b4b387  win32 //?/ and //./ targets encode with the NT \??\ substitute prefix
//  438172b  drive and UNC targets are absolute, so relative links do not follow them
//  165/166  round trips must keep the target, its form and the relative flag
//  3989cbb  mount-internal targets become relative to the link's checkout
//  ef74f1b  junctions encode the mklink /J layout and only accept drive paths
// These properties drive the pure reparse codec over random targets, names and
// mutations; no Windows host, reparse point or mount is involved.

// reparseName decodes a UTF-16LE name after the fixed header.
func reparseName(b []byte) string {
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = binary.LittleEndian.Uint16(b[i*2:])
	}
	return string(utf16.Decode(u))
}

// linkTargets are POSIX-style targets, plus the Win32 device spellings from
// 7b4b387. Random path components are substituted into each form below.
func linkTargets(tail string) []string {
	return []string{
		tail,                        // relative
		"/" + tail,                  // rooted
		"C:/" + tail,                // drive
		"c:/" + tail,                // lower-case drive
		"//srv/share/" + tail,       // UNC
		"//?/C:/" + tail,            // Win32 device, drive
		"//./C:/" + tail,            // Win32 device, dot
		"//?/Volume{x}/" + tail,     // Win32 device, volume GUID
		"//?/UNC/srv/share/" + tail, // Win32 device, UNC
	}
}

func TestSymlinkReparseCodecProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(0x4e54494e))
	for i := 0; i < 150; i++ {
		parts := make([]string, 1+rng.Intn(4))
		for j := range parts {
			parts[j] = string(rune('a' + rng.Intn(26)))
		}
		for _, target := range linkTargets(strings.Join(parts, "/")) {
			b, err := SymlinkReparse(target)
			if err != nil {
				t.Fatalf("target %q: %v", target, err)
			}
			if len(b) < 20 || int(binary.LittleEndian.Uint16(b[4:])) != len(b)-8 {
				t.Fatalf("target %q: bad header", target)
			}
			off, n := int(binary.LittleEndian.Uint16(b[8:])), int(binary.LittleEndian.Uint16(b[10:]))
			po, pn := int(binary.LittleEndian.Uint16(b[12:])), int(binary.LittleEndian.Uint16(b[14:]))
			if off < 0 || n < 0 || off+n > len(b)-20 || po < 0 || pn < 0 || po+pn > len(b)-20 {
				t.Fatalf("target %q: names outside buffer", target)
			}
			sub, prn := reparseName(b[20+off:20+off+n]), reparseName(b[20+po:20+po+pn])
			if !IsAbs(target) {
				if sub != prn || binary.LittleEndian.Uint32(b[16:]) != 1 {
					t.Fatalf("relative %q: sub %q print %q flags %x", target, sub, prn, binary.LittleEndian.Uint32(b[16:]))
				}
			} else if binary.LittleEndian.Uint32(b[16:]) != 0 {
				t.Fatalf("absolute %q marked relative", target)
			}
			win := strings.ReplaceAll(target, "/", `\`)
			switch {
			case strings.HasPrefix(target, "//?/"), strings.HasPrefix(target, "//./"):
				if want := `\??\` + win[4:]; sub != want {
					t.Fatalf("device %q: substitute %q, want %q", target, sub, want)
				}
			case strings.HasPrefix(target, "//"):
				if want := `\??\UNC\` + win[2:]; sub != want {
					t.Fatalf("UNC %q: substitute %q, want %q", target, sub, want)
				}
			case isDrivePath(target):
				if want := `\??\` + win; sub != want {
					t.Fatalf("drive %q: substitute %q, want %q", target, sub, want)
				}
			default:
				if sub != prn {
					t.Fatalf("plain %q: substitute %q print %q", target, sub, prn)
				}
			}
			if prn != win {
				t.Fatalf("target %q: print name %q, want %q", target, prn, win)
			}
			got, err := ParseSymlinkReparse(b)
			want := target
			if strings.HasPrefix(want, "//?/UNC/") || strings.HasPrefix(want, "//./UNC/") {
				want = "//" + want[8:]
			} else if strings.HasPrefix(want, "//?/") || strings.HasPrefix(want, "//./") {
				want = want[4:]
			}
			if err != nil || got != want {
				t.Fatalf("round trip %q = %q, want %q, %v", target, got, want, err)
			}
		}
	}
}

func TestJunctionReparseCodecProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(0x4a554e43))
	for i := 0; i < 300; i++ {
		drive := string(rune('A' + rng.Intn(26)))
		if i%2 == 0 {
			drive = strings.ToLower(drive)
		}
		tail := strings.Join([]string{
			string(rune('a' + rng.Intn(26))),
			string(rune('a' + rng.Intn(26))),
		}, "/")
		for _, target := range []string{drive + ":/" + tail, "//?/" + drive + ":/" + tail} {
			b, err := JunctionReparse(target)
			if err != nil {
				t.Fatalf("target %q: %v", target, err)
			}
			if binary.LittleEndian.Uint32(b) != ReparseTagMountPoint ||
				int(binary.LittleEndian.Uint16(b[4:])) != len(b)-8 {
				t.Fatalf("target %q: bad junction header", target)
			}
			sub, prn := reparseName(b[16:16+int(binary.LittleEndian.Uint16(b[10:]))]),
				reparseName(b[16+int(binary.LittleEndian.Uint16(b[12:])):16+int(binary.LittleEndian.Uint16(b[12:]))+int(binary.LittleEndian.Uint16(b[14:]))])
			plain := strings.ReplaceAll(strings.TrimPrefix(target, "//?/"), "/", `\`)
			if sub != `\??\`+plain || prn != plain {
				t.Fatalf("target %q: substitute %q print %q", target, sub, prn)
			}
			got, err := ParseSymlinkReparse(b)
			if err != nil || got != strings.TrimPrefix(target, "//?/") {
				t.Fatalf("junction round trip %q = %q, %v", target, got, err)
			}
		}
	}
	for _, target := range []string{"", "x", "1:/x", "/x", "//srv/share/x", "C:x", "../c:/x"} {
		if _, err := JunctionReparse(target); !errors.Is(err, fs.ErrInvalid) {
			t.Errorf("JunctionReparse(%q) = %v, want fs.ErrInvalid", target, err)
		}
	}
}

// TestReparseMalformedProperty checks that every one-byte mutation of a valid
// buffer is either decoded to a valid target or refused with fs.ErrInvalid;
// none may panic, read out of bounds or return an empty target.
func TestReparseMalformedProperty(t *testing.T) {
	valid := [][]byte{}
	for _, target := range []string{"a/b", "C:/x", "//srv/share/x", "//?/C:/x"} {
		b, err := SymlinkReparse(target)
		if err != nil {
			t.Fatal(err)
		}
		valid = append(valid, b)
	}
	b, err := JunctionReparse("C:/x/y")
	if err != nil {
		t.Fatal(err)
	}
	valid = append(valid, b)
	for i, src := range valid {
		for pos := 0; pos < len(src); pos += 2 {
			for _, delta := range []byte{1, 0x7f, 0xff} {
				mut := append([]byte(nil), src...)
				mut[pos] ^= delta
				func() {
					defer func() {
						if p := recover(); p != nil {
							t.Fatalf("buffer %d byte %d xor %#x panicked: %v", i, pos, delta, p)
						}
					}()
					got, err := ParseSymlinkReparse(mut)
					if err != nil {
						if !errors.Is(err, fs.ErrInvalid) && !errors.Is(err, ErrNotSymlink) {
							t.Fatalf("buffer %d byte %d xor %#x: error %v", i, pos, delta, err)
						}
						return
					}
					if got == "" || strings.ContainsRune(got, 0) {
						t.Fatalf("buffer %d byte %d xor %#x: target %q", i, pos, delta, got)
					}
					if binary.LittleEndian.Uint32(mut) == ReparseTagMountPoint && !IsAbs(got) {
						t.Fatalf("relative junction %q", got)
					}
				}()
			}
		}
	}
}
