package base

// Properties for clonesInto (b96ba4c): the volume warning is suppressed only
// when a real clone of a non-empty folder file succeeds. The probe must skip
// empty files (they clone even where blocks cannot be shared), skip symlinks
// and special files (never open them), and leave no file of its own behind.

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stencil-hq/ovnfs/internal/clone"
)

func writeProbeFile(t *testing.T, p, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestClonesIntoEmptyFilesProperty checks that roots with no non-empty regular
// file never report a clone: an empty file clones on any filesystem.
func TestClonesIntoEmptyFilesProperty(t *testing.T) {
	for _, files := range [][]string{
		nil,
		{"empty"},
		{"a", "b/c", "d/e/f"},
	} {
		root, out := t.TempDir(), t.TempDir()
		for _, name := range files {
			writeProbeFile(t, filepath.Join(root, name), "")
		}
		if clonesInto(root, volumeOf(t, root), out) {
			t.Fatalf("clonesInto with files %q = true, want false", files)
		}
		if entries := dirNames(t, out); len(entries) != 0 {
			t.Fatalf("probe left %q behind", entries)
		}
	}
}

// TestClonesIntoSkipsNonRegularProperty checks that a symlink to a non-empty
// file, and a directory tree with no regular file, do not count as a clone
// source: the walk must not follow links or open special files.
func TestClonesIntoSkipsNonRegularProperty(t *testing.T) {
	outside := t.TempDir()
	writeProbeFile(t, filepath.Join(outside, "target"), "non-empty")
	root, out := t.TempDir(), t.TempDir()
	if err := os.Symlink(filepath.Join(outside, "target"), filepath.Join(root, "link")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	for _, build := range []func(string){
		func(root string) {}, // the symlink tree already built
		func(root string) {
			if err := os.MkdirAll(filepath.Join(root, "a", "b"), 0o755); err != nil {
				t.Fatal(err)
			}
		},
	} {
		if err := os.RemoveAll(out); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(out, 0o755); err != nil {
			t.Fatal(err)
		}
		build(root)
		if clonesInto(root, volumeOf(t, root), out) {
			t.Fatalf("clonesInto followed a non-regular source in %s", root)
		}
		if entries := dirNames(t, out); len(entries) != 0 {
			t.Fatalf("probe left %q behind", entries)
		}
	}
}

// TestClonesIntoMatchesReflinkProperty checks that with a non-empty regular
// file the answer is exactly whether a direct clone succeeds, and that the
// probe removes its clone.
func TestClonesIntoMatchesReflinkProperty(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	src := filepath.Join(root, "a", "data")
	writeProbeFile(t, src, "non-empty bytes")
	in, err := os.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	probe := filepath.Join(out, "direct")
	supported := clone.Reflink(in, probe, 0o600) == nil
	if supported {
		if err := os.Remove(probe); err != nil {
			t.Fatal(err)
		}
	}
	if got := clonesInto(root, volumeOf(t, root), out); got != supported {
		t.Fatalf("clonesInto = %v, direct clone supported = %v", got, supported)
	}
	if entries := dirNames(t, out); len(entries) != 0 {
		t.Fatalf("probe left %q behind", entries)
	}
}

func volumeOf(t *testing.T, p string) uint64 {
	t.Helper()
	id, err := volumeID(p)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func dirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}
