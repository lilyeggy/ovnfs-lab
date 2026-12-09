package base

// Deterministic properties for per-name identities (cb784ef): a hard-linked
// folder file's names below a cache or local root each get their own Named
// identity, deterministically, claimed exactly once; a hash collision leaves
// the later name on its inode's identity instead of silently sharing.

import (
	"sync"
	"testing"

	"github.com/stencil-hq/ovnfs/internal/ident"
)

// TestCaptureIDProperty checks the capture-node identity constructor: it
// round-trips through ident.Of and is never a Named identity.
func TestCaptureIDProperty(t *testing.T) {
	for _, n := range []uint32{0, 1, 2, 4095, 1 << 16, ^uint32(0)} {
		id := captureID(n)
		if got := id.Space(); got != ident.Capture {
			t.Fatalf("captureID(%d).Space() = %v, want Capture", n, got)
		}
		if got := id.Value(); got != uint64(n) {
			t.Fatalf("captureID(%d).Value() = %d", n, got)
		}
		if id.IsNamed() {
			t.Fatalf("captureID(%d) is Named", n)
		}
		got, ok := ident.Of(hostInfo{id: id})
		if !ok || got != id {
			t.Fatalf("ident.Of(hostInfo{%d}) = %v, %v", n, got, ok)
		}
	}
}

// TestNamedIdentityProperty checks the Named identity space and pathHash:
// deterministic, inside Capture's named range, and injective on the finite
// path domain (a shared identity is exactly the collision the claim logic
// must detect).
func TestNamedIdentityProperty(t *testing.T) {
	paths := []string{
		"", "a", "a/b", "a/b/c", "A/B", "a\\b", "é", "dir/é", "dir/é",
		"node_modules/x", "node_modules/y", "target/debug/a", "a-b", "a_b",
	}
	seen := make(map[ident.ID]string, len(paths))
	for _, p := range paths {
		h := pathHash(p)
		if again := pathHash(p); again != h {
			t.Fatalf("pathHash(%q) not deterministic", p)
		}
		id := ident.Named(h)
		if !id.IsNamed() || !id.Hosted() || id.Space() != ident.Capture {
			t.Fatalf("Named(%#x) = %v, named=%v hosted=%v space=%v", h, id, id.IsNamed(), id.Hosted(), id.Space())
		}
		if prev, ok := seen[id]; ok {
			t.Fatalf("paths %q and %q share Named identity %v", prev, p, id)
		}
		seen[id] = p
	}
}

// TestNameClaimProperty checks Caches.name: a fresh path claims its Named
// identity, the same path keeps it, a colliding path does not steal it, and
// named resolves the id back to its one holder.
func TestNameClaimProperty(t *testing.T) {
	var c Caches
	paths := []string{"", "a", "a/b", "b", "target/debug/x", "é"}
	for _, p := range paths {
		want := ident.Named(pathHash(p))
		id, ok := c.name(p)
		if !ok || id != want {
			t.Fatalf("name(%q) = %v, %v, want %v, true", p, id, ok, want)
		}
		if q, ok := c.named(id); !ok || q != p {
			t.Fatalf("named(%v) = %q, %v, want %q, true", id, q, ok, p)
		}
		// Claiming again is idempotent.
		if id2, ok := c.name(p); !ok || id2 != id {
			t.Fatalf("second name(%q) = %v, %v, want %v, true", p, id2, ok, id)
		}
	}
	// A second distinct path that hashes elsewhere gets its own id.
	idA, _ := c.name("a")
	idB, _ := c.name("b")
	if idA == idB {
		t.Fatal("distinct paths share an identity")
	}
	// A collision: the id is already held by a different path, so the later
	// path must not claim it; the holder is unchanged.
	c2 := &Caches{names: map[ident.ID]string{ident.Named(pathHash("later")): "holder"}}
	id, ok := c2.name("later")
	if ok {
		t.Fatalf("name(%q) claimed a colliding identity", "later")
	}
	if want := ident.Named(pathHash("later")); id != want {
		t.Fatalf("name(%q) = %v, want the colliding id %v", "later", id, want)
	}
	if q, _ := c2.named(id); q != "holder" {
		t.Fatalf("collision changed the holder to %q", q)
	}
	// A collision with the same path is not a collision.
	c3 := &Caches{names: map[ident.ID]string{ident.Named(pathHash("same")): "same"}}
	if id, ok := c3.name("same"); !ok || id != ident.Named(pathHash("same")) {
		t.Fatalf("name(%q) = %v, %v, want its own id, true", "same", id, ok)
	}
}

// TestNameClaimConcurrentProperty claims every path from several goroutines:
// each claim of a fresh path succeeds and resolves back to that path, so a
// lookup relative to an open directory never loses a name it handed out.
func TestNameClaimConcurrentProperty(t *testing.T) {
	var c Caches
	paths := []string{"a", "a/b", "b", "c/d/e", "é", "x y"}
	var wg sync.WaitGroup
	errs := make(chan string, len(paths)*8)
	for range 8 {
		for _, p := range paths {
			wg.Add(1)
			go func(p string) {
				defer wg.Done()
				id, ok := c.name(p)
				if !ok {
					errs <- "claim of " + p + " failed"
					return
				}
				if q, ok := c.named(id); !ok || q != p {
					errs <- "named(" + p + ") = " + q
				}
			}(p)
		}
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Fatal(e)
	}
}
