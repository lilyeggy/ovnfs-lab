//go:build darwin || linux

package main

// Regression: upstream fix 73c9ed3 ("refreshed the local client after
// daemon-side changes"). After a pull rewrites files behind the NFSv3 client,
// the daemon chmods each changed path and every directory down to it through
// its own mount, using the mode its export view reports, so SETATTR replies
// make the client drop stale data and names.
//
// Law, over generated trees and path lists: the daemon asks its view exactly
// once for every component-boundary prefix of each tree/path under the
// checkout, parents before children; it chmods only entries that exist and are
// regular files or directories, with the mode from that view; symlinks and
// vanished paths are never chmodded, nothing outside the checkout is touched,
// and the symlink's target keeps its mode.

import (
	"math/rand"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// refreshModel is an independent restatement of the prefix walk: for each
// name, every proper component prefix then the name itself, deduplicated.
func refreshModel(checkout string, trees, paths []string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(name string) {
		if !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	for _, list := range [][]string{trees, paths} {
		for _, p := range list {
			parts := strings.Split(path.Join(checkout, p), "/")
			for i := 1; i < len(parts); i++ {
				add(strings.Join(parts[:i], "/"))
			}
			add(strings.Join(parts, "/"))
		}
	}
	return out
}

func TestRefreshPathsProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(0x73c9ed3))
	names := []string{"a", "b", "c", "d"}
	for round := 0; round < 30; round++ {
		mount := t.TempDir()
		const co = "co"
		// A random tree inside the checkout and one decoy branch outside it.
		dirs := []string{co}
		files := []string{}
		for i := 0; i < 1+rng.Intn(4); i++ {
			parent := dirs[rng.Intn(len(dirs))]
			d := path.Join(parent, names[rng.Intn(len(names))]+string(rune('0'+rng.Intn(3))))
			dirs = append(dirs, d)
			if err := os.MkdirAll(filepath.Join(mount, filepath.FromSlash(d)), 0o755); err != nil {
				t.Fatal(err)
			}
			for j := 0; j < rng.Intn(3); j++ {
				f := path.Join(d, "f"+string(rune('0'+rng.Intn(3))))
				if err := os.WriteFile(filepath.Join(mount, filepath.FromSlash(f)), nil, 0o600); err != nil {
					t.Fatal(err)
				}
				files = append(files, f)
			}
		}
		// At least one file in the checkout's root, so the path list is never empty.
		first := path.Join(co, "root-file")
		if err := os.WriteFile(filepath.Join(mount, filepath.FromSlash(first)), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		files = append(files, first)
		if err := os.MkdirAll(filepath.Join(mount, "other"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(mount, "other", "keep"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		// One symlink whose target must never be chmodded through it.
		target := path.Join(dirs[rng.Intn(len(dirs))], "target")
		if err := os.WriteFile(filepath.Join(mount, filepath.FromSlash(target)), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		link := path.Join(co, "link")
		if err := os.Symlink(filepath.Base(target), filepath.Join(mount, filepath.FromSlash(link))); err != nil {
			t.Fatal(err)
		}

		// Path lists mix existing files, vanished names, the symlink and
		// duplicates; the trees list names directories.
		var paths []string
		for _, f := range files {
			paths = append(paths, strings.TrimPrefix(f, co+"/"))
		}
		paths = append(paths, "link", "gone", "gone/deeper", files[0])
		if len(files) >= 2 {
			paths = append(paths, files[0])
		}
		rng.Shuffle(len(paths), func(i, j int) { paths[i], paths[j] = paths[j], paths[i] })
		trees := []string{}
		for _, d := range dirs {
			if d != co {
				trees = append(trees, strings.TrimPrefix(d, co+"/"))
			}
		}

		// The daemon's view: every regular file is 0640 there, directories
		// keep their host perm. The mount itself still shows 0600 files.
		const daemonFile = os.FileMode(0o640)
		var asked []string
		modeAt := map[string]os.FileMode{}
		lstat := func(name string) (os.FileInfo, error) {
			asked = append(asked, name)
			info, err := os.Lstat(filepath.Join(mount, filepath.FromSlash(name)))
			if err != nil || !info.Mode().IsRegular() {
				return info, err
			}
			return modeInfo{info, daemonFile}, nil
		}
		refreshPaths(mount, co, paths, trees, lstat)

		if want := refreshModel(co, trees, paths); !slices.Equal(asked, want) {
			t.Fatalf("round %d: asked %v, want %v", round, asked, want)
		}
		for _, name := range asked {
			info, err := os.Lstat(filepath.Join(mount, filepath.FromSlash(name)))
			if err != nil {
				continue
			}
			want := info.Mode()
			if info.Mode().IsRegular() {
				want = daemonFile
			}
			modeAt[name] = want
		}
		for name, want := range modeAt {
			info, err := os.Lstat(filepath.Join(mount, filepath.FromSlash(name)))
			if err != nil || info.Mode().Perm() != want.Perm() {
				t.Fatalf("round %d: %s mode = %v, %v; want %v", round, name, info.Mode(), err, want)
			}
		}
		// A symlink is not followed and its target keeps the host mode.
		ti, err := os.Lstat(filepath.Join(mount, filepath.FromSlash(target)))
		if err != nil || ti.Mode().Perm() != 0o600 {
			t.Fatalf("round %d: symlink target mode = %v, %v; want 0600", round, ti.Mode(), err)
		}
		if info, err := os.Lstat(filepath.Join(mount, filepath.FromSlash(link))); err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("round %d: link changed: %v", round, err)
		}
		if info, err := os.Lstat(filepath.Join(mount, "other", "keep")); err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("round %d: outside path changed: %v", round, err)
		}
	}
}
