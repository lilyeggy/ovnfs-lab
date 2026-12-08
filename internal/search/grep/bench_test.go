package grep

import (
	"bytes"
	"context"
	"testing"
)

// A ~256 KiB, 20k-line buffer with a match every tenth line: enough work for
// both cold-cache and steady-state scans, and a realistic literal hit rate.
func benchContent() []byte {
	line := []byte("the quick brown fox jumps over the lazy dog; error: need retry\n")
	plain := []byte("the quick brown fox jumps over the lazy dog; all is fine here\n")
	var b bytes.Buffer
	for i := 0; i < 20000; i++ {
		if i%10 == 0 {
			b.Write(line)
		} else {
			b.Write(plain)
		}
	}
	return b.Bytes()
}

func BenchmarkCompilePattern(b *testing.B) {
	patterns := []struct {
		name string
		pat  string
	}{
		{"literal", "need retry"},
		{"regex", `error: \w+ \w+`},
		{"rust-class", `error: \d+\s+\w+`},
	}
	for _, tc := range patterns {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for range b.N {
				if _, err := compilePattern(tc.pat, false, false, false); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkSearchCount(b *testing.B) {
	data := benchContent()
	opts := SearchOptions{Pattern: "need retry", Mode: Count}
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	for range b.N {
		res, err := Search(data, opts)
		if err != nil || res.MatchCount == 0 {
			b.Fatalf("Search: %v, count %d", err, res.MatchCount)
		}
	}
}

func BenchmarkSearchContent(b *testing.B) {
	data := benchContent()
	opts := SearchOptions{Pattern: `error: \w+ \w+`, Mode: Content, Before: 1, After: 1}
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	for range b.N {
		res, err := Search(data, opts)
		if err != nil || len(res.Matches) == 0 {
			b.Fatalf("Search: %v, matches %d", err, len(res.Matches))
		}
	}
}

// BenchmarkScannerScan measures the hot loop without per-call compilation:
// the scanner's DFA, slab, and prefilter caches are reused across iterations.
func BenchmarkScannerScan(b *testing.B) {
	data := benchContent()
	c, err := compilePattern(`error: \w+ \w+`, false, false, false)
	if err != nil {
		b.Fatal(err)
	}
	sc := newScanner(c)
	p := scanParams{content: false}
	ctx := context.Background()
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	for range b.N {
		sc.out = sc.out[:0]
		collected, count, _ := sc.scan(ctx, data, p)
		if collected == 0 || count == 0 {
			b.Fatal("no matches")
		}
	}
}
