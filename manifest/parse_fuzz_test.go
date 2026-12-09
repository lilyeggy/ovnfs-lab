package manifest

// Fuzz the strict manifest parser. A manifest is user-controlled input that
// decides which paths leave the machine, so the parser's laws are worth
// pinning over arbitrary bytes:
//
//   - parseLayer never panics;
//   - an error returns the zero layer (no partial rules or settings);
//   - an accepted manifest is deterministic: a second parse yields the same
//     rules (class, text, origin), cache, env and daemon settings;
//   - every accepted rule is a valid class with non-empty trimmed text and its
//     String() parses back identically;
//   - every accepted cache key names a canonical root;
//   - a project manifest (user=false) carries no daemon settings at all.
//
// This complements the deterministic manifest tests with adversarial input; it
// does not prove the YAML decoder for every document.

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/stencil-hq/ovnfs/rules"
)

func FuzzParseLayer(f *testing.F) {
	for _, doc := range []string{
		"", "null", "{}", "rules: |\n  source *\n",
		"rules: source *\n", "cache:\n  web/dist:\n    rebuild: x\n    key: [a]\n",
		"env:\n  image: img\n  setup: [a, b]\n",
		"state: /tmp/s\nmount: ~/m\nproto: nfs\n", "local: frozen\n",
		"unknown: 1\n", "rules: 1\n", "rules: |\n  bogus *\n",
		"cache:\n  .: {}\n", "cache:\n  /: {}\n", "env: []\n",
		"state: rel\n", "state: [x]\n", "rules: |\n  source #\n",
		"---\na: 1\n---\nb: 2\n", "&a [*a]\n", "\x00\xff",
	} {
		f.Add(doc)
	}
	f.Fuzz(func(t *testing.T, doc string) {
		for _, user := range []bool{false, true} {
			l, err := parseLayer([]byte(doc), "fuzz", user)
			if err != nil {
				if l.rules != nil || l.cache != nil || l.env.Image != "" || l.env.Setup != nil || l.daemon != (Daemon{}) {
					t.Fatalf("user=%v: error with partial layer %+v", user, l)
				}
				continue
			}
			if !user && l.daemon != (Daemon{}) {
				t.Fatalf("project manifest carries daemon settings %+v", l.daemon)
			}
			for _, r := range l.rules {
				switch r.Class {
				case rules.Source, rules.Cache, rules.Local, rules.Hidden:
				default:
					t.Fatalf("accepted rule with class %q", r.Class)
				}
				if r.Text == "" || strings.TrimSpace(r.Text) != r.Text {
					t.Fatalf("accepted rule with text %q", r.Text)
				}
				again, err := rules.ParseLine(r.String(), r.Origin)
				if err != nil || again.Class != r.Class || again.Text != r.Text {
					t.Fatalf("rule %+v does not round-trip: %+v, %v", r, again, err)
				}
			}
			for k := range l.cache {
				if root, ok := cacheRoot(k); !ok || root == "" {
					t.Fatalf("accepted cache key %q does not name a root", k)
				}
			}
			again, err := parseLayer([]byte(doc), "fuzz", user)
			if err != nil {
				t.Fatalf("user=%v: accepted then failed: %v", user, err)
			}
			if a, b := layerState(l), layerState(again); a != b {
				t.Fatalf("user=%v: nondeterministic parse:\n%s\n---\n%s", user, a, b)
			}
		}
	})
}

// layerState renders everything parseLayer returns, for determinism checks.
func layerState(l layer) string {
	var b strings.Builder
	for _, r := range l.rules {
		fmt.Fprintf(&b, "rule|%q|%q|%q\n", r.Class, r.Text, r.Origin)
	}
	for _, k := range slices.Sorted(maps.Keys(l.cache)) {
		c := l.cache[k]
		fmt.Fprintf(&b, "cache|%q|%q|%q\n", k, c.Rebuild, c.Key)
	}
	fmt.Fprintf(&b, "env|%q|%q\n", l.env.Image, l.env.Setup)
	d := l.daemon
	fmt.Fprintf(&b, "daemon|%q|%q|%q|%q|%q|%q|%q|%q|%q|%q|%q|%q|%q|%q|%q\n",
		d.State, d.Mount, d.Proto, d.Memory, d.Fsync, d.BlobCache, d.Atime, d.AllowOther,
		d.NFSIOSize, d.NFSNoIntr, d.NFSXattrs, d.GitRemotes, d.GitHooks, d.Local, d.StalePurge)
	return b.String()
}
