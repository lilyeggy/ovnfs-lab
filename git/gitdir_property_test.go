package git

// Properties of the submodule gitfile rules (fixes bd65893 and e6e67e0:
// submodule gitfiles kept per checkout, absorbed submodules given private git
// directories). ModuleDir decides, from physical paths alone, whether a
// nested repository is an absorbed submodule whose git directory must be
// copied privately; ParseGitfile/Gitfile are the naming contract around it.

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func gdModuleNames(rng *rand.Rand) string {
	parts := []string{"a", "b", "sub", "x.y", "d e", "UPPER"}
	var b strings.Builder
	for i := 0; i < 1+rng.Intn(4); i++ {
		if i > 0 {
			b.WriteByte('/')
		}
		b.WriteString(parts[rng.Intn(len(parts))])
	}
	return b.String()
}

func TestModuleDirRecognizesOnlyAbsorbedModules(t *testing.T) {
	root := t.TempDir()
	r := &Repo{Top: root, GitDir: filepath.Join(root, ".git"), CommonDir: filepath.Join(root, ".git")}
	rng := rand.New(rand.NewSource(3137))
	for i := 0; i < 500; i++ {
		name := gdModuleNames(rng)
		gitdir := filepath.Join(root, ".git", "modules", filepath.FromSlash(name))
		if err := os.MkdirAll(gitdir, 0o755); err != nil {
			t.Fatal(err)
		}
		sub := &Repo{Top: filepath.Join(root, filepath.FromSlash(name)), GitDir: gitdir, CommonDir: gitdir}
		if got, want := r.ModuleDir(sub), "modules/"+name; got != want {
			t.Fatalf("case %d: ModuleDir(%q) = %q, want %q", i, name, got, want)
		}
		// The answer is a property of the physical path, not of how the
		// caller spelled it: a syntactic detour resolves to the same module.
		detour := gitdir + string(filepath.Separator) + ".." + string(filepath.Separator) + filepath.Base(gitdir)
		sub.GitDir, sub.CommonDir = detour, detour
		if got, want := r.ModuleDir(sub), "modules/"+name; got != want {
			t.Fatalf("case %d: ModuleDir(%q) = %q on detour, want %q", i, name, got, want)
		}
		// A linked worktree (git dir != common dir) is never an absorbed
		// module, even when it lives under modules/.
		sub.CommonDir = filepath.Join(gitdir, "..", "..", "worktrees")
		if got := r.ModuleDir(sub); got != "" {
			t.Fatalf("case %d: linked worktree classified as module %q", i, got)
		}
		// Nor is a nested repository outside the modules tree.
		outside := filepath.Join(root, filepath.FromSlash(name), ".git")
		if err := os.MkdirAll(outside, 0o755); err != nil {
			t.Fatal(err)
		}
		sub.GitDir, sub.CommonDir = outside, outside
		if got := r.ModuleDir(sub); got != "" {
			t.Fatalf("case %d: outside repository classified as module %q", i, got)
		}
	}
}

func TestGitfileRoundTrip(t *testing.T) {
	rng := rand.New(rand.NewSource(3143))
	alphabet := []string{"a", "/", ".", " ", "é", "-", "\\"}
	bad := []string{"", "not a gitfile", "gitdir:", "gitdir: ", "gitdir: \n", "\n"}
	for _, in := range bad {
		if _, ok := ParseGitfile([]byte(in)); ok {
			t.Fatalf("ParseGitfile(%q) accepted a non-gitfile", in)
		}
	}
	for i := 0; i < 2000; i++ {
		var b strings.Builder
		for j := 0; j < 1+rng.Intn(12); j++ {
			b.WriteString(alphabet[rng.Intn(len(alphabet))])
		}
		path := b.String()
		content, err := Gitfile(path)
		if err != nil {
			if strings.ContainsAny(path, "\r\n") {
				continue
			}
			t.Fatalf("case %d: Gitfile(%q): %v", i, path, err)
		}
		got, ok := ParseGitfile(content)
		if !ok || got != path {
			t.Fatalf("case %d: round trip %q -> %q, %v", i, path, got, ok)
		}
		// CRLF and a second line do not change the target; git reads the
		// first line and strips one carriage return.
		extended := append([]byte("\r\ncomment\n"), content...)
		if got, ok := ParseGitfile(extended); ok {
			t.Fatalf("case %d: leading newline content accepted as %q", i, got)
		}
		withTail := append(append([]byte{}, content...), "ignored\n"...)
		if got, ok := ParseGitfile(withTail); !ok || got != path {
			t.Fatalf("case %d: trailing line changed target %q", i, got)
		}
	}
	for _, in := range []string{"gitdir: /x\r\n", "gitdir: /x\n\n", "gitdir: /x\nignored"} {
		got, ok := ParseGitfile([]byte(in))
		if !ok || got != "/x" {
			t.Fatalf("ParseGitfile(%q) = %q, %v", in, got, ok)
		}
	}
	_ = fmt.Sprint // keep fmt for failure messages above
}
