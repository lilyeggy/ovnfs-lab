//go:build windows

package source

// Property for 1bb25f3: a listing's directory entries must describe the
// directory itself, not the copy of its timestamps kept in the parent's NTFS
// index. That copy is only refreshed when a handle to the changed directory
// closes, so a walk that lists a parent before opening a child can otherwise
// see the child's pre-change mtime and key an unchanged tree differently on
// the next walk.

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadDirStatsSubdirectoryItself(t *testing.T) {
	root := t.TempDir()
	for i := range 20 {
		dir := filepath.Join(root, "d"+string(rune('a'+i)))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "f"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Grow each directory after the first listing. The parent index still
	// carries the old mtime until the directory is opened, which is exactly
	// the window the fix closes.
	first, _, err := readDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 20 {
		t.Fatalf("listing has %d entries, want 20", len(first))
	}
	for _, e := range first {
		if err := os.WriteFile(filepath.Join(root, e.Name(), "later"), []byte("y"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	entries, _, err := readDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !e.IsDir() {
			t.Fatalf("%s is not a directory", e.Name())
		}
		got, err := e.Info()
		if err != nil {
			t.Fatalf("%s: Info: %v", e.Name(), err)
		}
		want, err := os.Lstat(filepath.Join(root, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if got.Name() != want.Name() || got.Size() != want.Size() ||
			!got.ModTime().Equal(want.ModTime()) || got.Mode() != want.Mode() {
			t.Fatalf("%s: listing info %v size %d mtime %v mode %v, want %v size %d mtime %v mode %v",
				e.Name(), got.Name(), got.Size(), got.ModTime(), got.Mode(),
				want.Name(), want.Size(), want.ModTime(), want.Mode())
		}
	}
}
