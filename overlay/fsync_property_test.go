// Regression properties for upstream fixes e5e4d27 ("made memory fsync
// durability opt-in") and 1685021 ("made fsync write a memory file to its
// upper and sync it").
//
// Laws: with SyncOnFsync off the memory tier keeps its default speed, so a
// synced memory file stays in memory; with it on, fsync spills the file into
// its upper and syncs the host descriptor, later writes through any handle go
// to that host file, and a restart reads the bytes written before the sync.
// A failed spill reports the error, keeps the bytes in memory, and a retry
// settles them on disk.
package overlay

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"
)

// fsyncBytes returns deterministic content of n bytes for case seed.
func fsyncBytes(n, seed int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte('a' + (i*17+seed*13)%26)
	}
	return string(b)
}

// TestMemoryFsyncOptInProperty drives randomized files through both memory
// configurations and checks where the synced bytes live (memory only, or the
// upper and its host descriptor) and what a crash view reads after Flush.
func TestMemoryFsyncOptInProperty(t *testing.T) {
	rng := rand.New(rand.NewPCG(101, 7))
	for _, enabled := range []bool{false, true} {
		t.Run(fmt.Sprintf("sync_on_fsync=%v", enabled), func(t *testing.T) {
			for i := range 24 {
				upper := filepath.Join(t.TempDir(), "u")
				mem := NewMemory(1<<20, 64<<10, 0)
				mem.SyncOnFsync = enabled
				f, err := New(upper, nil, nil, mem)
				must(t, err)
				name := fmt.Sprintf("f%d", i)
				first := fsyncBytes(rng.IntN(9000), i)
				h, err := f.OpenFile(name, os.O_CREATE|os.O_RDWR, 0o644)
				must(t, err)
				other, err := f.OpenFile(name, os.O_RDWR, 0)
				must(t, err)
				_, err = h.Write([]byte(first))
				must(t, err)
				if _, err := os.Lstat(filepath.Join(upper, name)); !errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("case %d: file reached the upper before sync: %v", i, err)
				}
				must(t, h.(interface{ Sync() error }).Sync())
				if enabled {
					if got, err := upperFile(t, f, name); err != nil || got != first {
						t.Fatalf("case %d: upper after sync = %q, %v; want %q", i, got, err, first)
					}
					if f.Unflushed() {
						t.Fatalf("case %d: synced file stayed in memory", i)
					}
				} else {
					if _, err := os.Lstat(filepath.Join(upper, name)); !errors.Is(err, fs.ErrNotExist) {
						t.Fatalf("case %d: disabled sync spilled the file: %v", i, err)
					}
					if !f.Unflushed() {
						t.Fatalf("case %d: file left memory without a sync", i)
					}
				}

				// A second handle and later writes keep the view coherent.
				want := first
				if len(first) > 0 {
					_, err = other.(io.WriterAt).WriteAt([]byte("Z"), 0)
					must(t, err)
					want = "Z" + first[1:]
				}
				more := fsyncBytes(rng.IntN(3000), i+99)
				_, err = h.Write([]byte(more))
				must(t, err)
				want += more
				if got := read(t, f, name); got != want {
					t.Fatalf("case %d: overlay bytes after later writes = %q; want %q", i, got, want)
				}
				if enabled {
					if got, err := upperFile(t, f, name); err != nil || got != want {
						t.Fatalf("case %d: upper after later writes = %q, %v; want %q", i, got, err, want)
					}
				}
				must(t, other.Close())
				must(t, h.Close())
				if !enabled && !f.Unflushed() {
					t.Fatalf("case %d: unsynced file left memory on close", i)
				}
				must(t, f.Flush())
				if got := read(t, crashView(t, f), name); got != want {
					t.Fatalf("case %d: restart view = %q; want %q", i, got, want)
				}
			}
		})
	}
}

// TestMemoryFsyncFailureProperty injects a failure at each point of the spill
// and checks the error surfaces, the memory bytes survive, and a retry lands
// them on disk.
func TestMemoryFsyncFailureProperty(t *testing.T) {
	type failure struct {
		name   string
		inject func(t *testing.T, f *FS, real string)
		repair func(t *testing.T, f *FS, real string)
	}
	failures := []failure{
		{
			name:   "no-work-directory",
			inject: func(t *testing.T, f *FS, _ string) { must(t, os.RemoveAll(f.work)) },
			repair: func(t *testing.T, f *FS, _ string) { must(t, os.Mkdir(f.work, 0o700)) },
		},
		{
			name:   "directory-at-name",
			inject: func(t *testing.T, _ *FS, real string) { must(t, os.MkdirAll(filepath.Join(real, "block"), 0o755)) },
			repair: func(t *testing.T, _ *FS, real string) { must(t, os.RemoveAll(real)) },
		},
	}
	for _, fl := range failures {
		t.Run(fl.name, func(t *testing.T) {
			for _, size := range []int{0, 1, 4096, 50000} {
				mem := NewMemory(1<<20, 64<<10, 0)
				mem.SyncOnFsync = true
				f, err := New(t.TempDir(), nil, nil, mem)
				must(t, err)
				name := "file"
				data := fsyncBytes(size, size)
				h, err := f.OpenFile(name, os.O_CREATE|os.O_RDWR, 0o644)
				must(t, err)
				_, err = h.Write([]byte(data))
				must(t, err)
				real := filepath.Join(f.upper, name)

				fl.inject(t, f, real)
				if err := h.(interface{ Sync() error }).Sync(); err == nil {
					t.Fatalf("%s (size %d): sync succeeded despite a failed spill", fl.name, size)
				}
				if got := read(t, f, name); got != data || !f.Unflushed() {
					t.Fatalf("%s (size %d): failed spill lost memory bytes: %q, unflushed %v", fl.name, size, got, f.Unflushed())
				}

				fl.repair(t, f, real)
				must(t, h.(interface{ Sync() error }).Sync())
				if got, err := upperFile(t, f, name); err != nil || got != data {
					t.Fatalf("%s (size %d): upper after retry = %q, %v; want %q", fl.name, size, got, err, data)
				}
				if f.Unflushed() {
					t.Fatalf("%s (size %d): retried file stayed in memory", fl.name, size)
				}
				must(t, h.Close())
				if err := h.(interface{ Sync() error }).Sync(); !errors.Is(err, fs.ErrClosed) {
					t.Fatalf("%s (size %d): sync after close = %v, want ErrClosed", fl.name, size, err)
				}
			}
		})
	}
	// An unlinked memory file has no host file to sync, so syncing succeeds.
	f, err := New(t.TempDir(), nil, nil, func() *Memory {
		m := NewMemory(1<<20, 64<<10, 0)
		m.SyncOnFsync = true
		return m
	}())
	must(t, err)
	h, err := f.OpenFile("unlinked", os.O_CREATE|os.O_RDWR, 0o644)
	must(t, err)
	must(t, f.Remove("unlinked"))
	must(t, h.(interface{ Sync() error }).Sync())
	must(t, h.Close())
}
