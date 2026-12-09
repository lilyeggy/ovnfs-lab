package checkout

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"testing"

	"github.com/stencil-hq/ovnfs/api"
	"github.com/stencil-hq/ovnfs/internal/hostfile"
)

// applyPropWord returns a short deterministic name fragment.
func applyPropWord(rng *rand.Rand, n int) string {
	const letters = "abcdefghijklmnopqrstuvwxyz"
	b := make([]byte, n)
	for i := range b {
		b[i] = letters[rng.Intn(len(letters))]
	}
	return string(b)
}

// TestApplyReplacesRandomHeldAndReadOnlyFiles checks apply's replacement
// contract over random folder files: a file another process holds open, or one
// made read-only, is still replaced by the checkout's version. The fixed code
// reaches hostfile.Rename, whose POSIX semantics are exactly this contract.
func TestApplyReplacesRandomHeldAndReadOnlyFiles(t *testing.T) {
	isolateGit(t)
	f := newFixture(t)
	rng := rand.New(rand.NewSource(0xaf5f1c7))
	const cases = 24
	for c := range cases {
		name := fmt.Sprintf("replace%d", c)
		n := 2 + rng.Intn(4)
		base := make(map[string]string, n)
		updated := make(map[string]string, n)
		var paths []string
		for i := range n {
			p := fmt.Sprintf("d%d/f%d-%s.txt", rng.Intn(3), i, applyPropWord(rng, 4))
			base[p] = "base-" + applyPropWord(rng, 8)
			updated[p] = "updated-" + applyPropWord(rng, 8)
			paths = append(paths, p)
		}
		dir := folder(t, base)
		f.newCheckout(dir, name)
		for _, p := range paths {
			f.put(name, p, updated[p])
		}
		// Every case holds a file open and makes another read-only; the rest is randomized.
		var held []*os.File
		for i, p := range paths {
			full := filepath.Join(dir, filepath.FromSlash(p))
			if i == 0 || rng.Intn(2) == 0 {
				h, err := hostfile.Open(full)
				if err != nil {
					t.Fatal(err)
				}
				held = append(held, h)
			}
			if i == 1 || rng.Intn(3) == 0 {
				if err := os.Chmod(full, os.FileMode(0o400+rng.Intn(3)*0o100)); err != nil {
					t.Fatal(err)
				}
			}
		}
		reply, err := f.reg.Apply(context.Background(), api.ApplyArgs{Checkout: name})
		for _, h := range held {
			h.Close()
		}
		if err != nil {
			t.Fatalf("case %d: apply over held and read-only files = %v", c, err)
		}
		if reply.Refused || len(reply.Conflicts) != 0 {
			t.Fatalf("case %d: apply reply = %+v, want no refusal and no conflicts", c, reply)
		}
		for _, p := range paths {
			data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(p)))
			if err != nil || string(data) != updated[p] {
				t.Fatalf("case %d: folder %s = %q, %v; want %q", c, p, data, err, updated[p])
			}
		}
	}
}
