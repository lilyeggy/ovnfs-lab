package dataless

// Property for fix 83c97f7 ("enabled cloud-only file downloads on macos"):
// Materialize is a process-wide, best-effort setting. Whatever the kernel
// answers, every call — sequential or concurrent — must return the same
// outcome, must not panic, and must leave ordinary file reads working. The
// domain is repeated and concurrent calls on the running platform.

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
)

func TestMaterializeIdempotentProperty(t *testing.T) {
	first := Materialize()
	for i := 0; i < 10; i++ {
		if err := Materialize(); !sameOutcome(err, first) {
			t.Fatalf("call %d = %v, first call = %v", i, err, first)
		}
	}

	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = Materialize()
		}()
	}
	wg.Wait()
	for i, err := range errs {
		if !sameOutcome(err, first) {
			t.Fatalf("concurrent call %d = %v, first call = %v", i, err, first)
		}
	}

	// The policy, whatever it is, did not break ordinary reads.
	dir := t.TempDir()
	p := filepath.Join(dir, "file")
	if err := os.WriteFile(p, []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(p); err != nil || string(data) != "data" {
		t.Fatalf("read after Materialize = %q, %v", data, err)
	}
}

// sameOutcome treats two nil errors and two equal syscall errnos as the same
// answer; any other pair differs.
func sameOutcome(a, b error) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	var ae, be syscall.Errno
	if errors.As(a, &ae) && errors.As(b, &be) {
		return ae == be
	}
	return a.Error() == b.Error()
}
