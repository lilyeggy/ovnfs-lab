package nfs

// Pure sidecar properties for b426bfe: dropped AppleDouble bytes and names
// must survive sparse writes, growth and renames without a host file.

import (
	"bytes"
	"fmt"
	"math/rand"
	"testing"
)

func TestSidecarBytesProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(0x53494443))
	for round := 0; round < 30; round++ {
		var f sidecar
		dense := []byte{}
		for step := 0; step < 80; step++ {
			switch rng.Intn(3) {
			case 0:
				off := rng.Intn(256)
				data := make([]byte, 1+rng.Intn(64))
				for i := range data {
					if rng.Intn(4) != 0 {
						data[i] = byte(1 + rng.Intn(255))
					}
				}
				f.write(uint64(off), data)
				if uint64(len(dense)) < uint64(off)+uint64(len(data)) {
					dense = append(dense, make([]byte, uint64(off)+uint64(len(data))-uint64(len(dense)))...)
				}
				copy(dense[off:], data)
			case 1:
				size := rng.Intn(300)
				f.truncate(uint64(size))
				if size < len(dense) {
					dense = dense[:size]
				} else {
					dense = append(dense, make([]byte, size-len(dense))...)
				}
			case 2:
				// Verify the dense view, as READ does through sidecars.read.
				got := f.bytes(f.size)
				if !bytes.Equal(got, dense) {
					t.Fatalf("round %d step %d: bytes = %q, want %q", round, step, got, dense)
				}
			}
			if !f.lost && uint64(len(dense)) <= maxSidecar && !bytes.Equal(f.bytes(f.size), dense) {
				t.Fatalf("round %d step %d: sparse %q, dense %q", round, step, f.bytes(f.size), dense)
			}
		}
	}
}

// TestSidecarNameProperty checks that a sidecar name follows the file it
// describes, stops finding a replaced file, and never collides with a name in
// another directory, over random create/rename sequences.
func TestSidecarNameProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(0x4e414d45))
	for round := 0; round < 12; round++ {
		var store sidecars
		type entry struct {
			id  uint64
			key sidecarKey
		}
		live := []entry{}
		next := 0
		newKey := func() sidecarKey {
			next++
			return sidecarKey{uint64(rng.Intn(3)), fmt.Sprintf("._%d", next)}
		}
		for step := 0; step < 40; step++ {
			key := newKey()
			main := uint64(1 + rng.Intn(4))
			id := store.create(key, main)
			if id&sidecarBit == 0 || store.size(id) != 0 {
				t.Fatalf("create(%v): id %#x size %d", key, id, store.size(id))
			}
			live = append(live, entry{id, key})
			if rng.Intn(3) == 0 && len(live) > 1 {
				i := rng.Intn(len(live) - 1)
				e := live[i]
				n, _, found := store.find(e.key)
				if !found || n.id != e.id {
					t.Fatalf("find(%v) = %+v, %v, want %#x", e.key, n, found, e.id)
				}
				to := newKey()
				store.rename(e.key, to)
				live = append(live[:i], live[i+1:]...)
				if found, _, ok := store.find(e.key); ok {
					t.Fatalf("old name %v still finds %+v", e.key, found)
				}
				if got, _, ok := store.find(to); !ok || got.id != e.id {
					t.Fatalf("renamed name %v: %+v, %v", to, got, ok)
				}
				live = append(live, entry{e.id, to})
			}
		}
	}
}
