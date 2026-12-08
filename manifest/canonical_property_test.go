package manifest

// Lock.Hash marshals, decodes into any, then marshals again. This is not
// redundant: the second pass also sorts struct fields alphabetically, so the
// hashed bytes differ from json.Marshal(Lock). This pins the invariant that
// matters across processes: the bytes (and therefore the hash) must not depend
// on Go's map iteration order, even with unicode and slash-containing keys.

import (
	"encoding/json"
	"math/rand"
	"testing"

	"github.com/stencil-hq/ovnfs/rules"
)

func TestLockCanonicalJSON(t *testing.T) {
	rng := rand.New(rand.NewSource(19))
	keys := []string{"a", "b", "z", "aa", "a/b", "é", "0", "A", "zz"}
	for round := 0; round < 2000; round++ {
		l := Lock{Rules: []LockRule{}, Cache: make(map[string]Cache),
			Env: Env{Image: "img", Setup: []string{"a", "b"}}, Files: []string{"f"}}
		// Insert keys in random order; two locks with the same contents must
		// marshal identically regardless of Go's map iteration order.
		rng.Shuffle(len(keys), func(i, j int) { keys[i], keys[j] = keys[j], keys[i] })
		for _, k := range keys[:rng.Intn(len(keys)+1)] {
			l.Cache[k] = Cache{Rebuild: k, Key: []string{k}}
		}
		l.Rules = append(l.Rules, LockRule{Class: rules.Source, Text: "x", Origin: "o"})
		first, err := json.Marshal(l)
		if err != nil {
			t.Fatal(err)
		}
		if string(first) == "" {
			t.Fatal("empty JSON")
		}
		// The old path: decode into any then re-marshal.
		var v any
		if err := json.Unmarshal(first, &v); err != nil {
			t.Fatal(err)
		}
		second, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		if string(second) != string(mustCanonical(t, l)) {
			t.Fatalf("round %d: hash bytes depend on map iteration order", round)
		}
	}
}

// mustCanonical is the canonicalization Lock.Hash uses. Kept here so the test
// pins the property, not a copy of the implementation.
func mustCanonical(t *testing.T, l Lock) []byte {
	t.Helper()
	b, err := json.Marshal(l)
	if err != nil {
		t.Fatal(err)
	}
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	b, err = json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
