package checkout

// BenchmarkNew measures the in-process cost of opening a checkout, with no
// file protocol in the path. It is the number any "faster checkout" claim has
// to move: the CLI's `ovnfs new` adds an NFS/SMB/FUSE mount on top of it.
//
//	go test ./checkout -run '^$' -bench BenchmarkNew -benchtime 20x -cpuprofile /tmp/new.prof

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stencil-hq/ovnfs/api"
	"github.com/stencil-hq/ovnfs/overlay"
)

// buildTree writes dirs directories of perDir small files under root.
func buildTree(b *testing.B, root string, dirs, perDir int) {
	b.Helper()
	for d := range dirs {
		dir := filepath.Join(root, fmt.Sprintf("pkg%04d", d))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			b.Fatal(err)
		}
		for f := range perDir {
			p := filepath.Join(dir, fmt.Sprintf("f%03d.go", f))
			if err := os.WriteFile(p, []byte("package x\n\nfunc F() {}\n"), 0o644); err != nil {
				b.Fatal(err)
			}
		}
	}
}

func BenchmarkNew(b *testing.B) {
	for _, size := range []int{100, 1000, 10000} {
		b.Run(fmt.Sprintf("files=%d", size), func(b *testing.B) {
			src := b.TempDir()
			buildTree(b, src, size/20, 20)

			reg, err := Open(Config{
				State:     b.TempDir(),
				Mount:     b.TempDir(),
				Memory:    overlay.NewMemory(64<<20, 1<<20, 0),
				BlobCache: 64 << 20,
			})
			if err != nil {
				b.Fatal(err)
			}
			defer reg.Close()

			ctx := context.Background()
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				name := fmt.Sprintf("b%d", i)
				if _, err := reg.New(ctx, api.NewArgs{Dir: src, Name: name}); err != nil {
					b.Fatal(err)
				}
				b.StopTimer()
				if err := reg.Rm(ctx, api.RmArgs{Checkout: name}); err != nil {
					b.Fatal(err)
				}
				b.StartTimer()
			}
		})
	}
}

// buildTreeSized is buildTree with every file body of content bytes.
func buildTreeSized(b *testing.B, root string, dirs, perDir, content int) {
	b.Helper()
	body := bytes.Repeat([]byte("x"), content)
	for d := range dirs {
		dir := filepath.Join(root, fmt.Sprintf("pkg%04d", d))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			b.Fatal(err)
		}
		for f := range perDir {
			p := filepath.Join(dir, fmt.Sprintf("f%03d.go", f))
			if err := os.WriteFile(p, body, 0o644); err != nil {
				b.Fatal(err)
			}
		}
	}
}

// BenchmarkDiffBig answers whether Diff reads file content. If a no-change
// diff over 256 KB files costs the same as over 12-byte files, it is a stat
// walk; if it scales with bytes, it re-hashes and there is a 100x win in a
// stat cache. Compare with BenchmarkDiff/files=1000.
func BenchmarkDiffBig(b *testing.B) {
	const size, content = 1000, 256 << 10
	src := b.TempDir()
	buildTreeSized(b, src, size/20, 20, content)
	reg, err := Open(Config{
		State: b.TempDir(), Mount: b.TempDir(),
		Memory: overlay.NewMemory(64<<20, 1<<20, 0), BlobCache: 64 << 20,
	})
	if err != nil {
		b.Fatal(err)
	}
	defer reg.Close()
	ctx := context.Background()
	if _, err := reg.New(ctx, api.NewArgs{Dir: src, Name: "d"}); err != nil {
		b.Fatal(err)
	}
	b.SetBytes(size * content)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if _, err := reg.Diff(ctx, api.DiffArgs{Checkout: "d"}); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkNewManyIgnoreRules captures a monorepo-sized tree (10k files) whose
// .gitignore holds 1000 rules. The ignore matcher runs once per path, so this
// is where an O(paths x patterns) matcher shows up end to end.
func BenchmarkNewManyIgnoreRules(b *testing.B) {
	src := b.TempDir()
	buildTree(b, src, 100, 100)
	var pats []string
	for i := 0; i < 1000; i++ {
		switch i % 4 {
		case 0:
			pats = append(pats, fmt.Sprintf("build%d/", i))
		case 1:
			pats = append(pats, fmt.Sprintf("*.gen%d", i))
		case 2:
			pats = append(pats, fmt.Sprintf("/vendor/%d/", i))
		default:
			pats = append(pats, fmt.Sprintf("tmp%d.log", i))
		}
	}
	if err := os.WriteFile(filepath.Join(src, ".gitignore"), []byte(strings.Join(pats, "\n")+"\n"), 0o644); err != nil {
		b.Fatal(err)
	}
	reg, err := Open(Config{
		State: b.TempDir(), Mount: b.TempDir(),
		Memory: overlay.NewMemory(64<<20, 1<<20, 0), BlobCache: 64 << 20,
	})
	if err != nil {
		b.Fatal(err)
	}
	defer reg.Close()
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		name := fmt.Sprintf("n%d", i)
		if _, err := reg.New(ctx, api.NewArgs{Dir: src, Name: name}); err != nil {
			b.Fatal(err)
		}
		b.StopTimer()
		if err := reg.Rm(ctx, api.RmArgs{Checkout: name}); err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
	}
}

// BenchmarkDiff measures a no-change diff, the operation an agent's tool loop
// runs most often. It should be a stat-cache walk, not a re-hash.
func BenchmarkDiff(b *testing.B) {
	for _, size := range []int{1000, 10000} {
		b.Run(fmt.Sprintf("files=%d", size), func(b *testing.B) {
			src := b.TempDir()
			buildTree(b, src, size/20, 20)
			reg, err := Open(Config{
				State: b.TempDir(), Mount: b.TempDir(),
				Memory: overlay.NewMemory(64<<20, 1<<20, 0), BlobCache: 64 << 20,
			})
			if err != nil {
				b.Fatal(err)
			}
			defer reg.Close()
			ctx := context.Background()
			if _, err := reg.New(ctx, api.NewArgs{Dir: src, Name: "d"}); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				if _, err := reg.Diff(ctx, api.DiffArgs{Checkout: "d"}); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkGrepCorpus measures a system-level search over a generated corpus:
// 10k Go-like files searched by regex with the same traversal and ignore rules
// production uses. Unlike grep's microbenchmarks, this includes walking,
// filtering, reading and result construction.
func BenchmarkGrepCorpus(b *testing.B) {
	src := b.TempDir()
	for d := 0; d < 100; d++ {
		dir := filepath.Join(src, fmt.Sprintf("pkg%03d", d))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			b.Fatal(err)
		}
		for f := 0; f < 100; f++ {
			body := fmt.Sprintf("package p\n\nfunc F%d() {\n\t// TODO: optimize the payload %d\n\t_ = \"needle %d\"\n}\n", f, d, f)
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%03d.go", f)), []byte(body), 0o644); err != nil {
				b.Fatal(err)
			}
		}
	}
	reg, err := Open(Config{
		State: b.TempDir(), Mount: b.TempDir(),
		Memory: overlay.NewMemory(64<<20, 1<<20, 0), BlobCache: 64 << 20,
	})
	if err != nil {
		b.Fatal(err)
	}
	defer reg.Close()
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		res, err := reg.Grep(ctx, api.GrepArgs{
			SearchArgs: api.SearchArgs{Dir: src},
			Pattern:    `needle \d+`, Mode: "count",
		})
		if err != nil {
			b.Fatal(err)
		}
		if res.TotalMatches != 10000 {
			b.Fatalf("got %d matches, want 10000", res.TotalMatches)
		}
	}
}
