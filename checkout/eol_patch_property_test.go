package checkout

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/stencil-hq/ovnfs/api"
)

// eolPropContent returns deterministic text with a random mix of LF, CRLF,
// lone CR and NUL bytes, so the same generator covers text and binary sides.
func eolPropContent(rng *rand.Rand) string {
	var b strings.Builder
	for line := 0; line < 1+rng.Intn(4); line++ {
		if line > 0 {
			switch rng.Intn(4) {
			case 0:
				b.WriteString("\r\n")
			case 1:
				b.WriteByte('\n')
			default:
				b.WriteString("\r\n")
			}
		}
		b.WriteString(strings.Repeat(string(rune('a'+rng.Intn(6))), 1+rng.Intn(5)))
	}
	switch rng.Intn(10) {
	case 0:
		b.WriteByte('\r') // a lone CR makes git call the content binary
	case 1:
		b.WriteByte(0)
	}
	return b.String()
}

// TestBinaryPatchStoresRandomLineEndingsAsGit checks, over random work-tree
// content, that each side of a --binary patch is the blob git itself stores
// under core.autocrlf and the text, eol and crlf attributes. A change git's
// conversion normalizes away is not a change, and the patch applies to git's
// index. Git in a detached worktree is the oracle for the expected blob ids.
func TestBinaryPatchStoresRandomLineEndingsAsGit(t *testing.T) {
	isolateGit(t)
	rng := rand.New(rand.NewSource(0x6bfb535))
	dir := t.TempDir()
	attributes := "*.a text=auto\n*.b text\n*.c -text\n*.d eol=crlf\n"
	base := map[string]string{
		".gitattributes": attributes,
		"auto.a":         "a\r\nb\r\n",    // the base blob holds CRLF: auto keeps it
		"text.b":         "alpha\nbeta\n", // known text: lets a round change only its line endings
		"keep.c":         eolPropContent(rng),
		"eol.d":          eolPropContent(rng),
		"plain.g":        eolPropContent(rng),
	}
	for p, data := range base {
		write(t, filepath.Join(dir, p), data)
	}
	gitRun(t, dir, "init", "-q", "-b", "main")
	gitRun(t, dir, "config", "core.autocrlf", "false")
	gitRun(t, dir, "add", "--all")
	gitRun(t, dir, "commit", "-qm", "base")
	gitRun(t, dir, "config", "core.autocrlf", "true")

	f := newFixture(t)
	f.newCheckout(dir, "app")
	// The oracle has the same attributes and an index at HEAD, like the index
	// the checkout captured.
	worktree := filepath.Join(t.TempDir(), "wt")
	gitRun(t, dir, "worktree", "add", "-q", "--detach", worktree, "HEAD")

	committed := []string{"auto.a", "text.b", "keep.c", "eol.d", "plain.g"}
	paths := append(slices.Clone(committed), "new.h")
	oldID := make(map[string]string, len(paths))
	for _, p := range committed {
		oldID[p] = gitRun(t, dir, "rev-parse", "HEAD:"+p)
	}
	present := make(map[string]bool, len(paths))
	for _, p := range committed {
		present[p] = true
	}
	const rounds = 16
	sawConverted, sawNormalized := false, false
	for round := range rounds {
		state := make(map[string]*string, len(paths))
		for _, p := range paths {
			if rng.Intn(4) == 0 {
				continue
			}
			data := eolPropContent(rng)
			state[p] = &data
		}
		// Every round includes a change git's conversion normalizes away: the
		// raw bytes differ, the stored blob does not.
		variant := strings.ReplaceAll(base["text.b"], "\n", "\r\n")
		state["text.b"] = &variant
		for _, p := range paths {
			data := state[p]
			if data == nil {
				if present[p] {
					f.remove("app", p)
					present[p] = false
				}
				continue
			}
			f.put("app", p, *data)
			present[p] = true
		}
		// Reset the oracle index to HEAD: the captured index is fixed at HEAD,
		// so each round decides from it, not from the previous round.
		gitRun(t, worktree, "read-tree", "HEAD")
		newID := make(map[string]string, len(paths))
		for _, p := range paths {
			full := filepath.Join(worktree, filepath.FromSlash(p))
			if data := state[p]; data == nil {
				if err := os.Remove(full); err != nil && !os.IsNotExist(err) {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(full, []byte(*data), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		gitRun(t, worktree, "add", "--all")
		for _, p := range paths {
			if state[p] != nil {
				newID[p] = gitRun(t, worktree, "rev-parse", ":"+p)
			} else {
				newID[p] = zeroOID
			}
		}
		var want []api.Change
		for _, p := range paths {
			old := oldID[p]
			if old == "" {
				old = zeroOID
			}
			if data := state[p]; data != nil && newID[p] != string(blobID([]byte(*data))) {
				sawConverted = true
			}
			if old == newID[p] && state[p] != nil && *state[p] != base[p] {
				sawNormalized = true
			}
			switch {
			case old == newID[p]:
			case old == zeroOID:
				want = append(want, api.Change{Path: p, Status: "A"})
			case newID[p] == zeroOID:
				want = append(want, api.Change{Path: p, Status: "D"})
			default:
				want = append(want, api.Change{Path: p, Status: "M"})
			}
		}
		sort.Slice(want, func(i, j int) bool { return want[i].Path < want[j].Path })
		reply, err := f.reg.Diff(context.Background(), api.DiffArgs{Checkout: "app", Binary: true})
		if err != nil {
			t.Fatalf("round %d: diff: %v", round, err)
		}
		if !slices.Equal(reply.Changes, want) {
			t.Fatalf("round %d: changes = %+v, want %+v", round, reply.Changes, want)
		}
		for _, c := range want {
			old := oldID[c.Path]
			if old == "" {
				old = zeroOID
			}
			if line := fmt.Sprintf("index %s..%s", old, newID[c.Path]); !strings.Contains(reply.Patch, line) {
				t.Fatalf("round %d: patch lacks %q for %s:\n%s", round, line, c.Path, reply.Patch)
			}
		}
		patch := filepath.Join(t.TempDir(), fmt.Sprintf("round%d.patch", round))
		if err := os.WriteFile(patch, []byte(reply.Patch), 0o644); err != nil {
			t.Fatal(err)
		}
		gitRun(t, dir, "apply", "--cached", "--check", patch)
	}
	if !sawConverted || !sawNormalized {
		t.Fatalf("domain missed the fixed behavior: converted %v, normalized-away %v", sawConverted, sawNormalized)
	}
}
