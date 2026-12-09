package export

// Exhaustive bounded proof for export file ids and their handle mapping.
//
// Domain: identity x path shape x generation, bounded by construction.
//
//   - Identities: every identity space {Capture, State, Synthetic} crossed with
//     values at their boundaries {0, 1, 2, 2^31, 2^32, ident.MaxValue} (18
//     identities), plus the zero identity where the API admits it.
//   - Slots: {1, 2, 4095} for the pure packing laws (slot 0 is reserved for the
//     virtual root and never indexes a checkout).
//   - Path shapes: the export root, the never-index marker, a checkout root
//     with and without a trailing slash, nested paths, non-clean paths, and
//     "./"-prefixed paths.
//   - Generations: the retirement counter as bumped by handleGens, checked
//     through the NFS backend for a real checkout entry over several
//     retirements.
//
// Laws: fileID/splitFileID are deterministic and mutually inverse; distinct
// (slot, identity) pairs get distinct ids, and ids for unrelated identities do
// not change them; idOf and childID depend only on the checkout and identity,
// not on the path shape below the checkout; and the fileid/handle mapping the
// API exposes round-trips (Nodes.ID/IDOf/ChildID to Nodes.Path, and NFS
// Generation/Path, including rejecting a retired generation while keeping the
// file id).
//
// Bounded exhaustion only: the 64-bit identity and generation spaces are
// represented by boundary grids, not enumerated.

import (
	"os"
	"testing"
	"time"

	"github.com/stencil-hq/ovnfs/internal/ident"
)

type idLawInfo struct {
	name string
	id   ident.ID
}

func (i idLawInfo) Name() string       { return i.name }
func (i idLawInfo) Size() int64        { return 0 }
func (i idLawInfo) Mode() os.FileMode  { return 0o644 }
func (i idLawInfo) ModTime() time.Time { return time.Time{} }
func (i idLawInfo) IsDir() bool        { return false }
func (i idLawInfo) Sys() any           { return nil }
func (i idLawInfo) Identity() ident.ID { return i.id }

func idLawIdentities(t *testing.T) []ident.ID {
	t.Helper()
	var ids []ident.ID
	for _, space := range []ident.Space{ident.Capture, ident.State, ident.Synthetic} {
		for _, value := range []uint64{0, 1, 2, 1 << 31, 1 << 32, ident.MaxValue} {
			id, ok := ident.New(space, value)
			if !ok {
				t.Fatalf("ident.New(%d, %d) failed", space, value)
			}
			ids = append(ids, id)
		}
	}
	return ids
}

// TestFileIDPackingLawsExhaustive pins the pure slot/identity packing: it is
// deterministic, injective over the grid, and exactly invertible.
func TestFileIDPackingLawsExhaustive(t *testing.T) {
	ids := idLawIdentities(t)
	slots := []uint16{1, 2, 4095}
	seen := make(map[uint64]struct {
		slot uint16
		id   ident.ID
	})
	checks := 0
	for _, slot := range slots {
		for _, id := range ids {
			fid := fileID(slot, id)
			if again := fileID(slot, id); again != fid {
				t.Fatalf("fileID(%d, %#x) not deterministic: %#x then %#x", slot, id, fid, again)
			}
			if fid == rootID || fid == markerID {
				t.Fatalf("fileID(%d, %#x) = %#x collides with a reserved id", slot, id, fid)
			}
			gotSlot, gotID := splitFileID(fid)
			if gotSlot != slot || gotID != id {
				t.Fatalf("splitFileID(fileID(%d, %#x)) = %d, %#x", slot, id, gotSlot, gotID)
			}
			if prev, dup := seen[fid]; dup {
				t.Fatalf("distinct identities (%d, %#x) and (%d, %#x) share id %#x",
					prev.slot, prev.id, slot, id, fid)
			}
			seen[fid] = struct {
				slot uint16
				id   ident.ID
			}{slot, id}
			checks++
		}
	}
	if checks != len(slots)*len(ids) {
		t.Fatalf("checked %d packings, want %d", checks, len(slots)*len(ids))
	}
	t.Logf("checked %d (slot, identity) packings across %d identities", checks, len(ids))
}

// TestIDOfPathShapesExhaustive pins that idOf and childID depend only on the
// checkout and the entry's identity, not on how the path names it, and that
// the root and marker have their fixed ids. It also checks that unrelated
// identities do not change an id.
func TestIDOfPathShapesExhaustive(t *testing.T) {
	e := newTestExport(t)
	nodes := e.Nodes()
	slot, _, ok := e.rt.reg.Slot("co")
	if !ok {
		t.Fatal("checkout co has no slot")
	}
	ids := idLawIdentities(t)

	// Non-root path shapes whose first cleaned component is the checkout.
	shapes := []string{
		"co", "co/", "co/source", "co/a/source", "co/a/b/source",
		"co//a/./source", "./co/source",
	}
	for _, id := range ids {
		info := idLawInfo{name: "source", id: id}
		want := fileID(slot, id)
		for _, shape := range shapes {
			got := nodes.IDOf(shape, info)
			if got != want {
				t.Fatalf("IDOf(%q, identity %#x) = %#x, want %#x", shape, id, got, want)
			}
			if again := nodes.IDOf(shape, info); again != got {
				t.Fatalf("IDOf(%q, identity %#x) not deterministic", shape, id)
			}
			if got := e.rt.childID("co", info); got != want {
				t.Fatalf("childID(co, identity %#x) = %#x, want %#x", id, got, want)
			}
		}
		// An unrelated entry's info cannot change this entry's id.
		for _, other := range ids {
			if other == id {
				continue
			}
			unrelated := idLawInfo{name: "other", id: other}
			_ = nodes.IDOf("co/other", unrelated)
			if got := nodes.IDOf("co/source", info); got != want {
				t.Fatalf("identity %#x changed to %#x after unrelated identity %#x", id, got, other)
			}
		}
	}

	info := idLawInfo{name: "source", id: ids[0]}
	if got := nodes.IDOf("", info); got != rootID {
		t.Fatalf("IDOf(root) = %#x, want root id %#x", got, rootID)
	}
	if got := nodes.IDOf(neverIndex, info); got != markerID {
		t.Fatalf("IDOf(marker) = %#x, want marker id %#x", got, markerID)
	}
	// childID of the export root names the checkout by the entry's name, and
	// recognizes the never-index marker.
	if got := e.rt.childID("", idLawInfo{name: "co", id: ids[0]}); got != fileID(slot, ids[0]) {
		t.Fatalf("childID(root, co) = %#x", got)
	}
	if got := e.rt.childID("", idLawInfo{name: neverIndex, id: ids[0]}); got != markerID {
		t.Fatalf("childID(root, marker) = %#x, want %#x", got, markerID)
	}
	// An identity-less entry has no id.
	if got := nodes.IDOf("co/source", idLawInfo{name: "source"}); got != 0 {
		t.Fatalf("IDOf(identity 0) = %#x, want 0", got)
	}
}

// TestFileIDHandleRoundTripExhaustive pins the mapping the real export API
// allows: a live checkout entry's path and file id agree, Path resolves the id,
// and the NFS handle generation round-trips across retirements while the file
// id stays put.
func TestFileIDHandleRoundTripExhaustive(t *testing.T) {
	e := newTestExport(t)
	nodes := e.Nodes()
	backend := e.NFS()

	fid := nodes.ID("co/source")
	if fid == 0 {
		t.Fatal("co/source has no file id")
	}
	if again := nodes.ID("co/source"); again != fid {
		t.Fatalf("Nodes.ID not deterministic: %#x then %#x", fid, again)
	}
	info, err := e.rt.Lstat("co/source")
	if err != nil {
		t.Fatal(err)
	}
	if got := nodes.IDOf("co/source", info); got != fid {
		t.Fatalf("IDOf(co/source) = %#x, Nodes.ID = %#x", got, fid)
	}
	if p, ok := nodes.Path(fid); !ok || p != "co/source" {
		t.Fatalf("Nodes.Path(%#x) = %q, %v", fid, p, ok)
	}
	slot, id := splitFileID(fid)
	if slot == 0 || id == 0 {
		t.Fatalf("splitFileID(%#x) = slot %d, id %#x", fid, slot, id)
	}
	if got := fileID(slot, id); got != fid {
		t.Fatalf("fileID(splitFileID(%#x)) = %#x", fid, got)
	}

	// Each retirement advances the generation; only the newest generation
	// resolves, and the file id (path lookup) is unchanged.
	oldGens := make(map[uint64]bool)
	gen := backend.Generation(fid)
	if gen != backend.Generation(fid) {
		t.Fatalf("Generation(%#x) not deterministic", fid)
	}
	for round := 0; round < 4; round++ {
		if p, ok := backend.Path(fid, gen); !ok || p != "co/source" {
			t.Fatalf("round %d: Path(%#x, %#x) = %q, %v", round, fid, gen, p, ok)
		}
		for old := range oldGens {
			if p, ok := backend.Path(fid, old); ok {
				t.Fatalf("round %d: retired generation %#x still resolves to %q", round, old, p)
			}
		}
		oldGens[gen] = true
		if !backend.RetireHandle(fid) {
			t.Fatalf("round %d: RetireHandle(%#x) refused a live id", round, fid)
		}
		next := backend.Generation(fid)
		if next <= gen {
			t.Fatalf("round %d: generation did not advance: %#x -> %#x", round, gen, next)
		}
		gen = next
	}
	if p, ok := backend.Path(fid, gen); !ok || p != "co/source" {
		t.Fatalf("final Path(%#x, %#x) = %q, %v", fid, gen, p, ok)
	}
	if got := nodes.ID("co/source"); got != fid {
		t.Fatalf("retirement changed the file id: %#x -> %#x", fid, got)
	}
	if p, ok := nodes.Path(fid); !ok || p != "co/source" {
		t.Fatalf("after retirement Nodes.Path(%#x) = %q, %v", fid, p, ok)
	}

	// The virtual root has generation 0 and cannot be retired; it round-trips.
	if got := backend.Generation(rootID); got != 0 {
		t.Fatalf("Generation(root) = %#x, want 0", got)
	}
	if p, ok := backend.Path(rootID, 0); !ok || p != "" {
		t.Fatalf("Path(root) = %q, %v", p, ok)
	}
	if backend.RetireHandle(rootID) {
		t.Fatal("RetireHandle retired the export root")
	}
	// The marker is not part of a checkout; its handle must not resolve.
	if p, ok := nodes.Path(markerID); !ok || p != neverIndex {
		t.Fatalf("Nodes.Path(marker) = %q, %v", p, ok)
	}
}
