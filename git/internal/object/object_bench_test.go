package object

import (
	"bytes"
	"compress/zlib"
	"strings"
	"testing"
)

// Fixtures are built once per benchmark, outside the timed loop.

func benchID(f Format, seed byte) ID {
	id := ID{format: f}
	for i := range f.Size() {
		id.raw[i] = byte(seed + byte(i))
	}
	return id
}

func benchTreeBytes(f Format, n int) []byte {
	seed := benchID(f, 1)
	id := seed.raw[:f.Size()]
	var b []byte
	for i := range n {
		name := "file-" + strings.Repeat("x", i%7)
		b = append(b, "100644 "...)
		b = append(b, name...)
		b = append(b, 0)
		b = append(b, id...)
	}
	return b
}

func BenchmarkHashObject(b *testing.B) {
	for _, f := range []Format{SHA1, SHA256} {
		b.Run(f.String(), func(b *testing.B) {
			data := bytes.Repeat([]byte("benchmark object payload\n"), 16) // 400 B
			b.SetBytes(int64(len(data)))
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				sinkID = Hash(f, Blob, data)
			}
		})
	}
}

var sinkID ID

func BenchmarkParseID(b *testing.B) {
	s := benchID(SHA1, 3).String()
	b.SetBytes(int64(len(s)))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		sinkID, _ = ParseID(s)
	}
}

func BenchmarkEncodeTree(b *testing.B) {
	const n = 64
	entries := make([]TreeEntry, n)
	for i := range entries {
		entries[i] = TreeEntry{Name: "file-" + string(rune('a'+i%26)), Mode: ModeFile, ID: benchID(SHA1, byte(i))}
	}
	want := len(EncodeTree(entries))
	b.SetBytes(int64(want))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		sinkBytes = EncodeTree(entries)
	}
}

var sinkBytes []byte

func BenchmarkParseTree(b *testing.B) {
	data := benchTreeBytes(SHA1, 64)
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		sinkEntries, _ = ParseTree(SHA1, data)
	}
}

var sinkEntries []TreeEntry

func BenchmarkParseCommit(b *testing.B) {
	data := []byte("tree " + benchID(SHA1, 4).String() + "\n" +
		"parent " + benchID(SHA1, 5).String() + "\n" +
		"author Ann Author <ann@example.com> 1700000000 +0530\n" +
		"committer Cid <cid@example.com> 1700000123 -0700\n" +
		"gpgsig -----BEGIN PGP SIGNATURE-----\n abc\n -----END PGP SIGNATURE-----\n" +
		"\nsubject\n\nbody\n")
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		sinkCommit, _ = ParseCommit(SHA1, data)
	}
}

var sinkCommit *CommitObject

func BenchmarkApplyDelta(b *testing.B) {
	base := bytes.Repeat([]byte("0123456789abcdef"), 256) // 4 KiB
	// Delta header: base size, result size; copy all of base and insert a tag.
	var delta []byte
	delta = appendSize(delta, uint64(len(base)))
	delta = appendSize(delta, uint64(len(base)+8))
	var op byte = 0x80 // copy instruction
	op |= 1 << 4       // size uses 1 byte
	delta = append(delta, op, 0, 0, 0, 0, byte(len(base)), byte(len(base)>>8))
	delta = append(delta, 8)
	delta = append(delta, "APPENDED"...)
	b.SetBytes(int64(len(base) + 8))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		sinkBytes, _ = applyDelta(base, delta)
	}
}

func BenchmarkDecodeLoose(b *testing.B) {
	payload := bytes.Repeat([]byte("loose object payload\n"), 24)
	var compressed bytes.Buffer
	zw := zlib.NewWriter(&compressed)
	zw.Write(Header(Blob, int64(len(payload))))
	zw.Write(payload)
	zw.Close()
	data := compressed.Bytes()
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		sinkKind, sinkBytes, _ = DecodeLoose(bytes.NewReader(data), 0)
	}
}

var sinkKind Kind
