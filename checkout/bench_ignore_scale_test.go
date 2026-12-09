package checkout

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stencil-hq/ovnfs/api"
	"github.com/stencil-hq/ovnfs/overlay"
)

// BenchmarkNewTwentyThousandIgnoreRules measures checkout creation over a 10k-file
// tree whose .gitignore holds 20k rules: the matcher runs once per path. It is
// deliberately self-contained so the same file can be dropped into the
// pre-optimization tree to produce the comparison number.
func BenchmarkNewTwentyThousandIgnoreRules(b *testing.B) {
	src := b.TempDir()
	buildIgnoreScaleTree(b, src, 100, 100)
	var pats []string
	for i := 0; i < 20000; i++ {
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

// buildIgnoreScaleTree creates dirs*dirs regular files under root.
func buildIgnoreScaleTree(b *testing.B, root string, dirs, perDir int) {
	b.Helper()
	for d := 0; d < dirs; d++ {
		dir := filepath.Join(root, fmt.Sprintf("d%03d", d))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			b.Fatal(err)
		}
		for f := 0; f < perDir; f++ {
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%03d.txt", f)), []byte("x"), 0o644); err != nil {
				b.Fatal(err)
			}
		}
	}
}
