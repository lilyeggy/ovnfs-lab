package walk

import (
	"context"
	"fmt"
	"testing"
	"testing/fstest"

	"github.com/stencil-hq/ovnfs/internal/search/fsys"
)

func benchFS() fsys.FS {
	m := fstest.MapFS{}
	for i := 0; i < 12; i++ {
		for j := 0; j < 12; j++ {
			m[fmt.Sprintf("dir%02d/file%02d.go", i, j)] = &fstest.MapFile{Data: []byte("package x\n")}
		}
	}
	return fsys.FromIOFS(m)
}

func BenchmarkWalk(b *testing.B) {
	fs := benchFS()
	ctx := context.Background()
	b.ReportAllocs()
	for range b.N {
		var count int
		err := Walk(ctx, "/", Options{FS: fs, Workers: 1}, func(_ *Worker, e *Entry) Action {
			count++
			return Continue
		})
		if err != nil || count != 156 {
			b.Fatalf("walk: %v, count %d", err, count)
		}
	}
}

func BenchmarkCollectSorted(b *testing.B) {
	fs := benchFS()
	ctx := context.Background()
	opts := Options{FS: fs, Workers: 1, Sorted: true}
	b.ReportAllocs()
	for range b.N {
		entries, err := Collect(ctx, "/", opts)
		if err != nil || len(entries) != 156 {
			b.Fatalf("collect: %v, count %d", err, len(entries))
		}
	}
}

func BenchmarkParseIgnore(b *testing.B) {
	data := []byte("*.log\n!keep.log\nnode_modules/\nbuild/\n**/*.tmp\n# comment\n!important.tmp\n")
	ctx := context.Background()
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	for range b.N {
		if f := parseIgnore(ctx, data, nil); f == nil || len(f.rules) != 6 {
			b.Fatalf("parseIgnore: %v rules", len(f.rules))
		}
	}
}

func BenchmarkIgnoreMatch(b *testing.B) {
	f := parseIgnore(context.Background(),
		[]byte("*.log\n!keep.log\nnode_modules/\nbuild/\n**/*.tmp\n!important.tmp\n"), nil)
	if f == nil {
		b.Fatal("parseIgnore")
	}
	paths := []string{"main.go", "debug.log", "keep.log", "node_modules/x.js", "build/out.o", "src/important.tmp"}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		f.match(paths[i%len(paths)], false)
	}
}

func BenchmarkCompareOrderItems(b *testing.B) {
	a := orderItem{name: "some/path/to/file.go", idx: 1}
	c := orderItem{name: "some/path/to", slash: true, idx: -1}
	b.ReportAllocs()
	for range b.N {
		compareOrderItems(a, c)
	}
}
