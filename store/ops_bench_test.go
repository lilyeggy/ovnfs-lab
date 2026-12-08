package store

// Cross-package operation coverage: blobs and trees are the substrate of
// every checkout. These benchmarks complement checkout/bench_new_test.go,
// which measures the whole operation but cannot say which store call costs.

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func benchStore(b *testing.B) *Store {
	b.Helper()
	s, err := Open(filepath.Join(b.TempDir(), "store"), 64<<20)
	if err != nil {
		b.Fatal(err)
	}
	return s
}

func BenchmarkPutBytes(b *testing.B) {
	s := benchStore(b)
	for _, size := range []int{64, 4096, 1 << 20} {
		body := bytes.Repeat([]byte("x"), size)
		b.Run(fmt.Sprintf("size=%d", size), func(b *testing.B) {
			b.SetBytes(int64(size))
			b.ReportAllocs()
			for range b.N {
				if _, err := s.PutBytes(body); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkGetBytes(b *testing.B) {
	s := benchStore(b)
	body := bytes.Repeat([]byte("x"), 4096)
	id, err := s.PutBytes(body)
	if err != nil {
		b.Fatal(err)
	}
	b.Run("same-id", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			r, err := s.Open(id)
			if err != nil {
				b.Fatal(err)
			}
			if _, err := io.Copy(io.Discard, r); err != nil {
				b.Fatal(err)
			}
			r.Close()
		}
	})
	const n = 500
	ids := make([]OID, n)
	for i := range ids {
		ids[i], err = s.PutBytes([]byte(fmt.Sprintf("distinct %d", i)))
		if err != nil {
			b.Fatal(err)
		}
	}
	b.Run("cold-500", func(b *testing.B) {
		b.ReportAllocs()
		i := 0
		for range b.N {
			r, err := s.Open(ids[i%n])
			i++
			if err != nil {
				b.Fatal(err)
			}
			if _, err := io.Copy(io.Discard, r); err != nil {
				b.Fatal(err)
			}
			r.Close()
		}
	})
}

func BenchmarkPutFile(b *testing.B) {
	s := benchStore(b)
	dir := b.TempDir()
	body := bytes.Repeat([]byte("x"), 4096)
	path := filepath.Join(dir, "f")
	if err := os.WriteFile(path, body, 0o644); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for range b.N {
		if _, _, err := s.PutFile(path); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkFlatten(b *testing.B) {
	s := benchStore(b)
	for _, n := range []int{100, 10000} {
		entries := make([]Entry, n)
		for i := range entries {
			body, err := s.PutBytes([]byte(fmt.Sprintf("body %d", i)))
			if err != nil {
				b.Fatal(err)
			}
			entries[i] = Entry{Name: fmt.Sprintf("f%05d", i), Mode: ModeFile, ID: body}
		}
		root, err := s.PutTree(entries)
		if err != nil {
			b.Fatal(err)
		}
		b.Run(fmt.Sprintf("files=%d", n), func(b *testing.B) {
			b.ReportAllocs()
			for range b.N {
				if _, err := s.Flatten(root); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
