package index

import (
	"encoding/hex"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/stencil-hq/ovnfs/git/internal/object"
)

// Fixtures are built once per benchmark, outside the timed loop.

func benchIndex(n int, f object.Format) *Index {
	idx := New(f)
	idx.Entries = make([]Entry, n)
	for i := range idx.Entries {
		idx.Entries[i] = Entry{
			Path: fmt.Sprintf("dir%02d/file-%04d.txt", i%16, i),
			ID:   benchIdxID(f, byte(i)),
			Mode: object.ModeFile,
			Stat: Stat{Size: uint32(i)},
		}
	}
	return idx
}

func benchIdxID(f object.Format, seed byte) object.ID {
	raw := make([]byte, f.Size())
	for i := range raw {
		raw[i] = seed + byte(i)
	}
	id, _ := object.ParseID(hex.EncodeToString(raw))
	return id
}

func BenchmarkIndexFind(b *testing.B) {
	const n = 1024
	idx := benchIndex(n, object.SHA1)
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		_, _ = idx.Find(fmt.Sprintf("dir%02d/file-%04d.txt", i%16%n, i%n), 0)
	}
}

func BenchmarkIndexAdd(b *testing.B) {
	const base = 512
	f := object.SHA1
	b.ReportAllocs()
	for range b.N {
		idx := benchIndex(base, f)
		b.StartTimer()
		_ = idx.Add(Entry{Path: "dir00/new-file.txt", Mode: object.ModeFile, ID: benchIdxID(f, 200)})
		b.StopTimer()
	}
}

func BenchmarkIndexEncode(b *testing.B) {
	for _, version := range []uint32{2, 4} {
		b.Run(fmt.Sprintf("v%d", version), func(b *testing.B) {
			idx := benchIndex(256, object.SHA1)
			idx.Version = version
			// Warm up and measure size once.
			data := idx.encode(WriteOptions{})
			b.SetBytes(int64(len(data)))
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				_ = idx.encode(WriteOptions{})
			}
		})
	}
}

func BenchmarkIndexDecode(b *testing.B) {
	for _, version := range []uint32{2, 4} {
		b.Run(fmt.Sprintf("v%d", version), func(b *testing.B) {
			idx := benchIndex(256, object.SHA1)
			idx.Version = version
			data := idx.encode(WriteOptions{})
			b.SetBytes(int64(len(data)))
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				_, _, _ = decode(data, object.SHA1)
			}
		})
	}
}

func BenchmarkIndexReplace(b *testing.B) {
	const n = 512
	f := object.SHA1
	b.ReportAllocs()
	for range b.N {
		idx := benchIndex(n, f)
		rm := []string{idx.Entries[10].Path, idx.Entries[200].Path}
		add := []Entry{
			{Path: "dir00/new-a.txt", Mode: object.ModeFile, ID: benchIdxID(f, 90)},
			{Path: "dir01/new-b.txt", Mode: object.ModeFile, ID: benchIdxID(f, 91)},
		}
		b.StartTimer()
		_ = idx.Replace(rm, add)
		b.StopTimer()
	}
}

func BenchmarkIndexFileReadWrite(b *testing.B) {
	idx := benchIndex(256, object.SHA1)
	name := filepath.Join(b.TempDir(), "index")
	if err := WriteFile(name, idx, WriteOptions{}); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_, _ = Read(name, object.SHA1, ReadOptions{})
	}
}
