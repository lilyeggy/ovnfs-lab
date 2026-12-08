package overlay

// Properties for the cold-index fixes (4dc76c3, c5885fb, 3b0db5c, 5dda067,
// 2550cce): reopening an overlay must not change what it presents. The upper
// index may be cold (not yet built) or warm (built by a first lookup); every
// metadata, readdir and read answer must be identical either way, and no
// operation may write to the frozen lower.

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
)

func buildOverlayTree(t *testing.T, root string, n int) []string {
	t.Helper()
	var names []string
	for d := 0; d < 4; d++ {
		dir := filepath.Join(root, fmt.Sprintf("d%d", d))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < n; i++ {
			name := filepath.Join(dir, fmt.Sprintf("f%03d", i))
			if err := os.WriteFile(name, []byte(fmt.Sprintf("content %d/%d", d, i)), 0o644); err != nil {
				t.Fatal(err)
			}
			names = append(names, filepath.Join(fmt.Sprintf("d%d", d), fmt.Sprintf("f%03d", i)))
		}
	}
	return names
}

func overlayView(t *testing.T, f *FS, names []string, rng *rand.Rand) []string {
	t.Helper()
	var out []string
	for _, name := range names {
		info, err := f.Stat(name)
		if err != nil {
			t.Fatalf("Stat(%q): %v", name, err)
		}
		r, err := f.Open(name)
		if err != nil {
			t.Fatalf("Open(%q): %v", name, err)
		}
		buf := make([]byte, 64)
		m, err := r.Read(buf)
		if err != nil {
			t.Fatalf("Read(%q): %v", name, err)
		}
		r.Close()
		dir := filepath.Dir(name)
		if dir == "." {
			dir = "/"
		}
		ents, err := f.ReadDir(dir)
		if err != nil {
			t.Fatalf("ReadDir(%q): %v", dir, err)
		}
		out = append(out, fmt.Sprintf("%s|%s|%d|%q|%d", name, info.Mode(), info.Size(), buf[:m], len(ents)))
		_ = rng
	}
	return out
}

func TestOverlayColdWarmIndexEquivalence(t *testing.T) {
	rng := rand.New(rand.NewSource(29))
	lower, upper := t.TempDir(), t.TempDir()
	names := buildOverlayTree(t, lower, 8)

	before := snapshot(t, lower)
	warm, err := New(filepath.Join(upper, "u"), nil, dirBottom{lower}, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Write through the overlay into the upper: the cold-index fixes are
	// specifically about answering upper-file reads without loading the index.
	for i := 0; i < 8; i++ {
		name := fmt.Sprintf("d%d/written%03d", i%4, i)
		f, err := warm.Create(name)
		if err != nil {
			t.Fatalf("Create(%q): %v", name, err)
		}
		if _, err := f.Write([]byte(fmt.Sprintf("written %d", i))); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
	}
	// First pass warms the index; a fresh FS over the same upper starts cold.
	gotWarm := overlayView(t, warm, names, rng)
	cold, err := New(filepath.Join(upper, "u"), nil, dirBottom{lower}, nil)
	if err != nil {
		t.Fatal(err)
	}
	gotCold := overlayView(t, cold, names, rng)
	if len(gotWarm) != len(gotCold) {
		t.Fatalf("different answer counts: warm %d cold %d", len(gotWarm), len(gotCold))
	}
	for i := range gotWarm {
		if gotWarm[i] != gotCold[i] {
			t.Fatalf("entry %d differs:\nwarm %s\ncold %s", i, gotWarm[i], gotCold[i])
		}
	}
	if after := snapshot(t, lower); !equalSnapshot(before, after) {
		t.Fatalf("frozen lower changed:\nbefore %v\nafter  %v", before, after)
	}
}

func equalSnapshot(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
