package smb

import (
	"fmt"
	"os"
	"testing"
	"time"
)

func BenchmarkSmbPath(b *testing.B) {
	const p = `dir\sub\file.txt`
	b.SetBytes(int64(len(p)))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, st := smbPath(p); st != statusSuccess {
			b.Fatal("bad path")
		}
	}
}

func BenchmarkHeaderRoundTrip(b *testing.B) {
	h := header{CreditCharge: 1, Command: cmdRead, Credits: 8, MessageID: 42, TreeID: 7, SessionID: 99}
	raw := h.appendTo(nil)
	b.SetBytes(int64(len(raw)))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := decodeHeader(raw); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkExpandAccess(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = expandAccess(0x80000000 | accessReadData)
	}
}

func BenchmarkShareCompatible(b *testing.B) {
	o := &open{access: accessReadData | accessWriteData, shareAccess: 7, options: 0, deleteOnClose: false}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if !shareCompatible(accessReadData, 7, o) {
			b.Fatal("not compatible")
		}
	}
}

func BenchmarkDosWildcardMatch(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if !dosWildcardMatch("*.go", "some_file_name.go") {
			b.Fatal("no match")
		}
	}
}

func BenchmarkUTF16Append(b *testing.B) {
	const s = "a long-ish file name with emoji 🚀 and more"
	b.ReportAllocs()
	b.SetBytes(int64(utf16Len(s)))
	for i := 0; i < b.N; i++ {
		_ = utf16Append(nil, s)
	}
}

func BenchmarkUTF16Decode(b *testing.B) {
	const s = "a long-ish file name with emoji 🚀 and more"
	raw := utf16Append(nil, s)
	b.SetBytes(int64(len(raw)))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if utf16Decode(raw) != s {
			b.Fatal("bad decode")
		}
	}
}

type benchInfo struct{ mod time.Time }

func (b benchInfo) Name() string       { return "f" }
func (b benchInfo) Size() int64        { return 12345 }
func (b benchInfo) Mode() os.FileMode  { return 0o644 }
func (b benchInfo) ModTime() time.Time { return b.mod }
func (b benchInfo) IsDir() bool        { return false }
func (b benchInfo) Sys() any           { return nil }

func BenchmarkDirectoryEntry(b *testing.B) {
	c := &conn{}
	info := benchInfo{mod: time.Unix(1_700_000_000, 0)}
	e := dirEntry{name: "file.go", path: "dir/file.go"}
	dst := make([]byte, 0, 256)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		dst = appendDirectoryEntry(c, dst[:0], 37, e, info, 0, 42)
	}
}

func BenchmarkDirectoryResponse(b *testing.B) {
	data := make([]byte, 4096)
	b.SetBytes(int64(len(data) + 8))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = directoryResponse(data)
	}
}

func BenchmarkUTF16AppendASCII(b *testing.B) {
	const s = "src/pkg/file.go"
	b.ReportAllocs()
	b.SetBytes(int64(utf16Len(s)))
	for i := 0; i < b.N; i++ {
		_ = utf16Append(nil, s)
	}
}

// benchDirectoryEntries prepares n directory names as a listing would hand
// them to the encoder.
func benchDirectoryEntries(n int) ([]dirEntry, []os.FileInfo) {
	entries := make([]dirEntry, n)
	infos := make([]os.FileInfo, n)
	info := benchInfo{mod: time.Unix(1_700_000_000, 0)}
	for i := range n {
		name := fmt.Sprintf("file-%05d.go", i)
		entries[i] = dirEntry{name: name, path: "dir/" + name}
		infos[i] = info
	}
	return entries, infos
}

// BenchmarkDirectoryEntries encodes a whole directory listing for the two
// hot information classes: 12 (names only) and 37 (per-entry metadata).
func BenchmarkDirectoryEntries(b *testing.B) {
	for _, n := range []int{1000, 10000} {
		entries, infos := benchDirectoryEntries(n)
		for _, class := range []byte{12, 37} {
			b.Run(fmt.Sprintf("n=%d/class=%d", n, class), func(b *testing.B) {
				c := &conn{}
				dst := make([]byte, 0, n*128)
				b.SetBytes(int64(n * 64))
				b.ReportAllocs()
				for range b.N {
					dst = dst[:0]
					for i, e := range entries {
						dst = appendDirectoryEntry(c, dst, class, e, infos[i], uint32(i+1), uint64(i+42))
					}
					if len(dst) == 0 {
						b.Fatal("empty listing")
					}
				}
			})
		}
	}
}

// BenchmarkSmbPathBatch converts n SMB paths as one request each would.
func BenchmarkSmbPathBatch(b *testing.B) {
	for _, n := range []int{1000, 10000} {
		paths := make([]string, n)
		for i := range paths {
			paths[i] = fmt.Sprintf(`pkg%03d\src\file-%05d.go`, i/100, i)
		}
		b.Run(fmt.Sprintf("n=%d", n), func(b *testing.B) {
			b.SetBytes(int64(n * 32))
			b.ReportAllocs()
			for range b.N {
				for _, p := range paths {
					if _, st := smbPath(p); st != statusSuccess {
						b.Fatal("bad path")
					}
				}
			}
		})
	}
}

// BenchmarkUTF16LenASCII is the common case: a plain file name.
func BenchmarkUTF16LenASCII(b *testing.B) {
	const s = "src/pkg/some-file-name.go"
	b.ReportAllocs()
	for range b.N {
		if utf16Len(s) != 2*len(s) {
			b.Fatal("bad length")
		}
	}
}

// BenchmarkUTF16DecodeASCII measures a request path, which is almost always
// ASCII even though the codec must accept any UTF-16.
func BenchmarkUTF16DecodeASCII(b *testing.B) {
	const s = "src/pkg/some-file-name.go"
	raw := utf16Append(make([]byte, 0, 2*len(s)), s)
	b.SetBytes(int64(len(raw)))
	b.ReportAllocs()
	for range b.N {
		if utf16Decode(raw) != s {
			b.Fatal("bad decode")
		}
	}
}
