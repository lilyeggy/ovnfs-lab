package index

// Property tests for the two TREE-extension primitives: cache-tree nodes and
// EWAH bitmaps. Both are encodings where the parser and writer must agree for
// every admissible value, and where a hostile length must never produce an
// out-of-range answer. The corpus is generated from fixed seeds so any failure
// names a reproducible counterexample.

import (
	"bytes"
	"encoding/binary"
	"math/rand"
	"slices"
	"strings"
	"testing"

	"github.com/stencil-hq/ovnfs/git/internal/object"
)

// pctTree builds a well-formed tree with random children and validity states;
// names exercise git's length-first child ordering.
func pctTree(rng *rand.Rand, f object.Format, depth int) *CacheTree {
	names := []string{"", "a", "b", "aa", "ab", "z", "d1", "x"}
	t := &CacheTree{Name: names[rng.Intn(len(names))], Entries: rng.Intn(20)}
	if rng.Intn(4) == 0 {
		t.invalidate()
	} else {
		raw := make([]byte, f.Size())
		rng.Read(raw)
		t.ID, _ = object.IDFromRaw(f, raw)
	}
	if depth > 0 {
		for i := 0; i < rng.Intn(4); i++ {
			t.setChild(pctTree(rng, f, depth-1))
		}
	}
	return t
}

func pctWalk(t *CacheTree, out *[]*CacheTree) {
	*out = append(*out, t)
	for _, c := range t.Children {
		pctWalk(c, out)
	}
}

func pctEqual(a, b *CacheTree) bool {
	if a.Name != b.Name || a.Entries != b.Entries || a.ID != b.ID || len(a.Children) != len(b.Children) {
		return false
	}
	for i := range a.Children {
		if !pctEqual(a.Children[i], b.Children[i]) {
			return false
		}
	}
	return true
}

func TestCacheTreeEncodingRoundTrip(t *testing.T) {
	rng := rand.New(rand.NewSource(2027))
	for _, f := range []object.Format{object.SHA1, object.SHA256} {
		for i := 0; i < 500; i++ {
			root := pctTree(rng, f, 3)
			data := appendCacheTree(nil, root)
			got, err := parseCacheTree(data, f)
			if err != nil {
				t.Fatalf("format %v case %d: %v", f, i, err)
			}
			if !pctEqual(root, got) {
				t.Fatalf("format %v case %d: tree changed after round trip", f, i)
			}
			if again := appendCacheTree(nil, got); !bytes.Equal(data, again) {
				t.Fatalf("format %v case %d: encoding not stable", f, i)
			}
			var nodes []*CacheTree
			pctWalk(got, &nodes)
			for _, n := range nodes {
				for j := 1; j < len(n.Children); j++ {
					if compareChildName(n.Children[j-1].Name, n.Children[j].Name) >= 0 {
						t.Fatalf("format %v case %d: children out of order: %q %q", f, i,
							n.Children[j-1].Name, n.Children[j].Name)
					}
				}
			}
		}
	}
}

func TestCacheTreeInvalidatePathLaw(t *testing.T) {
	// A path below a node invalidates every ancestor on the path and removes
	// the node at its end. Repeating it must be idempotent; paths that do not
	// exist below the root must leave every real node unchanged.
	for i := 0; i < 500; i++ {
		root := &CacheTree{Name: "", Entries: 1}
		root.setChild(&CacheTree{Name: "d1", Entries: 1})
		root.child("d1").setChild(&CacheTree{Name: "x", Entries: 1})
		root.child("d1").setChild(&CacheTree{Name: "y", Entries: 1})
		root.invalidatePath("d1/x")
		var nodes []*CacheTree
		pctWalk(root, &nodes)
		for _, n := range nodes {
			if n.Name == "x" || n.Name == "d1" || n.Name == "" {
				if n.Valid() {
					t.Fatalf("case %d: node %q left valid", i, n.Name)
				}
			}
		}
		if len(root.child("d1").Children) != 1 || root.child("d1").child("x") != nil {
			t.Fatalf("case %d: d1/x not removed, siblings lost", i)
		}
		before := appendCacheTree(nil, root)
		root.invalidatePath("d1/x")
		if after := appendCacheTree(nil, root); !bytes.Equal(before, after) {
			t.Fatalf("case %d: invalidatePath is not idempotent", i)
		}
	}
}

// pctEncodeBitmap emits a valid EWAH stream: one RLW per word with one
// literal each, followed by the trailing RLW position. The decoder reads the
// literal count from the high 32 bits of the RLW and the run from the low
// 32 bits shifted by one, so rlw=2 means "one literal word".
func pctEncodeBitmap(bits []bool) []byte {
	words := make([]uint64, (len(bits)+63)/64)
	for i, b := range bits {
		if b {
			words[i/64] |= 1 << (i % 64)
		}
	}
	var b bytes.Buffer
	var head [8]byte
	binary.BigEndian.PutUint32(head[:4], uint32(len(bits)))
	binary.BigEndian.PutUint32(head[4:], uint32(2*len(words))) // one RLW plus one literal per word
	b.Write(head[:])
	for _, w := range words {
		binary.BigEndian.PutUint64(head[:], uint64(1)<<33) // one literal, run = 0
		b.Write(head[:8])
		binary.BigEndian.PutUint64(head[:], w)
		b.Write(head[:8])
	}
	b.Write(make([]byte, 16)) // trailing RLW position + literal slot
	return b.Bytes()
}

func pctOnes(bm bitmap) []int {
	var out []int
	for i := range bm.ones() {
		out = append(out, i)
	}
	return out
}

func TestEWAHBitmapRoundTrip(t *testing.T) {
	rng := rand.New(rand.NewSource(2031))
	for _, n := range []int{0, 1, 63, 64, 65, 127, 200, 513, 1024} {
		for i := 0; i < 60; i++ {
			bits := make([]bool, n)
			for j := range bits {
				bits[j] = rng.Intn(100) < i*2
			}
			data := pctEncodeBitmap(bits)
			bm, _, err := decodeEWAH(data, n)
			if err != nil {
				t.Fatalf("n=%d case=%d: decode: %v", n, i, err)
			}
			want := []int(nil)
			for j, b := range bits {
				if b {
					want = append(want, j)
				}
			}
			if got := pctOnes(bm); !slices.Equal(got, want) {
				t.Fatalf("n=%d case=%d: ones = %v, want %v", n, i, got, want)
			}
			for j := range bits {
				if bm.has(j) != bits[j] {
					t.Fatalf("n=%d case=%d: has(%d)=%v, want %v", n, i, j, bm.has(j), bits[j])
				}
			}
			if bm.has(n) || bm.has(-1) {
				t.Fatalf("n=%d case=%d: has outside range", n, i)
			}
		}
	}
}

func TestEWAHOversizedBitCountNeverReads(t *testing.T) {
	// A bitmap declaring more bits than the index has entries is rejected
	// without consulting the word count; a hostile length cannot make a short
	// buffer look like a valid bitmap.
	for _, n := range []int{0, 1, 10, 1000} {
		data := pctEncodeBitmap(make([]bool, 0)) // declares 0 bits
		binary.BigEndian.PutUint32(data[:4], uint32(n+1))
		_, _, err := decodeEWAH(data, n)
		if err == nil || !strings.Contains(err.Error(), "bits for") {
			t.Fatalf("maxBits=%d: want bit-count error, got %v", n, err)
		}
	}
}
