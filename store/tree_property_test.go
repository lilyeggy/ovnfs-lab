package store

import (
	"math/rand"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// TestTreeBuildProperty checks randomized flat-file maps survive a Build then
// Flatten round trip with the same identity, the same paths, modes and ids,
// and the same result when rebuilt. This covers the directory reconstruction
// and empty-directory rules that snapshot storage depends on.
func TestTreeBuildProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(0x7472656542696c))
	s := openStore(t)
	modes := []uint32{ModeFile, ModeExec, ModeSymlink, ModeDir}
	components := []string{"a", "b", "src", "bin", "ü", "日本", ".hidden", "z"}
	for round := range 80 {
		files := make(map[string]File)
		for range 1 + rng.Intn(20) {
			depth := 1 + rng.Intn(4)
			parts := make([]string, depth)
			for i := range parts {
				parts[i] = components[rng.Intn(len(components))]
			}
			p := strings.Join(parts, "/")
			mode := modes[rng.Intn(len(modes))]
			id := EmptyTree
			if mode != ModeDir {
				var err error
				id, err = s.PutBytes([]byte(p + "/" + string(rune('0'+rng.Intn(10)))))
				if err != nil {
					t.Fatal(err)
				}
			}
			// A file cannot also be a parent directory; skip such conflicts.
			conflict := false
			for q := range files {
				if strings.HasPrefix(q, p+"/") || strings.HasPrefix(p, q+"/") {
					conflict = true
					break
				}
			}
			if !conflict {
				files[p] = File{Mode: mode, ID: id}
			}
		}
		root, err := s.Build(files)
		if err != nil {
			t.Fatalf("round %d Build: %v", round, err)
		}
		got, err := s.Flatten(root)
		if err != nil {
			t.Fatalf("round %d Flatten: %v", round, err)
		}
		if !reflect.DeepEqual(got, files) {
			t.Fatalf("round %d: Flatten(Build(files)) = %v, want %v", round, got, files)
		}
		again, err := s.Build(got)
		if err != nil || again != root {
			t.Fatalf("round %d: rebuild = %s %v, want %s", round, again, err, root)
		}
	}
}

// TestManifestProperty checks the encoded chunk manifest's round trip and its
// corruption checks: a changed length or total must be rejected rather than
// returning a different set of chunk references. Large copy-only files use
// these manifests for deduplicated storage.
func TestManifestProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(0x6d616e69666573))
	for round := range 100 {
		n := 1 + rng.Intn(manifestFanout)
		refs := make([]chunkRef, n)
		var total int64
		for i := range refs {
			for j := range refs[i].id {
				refs[i].id[j] = byte(rng.Intn(256))
			}
			refs[i].size = 1 + rng.Int63n(1<<30)
			total += refs[i].size
		}
		data := manifestData(refs)
		got, gotTotal, err := parseManifest(data)
		if err != nil || gotTotal != total || !reflect.DeepEqual(got, refs) {
			t.Fatalf("round %d: parse total=%d err=%v, want total=%d, refs %v vs %v", round, gotTotal, err, total, got, refs)
		}
		// Every single-byte change in the header or a record must fail.
		positions := []int{0, 4, manifestHeader - 1, manifestHeader + 20, len(data) - 1}
		sort.Ints(positions)
		for _, pos := range positions {
			bad := append([]byte(nil), data...)
			bad[pos] ^= 0xff
			if _, _, err := parseManifest(bad); err == nil {
				t.Fatalf("round %d: accepted manifest with byte %d changed", round, pos)
			}
		}
	}
}
