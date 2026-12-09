package nfs

// Fuzz campaign for the file-handle codec. It checks that encoding (id, gen)
// and decoding is an exact round trip, and that arbitrary bytes are decoded or
// rejected without panic and according to the codec's length rule. Test-only.

import (
	"encoding/binary"
	"testing"
)

func FuzzHandleCodecLaws(f *testing.F) {
	var current encoder
	current.fh(0x0123456789abcdef, 7)
	f.Add(current.buf, uint64(0x0123456789abcdef), uint64(7))
	f.Add([]byte{}, uint64(0), uint64(0))
	idOnly := make([]byte, legacyIDOnlyFHSize)
	binary.BigEndian.PutUint64(idOnly, 42)
	f.Add(idOnly, uint64(42), uint64(1))
	unpadded := make([]byte, legacyUnpaddedFHSize)
	binary.BigEndian.PutUint64(unpadded, 42)
	binary.BigEndian.PutUint64(unpadded[8:], 9)
	f.Add(unpadded, uint64(42), uint64(9))
	f.Add(make([]byte, 3), uint64(0), uint64(0))

	f.Fuzz(func(t *testing.T, raw []byte, id, gen uint64) {
		if len(raw) > 512 {
			return
		}
		var e encoder
		e.fh(id, gen)
		if got := binary.BigEndian.Uint32(e.buf); got != fhSize {
			t.Fatalf("fh length prefix = %d, want %d", got, fhSize)
		}
		gotID, gotGen, ok := handleOf(e.buf[4:])
		if !ok || gotID != id || gotGen != gen {
			t.Fatalf("round trip of (%#x, %#x) = (%#x, %#x, %v)", id, gen, gotID, gotGen, ok)
		}

		decodedID, decodedGen, ok := handleOf(raw)
		switch len(raw) {
		case fhSize:
			if !ok || decodedID != binary.BigEndian.Uint64(raw) ||
				decodedGen != binary.BigEndian.Uint64(raw[8:]) {
				t.Fatalf("handleOf(%d-byte current) = (%#x, %#x, %v)", len(raw), decodedID, decodedGen, ok)
			}
		case legacyIDOnlyFHSize, legacyUnpaddedFHSize:
			if !ok || decodedID != binary.BigEndian.Uint64(raw) || decodedGen != legacyGen {
				t.Fatalf("handleOf(%d-byte legacy) = (%#x, %#x, %v)", len(raw), decodedID, decodedGen, ok)
			}
		default:
			if ok || decodedID != 0 || decodedGen != 0 {
				t.Fatalf("handleOf(%d-byte malformed) = (%#x, %#x, %v)", len(raw), decodedID, decodedGen, ok)
			}
		}
	})
}
