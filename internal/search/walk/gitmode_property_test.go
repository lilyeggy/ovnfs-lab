package walk

// Deterministic properties for 36da051 ("limited git discovery to repository
// markers"). The three GitModes must partition the same entry space:
//
//   - Hidden=false prunes every dot-prefixed name whatever the mode;
//   - SkipGit omits .git and its whole contents;
//   - ListGit reports the .git entry itself and never descends into it;
//   - WalkGit treats .git like any other directory;
//   - a .git file (gitfile) is a leaf in every mode.
//
// Walk and both Collect orders must agree, which paths() checks.

import (
	"slices"
	"testing"
)

// TestGitModePartitionProperty checks the modes on a tree holding a .git
// directory, a gitfile, a hidden file and an ordinary subtree.
func TestGitModePartitionProperty(t *testing.T) {
	root := makeTree(t,
		".git/",
		".git/HEAD=ref: refs/heads/main\n",
		".git/config=[core]\n",
		".git/objects/",
		".git/objects/ab=loose object\n",
		".gitfile=gitdir: elsewhere\n",
		".hidden=secret\n",
		"a/",
		"a/f=one\n",
		"a/.dot=two\n",
	)
	ordinary := []string{"a", "a/f"}
	withGitFile := []string{".gitfile", ".hidden", "a", "a/.dot", "a/f"}
	withGitDir := append(slices.Clone(withGitFile), ".git")
	withGitTree := append(slices.Clone(withGitDir), ".git/HEAD", ".git/config", ".git/objects", ".git/objects/ab")
	cases := []struct {
		hidden bool
		mode   GitMode
		want   []string
	}{
		{false, WalkGit, ordinary},
		{false, SkipGit, ordinary},
		{false, ListGit, ordinary},
		{true, WalkGit, withGitTree},
		{true, SkipGit, withGitFile},
		{true, ListGit, withGitDir},
	}
	for _, tc := range cases {
		opts := Options{Hidden: tc.hidden, Git: tc.mode, Workers: 1}
		got := paths(t, root, opts)
		want := slices.Clone(tc.want)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Fatalf("Hidden=%v Git=%d: got %q, want %q", tc.hidden, tc.mode, got, want)
		}
	}
}

// TestGitModeListNeverDescendsProperty checks that ListGit reports exactly the
// .git entry of each repository and no name below it, at every depth. A walk
// that descended into one would scan object stores and follow gitfile
// pointers.
func TestGitModeListNeverDescendsProperty(t *testing.T) {
	root := makeTree(t,
		"top/",
		"top/mod/",
		"top/mod/.git/",
		"top/mod/.git/objects/x=o",
		"top/mod/file=f",
		"nested/",
		"nested/.git=gitdir: x\n",
	)
	got := paths(t, root, Options{Hidden: true, Git: ListGit, Workers: 1})
	want := []string{"nested", "nested/.git", "top", "top/mod", "top/mod/.git", "top/mod/file"}
	if !slices.Equal(got, want) {
		t.Fatalf("ListGit = %q, want %q", got, want)
	}
	for _, p := range got {
		if len(p) > len("top/mod/.git") && p[:len("top/mod/.git")+1] == "top/mod/.git/" {
			t.Fatalf("ListGit descended into %q", p)
		}
	}
}
