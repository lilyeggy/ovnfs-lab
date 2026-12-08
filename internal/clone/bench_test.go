package clone

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

// fixture builds a source of roughly 1 MiB outside the timed loop. Each
// benchmark iteration copies to a fresh destination path.
func fixture(b *testing.B) (src string, data []byte) {
	dir := b.TempDir()
	src = filepath.Join(dir, "src")
	data = bytes.Repeat([]byte("abcdefghijklmnop"), 65536) // 1 MiB
	if err := os.WriteFile(src, data, 0o644); err != nil {
		b.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "dst"), 0o755); err != nil {
		b.Fatal(err)
	}
	return src, data
}

func BenchmarkFile(b *testing.B) {
	src, data := fixture(b)
	dir := filepath.Dir(src)
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		dst := filepath.Join(dir, "dst", strconv.Itoa(i))
		if err := File(src, dst); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkCopyTree(b *testing.B) {
	src, data := fixture(b)
	dir := filepath.Dir(src)
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		dst := filepath.Join(dir, "dst", strconv.Itoa(i))
		if err := CopyTree(src, dst); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkTree(b *testing.B) {
	src, data := fixture(b)
	dir := filepath.Dir(src)
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		dst := filepath.Join(dir, "dst", strconv.Itoa(i))
		if err := Tree(src, dst); err != nil {
			b.Fatal(err)
		}
	}
}
