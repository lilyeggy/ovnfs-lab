package overlay

// Properties for three upstream overlay fixes that are easy to regress and
// hard to notice on a case-insensitive or listing-cached host:
//
//   - 9101375: a layer's recorded metadata is the entry's own lstat, not the
//     stale copy NTFS keeps in its parent's directory listing. A directory
//     whose listing says size 0 after files were added must still be indexed
//     with its real size, like every other index update stats it.
//   - 9983fc1: a stored layer's manifest gives every name of one host file the
//     same identity. On Windows a raw entry's file id is read through its path
//     on first use; if Store removes the file first, renames stop telling the
//     layer's hard links apart.
//   - 8d95345: rename errors the caller caused (a directory over a file, a
//     path through a file, a missing source) stay errors. Windows reports
//     ENOTDIR as ERROR_PATH_NOT_FOUND, which also satisfies fs.ErrNotExist, so
//     the retransmission logic must not turn them into success or EIO.
//
// The first two laws run on every OS; their Windows-specific failure modes
// need a Windows runner. The rename law is exercised here on macOS and Linux
// and on Windows CI.

import (
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"path"
	"path/filepath"
	"slices"
	"syscall"
	"testing"

	"github.com/stencil-hq/ovnfs/internal/ident"
)

// TestLayerIndexMetadataMatchesLstatProperty indexes random trees and checks
// that every entry remembers what Lstat says about that entry itself.
func TestLayerIndexMetadataMatchesLstatProperty(t *testing.T) {
	rng := rand.New(rand.NewPCG(0x9101, 0x375))
	for trial := range 12 {
		dir := t.TempDir()
		// A directory that grew after its parent's listing was created: the
		// listing may still say size 0.
		grown := filepath.Join(dir, "grown")
		must(t, os.Mkdir(grown, 0o755))
		for i := range 1 + rng.IntN(40) {
			data := make([]byte, rng.IntN(4096))
			must(t, os.WriteFile(filepath.Join(grown, fmt.Sprintf("f%d", i)), data, 0o644))
		}
		// Files, nested directories, and hard links at random depths.
		var files []string
		for i := range 2 + rng.IntN(8) {
			rel := path.Join([]string{"a", "a/b", "grown", ""}[rng.IntN(4)], fmt.Sprintf("n%d", i))
			host := filepath.Join(dir, filepath.FromSlash(rel))
			must(t, os.MkdirAll(filepath.Dir(host), 0o755))
			must(t, os.WriteFile(host, []byte(fmt.Sprint(trial, "-", i)), 0o600+os.FileMode(rng.IntN(0o200))))
			files = append(files, rel)
		}
		if len(files) > 1 {
			must(t, os.Link(filepath.Join(dir, filepath.FromSlash(files[0])), filepath.Join(dir, filepath.FromSlash(files[1]+".hl"))))
		}
		// Symlinks need a privilege Windows runners may not grant; the law is
		// about metadata, so test them where the host can create one.
		if err := os.Symlink("target", filepath.Join(dir, "link")); err == nil {
			files = append(files, "link")
		}

		l, err := IndexLayer(dir)
		must(t, err)
		seen := 0
		must(t, l.Walk(func(p string, e Entry) error {
			if e.Kind == KindWhiteout {
				return nil
			}
			host := filepath.Join(dir, filepath.FromSlash(p))
			info, err := os.Lstat(host)
			if err != nil {
				return err
			}
			if e.Info.Mode().Type() != info.Mode().Type() || e.Info.Size() != info.Size() || !e.Info.ModTime().Equal(info.ModTime()) {
				t.Fatalf("trial %d: %s indexed as type %v size %d mtime %s, but lstat says type %v size %d mtime %s",
					trial, p, e.Info.Mode().Type(), e.Info.Size(), e.Info.ModTime(),
					info.Mode().Type(), info.Size(), info.ModTime())
			}
			if a, ok := ident.Of(e.Info); ok {
				if b, ok := ident.Of(info); !ok || a != b {
					t.Fatalf("trial %d: %s indexed identity %v, lstat identity %v %v", trial, p, a, b, ok)
				}
			}
			seen++
			return nil
		}))
		if seen == 0 {
			t.Fatalf("trial %d: indexed no entries", trial)
		}
	}
}

// TestStoredLayerHardLinkIdentityProperty stores random hard-link groups and
// checks that the manifest records one identity per host file.
func TestStoredLayerHardLinkIdentityProperty(t *testing.T) {
	rng := rand.New(rand.NewPCG(0x9983, 0xfc1))
	for trial := range 10 {
		dir := t.TempDir()
		groups := make([][]string, 1+rng.IntN(3))
		for g := range groups {
			first := fmt.Sprintf("g%d/0", g)
			host := filepath.Join(dir, filepath.FromSlash(first))
			must(t, os.MkdirAll(filepath.Dir(host), 0o755))
			must(t, os.WriteFile(host, []byte(fmt.Sprint(trial, "-", g)), 0o644))
			groups[g] = append(groups[g], first)
			for n := 1; n <= rng.IntN(3); n++ {
				name := fmt.Sprintf("g%d/%d", g, n)
				must(t, os.Link(host, filepath.Join(dir, filepath.FromSlash(name))))
				groups[g] = append(groups[g], name)
			}
		}
		l, err := IndexLayer(dir)
		must(t, err)
		m, err := l.manifest(nil, "")
		must(t, err)
		ids := make(map[string]ident.ID, len(m.Entries))
		for _, e := range m.Entries {
			ids[e.Path] = ident.ID(e.ID)
		}
		byID := map[ident.ID][]string{}
		for _, group := range groups {
			var got ident.ID
			for _, p := range group {
				id := ids[p]
				if id == 0 {
					t.Fatalf("trial %d: %s has no recorded identity", trial, p)
				}
				if got == 0 {
					got = id
				} else if id != got {
					t.Fatalf("trial %d: hard links %v recorded as %v and %v", trial, group, got, id)
				}
			}
			byID[got] = append(byID[got], group...)
		}
		// Distinct host files must not share an identity.
		for id, names := range byID {
			if len(names) > 1 && len(sharedGroup(groups, names)) > 1 {
				t.Fatalf("trial %d: identity %v covers unrelated names %v", trial, id, names)
			}
		}
	}
}

// sharedGroup reports how many distinct groups contain any of names.
func sharedGroup(groups [][]string, names []string) [][]string {
	var out [][]string
	for _, g := range groups {
		if slices.ContainsFunc(g, func(p string) bool { return slices.Contains(names, p) }) {
			out = append(out, g)
		}
	}
	return out
}

// TestRenameCallerErrorProperty checks that caller-caused rename failures
// remain errors and leave the merged view untouched, however the host numbers
// them.
func TestRenameCallerErrorProperty(t *testing.T) {
	for trial := range 20 {
		f := setup(t, map[string]string{
			"file":      "x",
			"dir/a":     "a",
			"dir/b":     "b",
			"other/c":   "c",
			"empty/":    "",
			"deep/x/y":  "y",
			"file2":     "z",
			"another/d": "d",
		})
		before := names(t, f, "")
		for _, tc := range []struct{ name, from, to string }{
			{"directory over file", "dir", "file"},
			{"file over non-empty directory", "file", "dir"},
			{"file through a file", "file2", "file/child"},
			{"missing source", "nope", "file"},
			{"missing destination parent", "file", "nope/child"},
			{"directory below a file", "dir", "file/sub"},
		} {
			err := f.Rename(tc.from, tc.to)
			if err == nil {
				t.Fatalf("trial %d: rename %s (%q -> %q) succeeded", trial, tc.name, tc.from, tc.to)
			}
			if errors.Is(err, syscall.EIO) {
				t.Fatalf("trial %d: rename %s (%q -> %q) = EIO, a caller error: %v",
					trial, tc.name, tc.from, tc.to, err)
			}
			if !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR) &&
				!errors.Is(err, syscall.EEXIST) && !errors.Is(err, syscall.ENOTEMPTY) &&
				!errors.Is(err, syscall.EISDIR) && !errors.Is(err, syscall.EINVAL) {
				t.Fatalf("trial %d: rename %s = unexpected error %v", trial, tc.name, err)
			}
			if after := names(t, f, ""); !slices.Equal(before, after) {
				t.Fatalf("trial %d: failed rename %s changed the view:\nbefore %v\nafter  %v",
					trial, tc.name, before, after)
			}
		}
	}
}
