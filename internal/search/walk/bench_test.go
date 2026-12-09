package walk

import (
	"context"
	"fmt"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
	"time"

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

func benchRuleSet(n int) []byte {
	var sb strings.Builder
	for i := 0; i < n; i++ {
		switch i % 4 {
		case 0:
			fmt.Fprintf(&sb, "build%d/\n", i)
		case 1:
			fmt.Fprintf(&sb, "*.gen%d\n", i)
		case 2:
			fmt.Fprintf(&sb, "/vendor/%d/\n", i)
		default:
			fmt.Fprintf(&sb, "tmp%d.log\n", i)
		}
	}
	return []byte(sb.String())
}

// BenchmarkIgnoreMatchScaled measures the matcher as the rule count grows.
// It also runs the same rules through a non-indexed copy, so the index's
// effect is visible without changing the tree.
func BenchmarkIgnoreMatchScaled(b *testing.B) {
	paths := make([]string, 10000)
	for i := range paths {
		paths[i] = fmt.Sprintf("pkg%03d/f%03d.go", i/100, i%100)
	}
	for _, n := range []int{6, 100, 1000} {
		data := benchRuleSet(n)
		if n == 6 {
			data = []byte("*.log\n!keep.log\nnode_modules/\nbuild/\n**/*.tmp\n!important.tmp\n")
		}
		f := parseIgnore(context.Background(), data, nil)
		linear := &ignoreFile{rules: f.rules}
		b.Run(fmt.Sprintf("rules=%d/indexed", n), func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				f.match(paths[i%len(paths)], false)
			}
		})
		b.Run(fmt.Sprintf("rules=%d/linear", n), func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				linear.match(paths[i%len(paths)], false)
			}
		})
	}
}

// BenchmarkIgnoreMatchAnchorWorst exercises the case that most disadvantages
// the index: 1000 anchored rules share one first component, and the path
// matches the very last rule, which the linear scan finds immediately.
func BenchmarkIgnoreMatchAnchorWorst(b *testing.B) {
	var sb strings.Builder
	for i := 0; i < 1000; i++ {
		fmt.Fprintf(&sb, "/vendor/d%03d/\n", i)
	}
	f := parseIgnore(context.Background(), []byte(sb.String()), nil)
	linear := &ignoreFile{rules: f.rules}
	for _, tc := range []struct {
		name string
		path string
	}{{"hit-last", "vendor/d999"}, {"miss", "vendor/nope"}} {
		b.Run(tc.name+"/indexed", func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				f.match(tc.path, true)
			}
		})
		b.Run(tc.name+"/linear", func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				linear.match(tc.path, true)
			}
		})
	}
}

// BenchmarkCollectIgnoreRules is the end-to-end in-memory walk over 10k files
// with small and monorepo-sized rule sets.
func BenchmarkCollectIgnoreRules(b *testing.B) {
	for _, n := range []int{6, 1000} {
		m := fstest.MapFS{}
		data := benchRuleSet(n)
		if n == 6 {
			data = []byte("*.log\n!keep.log\nnode_modules/\nbuild/\n**/*.tmp\n!important.tmp\n")
		}
		m[".gitignore"] = &fstest.MapFile{Data: data}
		m[".git/config"] = &fstest.MapFile{Data: []byte("[core]\n")}
		for i := 0; i < 100; i++ {
			for j := 0; j < 100; j++ {
				m[fmt.Sprintf("pkg%03d/f%03d.go", i, j)] = &fstest.MapFile{Data: []byte("package x\n")}
			}
		}
		fs := fsys.FromIOFS(m)
		b.Run(fmt.Sprintf("rules=%d", n), func(b *testing.B) {
			ctx := context.Background()
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				es, err := Collect(ctx, "/", Options{FS: fs, Workers: 1, Gitignore: true, Git: SkipGit})
				if err != nil || len(es) != 10100 {
					b.Fatalf("collect: %v, %d", err, len(es))
				}
			}
		})
	}
}

// indexFS is a pre-indexed in-memory tree: ReadDir is O(entries in that
// directory), unlike fstest.MapFS, which scans every key for each directory
// opened and would make a large tree quadratic. It measures walker traversal
// rather than the host filesystem or an adapter's map iteration.
type indexFS struct{ dirs map[string][]fs.DirEntry }

func (f *indexFS) Open(string) (fs.File, error) { return nil, fs.ErrNotExist }

func (f *indexFS) Stat(name string) (fs.FileInfo, error) {
	if _, ok := f.dirs[name]; ok {
		return dirInfo(name), nil
	}
	return nil, fs.ErrNotExist
}

func (f *indexFS) ReadDir(name string) ([]fs.DirEntry, error) { return f.dirs[name], nil }

type dirInfo string

func (d dirInfo) Name() string     { return string(d) }
func (dirInfo) Size() int64        { return 0 }
func (dirInfo) Mode() fs.FileMode  { return fs.ModeDir | 0o755 }
func (dirInfo) ModTime() time.Time { return time.Time{} }
func (dirInfo) IsDir() bool        { return true }
func (dirInfo) Sys() any           { return nil }

type benchEntry struct {
	name string
	dir  bool
}

func (e benchEntry) Name() string { return e.name }
func (e benchEntry) IsDir() bool  { return e.dir }
func (e benchEntry) Type() fs.FileMode {
	if e.dir {
		return fs.ModeDir
	}
	return 0
}
func (e benchEntry) Info() (fs.FileInfo, error) { return nil, fs.ErrNotExist }

// benchLargeFS builds an in-memory tree of n entries spread over dirs
// directories, with every directory's listing pre-built.
func benchLargeFS(n, dirs int) fsys.FS {
	m := map[string][]fs.DirEntry{".": nil}
	perDir := n / dirs
	for d := 0; d < dirs; d++ {
		sub := fmt.Sprintf("pkg%04d", d)
		m["."] = append(m["."], benchEntry{name: sub, dir: true})
		entries := make([]fs.DirEntry, perDir)
		for f := range perDir {
			entries[f] = benchEntry{name: fmt.Sprintf("f%05d.go", f)}
		}
		m[sub] = entries
	}
	return fsys.FromIOFS(&indexFS{dirs: m})
}

// BenchmarkCollectLarge walks 10k and 100k entries, unordered and sorted.
func BenchmarkCollectLarge(b *testing.B) {
	for _, n := range []int{10000, 100000} {
		dirs := n / 100
		fs := benchLargeFS(n, dirs)
		for _, sorted := range []bool{false, true} {
			b.Run(fmt.Sprintf("n=%d/sorted=%v", n, sorted), func(b *testing.B) {
				ctx := context.Background()
				b.ReportAllocs()
				for range b.N {
					entries, err := Collect(ctx, "/", Options{FS: fs, Workers: 1, Sorted: sorted})
					if err != nil || len(entries) != n+dirs {
						b.Fatalf("collect: %v, %d", err, len(entries))
					}
				}
			})
		}
	}
}

// BenchmarkWalkLarge measures the visitor walk's own cost, which reuses path
// storage and allocates per directory rather than per entry.
func BenchmarkWalkLarge(b *testing.B) {
	for _, n := range []int{10000, 100000} {
		dirs := n / 100
		fs := benchLargeFS(n, dirs)
		b.Run(fmt.Sprintf("n=%d", n), func(b *testing.B) {
			ctx := context.Background()
			b.ReportAllocs()
			for range b.N {
				count := 0
				err := Walk(ctx, "/", Options{FS: fs, Workers: 1}, func(_ *Worker, _ *Entry) Action {
					count++
					return Continue
				})
				if err != nil || count != n+dirs {
					b.Fatalf("walk: %v, %d", err, count)
				}
			}
		})
	}
}
