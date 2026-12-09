package overlay

// Deterministic property for ca1663e ("changed symlink metadata without
// following the link"): Chtimes on a symlink must set the link's own times
// and leave its target's metadata and bytes untouched. A host call that
// followed the link either edited the target or re-entered the daemon.

import (
	"math/rand"
	"os"
	"testing"
	"time"
)

// TestSymlinkTimesDoNotFollowProperty sets random times on an upper symlink
// and checks the target's modification time is exactly what it was.
func TestSymlinkTimesDoNotFollowProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(0xca1663e))
	for round := range 20 {
		f, err := New(t.TempDir(), nil, nil, nil)
		must(t, err)
		write(t, f, "target", "payload", os.O_CREATE|os.O_WRONLY)
		if err := f.Symlink("target", "link"); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		before, err := os.Stat(f.up("target"))
		must(t, err)
		stamp := time.Unix(1_600_000_000+int64(rng.Intn(1_000_000)), 0).UTC()
		must(t, f.Chtimes("link", stamp, stamp))
		after, err := os.Stat(f.up("target"))
		must(t, err)
		if !after.ModTime().Equal(before.ModTime()) {
			t.Fatalf("round %d: target mtime moved from %v to %v", round, before.ModTime(), after.ModTime())
		}
		link, err := os.Lstat(f.up("link"))
		must(t, err)
		if !link.ModTime().Equal(stamp) {
			t.Fatalf("round %d: link mtime = %v, want %v", round, link.ModTime(), stamp)
		}
		if got := read(t, f, "target"); got != "payload" {
			t.Fatalf("round %d: target content = %q", round, got)
		}
		// A zero time leaves the link's own time unchanged, as os.Chtimes.
		must(t, f.Chtimes("link", time.Time{}, time.Time{}))
		unchanged, err := os.Lstat(f.up("link"))
		must(t, err)
		if !unchanged.ModTime().Equal(stamp) {
			t.Fatalf("round %d: zero Chtimes moved the link to %v, want %v", round, unchanged.ModTime(), stamp)
		}
	}
}
