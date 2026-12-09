package kfs

// Exhaustive bounded proof for errnoOf, the mapping from export/host errors to
// the Linux errno the guest sees. Domain: every own Errno value (all named
// constants plus arbitrary values above the table), one representative host
// error per switch case, three unrecognized errors, four wrap-preserving
// constructors for each, and every joined pair (51 base errors, 2,601 pairs).
// All checks are exhaustive over that finite algebra, not sampled.
//
// errnoOf is not a plain switch: an *Errno anywhere in the chain wins before
// the host cases (errors.As), and errors.Join keeps the status of the earliest
// matching case. Both precedence laws are pinned below for the whole domain.

import (
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
	"testing"
)

type errnoCase struct {
	err  error
	want Errno
	rank int  // switch position; larger is later. Own Errno values rank -1.
	own  bool // carries an Errno found by errors.As
}

func errnoCases() []errnoCase {
	own := []Errno{
		EPERM, ENOENT, EIO, EAGAIN, EACCES, EBUSY, EEXIST, EXDEV,
		ENOTDIR, EISDIR, EINVAL, ETXTBSY, EFBIG, ENOSPC, EROFS, EMLINK,
		ENAMETOOLONG, ENOTEMPTY, ELOOP, EILSEQ, EOPNOTSUPP, ESTALE, EDQUOT,
		Errno(999), Errno(1 << 31),
	}
	cases := make([]errnoCase, 0, len(own)+20)
	for _, e := range own {
		cases = append(cases, errnoCase{err: e, want: e, rank: -1, own: true})
	}
	return append(cases,
		errnoCase{syscall.EXDEV, EXDEV, 1, false},
		errnoCase{syscall.ENOTEMPTY, ENOTEMPTY, 2, false},
		errnoCase{syscall.EEXIST, EEXIST, 3, false},
		errnoCase{syscall.EPERM, EPERM, 4, false},
		errnoCase{syscall.EACCES, EACCES, 5, false},
		errnoCase{syscall.EROFS, EROFS, 6, false},
		errnoCase{syscall.ESTALE, ESTALE, 7, false},
		errnoCase{os.ErrClosed, ESTALE, 7, false},
		errnoCase{syscall.ENOENT, ENOENT, 8, false},
		errnoCase{syscall.ENOTDIR, ENOTDIR, 9, false},
		errnoCase{syscall.EISDIR, EISDIR, 10, false},
		errnoCase{syscall.ENAMETOOLONG, ENAMETOOLONG, 11, false},
		errnoCase{syscall.ELOOP, ELOOP, 12, false},
		errnoCase{syscall.EILSEQ, EILSEQ, 13, false},
		errnoCase{syscall.EMLINK, EMLINK, 14, false},
		errnoCase{syscall.ENOSPC, ENOSPC, 15, false},
		errnoCase{syscall.EDQUOT, EDQUOT, 16, false},
		errnoCase{syscall.EFBIG, EFBIG, 17, false},
		errnoCase{syscall.ETXTBSY, ETXTBSY, 18, false},
		errnoCase{syscall.EBUSY, EBUSY, 19, false},
		errnoCase{syscall.EINVAL, EINVAL, 20, false},
		errnoCase{errors.ErrUnsupported, EOPNOTSUPP, 21, false},
		errnoCase{syscall.EOPNOTSUPP, EOPNOTSUPP, 21, false},
		errnoCase{syscall.EIO, EIO, 22, false},
		errnoCase{io.ErrUnexpectedEOF, EIO, 22, false},
		errnoCase{errors.New("unrecognized"), EIO, 22, false},
	)
}

func TestErrnoOfLawsExhaustive(t *testing.T) {
	if got := errnoOf(nil); got != 0 {
		t.Fatalf("errnoOf(nil) = %d, want 0", got)
	}
	cases := errnoCases()
	for _, c := range cases {
		if got := errnoOf(c.err); got != c.want {
			t.Fatalf("errnoOf(%v) = %d, want %d", c.err, got, c.want)
		}
		// Wrapping preserves the chain, and errnoOf reads only the chain.
		for _, w := range []error{
			fmt.Errorf("outer: %w", c.err),
			&os.PathError{Op: "op", Path: "p", Err: c.err},
			&os.LinkError{Op: "link", Old: "a", New: "b", Err: c.err},
			fmt.Errorf("outer: %w", &os.PathError{Op: "op", Path: "p", Err: c.err}),
		} {
			got := errnoOf(w)
			if got != c.want {
				t.Fatalf("errnoOf(wrapped %v) = %d, want %d", c.err, got, c.want)
			}
			if again := errnoOf(w); again != got {
				t.Fatalf("errnoOf(wrapped %v) not deterministic", c.err)
			}
		}
		if got := errnoOf(errors.Join(nil, c.err)); got != c.want {
			t.Fatalf("errnoOf(Join(nil, %v)) = %d, want %d", c.err, got, c.want)
		}
	}
	for _, a := range cases {
		for _, b := range cases {
			var want Errno
			switch {
			case a.own && b.own:
				// errors.As walks a join's operands in order.
				want = a.want
			case a.own:
				want = a.want
			case b.own:
				want = b.want
			case a.rank <= b.rank:
				want = a.want
			default:
				want = b.want
			}
			if got := errnoOf(errors.Join(a.err, b.err)); got != want {
				t.Fatalf("errnoOf(Join(%v, %v)) = %d, want %d", a.err, b.err, got, want)
			}
		}
	}
}
