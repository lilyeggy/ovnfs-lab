package git

// BenchmarkIgnoreMatch measures the ignore matcher the way a monorepo hits it:
// 10,000 paths checked against a growing .gitignore. Compare with
// `git check-ignore --no-index --stdin` on the same input (see EXPERIMENTS.md);
// git prunes per directory and this walks every pattern for every path.

import (
	"fmt"
	"strings"
	"testing"
)

func benchIgnore(b *testing.B, n int) *Ignore {
	b.Helper()
	var pats []string
	for i := 0; i < n; i++ {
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
	ig, err := NewIgnore(nil)
	if err != nil {
		b.Fatal(err)
	}
	if err := ig.Add("", []byte(strings.Join(pats, "\n"))); err != nil {
		b.Fatal(err)
	}
	return ig
}

func BenchmarkIgnoreMatch(b *testing.B) {
	var paths []string
	for d := 0; d < 100; d++ {
		for f := 0; f < 100; f++ {
			paths = append(paths, fmt.Sprintf("src/pkg%03d/file%03d.go", d, f))
		}
	}
	for _, n := range []int{10, 100, 1000} {
		ig := benchIgnore(b, n)
		b.Run(fmt.Sprintf("patterns=%d", n), func(b *testing.B) {
			b.ReportAllocs()
			for range b.N {
				for _, p := range paths {
					_ = ig.Ignored(p, false)
				}
			}
		})
	}
}
