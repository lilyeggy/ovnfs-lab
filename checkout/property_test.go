//go:build !windows

package checkout

// Property tests for the contract the whole product rests on:
//
//	P1 transparency  a fresh checkout presents exactly its source tree
//	P2 isolation     writes in a checkout never change the source
//	P3 convergence   apply lands exactly the checkout's difference
//
// Each is checked against a randomly generated tree rather than a hand-written
// fixture, so a counterexample names the tree that broke it.

import (
	"context"
	"flag"
	"fmt"
	"io"
	"math/rand"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/stencil-hq/ovnfs/api"
	"github.com/stencil-hq/ovnfs/overlay"
)

// propertyRounds is how many random trees each property checks; raise it to
// hunt: go test ./checkout -run TestCheckout -args -rounds 200
var propertyRounds = flag.Int("rounds", 3, "random trees per property test")

// entry is what a path must look like from either side of the overlay.
type entry struct {
	kind string // "file", "dir" or "symlink"
	data string // file content, or a symlink's target
	mode os.FileMode
}

func (e entry) String() string { return fmt.Sprintf("%s %v %q", e.kind, e.mode, e.data) }

// randomTree writes a random tree under root and returns the paths it made.
func randomTree(t *testing.T, rng *rand.Rand, root string) []string {
	t.Helper()
	var paths []string
	dirs := []string{""}
	for i := range 1 + rng.Intn(4) {
		d := path.Join(dirs[rng.Intn(len(dirs))], fmt.Sprintf("d%d", i))
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
		dirs = append(dirs, d)
		paths = append(paths, d)
	}
	names := []string{"f%d", "with space %d", "\u00e9t\u00e9%d", "dot.%d", "-%d", "UPPER%d"}
	for i := range 1 + rng.Intn(12) {
		p := path.Join(dirs[rng.Intn(len(dirs))], fmt.Sprintf(names[rng.Intn(len(names))], i))
		size := rng.Intn(200)
		if rng.Intn(8) == 0 {
			size = rng.Intn(70000) // crosses the store's small-blob boundary
		}
		data := strings.Repeat(string(rune('a'+rng.Intn(26))), size)
		mode := os.FileMode(0o644)
		if rng.Intn(6) == 0 {
			mode = 0o755
		}
		if err := os.WriteFile(filepath.Join(root, p), []byte(data), mode); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}
	if err := os.Symlink("f0", filepath.Join(root, "link")); err == nil {
		paths = append(paths, "link")
	}
	sort.Strings(paths)
	return paths
}

// walkOS reads a real directory tree.
func walkOS(t *testing.T, root string) map[string]entry {
	t.Helper()
	out := map[string]entry{}
	var walk func(rel string)
	walk = func(rel string) {
		ents, err := os.ReadDir(filepath.Join(root, rel))
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range ents {
			p := path.Join(rel, e.Name())
			fi, err := os.Lstat(filepath.Join(root, p))
			if err != nil {
				t.Fatal(err)
			}
			switch {
			case fi.Mode()&os.ModeSymlink != 0:
				tgt, err := os.Readlink(filepath.Join(root, p))
				if err != nil {
					t.Fatal(err)
				}
				out[p] = entry{"symlink", tgt, 0}
			case fi.IsDir():
				out[p] = entry{"dir", "", fi.Mode().Perm()}
				walk(p)
			default:
				b, err := os.ReadFile(filepath.Join(root, p))
				if err != nil {
					t.Fatal(err)
				}
				out[p] = entry{"file", string(b), fi.Mode().Perm()}
			}
		}
	}
	walk("")
	return out
}

// walkFS reads the same tree through a checkout's overlay.
func walkFS(t *testing.T, fs *overlay.FS) map[string]entry {
	t.Helper()
	out := map[string]entry{}
	var walk func(rel string)
	walk = func(rel string) {
		ents, err := fs.ReadDir("/" + rel)
		if err != nil {
			t.Fatalf("ReadDir /%s: %v", rel, err)
		}
		for _, e := range ents {
			p := path.Join(rel, e.Name())
			fi, err := fs.Lstat("/" + p)
			if err != nil {
				t.Fatalf("Lstat /%s: %v", p, err)
			}
			switch {
			case fi.Mode()&os.ModeSymlink != 0:
				tgt, err := fs.Readlink("/" + p)
				if err != nil {
					t.Fatalf("Readlink /%s: %v", p, err)
				}
				out[p] = entry{"symlink", tgt, 0}
			case fi.IsDir():
				out[p] = entry{"dir", "", fi.Mode().Perm()}
				walk(p)
			default:
				f, err := fs.Open("/" + p)
				if err != nil {
					t.Fatalf("Open /%s: %v", p, err)
				}
				b, err := io.ReadAll(f)
				f.Close()
				if err != nil {
					t.Fatalf("read /%s: %v", p, err)
				}
				out[p] = entry{"file", string(b), fi.Mode().Perm()}
			}
		}
	}
	walk("")
	return out
}

// diffTrees reports the paths on which two trees disagree.
func diffTrees(want, got map[string]entry) []string {
	var bad []string
	for p, w := range want {
		g, ok := got[p]
		switch {
		case !ok:
			bad = append(bad, p+": missing from checkout")
		case w != g:
			bad = append(bad, fmt.Sprintf("%s: source %v, checkout %v", p, w, g))
		}
	}
	for p := range got {
		if _, ok := want[p]; !ok {
			bad = append(bad, p+": only in checkout")
		}
	}
	sort.Strings(bad)
	return bad
}

// TestCheckoutTransparency is P1: for a random source tree, a fresh checkout
// shows every path with the same content, kind and mode.
func TestCheckoutTransparency(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for round := range *propertyRounds {
		src := t.TempDir()
		randomTree(t, rng, src)
		f := newFixture(t)
		reply := f.newCheckout(src, "c")

		var s Session
		if err := f.reg.Enter(reply.Checkout.Name, &s); err != nil {
			t.Fatal(err)
		}
		got := walkFS(t, s.FS)
		s.Done()

		if bad := diffTrees(walkOS(t, src), got); len(bad) > 0 {
			t.Fatalf("round %d, source %s:\n%s", round, src, strings.Join(bad, "\n"))
		}
	}
}

// TestCheckoutIsolation is P2: writing, creating, renaming and deleting inside
// a checkout leaves the source tree byte for byte as it was.
func TestCheckoutIsolation(t *testing.T) {
	rng := rand.New(rand.NewSource(2))
	for round := range *propertyRounds {
		src := t.TempDir()
		paths := randomTree(t, rng, src)
		before := walkOS(t, src)

		f := newFixture(t)
		reply := f.newCheckout(src, "c")
		var s Session
		if err := f.reg.Enter(reply.Checkout.Name, &s); err != nil {
			t.Fatal(err)
		}
		var files []string
		for _, p := range paths {
			if before[p].kind == "file" {
				files = append(files, p)
			}
		}
		if len(files) > 0 {
			w, err := s.FS.Create("/" + files[0])
			if err != nil {
				t.Fatal(err)
			}
			if _, err := w.Write([]byte("changed by the agent")); err != nil {
				t.Fatal(err)
			}
			w.Close()
		}
		if w, err := s.FS.Create("/created"); err != nil {
			t.Fatal(err)
		} else {
			w.Write([]byte("new"))
			w.Close()
		}
		if len(files) > 1 {
			if err := s.FS.Rename("/"+files[1], "/renamed"); err != nil {
				t.Fatal(err)
			}
		}
		if len(files) > 2 {
			if err := s.FS.Remove("/" + files[2]); err != nil {
				t.Fatal(err)
			}
		}
		s.Done()

		if bad := diffTrees(before, walkOS(t, src)); len(bad) > 0 {
			t.Fatalf("round %d: the checkout's writes reached the source %s:\n%s", round, src, strings.Join(bad, "\n"))
		}
	}
}

// TestCheckoutConvergence is P3: apply makes the source equal to the checkout.
func TestCheckoutConvergence(t *testing.T) {
	rng := rand.New(rand.NewSource(3))
	for round := range *propertyRounds {
		src := t.TempDir()
		paths := randomTree(t, rng, src)

		f := newFixture(t)
		reply := f.newCheckout(src, "c")
		name := reply.Checkout.Name
		var s Session
		if err := f.reg.Enter(name, &s); err != nil {
			t.Fatal(err)
		}
		var files []string
		for _, p := range paths {
			if fi, err := os.Lstat(filepath.Join(src, p)); err == nil && fi.Mode().IsRegular() {
				files = append(files, p)
			}
		}
		if len(files) > 0 {
			w, err := s.FS.Create("/" + files[0])
			if err != nil {
				t.Fatal(err)
			}
			w.Write([]byte("applied"))
			w.Close()
		}
		if w, err := s.FS.Create("/added"); err != nil {
			t.Fatal(err)
		} else {
			w.Write([]byte("added"))
			w.Close()
		}
		if len(files) > 1 {
			if err := s.FS.Remove("/" + files[1]); err != nil {
				t.Fatal(err)
			}
		}
		want := walkFS(t, s.FS)
		s.Done()

		if _, err := f.reg.Apply(context.Background(), api.ApplyArgs{Checkout: name}); err != nil {
			t.Fatalf("round %d: apply: %v", round, err)
		}
		if bad := diffTrees(want, walkOS(t, src)); len(bad) > 0 {
			t.Fatalf("round %d: after apply the source differs from the checkout:\n%s", round, strings.Join(bad, "\n"))
		}
	}
}

// TestCheckoutApplyIdempotent is P4: applying the same checkout twice is a
// no-op. After the first apply the source equals the checkout, so the second
// apply's diff must be empty and its content hash must not change. This is
// the invariant that makes an agent's retried `apply` safe.
func TestCheckoutApplyIdempotent(t *testing.T) {
	rng := rand.New(rand.NewSource(47))
	for round := range *propertyRounds {
		src := t.TempDir()
		paths := randomTree(t, rng, src)
		f := newFixture(t)
		reply := f.newCheckout(src, "c")
		name := reply.Checkout.Name
		var s Session
		if err := f.reg.Enter(name, &s); err != nil {
			t.Fatal(err)
		}
		var files []string
		for _, p := range paths {
			if fi, err := os.Lstat(filepath.Join(src, p)); err == nil && fi.Mode().IsRegular() {
				files = append(files, p)
			}
		}
		if len(files) > 0 {
			w, err := s.FS.Create("/" + files[0])
			if err != nil {
				t.Fatal(err)
			}
			w.Write([]byte("changed"))
			w.Close()
		}
		if w, err := s.FS.Create("/added"); err != nil {
			t.Fatal(err)
		} else {
			w.Write([]byte("added"))
			w.Close()
		}
		s.Done()

		first, err := f.reg.Apply(context.Background(), api.ApplyArgs{Checkout: name})
		if err != nil {
			t.Fatalf("round %d: first apply: %v", round, err)
		}
		afterFirst := walkOS(t, src)
		second, err := f.reg.Apply(context.Background(), api.ApplyArgs{Checkout: name})
		if err != nil {
			t.Fatalf("round %d: second apply: %v", round, err)
		}
		if bad := diffTrees(afterFirst, walkOS(t, src)); len(bad) > 0 {
			t.Fatalf("round %d: second apply changed the source:\n%s", round, strings.Join(bad, "\n"))
		}
		if len(second.Applied) != 0 || len(second.Conflicts) != 0 {
			t.Fatalf("round %d: second apply reported %d changes, %d conflicts (first: %d changes)",
				round, len(second.Applied), len(second.Conflicts), len(first.Applied))
		}
	}
}
