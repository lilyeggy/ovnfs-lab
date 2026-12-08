package merge

import (
	"fmt"
	"strings"
	"testing"
)

// Fixtures are built once per benchmark, outside the timed loop.

func benchFile(n int) []byte {
	var sb strings.Builder
	for i := range n {
		fmt.Fprintf(&sb, "line %04d: common content here\n", i)
	}
	return []byte(sb.String())
}

func benchMergeInputs(n int, conflict bool) (ours, base, theirs []byte) {
	base = benchFile(n)
	lines := strings.Split(strings.TrimSuffix(string(base), "\n"), "\n")
	oursLines := append([]string(nil), lines...)
	theirsLines := append([]string(nil), lines...)
	if conflict {
		oursLines[n/2] = "OURS CHANGE"
		theirsLines[n/2] = "THEIRS CHANGE"
	} else {
		oursLines[n/2] = "SHARED CHANGE"
		theirsLines[n/2] = "SHARED CHANGE"
	}
	return []byte(strings.Join(oursLines, "\n") + "\n"), base, []byte(strings.Join(theirsLines, "\n") + "\n")
}

func benchIDs(n int) ([]int32, []int32) {
	a := make([]int32, n)
	b := make([]int32, n)
	for i := range a {
		a[i] = int32(i % 50)
		b[i] = int32(i % 50)
	}
	if n > 10 {
		b[n/2] = 999 // one changed line
	}
	return a, b
}

func BenchmarkDiffLines(b *testing.B) {
	for _, n := range []int{64, 1024} {
		b.Run(fmt.Sprintf("n%d", n), func(b *testing.B) {
			a, c := benchIDs(n)
			b.SetBytes(int64(8 * n)) // two int32 slices
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				sinkHunks = diffLines(a, c)
			}
		})
	}
}

var sinkHunks []hunk

func BenchmarkFileClean(b *testing.B) {
	ours, base, theirs := benchMergeInputs(200, false)
	total := int64(len(ours) + len(base) + len(theirs))
	b.SetBytes(total)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		sinkMerged, _, _ = File(ours, base, theirs, Options{})
	}
}

var sinkMerged []byte

func BenchmarkFileConflict(b *testing.B) {
	ours, base, theirs := benchMergeInputs(200, true)
	total := int64(len(ours) + len(base) + len(theirs))
	b.SetBytes(total)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		sinkMerged, _, _ = File(ours, base, theirs, Options{})
	}
}

func BenchmarkFileDiff3(b *testing.B) {
	ours, base, theirs := benchMergeInputs(200, true)
	total := int64(len(ours) + len(base) + len(theirs))
	b.SetBytes(total)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		sinkMerged, _, _ = File(ours, base, theirs, Options{Style: StyleDiff3})
	}
}

func BenchmarkFileIdentical(b *testing.B) {
	data := benchFile(200)
	b.SetBytes(int64(3 * len(data)))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		sinkMerged, _, _ = File(data, data, data, Options{})
	}
}

func BenchmarkInternTable(b *testing.B) {
	data := benchFile(200)
	var tab internTable
	ls := tab.lines(data)
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		sinkIDs = tab.ids(ls)
	}
}

var sinkIDs []int32
