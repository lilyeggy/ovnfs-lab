package nfs

// Property for fixes b23b68c/04427ba ("honor stable writes and COMMIT"): a
// WRITE's acknowledged stability is the requested unstable level only for
// UNSTABLE; every DATA_SYNC/FILE_SYNC write syncs the addressed file exactly
// once before replying, while COMMIT always syncs the file at its current
// path. The domain is every stability level crossed with randomized offsets
// and payload lengths, on both protocols, plus an injected sync failure.

import (
	"bytes"
	"math/rand"
	"os"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/go-git/go-billy/v5"
)

// stableSyncCall records one Backend.SyncFile call.
type stableSyncCall struct {
	path string
	id   uint64
	gen  uint64
	// writer is true when the server handed a descriptor to sync.
	writer bool
}

// stableSyncFS records SyncFile calls and can fail them, as a full disk does.
type stableSyncFS struct {
	*testFS
	mu    sync.Mutex
	calls []stableSyncCall
	fail  atomic.Bool
}

func (f *stableSyncFS) SyncFile(p string, id, gen uint64, writer billy.File) error {
	f.mu.Lock()
	f.calls = append(f.calls, stableSyncCall{path: p, id: id, gen: gen, writer: writer != nil})
	failed := f.fail.Load()
	f.mu.Unlock()
	if failed {
		return syscall.ENOSPC
	}
	return f.testFS.SyncFile(p, id, gen, writer)
}

// take returns and clears the recorded calls.
func (f *stableSyncFS) take() []stableSyncCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := append([]stableSyncCall(nil), f.calls...)
	f.calls = f.calls[:0]
	return out
}

// stableHow is the acknowledged stability a request must produce.
func stableHow(how uint32) uint32 {
	if how == unstable3 {
		return unstable3
	}
	return fileSync3
}

func TestV3StableWriteCommitBarrierProperty(t *testing.T) {
	fs := &stableSyncFS{testFS: newTestFS(t)}
	const size = 64
	model := bytes.Repeat([]byte("."), size)
	if err := os.WriteFile(fs.host("f"), model, 0o644); err != nil {
		t.Fatal(err)
	}
	c := dial(t, startServer(t, &Server{FS: fs}))
	id := fs.FileID("f")

	rng := rand.New(rand.NewSource(9203))
	hows := []uint32{unstable3, 1, fileSync3}
	for round := 0; round < 24; round++ {
		how := hows[round%len(hows)] // every stability level in each trio
		off := rng.Intn(size - 16)
		n := 1 + rng.Intn(16)
		payload := bytes.Repeat([]byte{byte('A' + round%26)}, n)
		copy(model[off:], payload)
		fs.take()

		st, got, committed, _ := c.write3(id, uint64(off), how, payload)
		if st != stOK || got != uint32(n) {
			t.Fatalf("round %d: WRITE stability %d = %d, %d bytes; want OK, %d", round, how, st, got, n)
		}
		if want := stableHow(how); committed != want {
			t.Fatalf("round %d: WRITE stability %d acknowledged %d, want %d", round, how, committed, want)
		}
		calls := fs.take()
		if how == unstable3 {
			if len(calls) != 0 {
				t.Fatalf("round %d: unstable WRITE synced %d times", round, len(calls))
			}
		} else {
			if len(calls) != 1 {
				t.Fatalf("round %d: stable WRITE synced %d times, want 1", round, len(calls))
			}
			if call := calls[0]; call.path != "f" || call.id != id || call.gen != 0 || !call.writer {
				t.Fatalf("round %d: stable WRITE synced %+v, want f/%d/0 with the writer", round, call, id)
			}
		}
		if disk, err := os.ReadFile(fs.host("f")); err != nil || !bytes.Equal(disk, model) {
			t.Fatalf("round %d: disk %q (%v), want %q", round, disk, err, model)
		}
	}

	// COMMIT syncs the file at its current path.
	fs.take()
	if st, _ := c.commit3(id); st != stOK {
		t.Fatalf("COMMIT: status %d", st)
	}
	if calls := fs.take(); len(calls) != 1 || calls[0].path != "f" || calls[0].id != id {
		t.Fatalf("COMMIT synced %+v, want once at f/%d", calls, id)
	}

	// A rename moves the handle; COMMIT must still find and sync the new path.
	if err := fs.Rename("f", "g"); err != nil {
		t.Fatal(err)
	}
	if st, _, _, _ := c.write3(id, 0, unstable3, []byte("Z")); st != stOK {
		t.Fatalf("unstable WRITE after rename: status %d", st)
	}
	fs.take()
	if st, _ := c.commit3(id); st != stOK {
		t.Fatalf("COMMIT after rename: status %d", st)
	}
	if calls := fs.take(); len(calls) != 1 || calls[0].path != "g" || calls[0].id != id {
		t.Fatalf("COMMIT after rename synced %+v, want once at g/%d", calls, id)
	}
}

func TestV4StableWriteCommitBarrierProperty(t *testing.T) {
	fs := &stableSyncFS{testFS: newTestFS(t)}
	const size = 64
	model := bytes.Repeat([]byte("."), size)
	if err := os.WriteFile(fs.host("f"), model, 0o644); err != nil {
		t.Fatal(err)
	}
	srv, addr := v4serve(t, fs, nil)
	c := v4dial(t, addr)
	c.setup(srv, "c", nil)
	o := c.mustOpen("o", "f", share4AccessAll, false)
	id := fs.FileID("f")

	rng := rand.New(rand.NewSource(4417))
	hows := []uint32{stable4Unstable, 1, stable4FileSync}
	for round := 0; round < 24; round++ {
		how := hows[round%len(hows)]
		off := rng.Intn(size - 16)
		n := 1 + rng.Intn(16)
		payload := bytes.Repeat([]byte{byte('a' + round%26)}, n)
		copy(model[off:], payload)
		fs.take()

		r := c.run(v4PutFH(id), v4WriteHow(o.id, uint64(off), string(payload), how))
		r.skip(op4PutFH)
		d := r.next(op4Write, stOK)
		got, committed := d.u32(), d.u32()
		d.fixed(8) // write verifier
		r.end()
		if got != uint32(n) {
			t.Fatalf("round %d: WRITE count %d, want %d", round, got, n)
		}
		if want := stableHow(how); committed != want {
			t.Fatalf("round %d: WRITE stability %d acknowledged %d, want %d", round, how, committed, want)
		}
		calls := fs.take()
		if how == stable4Unstable {
			if len(calls) != 0 {
				t.Fatalf("round %d: unstable WRITE synced %d times", round, len(calls))
			}
		} else if len(calls) != 1 || calls[0].path != "f" || calls[0].id != id {
			t.Fatalf("round %d: stable WRITE synced %+v, want once at f/%d", round, calls, id)
		}
		if disk, err := os.ReadFile(fs.host("f")); err != nil || !bytes.Equal(disk, model) {
			t.Fatalf("round %d: disk %q (%v), want %q", round, disk, err, model)
		}
	}

	fs.take()
	r := c.run(v4PutFH(id), v4Commit())
	r.skip(op4PutFH)
	r.next(op4Commit, stOK).fixed(8)
	r.end()
	if calls := fs.take(); len(calls) != 1 || calls[0].path != "f" || calls[0].id != id {
		t.Fatalf("COMMIT synced %+v, want once at f/%d", calls, id)
	}
}

func TestStableWriteSyncFailureProperty(t *testing.T) {
	// NFSv3: a stable WRITE and COMMIT report ENOSPC, an unstable WRITE does
	// not sync and still succeeds; clearing the fault lets COMMIT complete.
	fs := &stableSyncFS{testFS: newTestFS(t)}
	if err := os.WriteFile(fs.host("f"), []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	c := dial(t, startServer(t, &Server{FS: fs}))
	id := fs.FileID("f")
	fs.fail.Store(true)
	if st, _, _, _ := c.write3(id, 0, fileSync3, []byte("retry")); st != stNoSpc {
		t.Fatalf("v3 stable WRITE on a failed sync: status %d, want NOSPC", st)
	}
	if got, err := os.ReadFile(fs.host("f")); err != nil || string(got) != "retry" {
		t.Fatalf("v3 stable WRITE lost its data: %q (%v)", got, err)
	}
	if st, n, committed, _ := c.write3(id, 5, unstable3, []byte("!")); st != stOK || n != 1 || committed != unstable3 {
		t.Fatalf("v3 unstable WRITE on a failed sync: status %d, %d bytes, stability %d", st, n, committed)
	}
	if st, _ := c.commit3(id); st != stNoSpc {
		t.Fatalf("v3 COMMIT on a failed sync: status %d, want NOSPC", st)
	}
	fs.fail.Store(false)
	if st, _ := c.commit3(id); st != stOK {
		t.Fatalf("v3 COMMIT after recovery: status %d", st)
	}

	// NFSv4: the same contract through WRITE and COMMIT.
	fs4 := &stableSyncFS{testFS: newTestFS(t)}
	if err := os.WriteFile(fs4.host("f"), []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv, addr := v4serve(t, fs4, nil)
	c4 := v4dial(t, addr)
	c4.setup(srv, "c", nil)
	o := c4.mustOpen("o", "f", share4AccessAll, false)
	id4 := fs4.FileID("f")
	fs4.fail.Store(true)
	r := c4.run(v4PutFH(id4), v4WriteHow(o.id, 0, "retry", stable4FileSync))
	r.skip(op4PutFH)
	r.next(op4Write, stNoSpc)
	r.end()
	if st := c4.run(v4PutFH(id4), v4Commit()).status; st != stNoSpc {
		t.Fatalf("v4 COMMIT on a failed sync: status %d, want NOSPC", st)
	}
	r = c4.run(v4PutFH(id4), v4WriteHow(o.id, 5, "!", stable4Unstable))
	r.skip(op4PutFH)
	d := r.next(op4Write, stOK)
	if n, committed := d.u32(), d.u32(); n != 1 || committed != stable4Unstable {
		t.Fatalf("v4 unstable WRITE on a failed sync: %d bytes, stability %d", n, committed)
	}
	d.fixed(8)
	r.end()
	fs4.fail.Store(false)
	r = c4.run(v4PutFH(id4), v4Commit())
	r.skip(op4PutFH)
	r.next(op4Commit, stOK).fixed(8)
	r.end()
}
