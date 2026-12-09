package overlay

import (
	"math/rand"
	"sort"
	"testing"
)

// TestOpIndexProperties checks the operation index against a scan of all
// operations: each(). results must be exactly the operations touching p, an
// ancestor of p or a descendant of p, and first() must agree with a scan.
// Host operations are serialized by these checks, so a missing ancestor or
// descendant would let a rename race a lookup underneath it.
func TestOpIndexProperties(t *testing.T) {
	rng := rand.New(rand.NewSource(0x6f70496e64))
	paths := []string{"a", "b", "a/b", "a/c", "a/b/c", "a/b/d", "b/c", "x/y/z"}
	for round := range 80 {
		var x opIndex
		ops := make([]*hostOp, 1+rng.Intn(8))
		registered := make(map[*hostOp][]string)
		for i := range ops {
			n := 1 + rng.Intn(3)
			ps := make([]string, n)
			for j := range ps {
				ps[j] = paths[rng.Intn(len(paths))]
			}
			ops[i] = &hostOp{paths: ps}
			x.add(ops[i], ps)
			registered[ops[i]] = ps
		}
		relevant := func(op *hostOp, p string) bool {
			for _, q := range registered[op] {
				if q == p || hasPrefixPath(q, p) || hasPrefixPath(p, q) {
					return true
				}
			}
			return false
		}
		for _, p := range paths {
			seen := map[*hostOp]bool{}
			x.each(p, func(op *hostOp) bool {
				if !relevant(op, p) {
					t.Fatalf("round %d: each(%q) yielded unrelated op %v", round, p, op)
				}
				seen[op] = true
				return true
			})
			for _, op := range ops {
				if relevant(op, p) && !seen[op] {
					t.Fatalf("round %d: each(%q) missed op %v", round, p, op)
				}
			}
			var want []*hostOp
			for _, op := range ops {
				if relevant(op, p) {
					want = append(want, op)
				}
			}
			sort.Slice(want, func(i, j int) bool { return opOrder(want[i], ops) < opOrder(want[j], ops) })
			// first() returns a matching operation, or nil when none matches.
			match := func(op *hostOp) bool { return op == ops[len(ops)-1] }
			found := x.first([]string{p}, match)
			any := false
			for _, op := range want {
				if match(op) {
					any = true
				}
			}
			if (found != nil) != any {
				t.Fatalf("round %d: first(%q) = %v, want match %v", round, p, found, any)
			}
		}
		// remove must leave only the remaining operations.
		for i, op := range ops {
			x.remove(op, registered[op])
			for _, p := range paths {
				var got []*hostOp
				x.each(p, func(o *hostOp) bool {
					got = append(got, o)
					return true
				})
				for _, o := range got {
					if o == op {
						t.Fatalf("round %d: removed op %d still indexed at %q", round, i, p)
					}
				}
			}
		}
	}
}

func opOrder(op *hostOp, ops []*hostOp) int {
	for i, o := range ops {
		if o == op {
			return i
		}
	}
	return -1
}

func hasPrefixPath(q, p string) bool {
	for q != "" && q != p {
		q = parent(q)
	}
	return q != "" && q == p
}
