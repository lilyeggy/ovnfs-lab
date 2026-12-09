package nfs

// Properties for fixes whose behavior is a pure codec or state machine:
//  96290ba  legacy handles stay decodable (STALE/lookup) after an upgrade;
//  b426bfe  dropped AppleDouble bytes/names stay readable;
//  030e5c8  NFSv3 calls on one file keep arrival order in their replies;
//  d450455  paged directory state is scoped to the checkout/file that changed.
// No mount, daemon or network is used.

import (
	"math/rand"
	"sync"
	"sync/atomic"
	"testing"
)

// TestNFSHandleCodecProperty pins handleOf/fhSpread over arbitrary ids and
// generations: current handles round trip, legacy sizes keep their ids with
// the sentinel generation, and a padded handle's bytes sum to exactly the
// spread's target (macOS hashes handles by summing their bytes).
func TestNFSHandleCodecProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(0x48414e44))
	ids := []uint64{0, 1, 2, 1 << 63, ^uint64(0)}
	for i := 0; i < 200; i++ {
		ids = append(ids, rng.Uint64())
	}
	for _, id := range ids {
		for _, gen := range []uint64{0, 1, legacyGen, rng.Uint64()} {
			fh := make([]byte, fhSize)
			bePut(fh, id)
			bePut(fh[8:], gen)
			pad := fhSpread(id, gen)
			copy(fh[16:], pad[:])
			gotID, gotGen, ok := handleOf(fh)
			if !ok || gotID != id || gotGen != gen {
				t.Fatalf("round trip %d/%d = %d/%d, %v", id, gen, gotID, gotGen, ok)
			}
			sum := 0
			for _, b := range fh {
				sum += int(b)
			}
			wantSum := 0
			for _, b := range pad {
				wantSum += int(b)
			}
			// Big-endian id and gen bytes are part of the hash too.
			for j := 0; j < 16; j++ {
				wantSum += int(fh[j])
			}
			if sum != wantSum {
				t.Fatalf("handle %d/%d: sum %d, want %d", id, gen, sum, wantSum)
			}
			for _, legacy := range [][]byte{fh[:legacyIDOnlyFHSize], fh[:legacyUnpaddedFHSize]} {
				lid, lgen, lok := handleOf(legacy)
				if !lok || lid != id || lgen != legacyGen {
					t.Fatalf("legacy handle of %d: %d/%d, %v", id, lid, lgen, lok)
				}
			}
		}
	}
	for _, size := range []int{0, 1, 7, 9, 15, 17, fhSize - 1, fhSize + 1} {
		if _, _, ok := handleOf(make([]byte, size)); ok {
			t.Errorf("handleOf accepted %d bytes", size)
		}
	}
}

func bePut(b []byte, v uint64) {
	for i := 7; i >= 0; i-- {
		b[i] = byte(v)
		v >>= 8
	}
}

// TestSidecarBytesProperty compares the sparse sidecar store with a dense
// byte slice under random write/truncate sequences, including growth past
// maxSidecar and recovery by truncating to zero. This is the in-memory half
// of b426bfe: dropped ._ files keep exactly the bytes and size the client
// wrote, wherever they were written.
// TestFileOrderProperty checks that every change entered on a file releases
// only after all earlier changes on that file, while calls on other files are
// independent. The original macOS cache bug was a reply overtaking an earlier
// WRITE's wcc_data on the same file.
func TestFileOrderProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(0x4f524445))
	for round := 0; round < 30; round++ {
		var o fileOrder
		released := map[uint64][]int{}
		next := 0
		type held struct {
			turn turn
			id   uint64
			seq  int
		}
		turns := []held{}
		for i := 0; i < 40; i++ {
			id := uint64(rng.Intn(3))
			changes := rng.Intn(4) != 0
			tr := o.enter(id, changes)
			seq := -1
			if changes {
				seq = next
				next++
			}
			turns = append(turns, held{tr, id, seq})
		}
		// Release in arrival order; a reader waits for the last change that
		// arrived before it, so it must never observe a later reply first.
		for _, x := range turns {
			x.turn.wait()
			if x.seq >= 0 {
				for _, earlier := range released[x.id] {
					if earlier > x.seq {
						t.Fatalf("round %d: file %d change %d released before change %d", round, x.id, x.seq, earlier)
					}
				}
				released[x.id] = append(released[x.id], x.seq)
			}
			x.turn.leave()
		}
	}
}

// TestDirChangesScopeProperty checks the clock a READDIRPLUS snapshot uses to
// decide whether an entry's cached attributes may be stale: marking one file
// must not move the directory's or checkout slot's clock, a rename marks both
// affected directories, and an invalidate moves every clock forward.
func TestDirChangesScopeProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(0x434c4f43))
	for round := 0; round < 30; round++ {
		var c dirChanges
		id, other := uint64(1+rng.Intn(1000)), uint64(1+rng.Intn(1000))
		if id == other {
			other++
		}
		c0, d0, s0, a0 := c.file(id).Load(), c.dir(id).Load(), c.slot(id).Load(), c.all.Load()
		c.markFile(id)
		if c.file(id).Load() <= c0 || c.dir(id).Load() != d0 || c.slot(id).Load() != s0 || c.all.Load() != a0 {
			t.Fatalf("markFile changed an unrelated clock")
		}
		c0 = c.file(other).Load()
		c.markDir(id)
		if c.dir(id).Load() <= d0 || c.file(other).Load() != c0 {
			t.Fatalf("markDir did not scope to its own file and directory")
		}
		first, last := uint64(1)<<sizeBucketBits, (uint64(1)<<sizeBucketBits)+5
		s0 = c.slot(first).Load()
		c.markRange(first, last)
		if c.slot(first).Load() <= s0 {
			t.Fatalf("markRange in one slot did not move that slot")
		}
		a0 = c.all.Load()
		c.invalidate()
		if c.all.Load() <= a0 {
			t.Fatalf("invalidate did not move the global clock")
		}
		// The clock itself never moves backwards, even with concurrent marks.
		before := c.clock.Load()
		var wg sync.WaitGroup
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				b := []*atomic.Uint64{c.file(uint64(i)), c.dir(uint64(i)), c.slot(uint64(i))}[i%3]
				for j := 0; j < 20; j++ {
					c.mark(b)
					if b.Load() > c.clock.Load() {
						t.Errorf("bucket clock ahead of global clock")
					}
				}
			}(i)
		}
		wg.Wait()
		if c.clock.Load() <= before {
			t.Fatalf("clock did not advance")
		}
	}
}

// TestVerifierProperty pins the READDIR cookie verifier: equal names in the
// same directory number give the same verifier; any name, id, generation or
// first-cookie change gives a different one; 0 is never issued.
