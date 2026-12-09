package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stencil-hq/ovnfs/api"
	"github.com/stencil-hq/ovnfs/checkout"
)

// inLinkCheckouts lists the checkouts whose inbound sessions are filed under
// key, newest last.
func inLinkCheckouts(l *links, key string) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	names := make([]string, len(l.sessions[key]))
	for i, in := range l.sessions[key] {
		names[i] = in.checkout
	}
	return names
}

// TestInboundSessionsPerCheckoutProperty attaches a random number of checkouts
// of one folder to one machine, then ends them in random order: every checkout
// keeps its own inbound session and ending one leaves the others serving reads
// (eac6e29).
func TestInboundSessionsPerCheckoutProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(0x494e424f554e44))
	for trial := 0; trial < 4; trial++ {
		t.Run(fmt.Sprintf("trial-%d", trial), func(t *testing.T) {
			k := 2 + rng.Intn(4) // 2..5 checkouts of one folder
			dir := linkFolder(t, map[string]string{"one.txt": "one", "two.txt": "two"})
			src := openLinks(t, fmt.Sprintf("n_src_%d", trial))
			host := openLinks(t, fmt.Sprintf("n_host_%d", trial))
			ctx := context.Background()
			pipes := make([]*pipedLink, k)
			names := make([]string, k)
			key := ""
			for i := 0; i < k; i++ {
				name := fmt.Sprintf("co%d", i)
				names[i] = name
				if _, err := src.reg.New(ctx, api.NewArgs{Dir: dir, Name: name}); err != nil {
					t.Fatal(err)
				}
				offer, blobs, _, err := src.reg.Offer(ctx, name, "")
				if err != nil {
					t.Fatal(err)
				}
				key = checkout.LinkKey(offer.Node, offer.Source)
				pipes[i] = pipeLink(t, host, offer, blobs)
				if got := inLinkCheckouts(host, key); len(got) != i+1 {
					t.Fatalf("after %d attachments the sessions are %v, want %d", i+1, got, i+1)
				}
			}
			if got := inLinkCheckouts(host, key); !sameSet(got, names) {
				t.Fatalf("sessions hold checkouts %v, want %v", got, names)
			}
			wants := host.reg.Missing(key)
			for ended, idx := range rng.Perm(k) {
				pipes[idx].stop()
				<-pipes[idx].gone
				want := k - ended - 1
				got := inLinkCheckouts(host, key)
				if len(got) != want {
					t.Fatalf("after ending %s the sessions are %v, want %d", names[idx], got, want)
				}
				if slices.Contains(got, names[idx]) {
					t.Fatalf("%s kept its session after ending: %v", names[idx], got)
				}
				if want == 0 {
					if err := host.fetch(ctx, key, wants); err == nil {
						t.Fatal("fetch succeeded with no session connected")
					}
					continue
				}
				if err := host.fetch(ctx, key, wants); err != nil {
					t.Fatalf("read through a remaining session after ending %s: %v", names[idx], err)
				}
			}
			if got := inLinkCheckouts(host, key); len(got) != 0 {
				t.Fatalf("sessions left after every link ended: %v", got)
			}
		})
	}
}

// sameSet reports whether a and b hold the same strings.
func sameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	x, y := slices.Clone(a), slices.Clone(b)
	slices.Sort(x)
	slices.Sort(y)
	return slices.Equal(x, y)
}

// TestRemovingCheckoutEndsEveryLinkProperty attaches random checkouts to
// random machines, removes one, and checks every link of that checkout ended
// while the others stay up (498f7c1).
func TestRemovingCheckoutEndsEveryLinkProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(0x524d4c494e4b))
	for trial := 0; trial < 4; trial++ {
		t.Run(fmt.Sprintf("trial-%d", trial), func(t *testing.T) {
			nCheckouts, nHosts := 2+rng.Intn(3), 1+rng.Intn(3)
			hosts := make([]*links, nHosts)
			hostMap := map[string]*links{}
			hostNames := make([]string, nHosts)
			for i := 0; i < nHosts; i++ {
				hostNames[i] = fmt.Sprintf("h%d", i)
				hosts[i] = openLinks(t, fmt.Sprintf("n_h%d_%d", trial, i))
				hostMap[hostNames[i]] = hosts[i]
			}
			src := openLinks(t, fmt.Sprintf("n_src_%d", trial))
			ended := make(chan string, nCheckouts*nHosts)
			src.dial = pipeDial(hostMap, ended)
			ctx := context.Background()
			names := make([]string, nCheckouts)
			attachments := map[string][]string{}
			for i := 0; i < nCheckouts; i++ {
				name := fmt.Sprintf("co%d", i)
				names[i] = name
				dir := linkFolder(t, map[string]string{"f.txt": name})
				if _, err := src.reg.New(ctx, api.NewArgs{Dir: dir, Name: name}); err != nil {
					t.Fatal(err)
				}
				for _, host := range hostNames {
					if len(attachments[name]) > 0 && rng.Intn(2) == 0 {
						continue
					}
					if _, err := src.attach(ctx, api.AttachArgs{Checkout: name, To: host}); err != nil {
						t.Fatalf("attach %s to %s: %v", name, host, err)
					}
					attachments[name] = append(attachments[name], host)
				}
			}
			target := names[rng.Intn(len(names))]
			if err := src.reg.Rm(ctx, api.RmArgs{Checkout: target}); err != nil {
				t.Fatal(err)
			}
			if got := src.attached(target, ""); len(got) != 0 {
				t.Fatalf("links of removed %s still registered: %v", target, linkNames(got))
			}
			for n := 0; n < len(attachments[target]); n++ {
				select {
				case host := <-ended:
					if !slices.Contains(attachments[target], host) {
						t.Fatalf("%s's session ended on %s, want only %v", target, host, attachments[target])
					}
				case <-time.After(5 * time.Second):
					t.Fatalf("only %d of %s's sessions ended on %v", n, target, attachments[target])
				}
			}
			var want []string
			for _, name := range names {
				if name == target {
					continue
				}
				for _, host := range attachments[name] {
					want = append(want, name+"@"+host)
				}
			}
			got := linkNames(src.attached("", ""))
			slices.Sort(got)
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Fatalf("links after removing %s = %v, want %v", target, got, want)
			}
		})
	}
}

// TestFolderReattachKeepsAllLinksProperty attaches one folder to a random run
// of machines: each attach replaces the folder's checkout, and every earlier
// link must survive and still be connected (53b7106).
func TestFolderReattachKeepsAllLinksProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(0x52454154544348))
	for trial := 0; trial < 4; trial++ {
		t.Run(fmt.Sprintf("trial-%d", trial), func(t *testing.T) {
			nHosts := 2 + rng.Intn(3)
			hostNames := make([]string, nHosts)
			hostMap := map[string]*links{}
			for i := 0; i < nHosts; i++ {
				hostNames[i] = fmt.Sprintf("h%d", i)
				hostMap[hostNames[i]] = openLinks(t, fmt.Sprintf("n_h%d_%d", trial, i))
			}
			src := openLinks(t, fmt.Sprintf("n_src_%d", trial))
			src.dial = pipeDial(hostMap, nil)
			ctx := context.Background()
			dir := linkFolder(t, map[string]string{"one.txt": "one"})
			name := ""
			for i, host := range hostNames {
				reply, err := src.attach(ctx, api.AttachArgs{Dir: dir, To: host})
				if err != nil {
					t.Fatalf("attach folder to %s: %v", host, err)
				}
				if i == 0 {
					name = reply.Checkout
				} else if reply.Checkout != name {
					t.Fatalf("reattached folder was %s, want the earlier %s", reply.Checkout, name)
				}
				want := make([]string, 0, i+1)
				for _, h := range hostNames[:i+1] {
					want = append(want, name+"@"+h)
				}
				got := linkNames(src.attached(name, ""))
				slices.Sort(got)
				slices.Sort(want)
				if !slices.Equal(got, want) {
					t.Fatalf("after attaching the folder to %s links = %v, want %v", host, got, want)
				}
				for _, h := range hostNames[:i+1] {
					found := src.attached(name, h)
					if len(found) != 1 || found[0].remote() == nil {
						t.Fatalf("link %s@%s is not connected after the folder was attached again", name, h)
					}
				}
			}
		})
	}
}

// TestAttachFailsWhenItsLinkEndsProperty removes a checkout after attach has
// offered it and is dialing: the waiting attach returns why the link ended
// instead of waiting forever (53b7106).
func TestAttachFailsWhenItsLinkEndsProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(0x41545441434845))
	for trial := 0; trial < 6; trial++ {
		t.Run(fmt.Sprintf("trial-%d", trial), func(t *testing.T) {
			name := fmt.Sprintf("app-%d", rng.Intn(1000))
			dir := linkFolder(t, map[string]string{"f.txt": name})
			src := openLinks(t, fmt.Sprintf("n_src_%d", trial))
			dialed := make(chan struct{})
			var once sync.Once
			src.dial = func(ctx context.Context, _, _ string) (io.ReadWriteCloser, error) {
				once.Do(func() { close(dialed) })
				<-ctx.Done()
				return nil, ctx.Err()
			}
			ctx := context.Background()
			if _, err := src.reg.New(ctx, api.NewArgs{Dir: dir, Name: name}); err != nil {
				t.Fatal(err)
			}
			failed := make(chan error, 1)
			go func() {
				_, err := src.attach(ctx, api.AttachArgs{Checkout: name, To: "slow"})
				failed <- err
			}()
			select {
			case <-dialed:
			case err := <-failed:
				t.Fatalf("attach returned before dialing: %v", err)
			case <-time.After(5 * time.Second):
				t.Fatal("attach never dialed")
			}
			if err := src.reg.Rm(ctx, api.RmArgs{Checkout: name}); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-failed:
				var he *checkout.Error
				if !errors.As(err, &he) || he.Code != "not_found" {
					t.Fatalf("attach of %s removed while dialing = %v, want not_found", name, err)
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("attach of removed %s still waiting", name)
			}
		})
	}
}
