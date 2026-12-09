package ident

// Property for 0ed7d06 ("limited file reference decoding to NTFS"): only an
// NTFS file reference is decoded to its 48-bit record number, and the decode
// must keep every record bit while dropping exactly the 16-bit incarnation
// counter. The State identity is built from that record, so folding the
// incarnation into it would alias two files that reuse a record, and dropping
// a record bit or failing to make the decode idempotent would make the same
// file change identity on the next stat.

import (
	"math/rand"
	"testing"
)

func TestNTFSRecordProperties(t *testing.T) {
	const (
		recordMask = uint64(1)<<48 - 1
		incarnMask = ^recordMask
	)
	rng := rand.New(rand.NewSource(0x4e544653))

	values := []uint64{0, 1, 2, 1<<48 - 2, 1<<48 - 1, 1 << 48, 1<<48 + 1, ^uint64(0)}
	for range 2000 {
		values = append(values, rng.Uint64())
	}
	for _, ref := range values {
		got := NTFSRecord(ref)
		if got != ref&recordMask {
			t.Fatalf("NTFSRecord(%#x) = %#x, want low 48 bits %#x", ref, got, ref&recordMask)
		}
		if got > recordMask {
			t.Fatalf("NTFSRecord(%#x) = %#x exceeds 48 bits", ref, got)
		}
		if again := NTFSRecord(got); again != got {
			t.Fatalf("NTFSRecord is not idempotent at %#x: %#x then %#x", ref, got, again)
		}
		// Changing only the incarnation counter must not change the record.
		other := ref ^ (rng.Uint64()|1)<<48&incarnMask
		if NTFSRecord(other) != got {
			t.Fatalf("incarnation bits changed the record: %#x vs %#x", ref, other)
		}
	}

	// The record is exactly the low 48 bits: two references decode equal iff
	// their record numbers are equal, so no two records alias.
	for range 2000 {
		a, b := rng.Uint64(), rng.Uint64()
		if (NTFSRecord(a) == NTFSRecord(b)) != (a&recordMask == b&recordMask) {
			t.Fatalf("record collision law failed for %#x and %#x", a, b)
		}
	}
	for i := uint64(0); i < 1000; i++ {
		if NTFSRecord(i+(1<<48)) != NTFSRecord(i) {
			t.Fatalf("incarnation bits changed record %#x", i)
		}
		if NTFSRecord(i) == NTFSRecord(i+1) {
			t.Fatalf("adjacent record numbers %#x and %#x decode alike", i, i+1)
		}
	}
}
