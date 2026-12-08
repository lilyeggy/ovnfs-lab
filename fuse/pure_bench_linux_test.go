//go:build linux

package fuse

import (
	"os"
	"testing"
	"time"

	gofuse "github.com/hanwen/go-fuse/v2/fuse"
)

func BenchmarkFuseUnixMode(b *testing.B) {
	modes := []os.FileMode{0o755 | os.ModeDir, 0o777 | os.ModeSymlink, 0o644, 0o4755, 0o644 | os.ModeNamedPipe}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = unixMode(modes[i%len(modes)])
	}
}

func BenchmarkFuseFileMode(b *testing.B) {
	modes := []uint32{0o040000 | 0o755, 0o120000 | 0o777, 0o100000 | 0o644, 0o100000 | 0o4755}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = fileMode(modes[i%len(modes)])
	}
}

func BenchmarkFuseErrno(b *testing.B) {
	errs := []error{nil, os.ErrNotExist, os.ErrPermission, os.ErrExist, os.ErrInvalid, &os.PathError{Op: "open", Path: "x", Err: os.ErrNotExist}}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = errno(errs[i%len(errs)])
	}
}

func BenchmarkFuseAttrTTL(b *testing.B) {
	a := &gofuse.Attr{Mode: 0o100644, Size: 42, Mtime: 1.7e9, Nlink: 1}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = attrTTL(a)
	}
}

func BenchmarkFuseFillAttr(b *testing.B) {
	x := &exportFS{}
	info := benchFileInfo{mod: time.Unix(1_700_000_000, 123456789)}
	var a gofuse.Attr
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		x.fill(&a, 42, info)
	}
}

type benchFileInfo struct{ mod time.Time }

func (b benchFileInfo) Name() string       { return "f" }
func (b benchFileInfo) Size() int64        { return 1 << 20 }
func (b benchFileInfo) Mode() os.FileMode  { return 0o644 }
func (b benchFileInfo) ModTime() time.Time { return b.mod }
func (b benchFileInfo) IsDir() bool        { return false }
func (b benchFileInfo) Sys() any           { return nil }
