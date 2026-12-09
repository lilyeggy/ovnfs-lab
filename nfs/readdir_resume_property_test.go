package nfs

// Property for fixes ff3b7d1 ("listed a changed directory again after its
// snapshot was evicted") and 7897fe4 ("resumed an evicted READDIR continuation
// after its last name"): when a continuation's listing snapshot is evicted and
// the directory changed, each page resumes strictly after the last name the
// previous page returned, numbered from its cookie; a reader that evicts the
// snapshot before every page still lists every surviving entry once and stops.
// A missing continuation point falls back to listing from the first entry.
// The domain is randomized directory sizes, page budgets, changes, and
// READDIR versus READDIRPLUS, plus a model check of the bounded resume LRU.

import (
	"fmt"
	"math/rand"
	"os"
	"path"
	"slices"
	"sort"
	"strings"
	"testing"
)

// resumeFixture makes directory "d" with n distinct empty files whose names
// sort in creation order, and returns the sorted names.
func resumeFixture(t *testing.T, fs *testFS, n int) []string {
	t.Helper()
	if err := os.Mkdir(fs.host("d"), 0o755); err != nil {
		t.Fatal(err)
	}
	names := make([]string, n)
	for i := range n {
		names[i] = fmt.Sprintf("r%03d-%s", i, strings.Repeat("x", i%5))
		fs.write(t, path.Join("d", names[i]), "")
	}
	sort.Strings(names)
	return names
}

// resumePageBudget returns the READDIR and READDIRPLUS budgets a round uses.
func resumePageBudget(plus bool, rng *rand.Rand) (dircount, maxcount uint32) {
	if plus {
		return 4096, uint32(720 + rng.Intn(100))
	}
	return 0, uint32(200 + rng.Intn(60))
}

func TestReaddirEvictionResumeProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(5571))
	for round := 0; round < 32; round++ {
		fs := newTestFS(t)
		files := resumeFixture(t, fs, 8+rng.Intn(17))
		s := &Server{FS: fs}
		call := direct(s)
		dir := fs.FileID("d")
		plus := round%2 == 1
		dircount, maxcount := resumePageBudget(plus, rng)

		pg := readdir3(t, call, plus, dir, 0, 0, dircount, maxcount)
		if pg.st != stOK || pg.eof {
			t.Fatalf("round %d: first page: %+v", round, pg)
		}
		last := pg.entries[len(pg.entries)-1]
		lastPos := slices.Index(files, last.name)
		if lastPos < 0 {
			t.Fatalf("round %d: first page ends at non-entry %q", round, last.name)
		}

		// Change the directory after the last name already listed: remove a
		// later entry, or add one that sorts after the last listed name.
		wantFiles := append([]string(nil), files...)
		if lastPos+1 < len(files) && rng.Intn(2) == 0 {
			rm := lastPos + 1 + rng.Intn(len(files)-lastPos-1)
			if err := os.Remove(fs.host(path.Join("d", files[rm]))); err != nil {
				t.Fatal(err)
			}
			wantFiles = append(wantFiles[:rm], wantFiles[rm+1:]...)
		} else {
			added := fmt.Sprintf("zz-%03d", round)
			fs.write(t, path.Join("d", added), "")
			wantFiles = append(wantFiles, added)
		}
		sort.Strings(wantFiles)

		seen := append([]dirEntry3(nil), pg.entries...)
		for pages := 1; !pg.eof; pages++ {
			if pages > 200 {
				t.Fatalf("round %d: listing does not end", round)
			}
			// Evict the snapshot before every page, keep the resume points.
			s.dirs = dirCache{}
			last = pg.entries[len(pg.entries)-1]
			pg = readdir3(t, call, plus, dir, last.cookie, pg.verf, dircount, maxcount)
			if pg.st != stOK || len(pg.entries) == 0 {
				t.Fatalf("round %d: page %d: status %d, %d entries", round, pages, pg.st, len(pg.entries))
			}
			first := pg.entries[0]
			if first.name <= last.name {
				t.Fatalf("round %d: page %d starts at %q after %q", round, pages, first.name, last.name)
			}
			if first.cookie != last.cookie+1 {
				t.Fatalf("round %d: page %d starts at cookie %d after %d", round, pages, first.cookie, last.cookie)
			}
			seen = append(seen, pg.entries...)
		}

		got := names(t, seen)
		want := append([]string{".", ".."}, wantFiles...)
		if !slices.Equal(got, want) {
			t.Fatalf("round %d plus=%v: listed %v, want %v", round, plus, got, want)
		}
	}
}

func TestReaddirResumePointMissProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(6637))
	for round := 0; round < 12; round++ {
		fs := newTestFS(t)
		files := resumeFixture(t, fs, 10+rng.Intn(11))
		s := &Server{FS: fs}
		call := direct(s)
		dir := fs.FileID("d")
		plus := round%2 == 1
		dircount, maxcount := resumePageBudget(plus, rng)

		first := readdir3(t, call, plus, dir, 0, 0, dircount, maxcount)
		if first.st != stOK || first.eof {
			t.Fatalf("round %d: first page: %+v", round, first)
		}
		// Change the directory so the continuation cannot use its snapshot.
		if err := os.Remove(fs.host(path.Join("d", files[len(files)-1]))); err != nil {
			t.Fatal(err)
		}
		last := first.entries[len(first.entries)-1]
		s.dirs = dirCache{}
		s.resumes = resumeCache{} // the continuation point is gone too
		pg := readdir3(t, call, plus, dir, last.cookie, first.verf, dircount, maxcount)
		if pg.st != stOK || len(pg.entries) == 0 {
			t.Fatalf("round %d: continuation without its point: status %d, %d entries", round, pg.st, len(pg.entries))
		}
		if e := pg.entries[0]; e.name != files[0] || e.cookie != last.cookie+1 {
			t.Fatalf("round %d: continuation without its point starts at %q cookie %d, want %q cookie %d", round, e.name, e.cookie, files[0], last.cookie+1)
		}
	}
}

// TestResumeCacheBoundedProperty drives the continuation LRU with a random
// put/get sequence over more points than it holds and compares its members
// with a reference least-recently-used model.
func TestResumeCacheBoundedProperty(t *testing.T) {
	var c resumeCache
	rng := rand.New(rand.NewSource(9137))
	const universe = resumeMax + 320
	keys := make([]resumeKey, universe)
	for i := range keys {
		keys[i] = resumeKey{dir: uint64(i % 37), verf: uint64(i), cookie: uint64(i * 3)}
	}
	var order []resumeKey // most recently used first
	member := make(map[resumeKey]bool, resumeMax)
	front := func(k resumeKey) bool {
		i := slices.Index(order, k)
		if i < 0 {
			return false
		}
		copy(order[1:i+1], order[:i])
		order[0] = k
		return true
	}
	insert := func(k resumeKey) {
		if front(k) {
			return
		}
		order = append(order, resumeKey{})
		copy(order[1:], order[:len(order)-1])
		order[0] = k
		member[k] = true
		if len(order) > resumeMax {
			delete(member, order[len(order)-1])
			order = order[:len(order)-1]
		}
	}
	// Fill past the bound first, so every random op below evicts something.
	for _, k := range keys {
		c.put(k, "")
		insert(k)
	}
	for i := 0; i < universe+800; i++ {
		k := keys[rng.Intn(universe)]
		if rng.Intn(5) == 0 {
			c.get(k)
			front(k)
			continue
		}
		c.put(k, fmt.Sprint(i))
		insert(k)
	}

	for _, k := range keys {
		_, ok := c.get(k)
		if ok != member[k] {
			t.Fatalf("point %+v present %v, model %v", k, ok, member[k])
		}
	}
	lruLen, byKey := c.lru.Len(), len(c.byKey)
	if lruLen != resumeMax || byKey != resumeMax {
		t.Fatalf("cache holds %d/%d points, want %d", lruLen, byKey, resumeMax)
	}
}
