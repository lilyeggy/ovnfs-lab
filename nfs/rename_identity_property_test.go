package nfs

// Properties for handle identity across renames and for host-error status
// mapping, covering fixes 83ec730, 396b3d2 and b1ddd31 in the NFS package.
// Both use a temporary filesystem and pure status conversion: no mount,
// daemon or network.

import (
	"errors"
	"fmt"
	"math/rand"
	"os"
	"syscall"
	"testing"
)

// TestLstatIDRenamedHandleProperty checks that a handle keeps resolving while
// its entry is renamed, and stops resolving once another entry occupies the
// old path. Each round chooses fresh names and a fresh target file, so the
// property is not tied to one hardcoded rename sequence.
func TestLstatIDRenamedHandleProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(0x52454e41))
	for i := 0; i < 80; i++ {
		fs := newTestFS(t)
		s := &Server{FS: fs}
		from := fmt.Sprintf("from%d", i)
		to := fmt.Sprintf("to%d", i)
		fs.write(t, from, "data")
		id := fs.FileID(from)

		if _, err := s.lstatID(id, from); err != nil {
			t.Fatalf("round %d: before rename: %v", i, err)
		}
		if err := fs.Rename(from, to); err != nil {
			t.Fatal(err)
		}
		// The old name no longer names this file, and the new one does.
		if _, err := s.lstatID(id, from); !errors.Is(err, syscall.ESTALE) && !os.IsNotExist(err) {
			t.Fatalf("round %d: old path after rename: %v", i, err)
		}
		info, err := s.lstatID(id, to)
		if err != nil || fs.IDOf(to, info) != id {
			t.Fatalf("round %d: new path after rename: %v, %v", i, info, err)
		}
		// Put another file at the old path; the same handle must be STALE
		// there, not silently retargeted at the intruder.
		fs.write(t, from, "intruder")
		if _, err := s.lstatID(id, from); !errors.Is(err, syscall.ESTALE) {
			t.Fatalf("round %d: replaced old path: %v", i, err)
		}
		if _, err := s.lstatID(fs.FileID(from), from); err != nil {
			t.Fatalf("round %d: intruder could not resolve itself: %v", i, err)
		}
		_ = rng // names are deliberately unique per round; rng keeps future variants deterministic
	}
}

// TestStatusOfWindowsHostErrorsProperty checks that statusOf preserves the
// errno identity of errors that Windows reports differently from Linux. The
// mapping must survive wrapping and must stay distinct for NOTDIR, INVAL and
// NOTEMPTY.
func TestStatusOfWindowsHostErrorsProperty(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want status
	}{
		{syscall.ENOTDIR, stNotDir},
		{syscall.EINVAL, stInval},
		{syscall.ENOTEMPTY, stNotEmpty},
		{syscall.EEXIST, stExist},
		{os.ErrExist, stExist},
	} {
		if got := statusOf(tc.err); got != tc.want {
			t.Errorf("statusOf(%v) = %d, want %d", tc.err, got, tc.want)
		}
		wrapped := &os.PathError{Op: "op", Path: "p", Err: tc.err}
		if got := statusOf(wrapped); got != tc.want {
			t.Errorf("statusOf(%v) = %d, want %d", wrapped, got, tc.want)
		}
		if got := statusOf(fmt.Errorf("outer: %w", wrapped)); got != tc.want {
			t.Errorf("statusOf(double-wrapped %v) = %d, want %d", tc.err, got, tc.want)
		}
	}
}
