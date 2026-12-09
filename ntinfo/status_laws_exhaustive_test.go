package ntinfo

// Exhaustive bounded proof for Status, the mapping from export errors to the
// NTSTATUS a Windows client sees. Domain: one representative error per switch
// case, two errors classified INTERNAL_ERROR, four wrap-preserving
// constructors for each, and every joined pair. status is checked on the whole
// finite algebra, not sampled.
//
// Status is a priority switch, so errors.Join(a, b) gets the status of the
// earlier case; the test enumerates all pairs to prove that precedence.

import (
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
	"testing"
)

type ntCase struct {
	err  error
	want uint32
	rank int
}

func ntCases() []ntCase {
	return []ntCase{
		{io.EOF, statusEndOfFile, 1},
		{os.ErrClosed, statusFileClosed, 2},
		{syscall.EBADF, statusFileClosed, 2},
		{syscall.ENOTDIR, statusNotADirectory, 3},
		{syscall.EISDIR, statusFileIsADirectory, 4},
		{syscall.ENOTEMPTY, statusDirectoryNotEmpty, 5},
		{os.ErrNotExist, statusObjectNameNotFound, 6},
		{os.ErrExist, statusObjectNameCollision, 7},
		{os.ErrPermission, statusAccessDenied, 8},
		{syscall.EPERM, statusAccessDenied, 8},
		{syscall.ENOSPC, statusDiskFull, 9},
		{syscall.EDQUOT, statusDiskFull, 9},
		{syscall.EXDEV, statusNotSameDevice, 10},
		{syscall.ELOOP, statusStoppedOnSymlink, 11},
		{syscall.ENAMETOOLONG, statusObjectNameInvalid, 12},
		{syscall.EMLINK, statusTooManyLinks, 13},
		{syscall.EINVAL, statusInvalidParameter, 14},
		{syscall.ENOSYS, statusNotSupported, 15},
		{syscall.ENOTSUP, statusNotSupported, 15},
		{syscall.EBUSY, statusSharingViolation, 16},
		{syscall.ETXTBSY, statusSharingViolation, 16},
		{syscall.ENOMEM, statusInsufficientResources, 17},
		{syscall.EMFILE, statusInsufficientResources, 17},
		{syscall.ENFILE, statusInsufficientResources, 17},
		{syscall.ECANCELED, statusCancelled, 18},
		{syscall.EIO, statusInternalError, 19},
		{io.ErrUnexpectedEOF, statusInternalError, 19},
	}
}

func TestStatusLawsExhaustive(t *testing.T) {
	if got := Status(nil); got != statusSuccess {
		t.Fatalf("Status(nil) = %#x, want success", got)
	}
	cases := ntCases()
	for _, c := range cases {
		got := Status(c.err)
		if got != c.want {
			t.Fatalf("Status(%v) = %#x, want %#x", c.err, got, c.want)
		}
		if again := Status(c.err); again != got {
			t.Fatalf("Status(%v) not deterministic", c.err)
		}
		for _, w := range []error{
			fmt.Errorf("outer: %w", c.err),
			&os.PathError{Op: "op", Path: "p", Err: c.err},
			&os.LinkError{Op: "link", Old: "a", New: "b", Err: c.err},
			fmt.Errorf("outer: %w", &os.PathError{Op: "op", Path: "p", Err: c.err}),
		} {
			if got := Status(w); got != c.want {
				t.Fatalf("Status(wrapped %v) = %#x, want %#x", c.err, got, c.want)
			}
		}
		if got := Status(errors.Join(nil, c.err)); got != c.want {
			t.Fatalf("Status(Join(nil, %v)) = %#x, want %#x", c.err, got, c.want)
		}
	}
	for _, a := range cases {
		for _, b := range cases {
			want := a
			if b.rank < a.rank {
				want = b
			}
			if got := Status(errors.Join(a.err, b.err)); got != want.want {
				t.Fatalf("Status(Join(%v, %v)) = %#x; earliest case %v gives %#x",
					a.err, b.err, got, want.err, want.want)
			}
			if got := Status(errors.Join(b.err, a.err)); got != want.want {
				t.Fatalf("Status(Join(%v, %v)) = %#x; earliest case gives %#x",
					b.err, a.err, got, want.want)
			}
		}
	}
}
