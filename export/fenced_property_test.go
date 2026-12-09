//go:build !windows

// Regression: upstream fix 5b83cad ("fix(nfs): handled vanished fenced cache
// handles without ESTALE").
//
// Law: for a fenced cache-root regular file, across the identity × generation
// × fenced-state matrix below, VanishedInfo resolves a handle exactly when that
// handle is the file's own still-current one and the host changed or removed
// the file after the fence — never ESTALE, and never the host's newer metadata.
// TruncateVanished then materializes an empty upper file under the same
// identity for a writable vanished file (EACCES for a read-only one) and
// returns ESTALE for every stale, foreign, non-hosted or non-vanished handle.
package export_test

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/stencil-hq/ovnfs/internal/ident"
	"github.com/stencil-hq/ovnfs/nfs"
)

const fencedPath = "app/target/release/deps/out"

// fencedFixture is one captured checkout with a fenced cache root and the
// pre-fence identities and metadata of its files.
type fencedFixture struct {
	f    *stackFixture
	b    nfs.Backend
	vb   nfs.VanishedBackend
	out  uint64 // out's hosted identity
	gen  uint64 // out's handle generation at capture
	pre  os.FileInfo
	host string // the host path backing out
}

// newFencedFixture captures the folder and observes out while it is still live,
// which is when the fence remembers its pre-fence identity and metadata.
func newFencedFixture(t *testing.T, readOnly bool) *fencedFixture {
	t.Helper()
	f := newStack(t, map[string]string{
		"source.rs":                 "fn main() {}",
		"target/CACHEDIR.TAG":       "Signature: 8a477f597d28d172789f06886806bc55\n",
		"target/release/deps/out":   "old-out",
		"target/release/deps/other": "old-other",
	})
	oldTime := time.Now().Add(-time.Hour).Truncate(time.Second)
	host := filepath.Join(f.lower, filepath.FromSlash("target/release/deps/out"))
	for _, rel := range []string{"target/release/deps/out", "target/release/deps/other"} {
		p := filepath.Join(f.lower, filepath.FromSlash(rel))
		if err := os.Chtimes(p, oldTime, oldTime); err != nil {
			t.Fatal(err)
		}
	}
	if readOnly {
		if err := os.Chmod(host, 0o444); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(host, 0o644) })
	}
	f.create(t, "app")
	b := f.export.NFS()
	pre, err := b.Lstat(fencedPath)
	if err != nil {
		t.Fatalf("Lstat before the fence moved: %v", err)
	}
	fx := &fencedFixture{f: f, b: b, vb: b.(nfs.VanishedBackend), out: b.FileID(fencedPath), pre: pre, host: host}
	if fx.out == 0 {
		t.Fatal("fenced file has no identity")
	}
	fx.gen = b.Generation(fx.out)
	return fx
}

// TestFencedVanishedProperty enumerates fenced states against identity and
// generation variants and asserts the resolve/materialize law.
func TestFencedVanishedProperty(t *testing.T) {
	states := []struct {
		label    string
		readOnly bool
		// mutate changes the world after capture. apply runs after the fixture.
		mutate func(t *testing.T, fx *fencedFixture)
		// vanished is the expected VanishedInfo answer for the file's own
		// current handle; all other matrix cells must answer false.
		vanished bool
		// truncateErr is the expected TruncateVanished error for the file's
		// own current handle: nil materializes, otherwise the errno.
		truncateErr error
		// hostData is the host file's bytes after the state, if present.
		hostData string
		hostGone bool
	}{
		{
			label:       "live",
			mutate:      func(t *testing.T, fx *fencedFixture) {},
			truncateErr: syscall.ESTALE, hostData: "old-out",
		},
		{
			label: "host-changed",
			mutate: func(t *testing.T, fx *fencedFixture) {
				if err := os.WriteFile(fx.host, []byte("NEW-HOST-OUTPUT-LONGER"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
			vanished: true, hostData: "NEW-HOST-OUTPUT-LONGER",
		},
		{
			label: "host-removed",
			mutate: func(t *testing.T, fx *fencedFixture) {
				if err := os.Remove(fx.host); err != nil {
					t.Fatal(err)
				}
			},
			vanished: true, hostGone: true,
		},
		{
			label: "upper-shadowed",
			mutate: func(t *testing.T, fx *fencedFixture) {
				if err := os.Remove(fx.host); err != nil {
					t.Fatal(err)
				}
				fh, err := fx.b.Create(fencedPath)
				if err != nil {
					t.Fatalf("create upper shadow: %v", err)
				}
				if err := fh.Close(); err != nil {
					t.Fatal(err)
				}
			},
			truncateErr: syscall.ESTALE, hostGone: true,
		},
		{
			label: "removed-in-checkout",
			mutate: func(t *testing.T, fx *fencedFixture) {
				// Remove first, while the host file is still visible: the
				// whiteout makes the path unvanished when the host later
				// rewrites it.
				if err := fx.b.Remove(fencedPath); err != nil {
					t.Fatalf("remove in checkout: %v", err)
				}
				if err := os.WriteFile(fx.host, []byte("NEW-HOST-OUTPUT-LONGER"), 0o644); err != nil {
					t.Fatal(err)
				}
			},
			truncateErr: syscall.ESTALE, hostData: "NEW-HOST-OUTPUT-LONGER",
		},
		{
			label: "host-changed-read-only", readOnly: true,
			mutate: func(t *testing.T, fx *fencedFixture) {
				if err := os.Chmod(fx.host, 0o644); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(fx.host, []byte("NEW-HOST-OUTPUT-LONGER"), 0o644); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(fx.host, 0o444); err != nil {
					t.Fatal(err)
				}
			},
			vanished: true, truncateErr: syscall.EACCES, hostData: "NEW-HOST-OUTPUT-LONGER",
		},
	}
	for _, st := range states {
		t.Run(st.label, func(t *testing.T) {
			if os.Geteuid() == 0 && st.truncateErr == syscall.EACCES {
				t.Skip("running as root: a 0444 host file does not refuse truncation")
			}
			fx := newFencedFixture(t, st.readOnly)
			other := fx.b.FileID("app/target/release/deps/other")
			source := fx.b.FileID("app/source.rs")
			if other == 0 || source == 0 || other == fx.out || source == fx.out {
				t.Fatalf("fixture ids out=%#x other=%#x source=%#x", fx.out, other, source)
			}
			st.mutate(t, fx)
			// Force the fence to observe the host change, as a LOOKUP would.
			if _, err := fx.b.Lstat(fencedPath); err != nil && !os.IsNotExist(err) {
				t.Fatalf("Lstat after mutation: %v", err)
			}

			// Generation variants: current, a retired handle, another
			// checkout life, and zero.
			gens := []struct {
				label string
				gen   uint64
			}{
				{"current", fx.gen},
				{"stale-handle-gen", fx.gen ^ 1},
				{"stale-checkout-life", fx.gen ^ (1 << 32)},
				{"zero", 0},
			}
			ids := []struct {
				label   string
				id, gen uint64
				own     bool // the fenced file's own identity
			}{
				{"self", fx.out, fx.gen, true},
				{"other", other, fx.b.Generation(other), false},
				{"non-hosted", source, fx.b.Generation(source), false},
				{"zero", 0, 0, false},
			}
			for _, ic := range ids {
				for _, gc := range gens {
					if ic.label != "self" && gc.label != "current" {
						continue // the other ids carry their own current generation
					}
					if gc.gen == 0 && fx.gen == 0 {
						continue // zero generation is not a distinct cell
					}
					want := st.vanished && ic.own && gc.gen == fx.gen
					p, info, ok := fx.vb.VanishedInfo(ic.id, gc.gen)
					if ok != want {
						t.Errorf("%s id=%s gen=%s: VanishedInfo = %q, %v, %v; want ok=%v",
							st.label, ic.label, gc.label, p, info, ok, want)
						continue
					}
					if !ok {
						continue
					}
					// Vanished answers with pre-fence metadata, never the
					// host's newer size or mtime.
					if p != fencedPath {
						t.Errorf("%s: vanished path = %q, want %q", st.label, p, fencedPath)
					}
					if info.Size() != fx.pre.Size() || !info.ModTime().Equal(fx.pre.ModTime()) {
						t.Errorf("%s: vanished metadata = size %d mtime %v, want pre-fence %d %v",
							st.label, info.Size(), info.ModTime(), fx.pre.Size(), fx.pre.ModTime())
					}
				}
			}

			// TruncateVanished refuses every non-own or stale handle with
			// ESTALE, before any successful call changes the state.
			for _, ic := range ids {
				for _, gc := range gens {
					if ic.label == "self" && gc.gen == fx.gen {
						continue // the own current handle, tested below
					}
					if ic.label != "self" && gc.label != "current" {
						continue
					}
					if _, _, err := fx.vb.TruncateVanished(ic.id, gc.gen); !errors.Is(err, syscall.ESTALE) {
						t.Errorf("%s id=%s gen=%s: TruncateVanished = %v, want ESTALE",
							st.label, ic.label, gc.label, err)
					}
				}
			}

			// The own current handle: materialize exactly when vanished.
			mp, minfo, err := fx.vb.TruncateVanished(fx.out, fx.gen)
			switch {
			case st.truncateErr == nil && err != nil:
				t.Fatalf("%s: TruncateVanished own handle = %v, want materialization", st.label, err)
			case st.truncateErr != nil && !errors.Is(err, st.truncateErr):
				t.Fatalf("%s: TruncateVanished own handle = %v, want %v", st.label, err, st.truncateErr)
			}
			if err != nil {
				return
			}
			if mp != fencedPath || minfo.Size() != 0 {
				t.Fatalf("%s: materialized %q size %d, want %q size 0", st.label, mp, minfo.Size(), fencedPath)
			}
			got, known := ident.Of(minfo)
			wantID := ident.ID(fx.out & ((1 << ident.Bits) - 1))
			if !known || got != wantID {
				t.Fatalf("%s: materialized identity %v (known %v), want %v", st.label, got, known, wantID)
			}
			// The handle now names the live upper file, no longer vanished.
			if _, ok := fx.b.Path(fx.out, fx.gen); !ok {
				t.Errorf("%s: materialized handle does not resolve", st.label)
			}
			if _, _, ok := fx.vb.VanishedInfo(fx.out, fx.gen); ok {
				t.Errorf("%s: materialized file still reported vanished", st.label)
			}
			if st.hostGone {
				if _, err := os.Lstat(fx.host); !os.IsNotExist(err) {
					t.Errorf("%s: host file did not stay removed: %v", st.label, err)
				}
			} else if data, err := os.ReadFile(fx.host); err != nil || string(data) != st.hostData {
				t.Errorf("%s: host file = %q, %v; want %q", st.label, data, err, st.hostData)
			}
		})
	}
}
