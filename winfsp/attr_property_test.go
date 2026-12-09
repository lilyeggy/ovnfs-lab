//go:build windows

package winfsp

// Pure WinFsp path/attribute properties for d92bf85 and 38c9ce7: driver names
// become the same export paths as SMB names, a name's parent is its directory,
// and directory links carry the directory attribute. No mounted drive is used.

import (
	"math/rand"
	"os"
	"path"
	"strings"
	"testing"
	"time"

	"github.com/stencil-hq/ovnfs/ntinfo"
	gowinfsp "github.com/winfsp/go-winfsp"
)

type attrTestInfo struct {
	os.FileInfo
	dirLink bool
	perm    os.FileMode
}

func (i attrTestInfo) Mode() os.FileMode  { return i.perm }
func (i attrTestInfo) LinksToDir() bool   { return i.dirLink }
func (i attrTestInfo) IsDir() bool        { return i.perm.IsDir() }
func (i attrTestInfo) Size() int64        { return 1024 }
func (i attrTestInfo) Sys() any           { return nil }
func (i attrTestInfo) ModTime() time.Time { return time.Unix(1_700_000_000, 0) }

func TestWinFSPPathProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(0x57494e46))
	parts := []string{"alpha", "src", "dir", "file.go"}
	for i := 0; i < 200; i++ {
		depth := 1 + rng.Intn(len(parts))
		p := strings.Join(parts[:depth], "/")
		winName := `\` + strings.ReplaceAll(p, "/", `\`)
		if got := exportPath(winName); got != p {
			t.Fatalf("exportPath(%q) = %q, want %q", winName, got, p)
		}
		if got := parent(p); got != path.Dir(p) && path.Dir(p) != "." {
			t.Fatalf("parent(%q) = %q, want %q", p, got, path.Dir(p))
		}
		if path.Dir(p) == "." && parent(p) != "" {
			t.Fatalf("parent(%q) = %q, want empty", p, parent(p))
		}
	}
}

func TestWinFSPAttributesProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(0x41545452))
	for i := 0; i < 200; i++ {
		mode := os.FileMode(rng.Intn(1 << 12))
		if i%3 == 0 {
			mode |= os.ModeDir
		}
		if i%4 == 0 {
			mode |= os.ModeSymlink
		}
		dirLink := mode&os.ModeSymlink != 0 && i%5 == 0
		info := attrTestInfo{perm: mode, dirLink: dirLink}
		want := ntinfo.Attributes(info)
		const fileAttr, dirAttr, reparse = 0x20, 0x10, 0x400
		if want&dirAttr != 0 != (mode.IsDir() || dirLink) {
			t.Fatalf("mode %o dirLink %v: directory attribute %v", mode, dirLink, want&dirAttr != 0)
		}
		if want&reparse != 0 != (mode&os.ModeSymlink != 0) {
			t.Fatalf("mode %o: reparse attribute %v", mode, want&reparse != 0)
		}
		if want&reparse != 0 && dirLink && want&dirAttr == 0 {
			t.Fatalf("directory symlink mode %o lost its directory attribute", mode)
		}
		if want&fileAttr != 0 && want&dirAttr != 0 {
			t.Fatalf("mode %o is both file and directory", mode)
		}
		var out gowinfsp.FSP_FSCTL_FILE_INFO
		fill(&out, 42, info)
		if out.FileAttributes != want || out.IndexNumber != 42 {
			t.Fatalf("fill: attributes %#x inode %d", out.FileAttributes, out.IndexNumber)
		}
		if out.FileSize != 1024 && !info.IsDir() {
			t.Fatalf("file size %d", out.FileSize)
		}
		if mode&os.ModeSymlink != 0 && out.ReparseTag != ntinfo.ReparseTagSymlink {
			t.Fatalf("symlink reparse tag %#x", out.ReparseTag)
		}
	}
}
