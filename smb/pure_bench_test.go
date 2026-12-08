package smb

import (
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
