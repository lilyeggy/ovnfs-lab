//go:build !windows

package overlay

// Property for fix c3edd1c ("staged new sockets in the work directory").
//
// Law: creating a sockets or fifo through Mknod must leave the checkout with
// exactly one new entry of the requested kind and mode. No staging name and no
// .ovnfs-node-* directory may survive anywhere below the upper or the work
// directory, whatever the name's length or depth, and a name that already
// exists must be refused with EEXIST and left byte-for-byte untouched.
//
// The bounded domain is every node kind the overlay accepts crossed with a
// deterministic set of path shapes: short, deep, long final component, long
// parent component, and a dotted component that could be mistaken for staging.

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestSocketStagingProperty(t *testing.T) {
	deep := "deep/" + strings.Repeat("d", 50) + "/more/" + strings.Repeat("e", 50)
	lower := map[string]string{"a/": "", "a/b/": "", "dir/with space/": "", "d." + strings.Repeat("x", 120) + "/": ""}
	for _, dir := range []string{"a", "dir/with space", "d." + strings.Repeat("x", 120), "deep", "deep/" + strings.Repeat("d", 50), deep} {
		lower[dir+"/"] = ""
	}
	names := []string{
		"s",
		"a/b/s",
		"dir/with space/s",
		"d." + strings.Repeat("x", 120) + "/s",
		strings.Repeat("n", 200),
		deep + "/s",
	}
	kinds := []struct {
		label string
		mode  os.FileMode
		perm  os.FileMode
		want  os.FileMode
	}{
		{"socket", os.ModeSocket | 0o700, os.ModeSocket | 0o700, os.ModeSocket},
		{"socket 0644", os.ModeSocket | 0o644, os.ModeSocket | 0o644, os.ModeSocket},
		{"fifo 0600", os.ModeNamedPipe | 0o600, os.ModeNamedPipe | 0o600, os.ModeNamedPipe},
	}
	for _, kind := range kinds {
		for _, name := range names {
			t.Run(kind.label+"/"+strings.ReplaceAll(name, "/", "_"), func(t *testing.T) {
				f := setup(t, lower)
				upperBefore := treeEntries(t, f.upper)
				workBefore := treeEntries(t, f.work)

				if err := f.Mknod(name, kind.mode); err != nil {
					t.Fatalf("Mknod(%q, %v): %v", name, kind.mode, err)
				}
				info, err := os.Lstat(f.up(name))
				if err != nil {
					t.Fatalf("Lstat(%q): %v", name, err)
				}
				if info.Mode()&os.ModeType != kind.want {
					t.Fatalf("mode %v, want type %v", info.Mode(), kind.want)
				}
				if info.Mode().Perm() != kind.perm.Perm() {
					t.Fatalf("permissions %04o, want %04o", info.Mode().Perm(), kind.perm.Perm())
				}

				upperAfter := treeEntries(t, f.upper)
				extra := additions(upperBefore, upperAfter)
				created := false
				for _, p := range extra {
					if Clean(p) == Clean(name) {
						created = true
						continue
					}
					// Creating through the overlay may copy a parent
					// directory up from a lower layer, and overlay metadata
					// directories (".wh.*") are internal, not staging.
					if strings.HasPrefix(filepath.Base(p), ".wh.") {
						continue
					}
					if isAncestor(p, Clean(name)) {
						if info, err := os.Lstat(filepath.Join(f.upper, p)); err != nil || !info.IsDir() {
							t.Fatalf("parent %q is not a directory: %v, %v", p, info, err)
						}
						continue
					}
					t.Fatalf("upper gained %q, want only %q and its parents", p, Clean(name))
				}
				if !created {
					t.Fatalf("upper lacks %q; gained %v", Clean(name), extra)
				}
				for _, p := range upperAfter {
					if strings.Contains(filepath.Base(p), "ovnfs-node-") || strings.HasPrefix(filepath.Base(p), ".ovnfs-node-") {
						t.Fatalf("staging directory %q left in the upper", p)
					}
				}
				// The work directory may gain identity metadata for the new
				// node, but no staging name may remain: stagingName is a
				// bare base-36 counter that the call removes before returning.
				for _, p := range additions(workBefore, treeEntries(t, f.work)) {
					base := filepath.Base(p)
					if strings.HasPrefix(base, "ovnfs-node-") || strings.HasPrefix(base, ".ovnfs-node-") {
						t.Fatalf("staging entry %q left in the work directory", p)
					}
				}
			})
		}
	}
}

// TestSocketStagingKeepsExistingName: Mknod never replaces an existing entry,
// even when a staging directory with the same prefix is present.
func TestSocketStagingKeepsExistingName(t *testing.T) {
	f := setup(t, map[string]string{"s": "keep"})
	// Old-style staging residue beside the name must not be touched or hide
	// the EEXIST.
	residue := filepath.Join(f.upper, ".ovnfs-node-old")
	if err := os.Mkdir(residue, 0o700); err != nil {
		t.Fatal(err)
	}
	err := f.Mknod("s", os.ModeSocket|0o700)
	if !errors.Is(err, syscall.EEXIST) {
		t.Fatalf("Mknod over an existing name = %v, want EEXIST", err)
	}
	if data := read(t, f, "s"); data != "keep" {
		t.Fatalf("existing entry changed: %q", data)
	}
	if info, err := os.Lstat(residue); err != nil || !info.IsDir() {
		t.Fatalf("pre-existing staging residue removed: %v, %v", info, err)
	}
	if info, err := f.Lstat("s"); err != nil || !info.Mode().IsRegular() {
		t.Fatalf("existing entry is now %v, %v", info, err)
	}
}

// treeEntries lists every path below root, relative to it.
func treeEntries(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(root, func(p string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		if rel != "." {
			out = append(out, rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// additions returns the entries of after that before does not hold.
func additions(before, after []string) []string {
	seen := make(map[string]struct{}, len(before))
	for _, p := range before {
		seen[p] = struct{}{}
	}
	var out []string
	for _, p := range after {
		if _, ok := seen[p]; !ok {
			out = append(out, p)
		}
	}
	return out
}

// isAncestor reports whether dir is a proper ancestor directory of p.
func isAncestor(dir, p string) bool {
	for q := filepath.Dir(p); q != "." && q != string(filepath.Separator); q = filepath.Dir(q) {
		if q == dir {
			return true
		}
	}
	return false
}
