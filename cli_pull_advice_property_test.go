package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/charmbracelet/colorprofile"
	"github.com/stencil-hq/ovnfs/admin"
	"github.com/stencil-hq/ovnfs/api"
)

// pullAdviceCaller answers pull with a conflict in folder or checkout mode.
type pullAdviceCaller struct {
	mu     sync.Mutex
	folder bool
}

func (c *pullAdviceCaller) Call(_ context.Context, op string, raw json.RawMessage) (any, error) {
	if op != "pull" {
		return nil, fmt.Errorf("operation = %q, want pull", op)
	}
	var a api.PullArgs
	if err := json.Unmarshal(raw, &a); err != nil {
		return nil, err
	}
	c.mu.Lock()
	folder := c.folder
	c.mu.Unlock()
	r := api.PullReply{ApplyReply: api.ApplyReply{
		Source:    "/src/" + a.Checkout,
		Conflicts: []api.Conflict{{Path: "f.txt", Reason: "both changed", Markers: true}},
	}}
	if folder {
		r.Folder = r.Source
	}
	return r, nil
}

func (c *pullAdviceCaller) setFolder(v bool) {
	c.mu.Lock()
	c.folder = v
	c.mu.Unlock()
}

// TestPullAdviceNamesLandProperty drives pull against randomized checkout
// names and checks the advice: a folder pull names both `ovnfs apply` and
// `ovnfs land <checkout>` (so commits are not left behind), while a pull
// without a folder keeps the plain pull-again advice (052cd46).
func TestPullAdviceNamesLandProperty(t *testing.T) {
	state, err := os.MkdirTemp("", "ovnfs")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(state) })
	l, err := admin.Listen(socketPath(state))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	caller := &pullAdviceCaller{}
	srv := admin.NewServer()
	srv.Ready(admin.Welcome{Version: 5, Ops: api.Ops, Features: api.Features}, caller, nil)
	go srv.Serve(l)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	c := &cli{ctx: ctx, state: state}
	t.Cleanup(c.close)

	savedOut, savedErr := stdout, stderr
	var out strings.Builder
	stdout = &colorprofile.Writer{Forward: io.Discard, Profile: colorprofile.ASCII}
	stderr = &colorprofile.Writer{Forward: &out, Profile: colorprofile.ASCII}
	t.Cleanup(func() { stdout, stderr = savedOut, savedErr })
	t.Setenv("PI_TOUCH_ID", "")
	t.Setenv("PI_TOUCH_SOCK", "")

	rng := rand.New(rand.NewSource(0x50554c4c414456))
	for i := 0; i < 24; i++ {
		name := fmt.Sprintf("co-%d.%s", rng.Intn(1000), string(rune('a'+rng.Intn(26))))
		folder := rng.Intn(2) == 0
		from := ""
		if rng.Intn(2) == 0 {
			from = "host"
		}
		caller.setFolder(folder)
		out.Reset()
		err := (&pullCmd{Checkout: name, From: from}).Run(c)
		if err == nil {
			t.Fatalf("case %d: pull %q with unresolved conflict returned no error", i, name)
		}
		got := out.String()
		if folder {
			for _, want := range []string{"ovnfs apply " + name, "ovnfs land " + name, "for its commits"} {
				if !strings.Contains(got, want) {
					t.Fatalf("case %d: folder pull advice %q lacks %q", i, got, want)
				}
			}
		} else {
			if !strings.Contains(got, "ovnfs pull "+name) {
				t.Fatalf("case %d: checkout pull advice %q lacks `ovnfs pull %s`", i, got, name)
			}
			if strings.Contains(got, "ovnfs land") {
				t.Fatalf("case %d: checkout pull advice %q names land", i, got)
			}
		}
	}
}
