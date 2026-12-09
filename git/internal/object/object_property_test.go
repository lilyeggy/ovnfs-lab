package object

// Properties for git's object primitives: names, tree entries and pack
// deltas. These are the byte-level contracts every higher layer builds on;
// the corpus is generated from fixed seeds and the domain is small enough
// that any reported counterexample can be reproduced verbatim.

import (
	"bytes"
	"encoding/binary"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func opRandomID(rng *rand.Rand, f Format) ID {
	raw := make([]byte, f.Size())
	rng.Read(raw)
	id, err := IDFromRaw(f, raw)
	if err != nil {
		panic(err)
	}
	return id
}

func TestObjectIDHexRoundTrip(t *testing.T) {
	rng := rand.New(rand.NewSource(3041))
	for _, f := range []Format{SHA1, SHA256} {
		for i := 0; i < 1000; i++ {
			id := opRandomID(rng, f)
			hex := id.String()
			if len(hex) != f.HexSize() || strings.ToUpper(hex) == hex && strings.IndexFunc(hex, func(r rune) bool { return r >= 'a' && r <= 'f' }) >= 0 {
				t.Fatalf("format %v case %d: unexpected hex %q", f, i, hex)
			}
			back, err := ParseID(hex)
			if err != nil || back != id {
				t.Fatalf("format %v case %d: ParseID(%q) = %v, %v", f, i, hex, back, err)
			}
			upper, err := ParseID(strings.ToUpper(hex))
			if err != nil || upper != id {
				t.Fatalf("format %v case %d: uppercase ParseID = %v, %v", f, i, upper, err)
			}
			if parsed, err := ParseIDFormat(f, hex); err != nil || parsed != id {
				t.Fatalf("format %v case %d: ParseIDFormat = %v, %v", f, i, parsed, err)
			}
			raw := id.Raw()
			if !bytes.Equal(raw, id.raw[:f.Size()]) || len(raw) != f.Size() {
				t.Fatalf("format %v case %d: raw name length or content changed", f, i)
			}
			raw[0] ^= 0xff
			if id.Raw()[0] == raw[0] {
				t.Fatalf("format %v case %d: Raw returned an alias", f, i)
			}
			for _, g := range []Format{SHA1, SHA256} {
				if g == f {
					continue
				}
				if other, err := ParseIDFormat(g, hex); err == nil || other.Format() == f {
					t.Fatalf("format %v case %d: accepted %q as %v", f, i, hex, g)
				}
			}
		}
	}
}

func TestTreeEncodingIsSortedAndStable(t *testing.T) {
	rng := rand.New(rand.NewSource(3049))
	names := []string{"a", "a.b", "a0", "b", "z", "A", "d", "d-", "aa", "~"}
	for _, f := range []Format{SHA1, SHA256} {
		for i := 0; i < 500; i++ {
			var entries []TreeEntry
			for j := 0; j < 1+rng.Intn(12); j++ {
				mode := []Mode{ModeFile, ModeExec, ModeSymlink, ModeTree, ModeGitlink}[rng.Intn(5)]
				entries = append(entries, TreeEntry{Name: names[rng.Intn(len(names))], Mode: mode, ID: opRandomID(rng, f)})
			}
			before := slices.Clone(entries)
			data := EncodeTree(entries)
			if !slices.Equal(entries, before) {
				t.Fatalf("format %v case %d: EncodeTree reordered its input", f, i)
			}
			got, err := ParseTree(f, data)
			if err != nil {
				t.Fatalf("format %v case %d: %v", f, i, err)
			}
			if !bytes.Equal(EncodeTree(got), data) {
				t.Fatalf("format %v case %d: tree encoding not stable", f, i)
			}
			for j := 1; j < len(got); j++ {
				if got[j-1].Name == got[j].Name && got[j-1].Mode == got[j].Mode {
					continue // duplicate entries compare equal; git keeps both
				}
				if CompareEntries(got[j-1], got[j]) > 0 {
					t.Fatalf("format %v case %d: entries out of tree order", f, i)
				}
			}
			// Tree order is stable under permutation when names are unique:
			// equal names with different modes have unspecified tie order.
			unique := true
			for a := range entries {
				for b := a + 1; b < len(entries); b++ {
					if entries[a].Name == entries[b].Name {
						unique = false
					}
				}
			}
			if unique {
				rng.Shuffle(len(entries), func(a, b int) { entries[a], entries[b] = entries[b], entries[a] })
				if shuffled := EncodeTree(entries); !bytes.Equal(shuffled, data) {
					t.Fatalf("format %v case %d: tree order depends on input order", f, i)
				}
			}
		}
	}
}

// opAppendSize writes the pack's seven-bit size encoding.
func opAppendSize(b []byte, v uint64) []byte {
	for v >= 0x80 {
		b = append(b, byte(v)|0x80)
		v >>= 7
	}
	return append(b, byte(v))
}

func TestDeltaApplyIsSizeAndCopyBounded(t *testing.T) {
	rng := rand.New(rand.NewSource(3053))
	for i := 0; i < 4000; i++ {
		base := make([]byte, rng.Intn(40))
		rng.Read(base)
		result := make([]byte, rng.Intn(40))
		rng.Read(result)
		// A well-formed delta of alternating copies and inserts must rebuild.
		var delta []byte
		delta = opAppendSize(delta, uint64(len(base)))
		delta = opAppendSize(delta, uint64(len(result)))
		var want []byte
		for len(want) < len(result) {
			if len(base) > 0 && rng.Intn(2) == 0 {
				n := 1 + rng.Intn(min(len(base), len(result)-len(want)))
				off := rng.Intn(len(base) - n + 1)
				// Copy opcode with offset bytes 0 and 1 and size byte 0;
				// size n is encoded as the byte following the opcode.
				delta = append(delta, 0x80|0x01|0x10, byte(off), byte(n))
				want = append(want, base[off:off+n]...)
			} else {
				n := 1 + rng.Intn(len(result)-len(want))
				piece := make([]byte, n)
				rng.Read(piece)
				delta = append(delta, byte(n))
				delta = append(delta, piece...)
				want = append(want, piece...)
			}
		}
		got, err := applyDelta(base, delta)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("case %d: applyDelta(%x, %x) = %x, %v, want %x", i, base, delta, got, err, want)
		}
	}
}

// opEmptyPack writes a valid empty pack and v2 index into dir.
func opEmptyPack(t *testing.T, dir string, f Format, name string) string {
	t.Helper()
	var pack []byte
	pack = append(pack, "PACK"...)
	var v [4]byte
	binary.BigEndian.PutUint32(v[:], 2)
	pack = append(pack, v[:]...)
	binary.BigEndian.PutUint32(v[:], 0) // object count
	pack = append(pack, v[:]...)
	h := f.New()
	h.Write(pack)
	pack = h.Sum(pack)
	if err := os.WriteFile(filepath.Join(dir, name+".pack"), pack, 0o644); err != nil {
		t.Fatal(err)
	}
	var idx []byte
	idx = append(idx, idxMagic...)
	binary.BigEndian.PutUint32(v[:], 2)
	idx = append(idx, v[:]...)
	idx = append(idx, make([]byte, 256*4)...) // empty fan-out
	packSum := pack[len(pack)-f.Size():]
	idx = append(idx, packSum...) // the pack checksum the index was built for
	h = f.New()
	h.Write(idx)
	idx = h.Sum(idx) // trailing index checksum
	path := filepath.Join(dir, name+".idx")
	if err := os.WriteFile(path, idx, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestDBRescanDiscoversMaintenancePacks(t *testing.T) {
	rng := rand.New(rand.NewSource(3061))
	for _, f := range []Format{SHA1, SHA256} {
		objects := t.TempDir()
		packDir := filepath.Join(objects, "pack")
		if err := os.MkdirAll(packDir, 0o755); err != nil {
			t.Fatal(err)
		}
		db, err := Open(objects, f)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for round := 0; round < 40; round++ {
			// Maintenance adds a pack, or removes one, between rescans.
			if len(names) > 0 && rng.Intn(3) == 0 {
				i := rng.Intn(len(names))
				name := names[i]
				names = append(names[:i], names[i+1:]...)
				for _, ext := range []string{".pack", ".idx"} {
					if err := os.Remove(filepath.Join(packDir, name+ext)); err != nil {
						t.Fatal(err)
					}
				}
			} else {
				name := "pack-" + strconv.Itoa(round)
				opEmptyPack(t, packDir, f, name)
				names = append(names, name)
			}
			if err := db.Rescan(); err != nil {
				t.Fatal(err)
			}
			if got := len(*db.dirs[0].packs.Load()); got != len(names) {
				t.Fatalf("format %v round %d: %d packs, want %d", f, round, got, len(names))
			}
		}
		// A truncated index is skipped; replacing it is picked up by rescan.
		good := opEmptyPack(t, packDir, f, "repair")
		names = append(names, "repair")
		if err := os.WriteFile(good, []byte("truncated"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := db.Rescan(); err != nil {
			t.Fatal(err)
		}
		if got, want := len(*db.dirs[0].packs.Load()), len(names)-1; got != want {
			t.Fatalf("format %v: broken index counted: %d packs, want %d", f, got, want)
		}
		opEmptyPack(t, packDir, f, "repair")
		if err := db.Rescan(); err != nil {
			t.Fatal(err)
		}
		if got := len(*db.dirs[0].packs.Load()); got != len(names) {
			t.Fatalf("format %v: repaired pack not discovered: %d, want %d", f, got, len(names))
		}
		db.Close()
	}
}
