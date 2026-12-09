// Regression: upstream fix 2b6deb0 ("fix(git): replayed commits under the
// folder's committer identity").
//
// Law: for every user.name/user.email (and committer.* override) matrix entry
// below, Replay stamps each replayed commit with exactly the committer that
// `git var GIT_COMMITTER_IDENT` reports inside the folder repository, while the
// author is preserved. Injected GIT_CONFIG_* environment config must not leak
// into the private scratch repository or break the replay.
package git

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// clearIdentityEnv removes ambient identity and injected-config variables from
// the test process (restoring them afterwards), so the folder's config decides
// the committer.
func clearIdentityEnv(t *testing.T) {
	t.Helper()
	keys := []string{
		"GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL", "GIT_COMMITTER_DATE",
		"GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_AUTHOR_DATE", "EMAIL",
		"GIT_CONFIG_COUNT", "GIT_CONFIG_PARAMETERS",
	}
	for i := 0; i < 8; i++ {
		keys = append(keys, "GIT_CONFIG_KEY_"+strconv.Itoa(i), "GIT_CONFIG_VALUE_"+strconv.Itoa(i))
	}
	for _, key := range keys {
		if v, ok := os.LookupEnv(key); ok {
			t.Setenv(key, v) // registers cleanup restore
			os.Unsetenv(key)
		}
	}
}

// committerIdent parses `git var GIT_COMMITTER_IDENT` into name and email.
func committerIdent(t *testing.T, dir string) (name, email string) {
	t.Helper()
	ident := testGit(t, dir, "var", "GIT_COMMITTER_IDENT")
	end := strings.LastIndex(ident, ">")
	start := strings.LastIndex(ident[:end], "<")
	if end < 0 || start < 0 {
		t.Fatalf("git var GIT_COMMITTER_IDENT = %q", ident)
	}
	return strings.TrimSpace(ident[:start]), strings.TrimSpace(ident[start+1 : end])
}

// TestReplayUsesFolderCommitter checks the replay's committer against git's own
// resolution over a config matrix and injected environment config.
func TestReplayUsesFolderCommitter(t *testing.T) {
	cases := []struct {
		label, name, email, cname, cemail string
	}{
		{label: "ascii", name: "Test Person", email: "test@localhost"},
		{label: "spaces", name: "Ada Lovelace", email: "ada@example.com"},
		{label: "unicode-latin", name: "José Ñúñez", email: "josé@exämple.com"},
		{label: "unicode-cjk", name: "李 雷", email: "li@例子.中国"},
		{label: "punctuation", name: "O'Brien, Jr.", email: "ob@example.com"},
		{label: "committer-override", name: "User Name", email: "user@example.com",
			cname: "Com Mitter", cemail: "com@example.com"},
	}
	for _, c := range cases {
		t.Run(c.label, func(t *testing.T) {
			clearIdentityEnv(t)
			ctx := context.Background()
			r := testRepo(t)
			testGit(t, r.Top, "config", "user.name", c.name)
			testGit(t, r.Top, "config", "user.email", c.email)
			if c.cname != "" {
				testGit(t, r.Top, "config", "committer.name", c.cname)
				testGit(t, r.Top, "config", "committer.email", c.cemail)
			}

			// The folder's git is the oracle for the resolved identity.
			wantName, wantEmail := committerIdent(t, r.Top)
			if wantName == "" || wantEmail == "" {
				t.Fatalf("git var resolved empty identity %q <%q>", wantName, wantEmail)
			}

			gitdir, work := branchCheckout(t, r)
			for _, name := range []string{"first", "second"} {
				testWrite(t, filepath.Join(work, name), name+"\n")
				testGit(t, work, "add", name)
				testGit(t, work, "commit", "-qm", name, "--author=Original Author <author@localhost>")
			}
			tip := testGit(t, work, "rev-parse", "HEAD")
			testWrite(t, filepath.Join(r.Top, "first"), "first\n")
			testWrite(t, filepath.Join(r.Top, "upstream"), "upstream\n")
			testGit(t, r.Top, "add", "first", "upstream")
			testGit(t, r.Top, "commit", "-qm", "upstream already has first")
			onto := testGit(t, r.Top, "rev-parse", "HEAD")

			// Injected config that would break the scratch repository if it
			// leaked: binds core.bare and forces gpg signatures.
			t.Setenv("GIT_CONFIG_COUNT", "2")
			t.Setenv("GIT_CONFIG_KEY_0", "core.bare")
			t.Setenv("GIT_CONFIG_VALUE_0", "true")
			t.Setenv("GIT_CONFIG_KEY_1", "commit.gpgsign")
			t.Setenv("GIT_CONFIG_VALUE_1", "true")

			scratch := t.TempDir()
			private, err := r.Replay(ctx, gitdir, tip, onto, scratch)
			if err != nil {
				t.Fatalf("Replay with injected config: %v", err)
			}
			if private == "" {
				t.Fatal("Replay returned no private git directory")
			}
			// Nothing injected was written to the scratch repository's config.
			for key, banned := range map[string]string{"core.bare": "true", "commit.gpgsign": "true"} {
				out, err := exec.Command("git", "-C", scratch, "config", "--local", "--get", key).Output()
				if err == nil && strings.TrimSpace(string(out)) == banned {
					t.Errorf("injected %s=%s leaked into scratch config", key, banned)
				}
			}

			t.Setenv("GIT_CONFIG_COUNT", "0")
			want := wantName + " <" + wantEmail + ">"
			log := testGit(t, scratch, "log", "--reverse", "--format=%cn <%ce>", onto+"..HEAD")
			if log != want {
				t.Fatalf("replayed committer = %q, want %q (git var in folder)", log, want)
			}
			// The original author survives the replay.
			if authors := testGit(t, scratch, "log", "--reverse", "--format=%an <%ae>", onto+"..HEAD"); authors != "Original Author <author@localhost>" {
				t.Fatalf("replayed author = %q", authors)
			}
			if base := testGit(t, scratch, "rev-parse", "HEAD^"); base != onto {
				t.Fatalf("replay base = %s, want %s", base, onto)
			}
			if testGit(t, work, "rev-parse", "HEAD") != tip || testGit(t, r.Top, "rev-parse", "HEAD") != onto {
				t.Fatal("replay changed a source ref")
			}
		})
	}
}
