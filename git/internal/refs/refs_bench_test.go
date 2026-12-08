package refs

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stencil-hq/ovnfs/git/internal/object"
)

// All fixtures are built once, outside the timed loop.

func benchRefID(seed byte) object.ID {
	raw := make([]byte, 20)
	for i := range raw {
		raw[i] = 0xab - byte(i) + seed
	}
	id, _ := object.IDFromRaw(object.SHA1, raw)
	return id
}

func benchRefDir(b *testing.B, packed bool) string {
	dir := b.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "refs", "heads"), 0o755); err != nil {
		b.Fatal(err)
	}
	for i := range 32 {
		p := filepath.Join(dir, "refs", "heads", fmt.Sprintf("branch-%02d", i))
		if err := os.WriteFile(p, []byte(benchRefID(byte(i)).String()+"\n"), 0o644); err != nil {
			b.Fatal(err)
		}
	}
	if packed {
		var sb strings.Builder
		sb.WriteString("# pack-refs with: peeled fully-peeled sorted \n")
		for i := range 128 {
			fmt.Fprintf(&sb, "%s refs/tags/tag-%03d\n", benchRefID(byte(i+50)).String(), i)
		}
		if err := os.WriteFile(filepath.Join(dir, "packed-refs"), []byte(sb.String()), 0o644); err != nil {
			b.Fatal(err)
		}
	}
	return dir
}

func benchStore(b *testing.B, dir string) *Store {
	s, err := Open(Options{GitDir: dir, Format: object.SHA1})
	if err != nil {
		b.Fatal(err)
	}
	return s
}

func BenchmarkRefCheckFormat(b *testing.B) {
	name := "//refs/heads//feature/foo-bar-123"
	opts := FormatOptions{Normalize: true}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_, _ = CheckRefFormat(name, opts)
	}
}

func BenchmarkRefCheckBranchName(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_ = CheckBranchName("feature/foo-bar-123")
	}
}

func BenchmarkRefParseLoose(b *testing.B) {
	data := []byte(benchRefID(7).String() + "\n")
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_, _ = parseLoose("refs/heads/main", data, object.SHA1)
	}
}

func BenchmarkRefReadLoose(b *testing.B) {
	s := benchStore(b, benchRefDir(b, false))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_, _ = s.Read("refs/heads/branch-16")
	}
}

func BenchmarkRefResolve(b *testing.B) {
	dir := benchRefDir(b, false)
	if err := os.WriteFile(filepath.Join(dir, "HEAD"), []byte("ref: refs/heads/branch-16\n"), 0o644); err != nil {
		b.Fatal(err)
	}
	s := benchStore(b, dir)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_, _ = s.Resolve("HEAD")
	}
}

func BenchmarkRefList(b *testing.B) {
	s := benchStore(b, benchRefDir(b, true))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_, _ = s.List("refs/")
	}
}

func BenchmarkRefReadPackedRefs(b *testing.B) {
	path := filepath.Join(benchRefDir(b, true), "packed-refs")
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_, _ = readPackedRefs(path, object.SHA1, nil)
	}
}

func BenchmarkRefParseReflog(b *testing.B) {
	var sb strings.Builder
	id := benchRefID(1)
	for i := range 20 {
		fmt.Fprintf(&sb, "%s %s Benchmark <b@example.com> 1700000000 +0000\tcommit: test %d\n",
			benchRefID(byte(i)).String(), id.String(), i)
	}
	data := []byte(sb.String())
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_, _ = parseReflogFile(data, object.SHA1)
	}
}

func BenchmarkRefExpand(b *testing.B) {
	s := benchStore(b, benchRefDir(b, false))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_, _, _ = s.Expand("branch-16")
	}
}

func BenchmarkRefMergeSorted(b *testing.B) {
	makeRefs := func(n int, prefix string) []Ref {
		out := make([]Ref, n)
		for i := range out {
			out[i] = Ref{Name: fmt.Sprintf("refs/heads/%s-%04d", prefix, i), ID: benchRefID(byte(i))}
		}
		return out
	}
	a, c := makeRefs(100, "a"), makeRefs(100, "c")
	b.SetBytes(int64(200))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_ = mergeSorted(a, c)
	}
}
