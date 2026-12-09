//go:build windows

package refs

// Properties for 143791f and 4fa9d24: Windows ref updates must retry the
// transient access-denied/sharing-violation window left by a concurrent
// release, and must not themselves hold a file in a way that blocks another
// writer's rename. The tests run in the project's windows-latest CI job.

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// TestRetryInUseProperty pins the retry policy: retryable errors are retried
// exactly len(retryDelays) times, success stops at once, and any other error
// is returned without a retry.
func TestRetryInUseProperty(t *testing.T) {
	for _, retryable := range []error{windows.ERROR_ACCESS_DENIED, windows.ERROR_SHARING_VIOLATION} {
		for failAt := 0; failAt <= len(retryDelays); failAt++ {
			calls := 0
			err := retryInUse(func() error {
				calls++
				if calls <= failAt {
					return retryable
				}
				return nil
			})
			if err != nil || calls != failAt+1 {
				t.Fatalf("%v failAt=%d: calls=%d err=%v, want calls=%d nil", retryable, failAt, calls, err, failAt+1)
			}
		}

		calls := 0
		err := retryInUse(func() error { calls++; return retryable })
		if !errors.Is(err, retryable) || calls != len(retryDelays)+1 {
			t.Fatalf("%v forever: calls=%d err=%v, want calls=%d and the last error", retryable, calls, err, len(retryDelays)+1)
		}
	}

	sentinel := errors.New("not a sharing error")
	calls := 0
	err := retryInUse(func() error { calls++; return sentinel })
	if !errors.Is(err, sentinel) || calls != 1 {
		t.Fatalf("non-retryable: calls=%d err=%v, want one call and %v", calls, err, sentinel)
	}
}

// TestReplaceFileWaitsForReader requires a commit to replace a ref even while
// another handle holds the old file without delete sharing for a moment.
func TestReplaceFileWaitsForReader(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "ref")
	replacement := filepath.Join(dir, "ref.lock")
	if err := os.WriteFile(target, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(replacement, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}

	p, err := windows.UTF16PtrFromString(target)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil,
		windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(5 * time.Millisecond)
		windows.CloseHandle(h)
	}()

	if err := replaceFile(replacement, target); err != nil {
		t.Fatalf("replaceFile with a short-lived reader: %v", err)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "new" {
		t.Fatalf("target after replace = %q, %v; want new", got, err)
	}
}

// TestCreateExclusiveReportsExisting pins the error contract lock.go relies
// on: a lock name that already exists is fs.ErrExist, not a raw NTSTATUS.
func TestCreateExclusiveReportsExisting(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ref.lock")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := createExclusive(path)
	if err == nil {
		f.Close()
		t.Fatal("createExclusive succeeded on an existing file")
	}
	if !errors.Is(err, fs.ErrExist) {
		t.Fatalf("createExclusive error = %v, want fs.ErrExist", err)
	}
}
