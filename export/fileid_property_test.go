package export

import (
	"math/rand"
	"testing"

	"github.com/stencil-hq/ovnfs/internal/ident"
	"github.com/stencil-hq/ovnfs/overlay"
)

// TestFileIDProperties checks that packing a checkout slot with an entry
// identity is invertible and keeps protocol ids below JavaScript's exact
// integer limit. A lost slot or overflowed identity would make a handle
// resolve to another checkout or entry after a rename.
func TestFileIDProperties(t *testing.T) {
	rng := rand.New(rand.NewSource(0x66696c656944))
	spaces := []ident.Space{ident.Capture, ident.State, ident.Synthetic}
	values := []uint64{0, 1, 1 << 31, 1 << 32, ident.MaxValue}
	for range 100 {
		values = append(values, uint64(rng.Int63n(int64(ident.MaxValue)+1)))
	}
	for _, slot := range []uint16{0, 1, 2, 123, 4095} {
		first, last := slotIDs(slot)
		if first != uint64(slot)<<ident.Bits || last != first|identityMask {
			t.Fatalf("slotIDs(%d) = %d..%d", slot, first, last)
		}
		for _, space := range spaces {
			for _, v := range values {
				id, ok := ident.New(space, v)
				if !ok {
					t.Fatalf("ident.New(%d, %d) failed", space, v)
				}
				fid := fileID(slot, id)
				if fid >= 1<<53 {
					t.Fatalf("fileID(%d, %d) = %d exceeds 2^53", slot, id, fid)
				}
				gotSlot, gotID := splitFileID(fid)
				if gotSlot != slot || gotID != id {
					t.Fatalf("splitFileID(fileID(%d, %d)) = %d, %d", slot, id, gotSlot, gotID)
				}
				if fid < first || fid > last {
					t.Fatalf("fileID(%d, %d) = %d outside %d..%d", slot, id, fid, first, last)
				}
			}
		}
	}
	// The virtual root and marker ids are never produced by a checkout entry.
	if rootID == markerID || rootID == 0 || markerID == 0 {
		t.Fatalf("root %d marker %d", rootID, markerID)
	}
	for slot := uint16(1); slot < 100; slot++ {
		first, last := slotIDs(slot)
		if first == rootID || first == markerID || last < first {
			t.Fatalf("slot %d overlaps reserved ids", slot)
		}
	}
}

// TestPathCacheProperties pins the invalidation contract of the cache that
// resolves a file id to a path: an answer is reused only when the checkout,
// its life, its namespace generation and the export's invalid count all
// match. A stale path after a rename would send an operation to another file.
func TestPathCacheProperties(t *testing.T) {
	rng := rand.New(rand.NewSource(0x70617468436163))
	var c pathCache
	fsA, fsB := new(overlay.FS), new(overlay.FS)
	// Distinct pointers stand in for distinct overlays.
	type key struct {
		fid     uint64
		path    string
		fs      *overlay.FS
		life    uint32
		names   uint64
		invalid uint64
	}
	var cases []key
	for range 300 {
		cases = append(cases, key{
			fid:     fileID(uint16(rng.Intn(8)), ident.ID(rng.Int63n(1<<ident.Bits))),
			path:    "co/" + string(rune('a'+rng.Intn(5))),
			fs:      []*overlay.FS{fsA, fsB}[rng.Intn(2)],
			life:    uint32(rng.Intn(3)),
			names:   uint64(rng.Intn(4)),
			invalid: uint64(rng.Intn(4)),
		})
	}
	for _, k := range cases {
		c.put(k.fid, k.path, k.fs, k.life, k.names, k.invalid)
		if got, ok := c.get(k.fid, k.fs, k.life, k.names, k.invalid); !ok || got != k.path {
			t.Fatalf("get(%d) = %q, %v, want %q", k.fid, got, ok, k.path)
		}
		for _, bad := range []struct {
			name  string
			fs    *overlay.FS
			life  uint32
			names uint64
			inv   uint64
		}{
			{"other fs", map[bool]*overlay.FS{true: fsB, false: fsA}[k.fs == fsA], k.life, k.names, k.invalid},
			{"other life", k.fs, k.life + 1, k.names, k.invalid},
			{"other generation", k.fs, k.life, k.names + 1, k.invalid},
			{"other invalid", k.fs, k.life, k.names, k.invalid + 1},
		} {
			if got, ok := c.get(k.fid, bad.fs, bad.life, bad.names, bad.inv); ok {
				t.Fatalf("get(%d) after %s = %q, want miss", k.fid, bad.name, got)
			}
		}
	}
}
