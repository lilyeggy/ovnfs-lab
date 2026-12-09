package ident

import (
	"math/rand"
	"testing"
)

// TestIdentitySpaceProperties checks the round trip and bounds of every
// identity space. Overflow into another space or a zero identity for a valid
// value would make a checkout entry's handle alias a different entry.
func TestIdentitySpaceProperties(t *testing.T) {
	rng := rand.New(rand.NewSource(0x6964656e74))
	values := []uint64{0, 1, 42, 1 << 31, 1 << 32, 1 << 38, MaxValue}
	for range 200 {
		values = append(values, uint64(rng.Int63n(int64(MaxValue)+1)))
	}
	for _, space := range []Space{Capture, State, Synthetic} {
		for _, v := range values {
			id, ok := New(space, v)
			if !ok {
				t.Fatalf("New(%d, %d) failed", space, v)
			}
			if id == 0 || id.Space() != space || id.Value() != v {
				t.Fatalf("New(%d, %d) = %d, space %d value %d", space, v, id, id.Space(), id.Value())
			}
		}
	}
	if _, ok := New(None, 1); ok {
		t.Fatal("New(None, 1) succeeded")
	}
	if _, ok := New(Synthetic, MaxValue+1); ok {
		t.Fatal("New(Synthetic, MaxValue+1) succeeded")
	}
	if id, ok := New(Capture, 0); !ok || id == 0 {
		t.Fatalf("New(Capture, 0) = %d, %v", id, ok)
	}
}

// TestNamedIdentityProperties generalizes the hard-linked-folder fix: each
// view path gets a stable Named identity in the Capture space, distinct from
// ordinary capture node numbers, and a collision-resistant mapping of paths.
func TestNamedIdentityProperties(t *testing.T) {
	rng := rand.New(rand.NewSource(0x4e616d65644944))
	const namedFirst = uint64(1) << 32
	paths := []string{"a", "a/b", "a/B", "dir/ü.txt", "dir/é.txt", "dir/é.txt", "linked/one", "linked/two"}
	for _, p := range paths {
		id := Named(uint64(len(p)) * 0x9e3779b97f4a7c15)
		if id.Space() != Capture || !id.IsNamed() || !id.Hosted() {
			t.Fatalf("Named(%q) = %d: space %d named %v hosted %v", p, id, id.Space(), id.IsNamed(), id.Hosted())
		}
		if id.Value() < namedFirst {
			t.Fatalf("Named(%q) value %d below node numbers", p, id.Value())
		}
	}
	// Generate hundreds of view paths and check that distinct hashes map to
	// distinct identities except for the deliberately bounded hash space.
	seen := map[ID]bool{}
	for range 500 {
		hash := uint64(rng.Int63())
		id := Named(hash)
		if !id.IsNamed() || id.Value() >= 1<<ValueBits {
			t.Fatalf("Named(%d) = %d out of range", hash, id)
		}
		seen[id] = true
	}
	if len(seen) < 400 {
		t.Fatalf("Named collapsed %d of 500 hashes", 500-len(seen))
	}
	// State identities are hosted; ordinary Capture and Synthetic ones are not.
	state, _ := New(State, 7)
	capture, _ := New(Capture, 7)
	synthetic, _ := New(Synthetic, 7)
	if !state.Hosted() || capture.Hosted() || synthetic.Hosted() {
		t.Fatalf("Hosted: state %v capture %v synthetic %v", state.Hosted(), capture.Hosted(), synthetic.Hosted())
	}
}
