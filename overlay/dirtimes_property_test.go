package overlay

// Deterministic properties for directory-time bookkeeping:
//
//   - c223c7a: a missing upper path surfaces as EIO, never as a user-visible
//     ENOENT/ENOTDIR, and unrelated errors pass through unchanged;
//   - 147c7b6: moving an unsettled directory with a rename carries exactly
//     that state; a vanished upper-only tree is either forgotten when it held
//     no data or refused with EIO when it did, repeatedly and without
//     forgetting the pending entry.

import (
	"errors"
	"fmt"
	"io/fs"
	"math/rand"
	"os"
	"path"
	"syscall"
	"testing"
	"time"

	"github.com/stencil-hq/ovnfs/internal/ident"
)

// TestUpperErrorProperty checks the two halves of upperError: missing paths
// become EIO while still not reading as missing, and other failures are
// returned as the same error value.
func TestUpperErrorProperty(t *testing.T) {
	missingErrs := []error{
		fs.ErrNotExist,
		fmt.Errorf("stat: %w", fs.ErrNotExist),
		&fs.PathError{Op: "lstat", Path: "d", Err: syscall.ENOENT},
		syscall.ENOTDIR,
		fmt.Errorf("open: %w", syscall.ENOTDIR),
	}
	for _, err := range missingErrs {
		got := upperError(err)
		if !errors.Is(got, syscall.EIO) {
			t.Fatalf("upperError(%v) = %v, want EIO", err, got)
		}
		if missing(got) {
			t.Fatalf("upperError(%v) still reads as missing: %v", err, got)
		}
		if got == err {
			t.Fatalf("upperError(%v) returned the same error, want an EIO wrapper", err)
		}
	}
	if got := upperError(nil); got != nil {
		t.Fatalf("upperError(nil) = %v, want nil", got)
	}
	for _, err := range []error{syscall.EACCES, syscall.EIO, errors.New("disk on fire")} {
		if got := upperError(err); got != err {
			t.Fatalf("upperError(%v) = %v, want it unchanged", err, got)
		}
	}
}

// TestMoveUnsettledProperty compares moveUnsettled with a set model over
// random renames, including renames to an existing destination and no-ops.
func TestMoveUnsettledProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(0x147c7b6))
	paths := []string{"", "a", "a/b", "a/b/c", "b", "z"}
	f := &FS{}
	model := make(map[string]bool)
	for range 400 {
		a := paths[rng.Intn(len(paths))]
		b := paths[rng.Intn(len(paths))]
		if rng.Intn(2) == 0 {
			if f.unsettled == nil {
				f.unsettled = make(map[string]struct{})
			}
			f.unsettled[a] = struct{}{}
			model[a] = true
		}
		f.moveUnsettled(a, b)
		if model[a] {
			delete(model, a)
			model[b] = true
		}
		if len(f.unsettled) != len(model) {
			t.Fatalf("unsettled has %d entries, model %d", len(f.unsettled), len(model))
		}
		for p := range model {
			if _, ok := f.unsettled[p]; !ok {
				t.Fatalf("unsettled lost %q", p)
			}
		}
		for p := range f.unsettled {
			if !model[p] {
				t.Fatalf("unsettled gained %q", p)
			}
		}
	}
}

// TestTimedInfoProperty checks that a directory's indexed time overlay
// reports the index's time and identity while untimed recovers the host
// metadata.
func TestTimedInfoProperty(t *testing.T) {
	p := t.TempDir()
	info, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	mtime := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	ti := timedInfo{FileInfo: info, mtime: mtime, sys: info.Sys()}
	if !ti.ModTime().Equal(mtime) {
		t.Fatalf("ModTime = %v, want %v", ti.ModTime(), mtime)
	}
	if ti.Sys() != info.Sys() {
		t.Fatal("Sys did not forward the host stat record")
	}
	if got := untimed(ti); got != info {
		t.Fatalf("untimed(timedInfo) = %v, want the wrapped info", got)
	}
	wantID, ok := ident.Of(info)
	if !ok {
		t.Fatal("host directory has no identity")
	}
	if got := ti.Identity(); got != wantID {
		t.Fatalf("Identity = %v, want %v", got, wantID)
	}
	if got := untimed(info); got != info {
		t.Fatal("untimed changed plain host metadata")
	}
}

// TestVanishedUpperReconcileProperty checks 147c7b6 over random upper-only
// trees: an empty vanished tree is reconciled away, while a tree holding an
// indexed file is refused with EIO on every attempt and keeps its entry.
func TestVanishedUpperReconcileProperty(t *testing.T) {
	if !retimable() {
		t.Skip("host does not defer visible directory times")
	}
	rng := rand.New(rand.NewSource(0x36b4dcd))
	for round := range 8 {
		f, err := New(t.TempDir(), nil, nil, NewMemory(1<<20, 64<<10, 0))
		must(t, err)
		depth := 1 + rng.Intn(3)
		segs := make([]string, depth)
		for i := range segs {
			segs[i] = fmt.Sprintf("d%d", rng.Intn(3))
		}
		dir := path.Join(segs...)
		must(t, f.MkdirAll(dir, 0o755))
		withData := rng.Intn(2) == 0
		if withData {
			write(t, f, path.Join(dir, "f"), "payload", os.O_CREATE|os.O_WRONLY)
		}
		must(t, f.Flush())
		deferTestDirTime(t, f, dir)
		must(t, os.RemoveAll(f.up(dir)))

		err = f.Flush()
		if withData {
			if !errors.Is(err, syscall.EIO) || missing(err) {
				t.Fatalf("round %d: Flush with vanished data = %v, want EIO", round, err)
			}
			if _, ok := f.index.entries[path.Join(dir, "f")]; !ok {
				t.Fatalf("round %d: failed reconciliation forgot the file", round)
			}
			if err := f.Flush(); !errors.Is(err, syscall.EIO) {
				t.Fatalf("round %d: second Flush = %v, want EIO again", round, err)
			}
		} else {
			if err != nil {
				t.Fatalf("round %d: Flush with an empty vanished tree = %v, want nil", round, err)
			}
			if _, ok := f.index.entries[dir]; ok {
				t.Fatalf("round %d: reconciled directory %q stayed indexed", round, dir)
			}
		}
	}
}
