package checkout

import (
	"context"
	"fmt"
	"math/rand"
	"testing"

	"github.com/stencil-hq/ovnfs/api"
)

// TestRmGuardsRandomCheckoutIDs checks removal matched under the removal lock:
// a caller's id removes the checkout only when it names the live instance, a
// stale id from a same-named predecessor is refused as a conflict, and the
// identity survives registry restarts.
func TestRmGuardsRandomCheckoutIDs(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	rng := rand.New(rand.NewSource(0x50635ef))
	const cases = 12
	for c := range cases {
		name := fmt.Sprintf("guard%d", c)
		dir := folder(t, map[string]string{"a": "base", "n": fmt.Sprintf("case %d", c)})
		first := f.newCheckout(dir, name).Checkout
		if first.ID == "" {
			t.Fatalf("case %d: new returned no checkout id", c)
		}
		current := first
		replaced := rng.Intn(2) == 0
		if replaced {
			if err := f.reg.Rm(ctx, api.RmArgs{Checkout: name, IfID: first.ID}); err != nil {
				t.Fatalf("case %d: rm with the current id = %v", c, err)
			}
			current = f.newCheckout(dir, name).Checkout
			f.put(name, "keep", "replacement")
		} else {
			f.put(name, "keep", "original")
		}
		if c%4 == 0 {
			// The id a caller reads is the same after a restart.
			if err := f.reg.Close(); err != nil {
				t.Fatal(err)
			}
			f.open()
			var listed api.Checkout
			for _, ck := range f.ls().Checkouts {
				if ck.Name == name {
					listed = ck
				}
			}
			if listed.Name != name || listed.ID != current.ID {
				t.Fatalf("case %d: checkout after reopen = %+v, want id %q", c, listed, current.ID)
			}
		}
		guard := []api.CheckoutID{"", current.ID, first.ID, api.CheckoutID("stale-" + string(current.ID))}[rng.Intn(4)]
		err := f.reg.Rm(ctx, api.RmArgs{Checkout: name, IfID: guard})
		remove := guard == "" || guard == current.ID
		listed := false
		for _, ck := range f.ls().Checkouts {
			if ck.Name == name {
				listed = true
			}
		}
		if remove {
			if err != nil || listed {
				t.Fatalf("case %d: rm with id %q = %v, still listed %v; want removal", c, guard, err, listed)
			}
			continue
		}
		if !isCode(err, "conflict") || !listed {
			t.Fatalf("case %d: rm with stale id %q = %v, listed %v; want conflict and a surviving checkout", c, guard, err, listed)
		}
		want := "original"
		if replaced {
			want = "replacement"
		}
		if got := f.read(name, "keep"); got != want {
			t.Fatalf("case %d: surviving checkout reads %q, want %q", c, got, want)
		}
		if err := f.reg.Rm(ctx, api.RmArgs{Checkout: name, IfID: current.ID}); err != nil {
			t.Fatalf("case %d: rm with the current id after a refusal = %v", c, err)
		}
	}
}
