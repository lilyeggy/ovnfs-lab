//go:build linux

package fuse

// Pure FUSE attribute properties:
//  85f30cb  every node of a non-root daemon is owned by the daemon's uid/gid;
//  d92bf85  protocol identities are kept in kernel attributes;
//  38c9ce7  symlinks to directories are reported as directories on Windows.
// The tests operate on the attribute conversion helpers, never on a mount.

import (
	"math/rand"
	"os"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
	"time"

	gofuse "github.com/hanwen/go-fuse/v2/fuse"
	"github.com/stencil-hq/ovnfs/internal/unixstat"
)

// attrTestInfo is a FileInfo with controllable mode, size, mtime and owner.
type attrTestInfo struct {
	name  string
	size  int64
	mode  os.FileMode
	mod   time.Time
	nlink uint32
	uid   uint32
	gid   uint32
	rdev  uint32
}

func (i attrTestInfo) Name() string       { return i.name }
func (i attrTestInfo) Size() int64        { return i.size }
func (i attrTestInfo) Mode() os.FileMode  { return i.mode }
func (i attrTestInfo) ModTime() time.Time { return i.mod }
func (i attrTestInfo) IsDir() bool        { return i.mode.IsDir() }
func (i attrTestInfo) Sys() any {
	return unixstat.Info{Nlink: i.nlink, UID: i.uid, GID: i.gid, Major: i.rdev >> 8, Minor: i.rdev & 0xff}
}

type testStat struct {
	uid, gid, nlink, rdev uint32
}

func TestFUSEOwnerAndModeProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(0x46555345))
	mod := time.Unix(1_700_000_000, 123456789)
	kinds := []os.FileMode{0, os.ModeDir, os.ModeSymlink, os.ModeNamedPipe, os.ModeSocket, os.ModeCharDevice, os.ModeDevice}
	for i := 0; i < 300; i++ {
		mode := kinds[rng.Intn(len(kinds))] | os.FileMode(rng.Intn(1<<12))
		info := attrTestInfo{
			name:  "n",
			size:  int64(rng.Intn(1 << 20)),
			mode:  mode,
			mod:   mod,
			nlink: uint32(1 + rng.Intn(5)),
			uid:   uint32(rng.Intn(1 << 20)),
			gid:   uint32(rng.Intn(1 << 20)),
			rdev:  uint32(rng.Intn(1 << 20)),
		}
		for _, root := range []bool{false, true} {
			ino := uint64(1 + rng.Intn(1<<30))
			if root {
				ino = rootID
			}
			x := &exportFS{uid: 5000, gid: 6000, chown: false}
			var a gofuse.Attr
			x.fill(&a, ino, info)
			if a.Ino != ino {
				t.Fatalf("inode %d became %d", ino, a.Ino)
			}
			if a.Mode&syscall.S_IFMT != unixMode(info.Mode())&syscall.S_IFMT {
				t.Fatalf("mode %o -> %o lost its type", info.Mode(), a.Mode)
			}
			wantPerm := uint32(info.Mode() & (os.ModePerm | os.ModeSetuid | os.ModeSetgid | os.ModeSticky))
			if a.Mode&0o7777 != wantPerm {
				t.Fatalf("mode %o -> %o lost its permission bits", info.Mode(), a.Mode)
			}
			if a.Uid != 5000 || a.Gid != 6000 {
				t.Fatalf("non-root daemon reported owner %d/%d", a.Uid, a.Gid)
			}
			wantRdev := uint32(unix.Mkdev(info.rdev>>8, info.rdev&0xff))
			if a.Nlink != info.nlink || a.Rdev != wantRdev {
				t.Fatalf("identity lost: nlink %d rdev %d, want %d/%d", a.Nlink, a.Rdev, info.nlink, wantRdev)
			}
			if info.size > 0 && (a.Size != uint64(info.size) || a.Blocks != (uint64(info.size)+511)/512) {
				t.Fatalf("size %d -> %d blocks %d", info.size, a.Size, a.Blocks)
			}
			if a.Mtime != uint64(mod.Unix()) {
				t.Fatalf("mtime %d, want %d", a.Mtime, mod.Unix())
			}
			// Root and a root daemon are the only cases that expose the
			// source file's owner.
			x.chown = true
			x.fill(&a, ino, info)
			if root {
				if a.Uid != 5000 || a.Gid != 6000 {
					t.Fatalf("root inode owner %d/%d", a.Uid, a.Gid)
				}
			} else if a.Uid != info.uid || a.Gid != info.gid {
				t.Fatalf("root daemon owner %d/%d, want %d/%d", a.Uid, a.Gid, info.uid, info.gid)
			}
		}
	}
}

func TestFUSEAttrTTLLaws(t *testing.T) {
	for _, nlink := range []uint32{0, 1, 2, 100} {
		for _, typ := range []uint32{syscall.S_IFREG, syscall.S_IFDIR, syscall.S_IFLNK} {
			a := &gofuse.Attr{Mode: typ | 0o644, Nlink: nlink}
			got := attrTTL(a)
			if typ == syscall.S_IFREG && nlink > 1 {
				if got != 0 {
					t.Errorf("hard-linked file cached for %v", got)
				}
			} else if got != TTL {
				t.Errorf("%o nlink=%d cached for %v, want %v", typ, nlink, got, TTL)
			}
		}
	}
}

func TestFUSEModeRoundTripProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(0x4d4f4445))
	kinds := []os.FileMode{0, os.ModeDir, os.ModeSymlink, os.ModeNamedPipe, os.ModeSocket, os.ModeCharDevice, os.ModeDevice}
	for i := 0; i < 300; i++ {
		want := kinds[rng.Intn(len(kinds))] | os.FileMode(rng.Intn(1<<12))
		mode := unixMode(want)
		got := fileMode(mode)
		if got != want.Perm()|want&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) {
			t.Fatalf("mode %o -> %o -> %o", want, mode, got)
		}
	}
}
