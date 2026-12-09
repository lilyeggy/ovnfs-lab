package checkout

// Regression: upstream fix fff4fac ("fix(overlay): kept raw AppleDouble
// sidecars when storing a layer", issue #60).
//
// Law: for every generated set of raw "._" sidecars, at the root and in
// directories that hold no other file, the bytes read back unchanged after
// their snapshot's layer is stored and after the registry restarts. macOS
// rmdir(2) deletes a directory holding only AppleDouble files, so pruning an
// emptied stored layer would silently drop a sidecar whose manifest entry
// remains: Lstat would succeed and reads would fail with ENOENT.
//
// The law is exercised over generated names, depths and sizes, not one fixture.

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

// TestAppleDoubleSidecarsSurviveStoreProperty writes random sidecars whose
// parent directories hold no ordinary file, stores the layer, and checks every
// sidecar before and after a restart.
func TestAppleDoubleSidecarsSurviveStoreProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(0xfff4fac))
	const alphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._- "
	dirs := []string{"", "d", "d/e", "only", "only/deep"}
	for round := 0; round < 6; round++ {
		f := newFixture(t)
		f.newCheckout(folder(t, map[string]string{"keep.txt": "base"}), "c")

		type sidecar struct {
			path string
			data string
		}
		var sidecars []sidecar
		seen := map[string]bool{}
		for len(sidecars) < 12 {
			var b strings.Builder
			b.WriteString("._")
			for n := 1 + rng.Intn(10); b.Len() < n+2; {
				b.WriteByte(alphabet[rng.Intn(len(alphabet))])
			}
			p := b.String()
			if dir := dirs[rng.Intn(len(dirs))]; dir != "" {
				p = dir + "/" + p
			}
			if seen[p] {
				continue
			}
			seen[p] = true
			data := strings.Repeat(string(rune('A'+rng.Intn(26))), rng.Intn(4097))
			if rng.Intn(5) == 0 {
				data = ""
			}
			f.put("c", p, data)
			sidecars = append(sidecars, sidecar{path: p, data: data})
		}
		// One ordinary file in the root keeps the root from being sidecar-only;
		// the "only" subtree deliberately holds nothing else.
		f.put("c", "ordinary.txt", "ordinary")

		f.snapLayer("c")
		check := func(when string) {
			t.Helper()
			for _, s := range sidecars {
				if got := f.read("c", s.path); got != s.data {
					t.Fatalf("round %d, %s: %s reads %d bytes, want %d", round, when, s.path, len(got), len(s.data))
				}
			}
			if got := f.read("c", "ordinary.txt"); got != "ordinary" {
				t.Fatalf("round %d, %s: ordinary file reads %q", round, when, got)
			}
		}
		check("after store")

		if err := f.reg.Close(); err != nil {
			t.Fatal(err)
		}
		f.open()
		check(fmt.Sprintf("after restart %d", round))
	}
}
