package kfs

import (
	"os"
	"testing"
	"time"
)

func BenchmarkReqAppend(b *testing.B) {
	r := Req{Op: OpLookup, UID: 1000, GID: 1000, ID: 42}
	buf := make([]byte, 0, ReqSize)
	b.SetBytes(ReqSize)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		buf = r.append(buf[:0])
	}
}

func BenchmarkReqDecode(b *testing.B) {
	r := Req{Op: OpLookup, UID: 1000, GID: 1000, ID: 42}
	raw := r.append(nil)
	var out Req
	b.SetBytes(int64(len(raw)))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if err := out.decode(raw); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkAttrAppend(b *testing.B) {
	a := Attr{ID: 42, Size: 1 << 20, Blocks: 2048, MtimeNs: 1700000000123456789, CtimeNs: 1700000000123456789, Mode: 0o100644, Nlink: 1, UID: 1000, GID: 1000}
	buf := make([]byte, 0, AttrSize)
	b.SetBytes(AttrSize)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		buf = a.append(buf[:0])
	}
}

func BenchmarkAttrDecode(b *testing.B) {
	a := Attr{ID: 42, Size: 1 << 20, Blocks: 2048, MtimeNs: 1700000000123456789, CtimeNs: 1700000000123456789, Mode: 0o100644, Nlink: 1, UID: 1000, GID: 1000}
	raw := a.append(nil)
	var out Attr
	b.SetBytes(int64(len(raw)))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if err := out.decode(raw); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkDirentRoundTrip(b *testing.B) {
	d := Dirent{Attr: Attr{ID: 7, Size: 42, Mode: 0o100644}, Name: "some-file-name.go"}
	raw := d.append(nil)
	var out Dirent
	b.SetBytes(int64(len(raw)))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if n, err := out.decode(raw); err != nil || n != len(raw) {
			b.Fatalf("decode: %d, %v", n, err)
		}
	}
}

func BenchmarkSplitCompound(b *testing.B) {
	sub := make([]byte, ReqSize)
	(&Req{Op: OpGetattr, ID: 2}).append(sub)
	body := make([]byte, 0, 16*(len(sub)+4))
	for range 16 {
		body = le.AppendUint32(body, uint32(len(sub)))
		body = append(body, sub...)
	}
	b.SetBytes(int64(len(body)))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		subs, ok := splitCompound(body)
		if !ok || len(subs) != 16 {
			b.Fatal("bad split")
		}
	}
}

func BenchmarkMaxReply(b *testing.B) {
	req := (&Req{Op: OpRead, ID: 2}).append(nil)
	req = append(req, le.AppendUint32(le.AppendUint32(le.AppendUint64(nil, 0), 4096), 0)...)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = maxReply(req)
	}
}

func BenchmarkLinuxMode(b *testing.B) {
	modes := []os.FileMode{0o755 | os.ModeDir, 0o777 | os.ModeSymlink, 0o644, 0o4755, 0o644 | os.ModeNamedPipe}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = linuxMode(modes[i%len(modes)])
	}
}

func BenchmarkFileMode(b *testing.B) {
	bits := []uint32{sIFDIR | 0o755, sIFLNK | 0o777, sIFREG | 0o644, 0o4755}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = fileMode(bits[i%len(bits)])
	}
}

func BenchmarkNameOf(b *testing.B) {
	name := []byte("a-longish-file-name-0123456789.go")
	b.SetBytes(int64(len(name)))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := nameOf(name); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkAttrOf(b *testing.B) {
	mtime := time.Unix(1_700_000_000, 123456789)
	f := benchFileInfo{info: &mtime}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = attrOf(42, f)
	}
}

type benchFileInfo struct{ info *time.Time }

func (b benchFileInfo) Name() string       { return "f" }
func (b benchFileInfo) Size() int64        { return 1 << 20 }
func (b benchFileInfo) Mode() os.FileMode  { return 0o644 }
func (b benchFileInfo) ModTime() time.Time { return *b.info }
func (b benchFileInfo) IsDir() bool        { return false }
func (b benchFileInfo) Sys() any           { return nil }
