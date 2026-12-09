package export

// Deterministic properties for the handle bookkeeping behind the rename
// fixes (83ec730, 396b3d2): a call that misses the path an id resolves to is
// only explained by a rename when the error says the entry left that path or
// another took it, and a file id's handle generation only ever moves forward.

import (
	"errors"
	"fmt"
	"io/fs"
	"math/rand"
	"sync"
	"syscall"
	"testing"
)

// TestMovedProperty checks the three errors a rename explains and that every
// other failure, wrapped or not, is not mistaken for one.
func TestMovedProperty(t *testing.T) {
	for _, err := range []error{
		fs.ErrNotExist,
		fmt.Errorf("lstat: %w", fs.ErrNotExist),
		&fs.PathError{Op: "lstat", Path: "p", Err: syscall.ENOENT},
		syscall.ENOTDIR,
		&fs.PathError{Op: "open", Path: "p", Err: syscall.ENOTDIR},
		syscall.ESTALE,
		fmt.Errorf("read: %w", syscall.ESTALE),
	} {
		if !moved(err) {
			t.Fatalf("moved(%v) = false, want true", err)
		}
	}
	for _, err := range []error{
		nil,
		fs.ErrPermission,
		syscall.EACCES,
		syscall.EIO,
		errors.New("other"),
		&fs.PathError{Op: "open", Path: "p", Err: syscall.EISDIR},
	} {
		if moved(err) {
			t.Fatalf("moved(%v) = true, want false", err)
		}
	}
}

// TestHandleGensProperty compares bump/get with a counter model and checks
// that concurrent retirements of one id are all counted, so no reader sees a
// handle the server already retired as current.
func TestHandleGensProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(0x83ec730))
	var h handleGens
	model := make(map[uint64]uint32)
	ids := []uint64{0, 1, rootID, markerID, 1 << 52, ^uint64(0)}
	for range 500 {
		id := ids[rng.Intn(len(ids))]
		switch rng.Intn(2) {
		case 0:
			h.bump(id)
			model[id]++
		default:
			if got, want := h.get(id), model[id]; got != want {
				t.Fatalf("get(%d) = %d, want %d", id, got, want)
			}
		}
	}
	for _, id := range ids {
		if got, want := h.get(id), model[id]; got != want {
			t.Fatalf("final get(%d) = %d, want %d", id, got, want)
		}
	}
	// Concurrent bumps of one id must all land.
	const goroutines, each = 8, 100
	var wg sync.WaitGroup
	for range goroutines {
		wg.Go(func() {
			for range each {
				h.bump(42)
			}
		})
	}
	wg.Wait()
	if got, want := h.get(42), uint32(goroutines*each); got != want {
		t.Fatalf("concurrent get(42) = %d, want %d", got, want)
	}
}
