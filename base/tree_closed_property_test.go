package base

// Property for 8168778 ("served nothing from a closed cache snapshot on
// windows"): whatever a snapshot tree served while open, closing it must make
// every lookup miss, and a later open must not resurrect it. The Windows tree
// resolves absolute paths and owns no handle, so this law is the only thing
// that makes its close observable; the Unix tree enforces it by closing the
// directory fd. Running the same test on both platforms keeps the two
// implementations on one contract.

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestTreeClosedServesNothingProperty(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("body"), 0o644); err != nil {
		t.Fatal(err)
	}
	linkable := os.Symlink("a.txt", filepath.Join(dir, "link")) == nil

	for round := range 50 {
		tr := newTree(dir)
		if err := tr.open(); err != nil {
			t.Fatalf("round %d: open: %v", round, err)
		}
		if _, err := tr.lstat("a.txt", nil); err != nil {
			t.Fatalf("round %d: open tree cannot lstat: %v", round, err)
		}
		if f, err := tr.openFile("a.txt"); err != nil {
			t.Fatalf("round %d: open tree cannot open file: %v", round, err)
		} else {
			f.Close()
		}
		if linkable {
			if _, err := tr.readlink("link"); err != nil {
				t.Fatalf("round %d: open tree cannot readlink: %v", round, err)
			}
		}

		tr.close()
		tr.close() // closing twice must be harmless
		for _, rel := range []string{"a.txt", "link", "missing"} {
			if _, err := tr.lstat(rel, nil); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("round %d: closed tree lstat(%q) = %v, want not-exist", round, rel, err)
			}
			if _, err := tr.openFile(rel); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("round %d: closed tree openFile(%q) = %v, want not-exist", round, rel, err)
			}
			if _, err := tr.readlink(rel); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("round %d: closed tree readlink(%q) = %v, want not-exist", round, rel, err)
			}
		}

		// A closed tree stays closed even if someone calls open again.
		if err := tr.open(); err != nil {
			t.Fatalf("round %d: reopen: %v", round, err)
		}
		if _, err := tr.lstat("a.txt", nil); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("round %d: reopened tree serves: %v", round, err)
		}
		tr.close()
	}
}
