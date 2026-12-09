// Regression: upstream fix 45c9b6b ("fix(git): discovered maintenance loose
// packs").
//
// Law: pack discovery is a property of the file suffix, not the file name. For
// every prefix enumerated below, a valid pack stored as <prefix><hash>.idx /
// <prefix><hash>.pack is loaded, so every object reads back with its kind and
// bytes — both when the DB opens after the pack exists and when an already-open
// DB rescans after the pack appears. Enumerated for both SHA-1 and SHA-256.
package object

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// renamePack writes a staged pack under a new name in packDir. Both files move
// together: a pack is only discoverable through an .idx with its .pack beside it.
func renamePack(t *testing.T, packDir, name string, pack, idx []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(packDir, name+".pack"), pack, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(packDir, name+".idx"), idx, 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestPackDiscoveryAnyFilename checks every prefix, not just "pack-", is scanned.
func TestPackDiscoveryAnyFilename(t *testing.T) {
	for _, format := range []string{"sha1", "sha256"} {
		t.Run(format, func(t *testing.T) {
			src := newRepo(t, "--object-format="+format)
			src.fastImportLoose(history(src.format, 6, "discovery"))
			want := src.allObjects()
			if len(want) == 0 {
				t.Fatal("source has no objects")
			}

			// Build one real pack outside the destination repositories, then
			// store renamed copies of it. This isolates filename discovery
			// from pack construction.
			stage := t.TempDir()
			src.git(nil, "pack-objects", "--all", "-q", filepath.Join(stage, "pack"))
			var packName, idxName string
			ents, err := os.ReadDir(stage)
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range ents {
				switch {
				case strings.HasSuffix(e.Name(), ".pack"):
					packName = e.Name()
				case strings.HasSuffix(e.Name(), ".idx"):
					idxName = e.Name()
				}
			}
			if packName == "" || idxName == "" {
				t.Fatalf("pack-objects wrote %v, want a .pack and .idx", ents)
			}
			pack, err := os.ReadFile(filepath.Join(stage, packName))
			if err != nil {
				t.Fatal(err)
			}
			idx, err := os.ReadFile(filepath.Join(stage, idxName))
			if err != nil {
				t.Fatal(err)
			}
			hash := strings.TrimSuffix(strings.TrimPrefix(packName, "pack-"), ".pack")
			if hash == packName {
				t.Fatalf("unexpected pack name %q", packName)
			}

			cases := []struct{ label, name string }{
				{"canonical", "pack-" + hash},
				{"loose", "loose" + "-" + hash},
				{"single-letter", "x-" + hash},
				{"no-separator", "x" + hash},
				{"no-prefix", hash},
				{"hidden", ".hidden-" + hash},
				{"uppercase", "PACK-" + hash},
				{"dotted", "maintenance.pack-" + hash},
				{"unicode", "préfixe-" + hash},
			}
			for _, c := range cases {
				t.Run(c.label, func(t *testing.T) {
					// The pack exists before the DB is opened.
					dst := newRepo(t, "--bare", "--object-format="+format)
					renamePack(t, filepath.Join(dst.objects(), "pack"), c.name, pack, idx)
					checkAllObjects(t, dst.open(), want)

					// An open DB discovers a maintenance pack on rescan.
					dst2 := newRepo(t, "--bare", "--object-format="+format)
					db := dst2.open()
					if got := len(*db.dirs[0].packs.Load()); got != 0 {
						t.Fatalf("fresh DB loaded %d packs", got)
					}
					renamePack(t, filepath.Join(dst2.objects(), "pack"), c.name, pack, idx)
					if err := db.Rescan(); err != nil {
						t.Fatalf("Rescan: %v", err)
					}
					if got := len(*db.dirs[0].packs.Load()); got != 1 {
						t.Fatalf("rescan loaded %d packs named %s, want 1", got, c.name)
					}
					checkAllObjects(t, db, want)
				})
			}
		})
	}
}
