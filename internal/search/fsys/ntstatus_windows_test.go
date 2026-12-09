//go:build windows

package fsys

// Property for f5049cc: Win32/NTSTATUS failures must reach callers in the
// dialect Session.OpenFile documents, not as raw NTSTATUS values. A missing
// path stays fs.ErrNotExist, a directory opened as a file is ErrNotRegular,
// and a non-NTSTATUS error is passed through untouched.

import (
	"errors"
	"io/fs"
	"syscall"
	"testing"

	"golang.org/x/sys/windows"
)

func TestNTErrMapping(t *testing.T) {
	if got := ntErr(windows.STATUS_FILE_IS_A_DIRECTORY); !errors.Is(got, ErrNotRegular) {
		t.Fatalf("ntErr(STATUS_FILE_IS_A_DIRECTORY) = %v, want ErrNotRegular", got)
	}

	for _, tc := range []struct {
		status windows.NTStatus
		want   error
	}{
		{windows.STATUS_OBJECT_NAME_NOT_FOUND, fs.ErrNotExist},
		{windows.STATUS_OBJECT_PATH_NOT_FOUND, fs.ErrNotExist},
		{windows.STATUS_ACCESS_DENIED, fs.ErrPermission},
	} {
		err := ntErr(tc.status)
		if err == nil || !errors.Is(err, tc.want) {
			t.Errorf("ntErr(%#x) = %v, want a %v", uint32(tc.status), err, tc.want)
		}
		if errors.Is(err, ErrNotRegular) {
			t.Errorf("ntErr(%#x) = %v, unexpectedly ErrNotRegular", uint32(tc.status), err)
		}
	}

	sentinel := errors.New("plain error")
	if got := ntErr(sentinel); got != sentinel {
		t.Fatalf("ntErr(non-NTSTATUS) = %v, want the original error", got)
	}

	// Every NTSTATUS maps to something; none may panic or return nil.
	for _, status := range []windows.NTStatus{
		windows.STATUS_SUCCESS,
		windows.STATUS_END_OF_FILE,
		windows.STATUS_DELETE_PENDING,
		windows.STATUS_INVALID_HANDLE,
		windows.STATUS_NOT_IMPLEMENTED,
		windows.STATUS_NO_SUCH_FILE,
		windows.NTStatus(syscall.ERROR_NOT_FOUND),
	} {
		if err := ntErr(status); err == nil {
			t.Errorf("ntErr(%#x) = nil", uint32(status))
		}
	}
}
