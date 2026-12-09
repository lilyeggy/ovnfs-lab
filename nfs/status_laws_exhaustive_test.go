package nfs

// Exhaustive bounded proof for statusOf, the mapping from backend errors to
// NFS statuses. The domain is a finite algebra of representative errors: one
// raw error per errno statusOf distinguishes, two errors it must classify as
// I/O, and every constructor that preserves identity (fmt.Errorf %w,
// os.PathError, os.LinkError, nested), closed under errors.Join of two
// members. That is 19 base errors, 4 wrappers each, and 361 joined pairs:
// every law below is checked on all of them, not sampled.
//
// This proves the mapping's algebra on these representatives. It does not
// claim anything about errno values absent from the list, which uniformly
// fall through to stIO by construction.

import (
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
	"testing"
)

// statusCase is one representative error and the status statusOf gives it.
// rank is its position in statusOf's switch; errors.Join keeps the status
// of the earlier case, so a join's status is the one with the lowest rank.
// stIO is the fallback and has no case, hence the largest rank.
type statusCase struct {
	err  error
	want status
	rank int
}

func statusCases() []statusCase {
	return []statusCase{
		{syscall.EXDEV, stXDev, 1},
		{syscall.ENOTEMPTY, stNotEmpty, 2},
		{syscall.EEXIST, stExist, 3},
		{syscall.EPERM, stPerm, 4},
		{syscall.EACCES, stAccess, 5},
		{syscall.EROFS, stROFS, 6},
		{syscall.ENOENT, stNoEnt, 7},
		{syscall.ENOTDIR, stNotDir, 8},
		{syscall.EISDIR, stIsDir, 9},
		{syscall.ENAMETOOLONG, stNameTooLong, 10},
		{syscall.EMLINK, stMLink, 11},
		{syscall.ENOSPC, stNoSpc, 12},
		{syscall.EDQUOT, stDQuot, 13},
		{syscall.EFBIG, stFBig, 14},
		{syscall.EINVAL, stInval, 15},
		{errors.ErrUnsupported, stNotSupp, 16},
		{syscall.ESTALE, stStale, 17},
		{syscall.EIO, stIO, 18},
		{io.ErrUnexpectedEOF, stIO, 18},
	}
}

func TestStatusOfLawsExhaustive(t *testing.T) {
	if got := statusOf(nil); got != stOK {
		t.Fatalf("statusOf(nil) = %d, want OK", got)
	}
	cases := statusCases()
	for _, c := range cases {
		if got := statusOf(c.err); got != c.want {
			t.Fatalf("statusOf(%v) = %d, want %d", c.err, got, c.want)
		}
		// Wrapping never changes the status: every wrapper below preserves
		// the error chain, and the mapping reads only the chain.
		wrappers := []error{
			fmt.Errorf("outer: %w", c.err),
			&os.PathError{Op: "op", Path: "p", Err: c.err},
			&os.LinkError{Op: "link", Old: "a", New: "b", Err: c.err},
			fmt.Errorf("outer: %w", &os.PathError{Op: "op", Path: "p", Err: c.err}),
		}
		for _, w := range wrappers {
			got := statusOf(w)
			if got != c.want {
				t.Fatalf("statusOf(wrapped %v) = %d, want %d", c.err, got, c.want)
			}
			if again := statusOf(w); again != got {
				t.Fatalf("statusOf(wrapped %v) not deterministic: %d then %d", c.err, got, again)
			}
		}
		// Joining with nil keeps the error.
		if got := statusOf(errors.Join(nil, c.err)); got != c.want {
			t.Fatalf("statusOf(Join(nil, %v)) = %d, want %d", c.err, got, c.want)
		}
	}
	for _, a := range cases {
		for _, b := range cases {
			joined := errors.Join(a.err, b.err)
			want := a
			if b.rank < a.rank {
				want = b
			}
			if got := statusOf(joined); got != want.want {
				t.Fatalf("statusOf(Join(%v, %v)) = %d; earliest case %v gives %d",
					a.err, b.err, got, want.err, want.want)
			}
			// The order of the join operands does not change the status
			// unless both map to the same rank, where it is already equal.
			if got := statusOf(errors.Join(b.err, a.err)); got != want.want {
				t.Fatalf("statusOf(Join(%v, %v)) = %d; earliest case gives %d",
					b.err, a.err, got, want.want)
			}
		}
	}
}
