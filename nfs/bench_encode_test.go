package nfs

import (
	"fmt"
	"math"
	"os"
	"testing"
	"time"
)

// BenchmarkFattr3 encodes n attribute replies into one growing result, as a
// READDIRPLUS page does.
func BenchmarkFattr3(b *testing.B) {
	a := attrs{typ: typeReg, mode: 0o644, nlink: 1, uid: 501, gid: 20,
		size: 12345, fileid: 42, mtime: time.Unix(1_700_000_000, 0)}
	for _, n := range []int{1000, 10000} {
		b.Run(fmt.Sprintf("n=%d", n), func(b *testing.B) {
			e := &encoder{buf: make([]byte, 0, n*84)}
			b.SetBytes(int64(n * 84))
			b.ReportAllocs()
			for range b.N {
				e.buf = e.buf[:0]
				for range n {
					fattr3(e, &a)
				}
			}
		})
	}
}

// BenchmarkAttrsOf builds n attrs from FileInfo, the per-entry cost of an
// attribute reply before it is encoded.
func BenchmarkAttrsOf(b *testing.B) {
	f, err := os.CreateTemp(b.TempDir(), "f")
	if err != nil {
		b.Fatal(err)
	}
	f.Close()
	info, err := os.Lstat(f.Name())
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for range b.N {
		_ = attrsOf(42, info)
	}
}

// BenchmarkReaddirEntries encodes whole READDIR (plus false) and READDIRPLUS
// pages of n entries into a reusable reply buffer.
func BenchmarkReaddirEntries(b *testing.B) {
	fs := newTestFS(b)
	s := &Server{FS: fs}
	for _, n := range []int{1000, 10000} {
		names := make([]string, n)
		for i := range names {
			names[i] = fmt.Sprintf("file-%05d.go", i)
		}
		for _, plus := range []bool{false, true} {
			b.Run(fmt.Sprintf("n=%d/plus=%v", n, plus), func(b *testing.B) {
				r := dirReply3{s: s, plus: plus, base: 0, maxcount: math.MaxUint32, dircount: math.MaxUint32}
				r.res = &encoder{buf: make([]byte, 0, n*160)}
				b.SetBytes(int64(n * 100))
				b.ReportAllocs()
				for range b.N {
					r.res.buf = r.res.buf[:0]
					r.n, r.dirBytes = 0, 0
					a := attrs{typ: typeReg, mode: 0o644, nlink: 1, size: 12345, mtime: time.Unix(1_700_000_000, 0)}
					for i, name := range names {
						a.fileid = uint64(i + 42)
						if !r.add(name, uint64(i+3), a.fileid, &a) {
							b.Fatalf("entry %d did not fit", i)
						}
					}
				}
			})
		}
	}
}
