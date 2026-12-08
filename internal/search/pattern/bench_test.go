package pattern

import (
	"testing"
)

var benchPaths = []string{
	"src/main.go", "src/pkg/util.go", "src/pkg/deep/file.go", "src/pkg/deep/nested/x.go",
	"lib/foo.rs", "lib/bar.rs", "docs/readme.md", "docs/guide/intro.md",
	"test/unit_test.go", "test/integration/x_test.go", "vendor/dep/main.go",
}

func BenchmarkCompile(b *testing.B) {
	globs := []struct {
		name string
		pat  string
	}{
		{"literal", "src/main.go"},
		{"basename-suffix", "**/*.go"},
		{"wildcard", "src/**/*.go"},
		{"alternation", "{src,lib}/**/*.{go,rs}"},
		{"class", "src/[st]rc/*.go"},
	}
	for _, tc := range globs {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for range b.N {
				if _, err := Compile(tc.pat, Options{}); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkMatch(b *testing.B) {
	globs := []struct {
		name, pat string
	}{
		{"basename-suffix", "**/*.go"},
		{"path-wildcard", "src/**/*.go"},
		{"alternation", "{src,lib}/**/*.go"},
	}
	for _, tc := range globs {
		g, err := Compile(tc.pat, Options{})
		if err != nil {
			b.Fatal(err)
		}
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				g.Match(benchPaths[i%len(benchPaths)])
			}
		})
	}
}

func BenchmarkMayMatchUnder(b *testing.B) {
	g, err := Compile("src/**/*.go", Options{})
	if err != nil {
		b.Fatal(err)
	}
	dirs := []string{"src", "src/pkg", "lib", "docs", ""}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		g.MayMatchUnder(dirs[i%len(dirs)])
	}
}
