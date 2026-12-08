package checkout

// BenchmarkNew measures the in-process cost of opening a checkout, with no
// file protocol in the path. It is the number any "faster checkout" claim has
// to move: the CLI's `ovnfs new` adds an NFS/SMB/FUSE mount on top of it.
//
//	go test ./checkout -run '^$' -bench BenchmarkNew -benchtime 20x -cpuprofile /tmp/new.prof

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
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
