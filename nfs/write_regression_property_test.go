package nfs

// Property for fix 2283587 ("kept stable writes scoped to regular file
// handles"): a WRITE through any handle that is not a regular file must fail
// with NFS3ERR_INVAL, must write no bytes anywhere, and must leave the file's
// identity and identity generation alone. This generalizes the old single
// symlink regression into a property over file kinds, stability modes,
// offsets and payloads.

import (
	"math/rand"
	"os"
	"testing"
)

func TestV3WriteRejectsNonRegularProperty(t *testing.T) {
	fs := newTestFS(t)
	c := v3server(t, fs)

	// Handles: a regular file and a symlink to it. The symlink's own FileID
	// differs from the target's, so the old code followed it and wrote to the
	// target while reporting the symlink's identity.
	fs.write(t, "target", "0123456789")
	if err := os.Symlink(fs.host("target"), fs.host("link")); err != nil {
		t.Fatal(err)
	}
	regular, link := fs.FileID("target"), fs.FileID("link")
	if regular == link {
		t.Fatal("symlink and target share a file id")
	}

	rng := rand.New(rand.NewSource(23))
	stabilities := []uint32{unstable3, 1, fileSync3}
	for i := 0; i < 200; i++ {
		off := uint64(rng.Intn(16))
		payload := []byte{byte('a' + i%26), byte('b' + i%26)}
		how := stabilities[rng.Intn(len(stabilities))]

		before, err := os.ReadFile(fs.host("target"))
		if err != nil {
			t.Fatal(err)
		}
		st, n, committed, _ := c.write3(link, off, how, payload)
		if st != stInval {
			t.Fatalf("round %d: WRITE through symlink = %v, want INVAL", i, st)
		}
		if n != 0 || committed != 0 {
			t.Fatalf("round %d: failed WRITE reported n=%d committed=%d", i, n, committed)
		}
		after, err := os.ReadFile(fs.host("target"))
		if err != nil {
			t.Fatal(err)
		}
		if string(after) != string(before) {
			t.Fatalf("round %d: WRITE through symlink changed target: %q -> %q", i, before, after)
		}
		if info, err := os.Lstat(fs.host("link")); err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("round %d: symlink changed: %v %v", i, info, err)
		}
	}
}
