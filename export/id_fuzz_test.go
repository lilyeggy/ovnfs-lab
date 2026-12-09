package export

// Fuzz campaign for the slot/identity packing behind export file ids. It
// checks determinism, exact inversion, injectivity for one slot, and the
// JavaScript-exact-integer bound. Test-only.

import (
	"testing"

	"github.com/stencil-hq/ovnfs/internal/ident"
)

func FuzzFileIDPackingLaws(f *testing.F) {
	f.Add(uint16(0), uint64(0), uint64(0))
	f.Add(uint16(1), uint64(1), uint64(1))
	f.Add(uint16(4095), uint64(ident.Synthetic), uint64(ident.MaxValue))
	f.Add(uint16(2), uint64(ident.Capture), uint64(0x0123456789))

	f.Fuzz(func(t *testing.T, slot uint16, spaceValue, value uint64) {
		space := ident.Space(spaceValue)
		if space == ident.None || space > ident.Synthetic || value > ident.MaxValue || slot >= 1<<12 {
			return
		}
		id, ok := ident.New(space, value)
		if !ok {
			t.Fatalf("ident.New(%d, %#x) rejected a valid pair", space, value)
		}
		fid := fileID(slot, id)
		if again := fileID(slot, id); again != fid {
			t.Fatalf("fileID(%d, %#x) = %#x then %#x", slot, id, fid, again)
		}
		gotSlot, gotID := splitFileID(fid)
		if gotSlot != slot || gotID != id {
			t.Fatalf("splitFileID(fileID(%d, %#x)) = (%d, %#x)", slot, id, gotSlot, gotID)
		}
		if fid >= 1<<53 {
			t.Fatalf("fileID(%d, %#x) = %#x exceeds 2^53", slot, id, fid)
		}
		if fid == rootID || fid == markerID {
			t.Fatalf("fileID(%d, %#x) = %#x is reserved", slot, id, fid)
		}
		// Injective for this slot: another identity must not pack to fid.
		for _, otherValue := range []uint64{0, 1, value, value ^ 1, ident.MaxValue} {
			if otherValue > ident.MaxValue || otherValue == value {
				continue
			}
			other, ok := ident.New(space, otherValue)
			if !ok {
				continue
			}
			if fileID(slot, other) == fid {
				t.Fatalf("fileID(%d, %#x) = fileID(%d, %#x) = %#x", slot, id, slot, other, fid)
			}
		}
	})
}
