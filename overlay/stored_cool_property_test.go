// Regression properties for upstream fix 488d8b8 ("dropped idle stored-layer
// indexes").
//
// Laws: a stored layer restored from its metadata presents the same view after
// its idle index is dropped and decoded again, and two hard-link names still
// compare equal across decodes; Relayer swaps the restored copy into an
// overlay's stack without changing what it reads. The manifest decoder also
// follows encoding/json's semantics for key order, key case, repeated keys and
// the final version. The laws are exercised over randomized stored trees and
// randomized manifest documents, not one fixture.
package overlay

import (
	"bytes"
	"compress/flate"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"math/rand/v2"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/stencil-hq/ovnfs/internal/ident"
)

// storedCoolFixture indexes, stores and restores a random layer. It returns
// the source layer, the restored one, their blobs, one hard-link pair and a
// bottom.
func storedCoolFixture(t *testing.T, rng *rand.Rand, trial int) (*Layer, *Layer, memBlobs, [2]string, dirBottom) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "layer")
	must(t, os.MkdirAll(dir, 0o755))
	blobs, ids := memBlobs{}, map[string]string{}
	dirs := []string{"", "a", "a/sub", "b"}
	var names []string
	for i := range 2 + rng.IntN(7) {
		p := path.Join(dirs[rng.IntN(len(dirs))], fmt.Sprintf("f%d", i))
		data := fmt.Sprintf("content-%d-%d-%d", trial, i, rng.IntN(1<<20))
		host := filepath.Join(dir, filepath.FromSlash(p))
		must(t, os.MkdirAll(filepath.Dir(host), 0o755))
		must(t, os.WriteFile(host, []byte(data), 0o644))
		ids[p] = "blob-" + p
		blobs[ids[p]] = []byte(data)
		names = append(names, p)
	}
	link := names[rng.IntN(len(names))]
	hard := path.Join(path.Dir(link), fmt.Sprintf("hl%d", trial))
	must(t, os.Link(filepath.Join(dir, filepath.FromSlash(link)), filepath.Join(dir, filepath.FromSlash(hard))))
	ids[hard] = ids[link]
	sym := path.Join("a", fmt.Sprintf("link%d", trial))
	must(t, os.MkdirAll(filepath.Join(dir, "a"), 0o755))
	must(t, os.Symlink(path.Base(link), filepath.Join(dir, filepath.FromSlash(sym))))
	ids[sym] = "blob-" + sym
	blobs[ids[sym]] = []byte(path.Base(link))

	l, err := IndexLayer(dir)
	must(t, err)
	must(t, l.Store(ids, "tree", blobs))
	restored, err := RestoreLayer(l.Dir(), l.Metadata(), blobs)
	must(t, err)
	return l, restored, blobs, [2]string{link, hard}, dirBottom{tree(t, map[string]string{"gone": "bottom"})}
}

// storedEntryState renders every indexed entry and its stored blob.
func storedEntryState(t *testing.T, l *Layer) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := l.Walk(func(p string, e Entry) error {
		var id uint64
		if got, ok := ident.Of(e.Info); ok {
			id = uint64(got)
		}
		blob, _ := l.Blob(p)
		out[p] = fmt.Sprintf("%d|%t|%s|%s|%v|%d|%d|%x|%s",
			e.Kind, e.Opaque, e.Redirect, e.Origin, e.Info.Mode(), e.Info.Size(), e.Info.ModTime().UnixNano(), id, blob)
		return nil
	})
	must(t, err)
	return out
}

// TestStoredLayerCooledViewProperty checks view and hard-link identity
// equivalence after the idle index is dropped, and the Relayer stack swap.
func TestStoredLayerCooledViewProperty(t *testing.T) {
	rng := rand.New(rand.NewPCG(29, 71))
	for trial := range 10 {
		l, restored, _, links, bottom := storedCoolFixture(t, rng, trial)
		want := viewOf(t, func() *FS {
			f, err := New("", []*Layer{l}, bottom, nil)
			must(t, err)
			return f
		}())
		wantEntries := storedEntryState(t, l)

		check := func(stage string, layer *Layer) {
			t.Helper()
			f, err := New("", []*Layer{layer}, bottom, nil)
			must(t, err)
			assertSameView(t, viewOf(t, f), want)
			a, okA := layer.Get(links[0])
			b, okB := layer.Get(links[1])
			if !okA || !okB || !sameEntry(a.Info, b.Info) {
				t.Fatalf("trial %d %s: hard links lost their identity", trial, stage)
			}
			if got := storedEntryState(t, layer); !maps.Equal(got, wantEntries) {
				t.Fatalf("trial %d %s: indexed entries changed across decodes", trial, stage)
			}
		}
		check("restored", restored)

		for range 6 {
			restored.Cool(1)
			if restored.resident.Load() == nil {
				break
			}
		}
		if restored.resident.Load() != nil {
			t.Fatalf("trial %d: idle stored-layer index kept", trial)
		}
		check("cooled", restored)

		fresh, err := RestoreLayer(l.Dir(), l.Metadata(), restored.blobs)
		must(t, err)
		f, err := New("", []*Layer{restored}, bottom, nil)
		must(t, err)
		f.Relayer(restored, fresh)
		if stack := f.Stack(); len(stack) != 1 || stack[0] != fresh {
			t.Fatalf("trial %d: Relayer left stack %v, want the restored copy", trial, stack)
		}
		assertSameView(t, viewOf(t, f), want)
	}
}

// varyKeyCase returns key with some letters randomly upper-cased, the way the
// decoder must accept a manifest's field names.
func varyKeyCase(rng *rand.Rand, key string) string {
	b := []byte(key)
	for i, c := range b {
		if rng.IntN(2) == 0 {
			b[i] = byte(unicode.ToUpper(rune(c)))
		}
	}
	return string(b)
}

// compressManifestDocument flate-compresses a JSON manifest document.
func compressManifestDocument(t *testing.T, doc string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w, err := flate.NewWriter(&buf, flate.DefaultCompression)
	must(t, err)
	_, err = io.WriteString(w, doc)
	must(t, err)
	must(t, w.Close())
	return buf.Bytes()
}

// TestDecodeManifestKeySemanticsProperty builds a valid manifest document with
// its keys in random order and case and with repeated version and entries
// keys, and checks the decoded index follows encoding/json's final-key rules.
func TestDecodeManifestKeySemanticsProperty(t *testing.T) {
	rng := rand.New(rand.NewPCG(37, 13))
	l, _, blobs, _, _ := storedCoolFixture(t, rng, 0)
	base, err := RestoreLayer(l.Dir(), l.Metadata(), blobs)
	must(t, err)
	want := storedEntryState(t, base)

	var m manifest
	raw, err := io.ReadAll(flate.NewReader(bytes.NewReader(l.Metadata())))
	must(t, err)
	must(t, json.Unmarshal(raw, &m))
	entries, err := json.Marshal(m.Entries)
	must(t, err)
	decoy, err := json.Marshal(append([]manifestEntry{m.Entries[0]}, m.Entries...))
	must(t, err)
	if len(m.Entries) < 2 {
		t.Fatal("fixture: need at least a root and one entry")
	}

	for trial := range 24 {
		type field struct{ key, value string }
		fields := []field{
			{varyKeyCase(rng, "v"), "999"},
			{varyKeyCase(rng, "e"), string(decoy)},
			{varyKeyCase(rng, "e"), string(entries)},
			{varyKeyCase(rng, "r"), `"tree"`},
			{varyKeyCase(rng, "unknown"), `{"nested":[1,2,3]}`},
			{varyKeyCase(rng, "v"), fmt.Sprint(manifestVersion)},
		}
		rng.Shuffle(len(fields), func(i, j int) { fields[i], fields[j] = fields[j], fields[i] })
		parts := make([]string, len(fields))
		var lastVersion, lastEntries string
		for i, f := range fields {
			parts[i] = fmt.Sprintf("%q:%s", f.key, f.value)
			switch {
			case strings.EqualFold(f.key, "v"):
				lastVersion = f.value
			case strings.EqualFold(f.key, "e"):
				lastEntries = f.value
			}
		}
		doc := "{" + strings.Join(parts, ",") + "}"
		got, err := RestoreLayer(l.Dir(), compressManifestDocument(t, doc), blobs)
		validVersion := lastVersion == fmt.Sprint(manifestVersion)
		validEntries := lastEntries == string(entries)
		if !validVersion || !validEntries {
			if err == nil {
				t.Fatalf("trial %d: decode accepted final version %s entries %v", trial, lastVersion, validEntries)
			}
			continue
		}
		if err != nil {
			t.Fatalf("trial %d: decode rejected valid final keys: %v\ndoc %s", trial, err, doc)
		}
		if gotState := storedEntryState(t, got); !maps.Equal(gotState, want) {
			t.Fatalf("trial %d: decoded index differs for final key order\n doc %s", trial, doc)
		}
		if children := slices.Sorted(maps.Keys(got.Children(""))); !slices.Equal(children, slices.Sorted(maps.Keys(base.Children("")))) {
			t.Fatalf("trial %d: root children = %v", trial, children)
		}
	}
}
