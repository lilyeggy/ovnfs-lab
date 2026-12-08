package rules

import "testing"

// benchFacts is a static Facts; it allocates nothing and records nothing.
type benchFacts struct {
	dir, ignored, tracked bool
	size                  int64
}

func (f *benchFacts) Dir() bool      { return f.dir }
func (f *benchFacts) Size() int64    { return f.size }
func (f *benchFacts) Tracked() bool  { return f.tracked }
func (f *benchFacts) Ignored() bool  { return f.ignored }
func (f *benchFacts) CacheDir() bool { return false }
func (f *benchFacts) VenvDir() bool  { return false }

var benchPaths = []string{
	"src/main.go", "node_modules/pkg/index.js", "a/b/c/d/.env.local",
	"web/dist/bundle.js", ".venv/bin/python", "x/y/z/large.bin",
}

func BenchmarkParseLine(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := ParseLine("hidden !tracked & (venvdir | dir & (.venv | .tox | .nox))", "builtin"); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkBuiltins(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := Parse(builtinText, "builtin", 1); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRuleMatches(b *testing.B) {
	r, err := ParseLine("cache cachedir | dir & (node_modules | __pycache__ | .next)", "builtin")
	if err != nil {
		b.Fatal(err)
	}
	p, f := "a/b/node_modules", &benchFacts{dir: true}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if !r.Matches(p, f) {
			b.Fatal("no match")
		}
	}
}

func BenchmarkSetMatch(b *testing.B) {
	set := Set{Rules: Builtins()}
	f := &benchFacts{dir: true}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, ok := set.Match(benchPaths[i%len(benchPaths)], f); !ok {
			b.Fatal("no rule")
		}
	}
}

func BenchmarkSetClassify(b *testing.B) {
	set := Set{Rules: Builtins()}
	f := &benchFacts{dir: true}
	path := "src/deep/dir/node_modules/pkg/file.js"
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = set.Classify(path, func(string) Facts { return f })
	}
}

func BenchmarkIsSecret(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if !IsSecret("a/b/.env.local", false) {
			b.Fatal("not secret")
		}
	}
}
