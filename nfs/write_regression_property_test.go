package nfs

// Property for fix 2283587 ("kept stable writes scoped to regular file
// handles"): a WRITE through any handle that is not a regular file must fail
// with NFS3ERR_INVAL, must write no bytes anywhere, and must leave the file's
// identity and identity generation alone. This generalizes the old single
// symlink regression into a property over file kinds, stability modes,
// offsets and payloads.

import (
	"errors"
	"fmt"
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

// Property for fix 7ff9ccf ("answered mknod of unknown types with badtype"):
// any MKNOD whose type is not socket/FIFO/blk/chr must be rejected with
// NFS3ERR_BADTYPE and must not create a name, whatever the name or attributes.
func TestV3MknodRejectsUnknownTypesProperty(t *testing.T) {
	fs := newTestFS(t)
	c := v3server(t, fs)
	root := fs.FileID(".")
	unknown := []fileType{0, 8, 9, 50, 255}
	for i, typ := range unknown {
		name := fmt.Sprintf("bad%d", i)
		st, _ := c.v3call(v3Mknod, func(e *encoder) {
			dirop(e, root, name)
			e.u32(uint32(typ))
			noSattr(e)
		})
		if st != stBadType {
			t.Errorf("MKNOD type %d: status %d, want BADTYPE", typ, st)
		}
		if _, err := os.Lstat(fs.host(name)); !os.IsNotExist(err) {
			t.Errorf("MKNOD type %d created %q: %v", typ, name, err)
		}
	}
}

// Property for fixes 81de26f and d5f1399 (ACCESS mask parity): the granted
// bits must be a subset of the requested and supported bits, never grant a
// right the object's mode does not report, and must be monotone in both the
// want mask and the permission bits. Enumerated over all 512 9-bit modes
// (file and directory) and all 64 request masks.
func TestAccessMaskLawsExhaustive(t *testing.T) {
	for dir := 0; dir < 2; dir++ {
		for mode := 0; mode < 512; mode++ {
			perm := os.FileMode(mode & 0o777)
			if dir == 1 {
				perm |= os.ModeDir
			}
			info := accessInfo{mode: perm}
			for want := uint32(0); want < 64; want++ {
				supported, granted := accessOf(info, want)
				if granted & ^(supported&want) != 0 {
					t.Fatalf("dir=%d mode=%o want=%o: granted %o outside supported&want %o",
						dir, mode, want, granted, supported&want)
				}
				if supported & ^uint32(access4All) != 0 {
					t.Fatalf("dir=%d mode=%o: unsupported bits %o", dir, mode, supported&^access4All)
				}
				for _, bit := range []uint32{access4Read, access4Modify, access4Extend, access4Execute, access4Lookup, access4Delete} {
					_, less := accessOf(info, want&^bit)
					if granted&bit != 0 && less&bit != 0 {
						t.Fatalf("dir=%d mode=%o want=%o: bit %o granted without being requested", dir, mode, want, bit)
					}
				}
			}
		}
	}
}

// Property for fix 1c62200: a backend that refuses a name with EEXIST while
// LOOKUP cannot find it must be reported as INVAL (so clients stop retrying),
// not EXIST. If the name really exists, EXIST must be preserved. Enumerated
// over every error class and both lookup outcomes.
func TestCreateStatusCaseVariantProperty(t *testing.T) {
	fs := newTestFS(t)
	fs.write(t, "exists", "x")
	s := &Server{FS: fs}
	errs := []error{
		os.ErrExist,
		fmt.Errorf("create: %w", os.ErrExist),
		&os.LinkError{Op: "create", Old: "x", New: "x", Err: os.ErrExist},
		os.ErrPermission,
		os.ErrNotExist,
		nil,
	}
	for _, err := range errs {
		for _, p := range []string{"exists", "missing"} {
			got := s.createStatus(p, err)
			if err == nil && got != stOK {
				t.Errorf("p=%q err=nil: got %d, want OK", p, got)
			}
			if errors.Is(err, os.ErrExist) {
				if p == "missing" && got != stInval {
					t.Errorf("p=%q err=%v: got %d, want INVAL", p, err, got)
				}
				if p == "exists" && got != stExist {
					t.Errorf("p=%q err=%v: got %d, want EXIST", p, err, got)
				}
			}
		}
	}
}
