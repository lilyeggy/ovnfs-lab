package checkout

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stencil-hq/ovnfs/api"
)

// TestOpenReservesRandomUndeletableLeftovers checks that every upper or git
// leftover the sweep cannot remove keeps its checkout name reserved, as after a
// failed rm: a new checkout of that name is refused instead of inheriting its
// files, while the registry still opens with its live checkouts.
func TestOpenReservesRandomUndeletableLeftovers(t *testing.T) {
	enforcedPerms(t)
	f := newFixture(t)
	f.newCheckout(folder(t, map[string]string{"a": "base"}), "live")
	if err := f.reg.Close(); err != nil {
		t.Fatal(err)
	}
	rng := rand.New(rand.NewSource(0x912e796))
	var leftovers []string
	for i := range 10 {
		name := fmt.Sprintf("stuck%d-%s", i, applyPropWord(rng, 3))
		leftovers = append(leftovers, name)
		kinds := []string{"uppers"}
		if rng.Intn(2) == 0 {
			kinds = append(kinds, "git")
		}
		for _, kind := range kinds {
			if err := os.MkdirAll(filepath.Join(f.state, kind, name), 0o755); err != nil {
				t.Fatal(err)
			}
			write(t, filepath.Join(f.state, kind, name, "left.txt"), "left behind")
		}
	}
	for _, kind := range []string{"uppers", "git"} {
		if err := os.Chmod(filepath.Join(f.state, kind), 0o500); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, kind := range []string{"uppers", "git"} {
			os.Chmod(filepath.Join(f.state, kind), 0o700)
		}
	})
	var mu sync.Mutex
	var faults []string
	cfg := f.config()
	cfg.Emit = func(e Event) {
		if e.Name != "fault" {
			return
		}
		mu.Lock()
		faults = append(faults, e.Payload.(map[string]any)["message"].(string))
		mu.Unlock()
	}
	reg, err := Open(cfg)
	if err != nil {
		t.Fatalf("open with undeletable leftovers = %v", err)
	}
	f.reg = reg
	t.Cleanup(func() {
		reg.Close()
		reg.trash.Wait()
	})
	listed := false
	for _, ck := range f.ls().Checkouts {
		listed = listed || ck.Name == "live"
	}
	if !listed {
		t.Fatal("open lost the live checkout to an undeletable leftover")
	}
	eventually(t, "not every undeletable leftover was reported", func() bool {
		mu.Lock()
		defer mu.Unlock()
		for _, name := range leftovers {
			found := false
			for _, m := range faults {
				if strings.Contains(m, "uppers/"+name) || strings.Contains(m, "git/"+name) {
					found = true
				}
			}
			if !found {
				return false
			}
		}
		return true
	})
	dir := folder(t, map[string]string{"a": "base"})
	for _, name := range leftovers {
		_, err := f.reg.New(context.Background(), api.NewArgs{Dir: dir, Name: name})
		if err == nil || !strings.Contains(err.Error(), "already exists") {
			t.Fatalf("new checkout named after kept leftover %s = %v; want already exists", name, err)
		}
	}
	// The state directories must be writable for any create, so restore them
	// before showing that a name the sweep never reserved is free.
	for _, kind := range []string{"uppers", "git"} {
		if err := os.Chmod(filepath.Join(f.state, kind), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	fresh := fmt.Sprintf("fresh-%s", applyPropWord(rng, 4))
	if _, err := f.reg.New(context.Background(), api.NewArgs{Dir: dir, Name: fresh}); err != nil {
		t.Fatalf("new checkout with an unreserved name = %v", err)
	}
	if _, err := f.reg.New(context.Background(), api.NewArgs{Dir: dir, Name: leftovers[0]}); err == nil {
		t.Fatalf("a kept leftover's name became free while its files remain")
	}
}
