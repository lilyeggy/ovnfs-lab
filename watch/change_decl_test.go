package watch

import (
	"fmt"
	"math/rand"
	"testing"
)

// TestChangeDeclaredForEveryPlatform refers to Change without a backend build
// tag, as watch_other.go does. Moving the declaration back into a backend file
// (hub.go) breaks this test's build for GOOS=darwin CGO_ENABLED=0, the vet
// failure 34d6e99 fixed (34d6e99).
func TestChangeDeclaredForEveryPlatform(t *testing.T) {
	rng := rand.New(rand.NewSource(0x4348414e4745))
	for i := 0; i < 64; i++ {
		path := fmt.Sprintf("tree/%d/%08x", i, rng.Uint32())
		tree := rng.Intn(2) == 0
		c := Change{Path: path, Tree: tree}
		if c.Path != path || c.Tree != tree {
			t.Fatalf("Change{%q, %v} reads back as {%q, %v}", path, tree, c.Path, c.Tree)
		}
	}
}
