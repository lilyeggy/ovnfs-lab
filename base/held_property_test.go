package base

// Deterministic properties for the cache-snapshot held-file record:
//
//   - 9e3c0df: the record is an ordinary path->entry map under a lock, so
//     random put/get/forget sequences must agree with a plain map model.
//   - 37885b3: sumOf reads the whole file from its start without moving the
//     caller's read offset, and refuses an entry that changed since the
//     snapshot (size, mtime or inode), so a reader never sees a shifted
//     stream or a stale sum.

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"io"
	"io/fs"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
)

// TestHeldRecordProperty compares heldRecord with a map model under random
// operations, including repeated puts, forgotten entries and missing gets.
func TestHeldRecordProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(0x9e3c0df))
	paths := []string{
		"node_modules", "node_modules/a", "node_modules/a/f",
		"node_modules/b", "target/debug/x", "target/debug/y", "",
	}
	var r heldRecord
	model := make(map[string]heldEntry)
	randEntry := func() heldEntry {
		return heldEntry{
			ino: rng.Uint64(), size: rng.Int63(), mtime: rng.Int63(),
			typ: os.FileMode(rng.Intn(4)), answered: rng.Int63(),
		}
	}
	for range 600 {
		p := paths[rng.Intn(len(paths))]
		switch rng.Intn(3) {
		case 0:
			e := randEntry()
			r.put(p, e)
			model[p] = e
		case 1:
			r.forget(p)
			delete(model, p)
		default:
			got, ok := r.get(p)
			want, wantOK := model[p]
			if ok != wantOK || got != want {
				t.Fatalf("get(%q) = %+v, %v, want %+v, %v", p, got, ok, want, wantOK)
			}
		}
	}
	for _, p := range paths {
		got, ok := r.get(p)
		want, wantOK := model[p]
		if ok != wantOK || got != want {
			t.Fatalf("final get(%q) = %+v, %v, want %+v, %v", p, got, ok, want, wantOK)
		}
	}
}

// TestHeldEntrySameProperty checks that same is reflexive and that changing
// any identifying field makes two entries different; a missed field would let
// a replaced file answer with a stale sum.
func TestHeldEntrySameProperty(t *testing.T) {
	base := heldEntry{ino: 7, size: 11, mtime: 13, typ: 0, sum: [sumSize]byte{1}, answered: 17}
	if !base.same(base) {
		t.Fatal("same is not reflexive")
	}
	variants := []heldEntry{
		{ino: 8, size: 11, mtime: 13, typ: 0, sum: [sumSize]byte{1}, answered: 17},
		{ino: 7, size: 12, mtime: 13, typ: 0, sum: [sumSize]byte{1}, answered: 17},
		{ino: 7, size: 11, mtime: 14, typ: 0, sum: [sumSize]byte{1}, answered: 17},
		{ino: 7, size: 11, mtime: 13, typ: os.ModeSymlink, sum: [sumSize]byte{1}, answered: 17},
	}
	for i, v := range variants {
		if base.same(v) {
			t.Fatalf("variant %d compared equal: %+v", i, v)
		}
		if v.same(base) {
			t.Fatalf("variant %d compared equal in reverse", i)
		}
	}
	// answered is not part of the file's identity: it changes as the record
	// answers at later change times.
	later := base
	later.answered = 99
	if !base.same(later) {
		t.Fatal("answered must not affect identity")
	}
}

// TestSumOfPreservesOffsetProperty checks sumOf on random file contents and
// starting offsets: the digest is the file's SHA-256 prefix, and both the
// descriptor offset and the remaining bytes are unchanged.
func TestSumOfPreservesOffsetProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(0x37885b3))
	for round := range 60 {
		data := make([]byte, rng.Intn(4096))
		rng.Read(data)
		p := filepath.Join(t.TempDir(), "held")
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		f, err := os.Open(p)
		if err != nil {
			t.Fatal(err)
		}
		info, err := f.Stat()
		if err != nil {
			t.Fatal(err)
		}
		e, ok := heldEntryOf(info)
		if !ok {
			t.Fatalf("round %d: heldEntryOf(%v) has no identity", round, info)
		}
		if e.typ != 0 {
			t.Fatalf("round %d: regular file type = %v", round, e.typ)
		}
		off := int64(0)
		if len(data) > 0 {
			off = int64(rng.Intn(len(data) + 1))
		}
		if _, err := f.Seek(off, io.SeekStart); err != nil {
			t.Fatal(err)
		}
		sum, err := sumOf(f, e)
		if err != nil {
			t.Fatalf("round %d (offset %d): sumOf: %v", round, off, err)
		}
		want := sha256.Sum256(data)
		if !bytes.Equal(sum[:], want[:sumSize]) {
			t.Fatalf("round %d: sum = %x, want %x", round, sum, want[:sumSize])
		}
		pos, err := f.Seek(0, io.SeekCurrent)
		if err != nil {
			t.Fatal(err)
		}
		if pos != off {
			t.Fatalf("round %d: sumOf moved the offset from %d to %d", round, off, pos)
		}
		rest, err := io.ReadAll(f)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(rest, data[off:]) {
			t.Fatalf("round %d: remainder after sumOf = %q, want %q", round, rest, data[off:])
		}
		// A file that changed since the record was taken must be refused, so
		// the old sum never answers for new bytes.
		if err := os.WriteFile(p, append(bytes.Clone(data), 'x'), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := sumOf(f, e); !errors.Is(err, fs.ErrInvalid) {
			t.Fatalf("round %d: sumOf after change = %v, want fs.ErrInvalid", round, err)
		}
		f.Close()
	}
}
