package smb

// Pure properties for SMB fixes:
//  c219d58/faa4366  followed links are marked on every SMB 3 dialect;
//  da75b44          attribute-only opens do not take part in sharing checks;
//  438172b          drive and UNC link targets must be treated as absolute.
// The path and access-mark checks run entirely in memory; the wire-level
// dialect and reparse-mark checks use the existing loopback test client,
// with no external daemon or network.

import (
	"errors"
	"io/fs"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stencil-hq/ovnfs/ntinfo"
)

// TestSMBPathLawsProperty enumerates the rules smbPath must apply to every
// path component: backslashes are separators, dot and empty components are
// dropped, parent traversal and named streams other than :$DATA are refused,
// and illegal characters or control bytes are refused.
func TestSMBPathLawsProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(0x534d4250))
	good := []string{"a", "a/b", `a\b`, "a/./b", `a\.\b`, "a/b/c"}
	bad := map[string]uint32{
		"../a": statusObjectNameInvalid, `..\a`: statusObjectNameInvalid,
		"a/../b": statusObjectNameInvalid, "a/:stream": statusObjectNameNotFound,
		"a/:$index": statusObjectNameNotFound, "a/*": statusObjectNameInvalid,
		"a?b": statusObjectNameInvalid, "a<b": statusObjectNameInvalid,
		"a\x01b": statusObjectNameInvalid, string([]byte{0xff, 'a'}): statusObjectNameInvalid,
		"a/\x00b": statusObjectNameInvalid,
	}
	for _, p := range good {
		got, st := smbPath(p)
		if st != statusSuccess {
			t.Errorf("smbPath(%q) status %#x", p, st)
		}
		want := strings.ReplaceAll(p, `\`, "/")
		for strings.Contains(want, "/./") {
			want = strings.ReplaceAll(want, "/./", "/")
		}
		if got != want {
			t.Errorf("smbPath(%q) = %q, want %q", p, got, want)
		}
	}
	for p, wantSt := range bad {
		if _, st := smbPath(p); st != wantSt {
			t.Errorf("smbPath(%q) status %#x, want %#x", p, st, wantSt)
		}
	}
	// Random legal names must round trip through the canonical form.
	alphabet := []byte("abcXYZ019 ._-")
	for i := 0; i < 300; i++ {
		parts := make([]string, 1+rng.Intn(4))
		for j := range parts {
			b := make([]byte, 1+rng.Intn(8))
			for k := range b {
				b[k] = alphabet[rng.Intn(len(alphabet))]
			}
			parts[j] = strings.TrimSpace(string(b))
			if parts[j] == "" {
				parts[j] = "a"
			}
		}
		p := strings.Join(parts, `\`)
		got, st := smbPath(p)
		want := make([]string, 0, len(parts))
		for _, p := range parts {
			if p != "." {
				want = append(want, p)
			}
		}
		if st != statusSuccess || got != strings.Join(want, "/") {
			t.Errorf("smbPath(%q) = %q, %#x", p, got, st)
		}
	}
}

// TestUTF16CodecProperty pins the wire encoding of names: shadowing every
// rune, including surrogate pairs, must round trip and the encoded length
// must match utf16Len.
func TestUTF16CodecProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(0x55544631))
	runes := []rune{'a', 'Z', '0', ' ', '/', '\\', '中', '🚀', 0xffff}
	for i := 0; i < 300; i++ {
		var s strings.Builder
		for j := 0; j < 1+rng.Intn(16); j++ {
			s.WriteRune(runes[rng.Intn(len(runes))])
		}
		want := s.String()
		b := utf16Append(nil, want)
		if len(b) != utf16Len(want) || len(b)%2 != 0 {
			t.Fatalf("%q: encoded %d bytes, utf16Len %d", want, len(b), utf16Len(want))
		}
		if got := utf16Decode(b); got != want {
			t.Fatalf("round trip %q = %q", want, got)
		}
	}
}

// TestShareCompatibleAttributeOnlyProperty generalizes da75b44: an open
// without data, execute or delete rights (for example FILE_READ_ATTRIBUTES)
// participates in no sharing check, whatever share mode its peers hold.
func TestShareCompatibleAttributeOnlyProperty(t *testing.T) {
	const data = accessReadData | accessWriteData | accessAppendData | accessExecute | accessDelete
	rng := rand.New(rand.NewSource(0x53484152))
	for i := 0; i < 500; i++ {
		otherRights := uint32(rng.Intn(1 << 12))
		otherShare := uint32(rng.Intn(8))
		o := &open{access: otherRights, shareAccess: otherShare}
		// Attribute-only rights are outside the read/write/delete classes.
		attrOnly := uint32(rng.Intn(1<<20+1)) &^ data
		if !shareCompatible(attrOnly, 0, o) {
			t.Fatalf("attribute-only access %#x vs %+v was refused", attrOnly, o)
		}
		if !shareCompatible(attrOnly, uint32(rng.Intn(8)), o) {
			t.Fatalf("attribute-only access %#x with a share mode was refused", attrOnly)
		}
		if !shareCompatible(0, 0, &open{}) {
			t.Fatal("zero access must not take part in sharing")
		}
	}
}

// TestFollowedLinkDialectProperty checks c219d58/faa4366 over every SMB 3
// dialect and each kind of link name: opening through a followed link sets
// SMB2_CREATE_FLAG_REPARSEPOINT in CREATE flags; opening the link itself, a
// link in an earlier component or a plain name does not. SMB 2.002 has no
// flag field and must leave it clear.
func TestFollowedLinkDialectProperty(t *testing.T) {
	fixture := startSMB(t, nil, func(lower, upper string) {
		if err := os.MkdirAll(filepath.Join(lower, "dir"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(lower, "dir", "child"), []byte("data"), 0o644); err != nil {
			t.Fatal(err)
		}
		for link, target := range map[string]string{"filelink": "dir/child", "dirlink": "dir", "chain": "dirlink"} {
			if err := os.Symlink(target, filepath.Join(upper, link)); err != nil {
				t.Fatal(err)
			}
		}
	})
	cases := []struct {
		name    string
		options uint32
		want    bool
	}{
		{"filelink", 0x40, true},
		{"dirlink", 0x1, true},
		{"chain", 0x1, true},
		{"filelink", 0x200040, false}, // FILE_OPEN_REPARSE_POINT
		{"dirlink/child", 0x40, false},
		{"dir/child", 0x40, false},
	}
	for dialect, supported := range map[uint16]bool{0x0202: false, 0x0210: false, 0x0300: true, 0x0302: true, 0x0311: true} {
		c := newWireClient(t, fixture.address)
		c.negotiate([]uint16{dialect})
		c.expectStatus(c.login("", "", true), wireSuccess)
		c.expectStatus(c.treeConnect("test"), wireSuccess)
		for _, tc := range cases {
			id, r := c.create(tc.name, 1, tc.options)
			c.expectStatus(r, wireSuccess)
			flagged := r.body[3]&1 != 0
			if want := tc.want && supported; flagged != want {
				t.Errorf("dialect %#x %s options %#x: flag %v, want %v", dialect, tc.name, tc.options, flagged, want)
			}
			c.expectStatus(c.close(id), wireSuccess)
		}
	}
}

// TestNTLinkTargetAbsoluteProperty covers 438172b: a link stored with a
// drive or UNC target must be classified absolute by both SMB's path
// resolver and the reparse codec, so it is never treated as relative to the
// link's parent.
func TestNTLinkTargetAbsoluteProperty(t *testing.T) {
	for _, target := range []string{
		"C:/dir/file", "c:/", "//srv/share/dir", "//?/C:/dir", "//./C:/dir",
		"/dir/file", "//srv/share",
	} {
		if !ntinfo.IsAbs(target) {
			t.Errorf("IsAbs(%q) = false", target)
		}
	}
	for _, target := range []string{"dir/file", "../dir", "C:dir", "1:/dir", "x/C:/dir"} {
		if ntinfo.IsAbs(target) {
			t.Errorf("IsAbs(%q) = true", target)
		}
	}
	// A reparse buffer carrying a link target must decode to the same
	// classification; malformed buffers must fail with fs.ErrInvalid.
	for _, target := range []string{"C:/dir/file", "//srv/share/dir", "/dir/file", "dir/file"} {
		b, err := ntinfo.SymlinkReparse(target)
		if err != nil {
			t.Fatal(err)
		}
		got, err := ntinfo.ParseSymlinkReparse(b)
		if err != nil || ntinfo.IsAbs(got) != ntinfo.IsAbs(target) {
			t.Errorf("%q decoded to %q, %v", target, got, err)
		}
	}
	if _, err := ntinfo.ParseSymlinkReparse([]byte{1, 2, 3}); !errors.Is(err, fs.ErrInvalid) {
		t.Errorf("malformed buffer: %v", err)
	}
}
