package checkout

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stencil-hq/ovnfs/api"
)

// TestApplyRefusesRandomSourceThatIsNotADirectory checks that apply fails with
// code "invalid" whenever the checkout's source folder has been replaced by a
// regular file, instead of reporting every path as a deletion conflict, and
// that a source that is still a directory applies normally.
func TestApplyRefusesRandomSourceThatIsNotADirectory(t *testing.T) {
	isolateGit(t)
	f := newFixture(t)
	rng := rand.New(rand.NewSource(0x87f796b))
	const cases = 20
	for c := range cases {
		name := fmt.Sprintf("source%d", c)
		n := 1 + rng.Intn(4)
		base := make(map[string]string, n)
		var paths []string
		for i := range n {
			p := fmt.Sprintf("f%d-%s.txt", i, applyPropWord(rng, 3))
			base[p] = "base-" + applyPropWord(rng, 6)
			paths = append(paths, p)
		}
		dir := folder(t, base)
		f.newCheckout(dir, name)
		for _, p := range paths {
			f.put(name, p, "checkout-"+p)
		}
		if c%2 == 1 {
			// Control: an unchanged directory source still applies every edit.
			reply, err := f.reg.Apply(context.Background(), api.ApplyArgs{Checkout: name})
			if err != nil || reply.Refused || len(reply.Conflicts) != 0 || len(reply.Applied) != n {
				t.Fatalf("case %d: apply over a directory source = %+v, %v", c, reply, err)
			}
			for _, p := range paths {
				if data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(p))); err != nil || string(data) != "checkout-"+p {
					t.Fatalf("case %d: folder %s = %q, %v", c, p, data, err)
				}
			}
			continue
		}
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
		payload := []byte("not a directory: " + applyPropWord(rng, 12))
		if c%4 == 0 {
			payload = nil // an empty file is not a directory either
		}
		if err := os.WriteFile(dir, payload, 0o644); err != nil {
			t.Fatal(err)
		}
		reply, err := f.reg.Apply(context.Background(), api.ApplyArgs{Checkout: name})
		if !isCode(err, "invalid") || !strings.Contains(err.Error(), "is not a directory") {
			t.Fatalf("case %d: apply over a source file = %v, reply %+v; want invalid source", c, err, reply)
		}
		if reply.Refused || len(reply.Conflicts) != 0 {
			t.Fatalf("case %d: apply over a source file reported conflicts: %+v", c, reply)
		}
		if data, statErr := os.ReadFile(dir); statErr != nil || string(data) != string(payload) {
			t.Fatalf("case %d: source file after refused apply = %q, %v; want %q", c, data, statErr, payload)
		}
	}
}
