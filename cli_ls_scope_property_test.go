package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"os"
	"sync"
	"testing"

	"github.com/stencil-hq/ovnfs/admin"
	"github.com/stencil-hq/ovnfs/api"
)

// scopeWant applies `ls NAME`'s documented scope to a synthetic daemon reply
// without calling scopeLsReply: the named live checkouts and their snapshots,
// plus orphan snapshots of a name with no live checkout.
func scopeWant(in api.LsReply, name string) (checkouts, snapshots []string) {
	checkouts, snapshots = []string{}, []string{}
	for _, h := range in.Checkouts {
		if h.Name == name {
			checkouts = append(checkouts, h.Name)
		}
	}
	live := len(checkouts) > 0
	for _, s := range in.Snapshots {
		if s.Checkout == name && (!s.Orphan || !live) {
			snapshots = append(snapshots, s.ID)
		}
	}
	return checkouts, snapshots
}

// randomLsReply builds a bounded reply from a small name pool, with duplicate
// and orphan entries, so the filter's ordering and orphan rule are exercised.
func randomLsReply(rng *rand.Rand) api.LsReply {
	pool := []string{"a", "b", "c", "d", "gone"}
	pick := func() string { return pool[rng.Intn(len(pool))] }
	r := api.LsReply{Checkouts: []api.Checkout{}, Snapshots: []api.Snapshot{}}
	for i, n := 0, rng.Intn(5); i < n; i++ {
		r.Checkouts = append(r.Checkouts, api.Checkout{Name: pick(), Path: fmt.Sprintf("/m/%d", i)})
	}
	for i, n := 0, rng.Intn(8); i < n; i++ {
		r.Snapshots = append(r.Snapshots, api.Snapshot{ID: fmt.Sprintf("s%d", i), Checkout: pick(), Orphan: rng.Intn(3) == 0})
	}
	return r
}

func randomLsName(rng *rand.Rand) string {
	pool := []string{"a", "b", "c", "d", "gone", "missing"}
	return pool[rng.Intn(len(pool))]
}

// TestScopeLsReplyProperty randomizes replies and names and checks that the
// scoping keeps exactly the named checkout and its snapshots, in order, and
// nothing else (147b81d).
func TestScopeLsReplyProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(0x4c5353434f5045))
	for i := 0; i < 150; i++ {
		in, name := randomLsReply(rng), randomLsName(rng)
		wantCo, wantSnap := scopeWant(in, name)
		got := scopeLsReply(in, name)
		gotCo, gotSnap := make([]string, len(got.Checkouts)), make([]string, len(got.Snapshots))
		for j, h := range got.Checkouts {
			gotCo[j] = h.Name
		}
		for j, s := range got.Snapshots {
			gotSnap[j] = s.ID
		}
		if fmt.Sprint(gotCo) != fmt.Sprint(wantCo) || fmt.Sprint(gotSnap) != fmt.Sprint(wantSnap) {
			t.Fatalf("case %d: scope(%q) checkouts %v snapshots %v; want %v %v (reply %+v)", i, name, gotCo, gotSnap, wantCo, wantSnap, in)
		}
		if got.Checkouts == nil || got.Snapshots == nil {
			t.Fatalf("case %d: scoped reply has nil lists; JSON would encode null: %+v", i, got)
		}
	}
}

// lsScopeCaller answers ls with the reply held when the request arrives.
type lsScopeCaller struct {
	mu    sync.Mutex
	reply api.LsReply
}

func (c *lsScopeCaller) Call(_ context.Context, op string, _ json.RawMessage) (any, error) {
	if op != "ls" {
		return nil, fmt.Errorf("operation = %q, want ls", op)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.reply, nil
}

func (c *lsScopeCaller) set(r api.LsReply) {
	c.mu.Lock()
	c.reply = r
	c.mu.Unlock()
}

// captureMainStdout runs fn with os.Stdout piped, returning what it printed.
func captureMainStdout(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	saved := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	defer func() { os.Stdout = saved }()
	runErr := fn()
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(r)
	r.Close()
	if err != nil {
		t.Fatal(err)
	}
	return string(data), runErr
}

// TestLsJSONScopesToNameProperty drives `--json ls NAME` end to end against a
// daemon that lists every checkout, and checks the printed JSON is scoped
// exactly as the table is (147b81d). A missing name prints nothing and errors.
func TestLsJSONScopesToNameProperty(t *testing.T) {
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
	caller := &lsScopeCaller{}
	srv := admin.NewServer()
	srv.Ready(admin.Welcome{Version: 5, Ops: api.Ops, Features: api.Features}, caller, nil)
	go srv.Serve(l)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	c := &cli{ctx: ctx, state: state, json: true}
	t.Cleanup(c.close)

	rng := rand.New(rand.NewSource(0x4c534a534f4e))
	for i := 0; i < 24; i++ {
		in, name := randomLsReply(rng), randomLsName(rng)
		caller.set(in)
		wantCo, wantSnap := scopeWant(in, name)
		out, err := captureMainStdout(t, func() error { return (&lsCmd{Target: name}).Run(c) })
		if len(wantCo) == 0 && len(wantSnap) == 0 {
			if err == nil || out != "" {
				t.Fatalf("case %d: ls %q of a reply without it = %q, %v; want no output and an error", i, name, out, err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("case %d: ls %q: %v", i, name, err)
		}
		var got api.LsReply
		if err := json.Unmarshal([]byte(out), &got); err != nil {
			t.Fatalf("case %d: ls %q printed %q: %v", i, name, out, err)
		}
		gotCo, gotSnap := make([]string, len(got.Checkouts)), make([]string, len(got.Snapshots))
		for j, h := range got.Checkouts {
			gotCo[j] = h.Name
		}
		for j, s := range got.Snapshots {
			gotSnap[j] = s.ID
		}
		if fmt.Sprint(gotCo) != fmt.Sprint(wantCo) || fmt.Sprint(gotSnap) != fmt.Sprint(wantSnap) {
			t.Fatalf("case %d: --json ls %q = checkouts %v snapshots %v; want %v %v (reply %+v)", i, name, gotCo, gotSnap, wantCo, wantSnap, in)
		}
	}
}
