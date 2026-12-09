package nfs

// Exhaustive bounded proof for the NFS file-handle codec: encoder.fh,
// decoder.fh and handleOf. The NFSv3 and NFSv4 paths share these functions, so
// this covers both protocol versions' handle representation.
//
// Handle types are exactly the three the codec accepts: the current 64-byte
// handle (id, generation and spread padding), the legacy 8-byte id-only handle,
// and the legacy 16-byte unpadded id+generation handle. Ids are 64-bit and
// generations are 64-bit, so they cannot be enumerated; by construction the
// domain is a finite representative grid: ids covering the export layout
// (slot << 41 | identity space << 39 | value, with slots {0,1,2,4095}, spaces
// {0..3}, values at their boundaries) plus raw bit patterns at every uint64
// boundary, crossed with generations {0..3, 2^31, 2^32-1, 2^32, legacyGen-1,
// legacyGen, MaxUint64}. Content of malformed handles is representative
// (all 0xFF), since the codec rejects them by length alone.
//
// Laws: current decode(encode(h)) == h with id and generation preserved
// bit-for-bit (so an id packing any filesystem/identity space survives);
// legacy handles preserve the id, and the 16-byte form deliberately normalizes
// any generation to legacyGen; type length is preserved in the encoding; and
// every other length is rejected without panic.
//
// Bounded exhaustion only: ids and generations outside the representative grid
// are not enumerated, and no claim is made about server-level validity beyond
// what handleOf checks.

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func handleIDs() []uint64 {
	ids := []uint64{
		0, 1, 2, 3,
		1<<8 - 1, 1 << 8, 1<<31 - 1, 1 << 31,
		1<<32 - 1, 1 << 32, 1<<39 - 1, 1 << 39, 1 << 41,
		1<<53 - 1, 1 << 53, 1<<63 - 1, 1 << 63,
		^uint64(0) - 1, ^uint64(0),
		0x0123456789abcdef, 0xfedcba9876543210,
	}
	for _, slot := range []uint64{0, 1, 2, 4095} {
		for _, space := range []uint64{0, 1, 2, 3} {
			for _, value := range []uint64{0, 1, 2, 1<<32 - 1, 1 << 32, 1<<39 - 1} {
				ids = append(ids, slot<<41|space<<39|value)
			}
		}
	}
	seen := make(map[uint64]bool, len(ids))
	out := ids[:0]
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func handleGens() []uint64 {
	return []uint64{0, 1, 2, 3, 1<<31 - 1, 1 << 31, 1<<32 - 1, 1 << 32,
		legacyGen - 1, legacyGen, ^uint64(0)}
}

func noHandlePanic(t *testing.T, what string, fn func()) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("%s panicked: %v", what, r)
		}
	}()
	fn()
}

func TestHandleCodecLawsExhaustive(t *testing.T) {
	ids, gens := handleIDs(), handleGens()
	checks := 0

	for _, id := range ids {
		for _, gen := range gens {
			// Current handle: encoder.fh writes a 64-byte opaque with the id,
			// generation and deterministic spread padding.
			var e encoder
			e.fh(id, gen)
			if got := binary.BigEndian.Uint32(e.buf); got != fhSize {
				t.Fatalf("fh(%#x, %#x) length prefix = %d, want %d", id, gen, got, fhSize)
			}
			fh := e.buf[4:]
			if len(fh) != fhSize {
				t.Fatalf("fh(%#x, %#x) handle length = %d, want %d", id, gen, len(fh), fhSize)
			}
			gotID, gotGen, ok := handleOf(fh)
			if !ok || gotID != id || gotGen != gen {
				t.Fatalf("handleOf(fh(%#x, %#x)) = %#x, %#x, %v", id, gen, gotID, gotGen, ok)
			}
			// Id (and the export slot/identity-space bits it packs) survives
			// exactly: type and filesystem identity are preserved.
			if got := binary.BigEndian.Uint64(fh); got != id {
				t.Fatalf("handle id bytes = %#x, want %#x", got, id)
			}
			if got := binary.BigEndian.Uint64(fh[8:]); got != gen {
				t.Fatalf("handle generation bytes = %#x, want %#x", got, gen)
			}
			pad := fhSpread(id, gen)
			if !bytes.Equal(fh[fhKeySize:], pad[:]) {
				t.Fatalf("fh(%#x, %#x) spread padding differs from fhSpread", id, gen)
			}
			// decoder.fh must make the same decision and consume the handle.
			var d decoder
			d.buf = e.buf
			did, dgen, dok := d.fh(fhSize)
			if d.err != nil || !dok || did != id || dgen != gen {
				t.Fatalf("decoder.fh(%#x, %#x) = %#x, %#x, %v (err %v)", id, gen, did, dgen, dok, d.err)
			}
			if len(d.buf) != 0 {
				t.Fatalf("decoder.fh(%#x, %#x) left %d bytes", id, gen, len(d.buf))
			}
			checks++

			// Legacy 8-byte id-only handle: same id, legacy generation.
			idOnly := make([]byte, legacyIDOnlyFHSize)
			binary.BigEndian.PutUint64(idOnly, id)
			gotID, gotGen, ok = handleOf(idOnly)
			if !ok || gotID != id || gotGen != legacyGen {
				t.Fatalf("handleOf(legacy id-only %#x) = %#x, %#x, %v", id, gotID, gotGen, ok)
			}
			var le encoder
			le.opaque(idOnly)
			var ld decoder
			ld.buf = le.buf
			gotID, gotGen, ok = ld.fh(fhSize)
			if ld.err != nil || !ok || gotID != id || gotGen != legacyGen {
				t.Fatalf("decoder.fh(legacy id-only %#x) = %#x, %#x, %v (err %v)", id, gotID, gotGen, ok, ld.err)
			}
			checks++

			// Legacy 16-byte unpadded id+generation handle: the id is preserved
			// and any stored generation is normalized to legacyGen, which is why
			// upgrades make old handles stale rather than bad.
			unpadded := make([]byte, legacyUnpaddedFHSize)
			binary.BigEndian.PutUint64(unpadded, id)
			binary.BigEndian.PutUint64(unpadded[8:], gen)
			gotID, gotGen, ok = handleOf(unpadded)
			if !ok || gotID != id || gotGen != legacyGen {
				t.Fatalf("handleOf(legacy unpadded %#x, %#x) = %#x, %#x, %v", id, gen, gotID, gotGen, ok)
			}
			var ue encoder
			ue.opaque(unpadded)
			var ud decoder
			ud.buf = ue.buf
			gotID, gotGen, ok = ud.fh(fhSize)
			if ud.err != nil || !ok || gotID != id || gotGen != legacyGen {
				t.Fatalf("decoder.fh(legacy unpadded %#x, %#x) = %#x, %#x, %v (err %v)", id, gen, gotID, gotGen, ok, ud.err)
			}
			checks++
		}
	}

	// Every length the codec does not accept is rejected by handleOf, and
	// decoder.fh reports either the bad handle (length <= limit) or GARBAGE_ARGS
	// (length > limit), never panicking.
	for n := 0; n <= fhSize+16; n++ {
		if n == fhSize || n == legacyIDOnlyFHSize || n == legacyUnpaddedFHSize {
			continue
		}
		raw := bytes.Repeat([]byte{0xff}, n)
		noHandlePanic(t, "handleOf(malformed)", func() {
			if id, gen, ok := handleOf(raw); ok || id != 0 || gen != 0 {
				t.Fatalf("handleOf(%d-byte malformed) = %#x, %#x, %v", n, id, gen, ok)
			}
		})
		var e encoder
		e.opaque(raw)
		var d decoder
		d.buf = e.buf
		ok := false
		noHandlePanic(t, "decoder.fh(malformed)", func() {
			_, _, ok = d.fh(fhSize)
		})
		if ok {
			t.Fatalf("decoder.fh accepted a %d-byte malformed handle", n)
		}
		if n > fhSize {
			if d.err != errGarbage {
				t.Fatalf("decoder.fh(%d bytes) error = %v, want errGarbage", n, d.err)
			}
		} else if d.err != nil {
			t.Fatalf("decoder.fh(%d bytes) rejected at the decoder layer: %v", n, d.err)
		}
		checks++
	}
	t.Logf("checked %d (handle type, id, generation) combinations plus malformed lengths", checks)
}
