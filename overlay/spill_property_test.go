// Regression: upstream fixes 93a6c1d ("kept the disk copy until a memory file
// replacing it spills") and 73d4f6f ("retried memory files whose write to disk
// failed").
//
// Law: whatever point the spill's disk write fails at — creating the staging
// file, or renaming it into the upper — the memory file stays in the namespace
// and reads back its identical bytes, is parked for retry, and settles on disk
// once the failure clears (the restart view then reads the same bytes). The
// law is exercised over failure points and generated file sizes, not one case.
package overlay

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// spillFailure re-creates a spill failure at one point in the write path and
// repairs it for the retry.
type spillFailure struct {
	label  string
	inject func(t *testing.T, f *FS)
	repair func(t *testing.T, f *FS)
	// skip is set when the failure cannot be injected on this machine (root).
	skip func() bool
}

// TestSpillFailureKeepsBytesParked drives writeBack into each failure point and
// checks the bytes survive in memory and finally on disk.
func TestSpillFailureKeepsBytesParked(t *testing.T) {
	failures := []spillFailure{
		{
			label: "stage-file",
			// No work directory: creating the staging file fails.
			inject: func(t *testing.T, f *FS) { must(t, os.RemoveAll(f.work)) },
			repair: func(t *testing.T, f *FS) { must(t, os.Mkdir(f.work, 0o700)) },
		},
		{
			label: "rename-onto-directory",
			// A host directory at the destination makes the rename fail after
			// the staging file was written.
			inject: func(t *testing.T, f *FS) {
				p := filepath.Join(f.upper, "d")
				must(t, os.MkdirAll(p, 0o755))
				must(t, os.Mkdir(filepath.Join(p, "new"), 0o755))
			},
			repair: func(t *testing.T, f *FS) {
				must(t, os.Remove(filepath.Join(f.upper, "d", "new")))
			},
		},
		{
			label: "rename-permission",
			// A read-only destination directory lets the staging write succeed
			// but refuses the rename into place.
			inject: func(t *testing.T, f *FS) {
				p := filepath.Join(f.upper, "d")
				must(t, os.MkdirAll(p, 0o755))
				must(t, os.Chmod(p, 0o555))
			},
			repair: func(t *testing.T, f *FS) {
				must(t, os.Chmod(filepath.Join(f.upper, "d"), 0o755))
			},
			skip: func() bool { return os.Geteuid() == 0 },
		},
	}
	sizes := []int{0, 1, 4096, 60000}
	for _, fl := range failures {
		fl := fl
		t.Run(fl.label, func(t *testing.T) {
			if fl.skip != nil && fl.skip() {
				t.Skip("running as root: permissions do not block writing")
			}
			for _, size := range sizes {
				size := size
				t.Run("size-"+strconv.Itoa(size), func(t *testing.T) {
					mem := NewMemory(1<<20, 64<<10, 0)
					mem.retryEvery = time.Hour // only the manual retry runs
					f, err := New(t.TempDir(), nil, nil, mem)
					must(t, err)
					must(t, f.MkdirAll("d", 0o755))
					must(t, f.Flush()) // let the queued host mkdir land before injecting
					data := spillData(size)

					fl.inject(t, f)
					write(t, f, "d/new", data, os.O_CREATE|os.O_WRONLY)
					f.mu.Lock()
					m := f.files["d/new"]
					f.mu.Unlock()
					if m == nil {
						t.Fatal("fixture: file did not stay in memory")
					}

					// The spill fails at the injected point and parks the file.
					f.writeBack(m)
					if n, msg := mem.Parked(); n != 1 || msg == "" {
						t.Fatalf("Parked() = %d, %q after %s failure; want 1 file", n, msg, fl.label)
					}
					// No file data reached the upper yet.
					if info, err := os.Lstat(filepath.Join(f.upper, "d", "new")); err == nil && info.Mode().IsRegular() {
						t.Fatalf("%s failure still wrote data to the upper", fl.label)
					}
					// The file stays readable through the overlay with the
					// identical bytes while it waits in memory.
					if got := read(t, f, "d/new"); got != data {
						t.Fatalf("%s: bytes while parked = %q, want %q", fl.label, got, data)
					}
					if !f.Unflushed() {
						t.Fatalf("%s: file left memory after a failed spill", fl.label)
					}

					// Clearing the failure lets the retry settle the file on disk.
					fl.repair(t, f)
					must(t, f.Flush())
					if f.Unflushed() {
						t.Fatalf("%s: file still in memory after retry", fl.label)
					}
					if n, _ := mem.Parked(); n != 0 {
						t.Fatalf("%s: %d files still parked after retry", fl.label, n)
					}
					if got, err := upperFile(t, f, "d/new"); err != nil || got != data {
						t.Fatalf("%s: upper bytes = %q, %v; want %q", fl.label, got, err, data)
					}
					if got := read(t, crashView(t, f), "d/new"); got != data {
						t.Fatalf("%s: restart view bytes = %q, want %q", fl.label, got, data)
					}
				})
			}
		})
	}
}

// spillData returns deterministic bytes whose content depends on size.
func spillData(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte('a' + (i*31+n)%26)
	}
	return string(b)
}
