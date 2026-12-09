// Regression property for upstream fix 51511cb ("freeze nested Git state in
// virtual local snapshots").
//
// Law: a virtual cache snapshot copies each nested repository's .git, so a
// checkout reads the HEAD, refs and index captured when it opened however the
// folder changes them afterwards, across a base reopen; ordinary local roots
// keep following the folder. The law is exercised over randomized nested
// repository paths, branches and file contents, not one fixture.
package base

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"

	"github.com/stencil-hq/ovnfs/overlay"
)

// nestedSnapshot is the nested repository state a virtual snapshot captures.
type nestedSnapshot struct {
	rel     string
	branch  string
	content string
	ref     string
	head    string
	index   string
}

// newNestedSnapshotRepo creates a nested repository at rel with one commit on
// branch and records the Git state a checkout must keep reading.
func newNestedSnapshotRepo(t *testing.T, root, rel, branch, content string) nestedSnapshot {
	t.Helper()
	dir := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "init", "-q", "-b", branch)
	runGit(t, dir, "config", "user.email", "test@example.com")
	runGit(t, dir, "config", "user.name", "Test")
	writeTestFile(t, filepath.Join(dir, "source.txt"), content)
	writeTestFile(t, filepath.Join(dir, "docs", "note.md"), content+"-note")
	runGit(t, dir, "add", "--all")
	runGit(t, dir, "commit", "-qm", "initial")
	index, err := os.ReadFile(filepath.Join(dir, ".git", "index"))
	if err != nil {
		t.Fatal(err)
	}
	return nestedSnapshot{
		rel:     rel,
		branch:  branch,
		content: content,
		ref:     runGit(t, dir, "symbolic-ref", "HEAD"),
		head:    runGit(t, dir, "rev-parse", "HEAD"),
		index:   string(index),
	}
}

// TestVirtualNestedGitSnapshotProperty checks the captured nested Git state
// after host commits, branch changes and a base reopen, while an ordinary
// local root follows the folder throughout.
func TestVirtualNestedGitSnapshotProperty(t *testing.T) {
	rng := rand.New(rand.NewPCG(61, 19))
	rels := []string{"nested", "vendor/deep", "packages/a/b"}
	branches := []string{"main", "feature", "trunk"}
	for trial := range 6 {
		repo, dir := repository(t)
		states := make([]nestedSnapshot, 0, 2)
		for k := range 1 + rng.IntN(2) {
			rel := rels[(trial+k)%len(rels)]
			branch := branches[rng.IntN(len(branches))]
			content := fmt.Sprintf("captured-%d-%d-%d", trial, k, rng.IntN(1<<20))
			states = append(states, newNestedSnapshotRepo(t, dir, rel, branch, content))
		}
		writeTestFile(t, filepath.Join(dir, ".env"), "host-secret-0")
		writeTestFile(t, filepath.Join(dir, ".aws", "token"), "local-0")

		b, config := createTestBase(t, repo, nil)
		if len(b.gitRoots) == 0 {
			t.Fatalf("trial %d: fixture recorded no nested Git roots", trial)
		}
		id := fmt.Sprintf("%s%d", VirtualCachesPrefix, trial)
		c := b.TakeCaches(id)
		c.Wait()
		view := b.Bottom(c)
		check := func(stage string, view overlay.Bottom) {
			t.Helper()
			for _, st := range states {
				for p, want := range map[string]string{
					st.rel + "/.git/HEAD":      "ref: " + st.ref + "\n",
					st.rel + "/.git/" + st.ref: st.head + "\n",
					st.rel + "/.git/index":     st.index,
					st.rel + "/source.txt":     st.content,
				} {
					if got := read(t, view, p); got != want {
						t.Fatalf("trial %d %s: %s = %q, want the captured %q", trial, stage, p, got, want)
					}
				}
			}
			if got := read(t, view, ".env"); got != currentEnv(t, dir) {
				t.Fatalf("trial %d %s: .env = %q, want the folder's %q", trial, stage, got, currentEnv(t, dir))
			}
		}
		check("opened", view)

		// The folder moves every nested repository on, and both local roots.
		for k, st := range states {
			nested := filepath.Join(dir, filepath.FromSlash(st.rel))
			writeTestFile(t, filepath.Join(nested, "source.txt"), fmt.Sprintf("host-%d-%d", trial, k))
			runGit(t, nested, "add", "--all")
			runGit(t, nested, "commit", "-qm", "host change")
			runGit(t, nested, "checkout", "-q", "-b", fmt.Sprintf("host-%d-%d", trial, k))
		}
		writeTestFile(t, filepath.Join(dir, ".env"), "host-secret-1")
		writeTestFile(t, filepath.Join(dir, ".aws", "added"), "local-1")
		check("after host changes", view)
		if got := read(t, view, ".aws/added"); got != "local-1" {
			t.Fatalf("trial %d: added local root file = %q, want the folder's", trial, got)
		}

		if err := b.Close(); err != nil {
			t.Fatal(err)
		}
		reopened, err := Open(config, b.Meta())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { reopened.Close() })
		check("reopened", reopened.Bottom(reopened.OpenCaches(id)))
		if got := read(t, reopened.Bottom(reopened.OpenCaches(id)), ".aws/added"); got != "local-1" {
			t.Fatalf("trial %d: added local root file after reopen = %q, want the folder's", trial, got)
		}
	}
}

// currentEnv reads the folder's live .env value.
func currentEnv(t *testing.T, dir string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, ".env"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
