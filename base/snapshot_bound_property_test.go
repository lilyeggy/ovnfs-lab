// Regression: upstream fix e5586a2 ("fix(base): bounded local directory
// snapshot copies during restart").
//
// Law: directory copies into a cache snapshot are admitted by a global slot
// channel, so while every slot is held no take completes — but a parent
// listing still answers at once, a snapshot with no local directories finishes
// without a slot, and once slots are released every entry of every directory
// size around the bound is copied without loss. A completed snapshot survives
// a restart with all entries. The law is checked over slot limits {1,2,3} and
// directory sizes {0,1,2,4,9}.
package base

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// finishWithin fails unless fn finishes before the deadline, so a lost slot cannot
// hang the test binary.
func finishWithin(t *testing.T, what string, fn func() error) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- fn() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("%s did not finish; the copy bound lost a slot", what)
	}
}

// TestLocalDirectoryCopyBound checks the slot bound and entry preservation over
// limits and directory sizes, through a restart.
func TestLocalDirectoryCopyBound(t *testing.T) {
	original := takeSlots
	t.Cleanup(func() { takeSlots = original })

	for _, limit := range []int{1, 2, 3} {
		limit := limit
		for _, size := range []int{0, 1, 2, 4, 9} {
			size := size
			t.Run(fmt.Sprintf("limit-%d/size-%d", limit, size), func(t *testing.T) {
				takeSlots = make(chan struct{}, limit)
				repo, dir := repository(t)
				mustMkdir(t, filepath.Join(dir, ".aws"))
				want := map[string]string{}
				for i := 0; i < size; i++ {
					p := fmt.Sprintf(".aws/items/f%02d", i)
					want[p] = fmt.Sprintf("entry %d\n", i)
					writeTestFile(t, filepath.Join(dir, filepath.FromSlash(p)), want[p])
				}
				// A cache root never waits for a slot; only local roots copy.
				writeTestFile(t, filepath.Join(dir, "node_modules", "pkg", "x.js"), "cache")
				b, config := createTestBase(t, repo, nil)

				// Hold every slot, then start the snapshot. Its parent
				// listing must not wait for the directory copy.
				for range limit {
					takeSlots <- struct{}{}
				}
				c := b.OpenCaches("bound")
				finishWithin(t, "parent listing", func() error {
					infos, err := b.Bottom(c).ReadDir("")
					if err != nil {
						return err
					}
					for _, name := range []string{".aws", "node_modules"} {
						if !slices.ContainsFunc(infos, func(i os.FileInfo) bool { return i.Name() == name }) {
							return fmt.Errorf("listing lacks %s", name)
						}
					}
					return nil
				})
				// With no slot free, the directory copy must not have run,
				// so the take is not marked complete.
				select {
				case <-c.done:
					t.Fatalf("take completed with all %d slots held", limit)
				default:
				}
				if _, err := os.Stat(filepath.Join(c.dir, rootsFile)); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("queued snapshot marked complete: %v", err)
				}

				// Release the slots; the take proceeds and loses nothing.
				for range limit {
					<-takeSlots
				}
				finishWithin(t, "take after release", func() error { c.Wait(); return nil })
				if len(takeSlots) != 0 {
					t.Fatalf("%d copy slots still held after the take, want 0", len(takeSlots))
				}
				if _, err := os.Stat(filepath.Join(c.dir, rootsFile)); err != nil {
					t.Fatalf("complete snapshot has no roots file: %v", err)
				}
				view := b.Bottom(c)
				for p, data := range want {
					if got := read(t, view, p); got != data {
						t.Fatalf("%s = %q, want %q", p, got, data)
					}
				}
				entriesAt := ".aws"
				if size != 0 {
					entriesAt = ".aws/items"
				}
				if got := names(t, view, entriesAt); len(got) != size {
					t.Fatalf("copied entries at %s = %v, want %d", entriesAt, got, size)
				}
				if _, err := os.Lstat(filepath.Join(c.tree, "node_modules")); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("a fenced cache root was copied: %v", err)
				}

				// Restart: the complete snapshot is reused with every entry.
				meta := b.Meta()
				mustClose(t, b)
				reopened, err := Open(config, meta)
				if err != nil {
					t.Fatal(err)
				}
				defer reopened.Close()
				again := reopened.OpenCaches("bound")
				finishWithin(t, "reopened snapshot", func() error { again.Wait(); return nil })
				rview := reopened.Bottom(again)
				for p, data := range want {
					if got := read(t, rview, p); got != data {
						t.Fatalf("after restart %s = %q, want %q", p, got, data)
					}
				}
			})
		}
	}

	// A snapshot whose only roots are cache roots has no directory copies to
	// queue: it completes even with every slot held.
	for _, limit := range []int{1, 2} {
		t.Run(fmt.Sprintf("cache-only/limit-%d", limit), func(t *testing.T) {
			takeSlots = make(chan struct{}, limit)
			repo, dir := repository(t)
			writeTestFile(t, filepath.Join(dir, "node_modules", "pkg", "x.js"), "cache")
			b, _ := createTestBase(t, repo, nil)
			for range limit {
				takeSlots <- struct{}{}
			}
			c := b.OpenCaches("cache-only")
			finishWithin(t, "cache-only take", func() error { c.Wait(); return nil })
			if _, err := os.Stat(filepath.Join(c.dir, rootsFile)); err != nil {
				t.Fatalf("cache-only snapshot is incomplete: %v", err)
			}
			if _, err := os.Lstat(filepath.Join(c.tree, "node_modules")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("cache root copied: %v", err)
			}
			for range limit {
				<-takeSlots
			}
		})
	}
}

// mustClose closes b, failing on error.
func mustClose(t *testing.T, b *Base) {
	t.Helper()
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
}

// mustMkdir creates a fixture directory.
func mustMkdir(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
}
