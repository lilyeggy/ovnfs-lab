package rules

import (
	"math/rand"
	"path"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// testFacts is a deterministic, side-effect-free Facts: every boolean and the
// size are drawn from an int so a property can enumerate its whole state.
type testFacts struct {
	state int
	size  int64
}

func (f testFacts) Dir() bool      { return f.state&1 != 0 }
func (f testFacts) Size() int64    { return f.size }
func (f testFacts) Tracked() bool  { return f.state&2 != 0 }
func (f testFacts) Ignored() bool  { return f.state&4 != 0 }
func (f testFacts) CacheDir() bool { return f.state&8 != 0 }
func (f testFacts) VenvDir() bool  { return f.state&16 != 0 }

// TestDeMorganProperties checks the boolean laws every compiled predicate must
// satisfy, over generated expressions and all 32 Facts states. A parser that
// loses a negation or swaps an operator breaks one of these laws.
func TestDeMorganProperties(t *testing.T) {
	rng := rand.New(rand.NewSource(0x64654d6f7267616e))
	atoms := []string{"tracked", "ignored", "untracked", "dir", "cachedir", "venvdir", "secret", "*.go", "docs/**", "size > 10", "size <= 1MB"}
	var gen func(int) string
	gen = func(depth int) string {
		if depth == 0 {
			return atoms[rng.Intn(len(atoms))]
		}
		switch rng.Intn(4) {
		case 0:
			return "!(" + gen(depth-1) + ")"
		case 1:
			return gen(depth-1) + " | " + gen(depth-1)
		case 2:
			return gen(depth-1) + " & " + gen(depth-1)
		default:
			return atoms[rng.Intn(len(atoms))]
		}
	}
	var check func(string)
	check = func(text string) {
		a, err := parseExpr(text)
		if err != nil {
			t.Fatalf("parse %q: %v", text, err)
		}
		b, err := parseExpr("!(" + text + ")")
		if err != nil {
			t.Fatalf("parse negation of %q: %v", text, err)
		}
		c, err := parseExpr("!!(" + text + ")")
		if err != nil {
			t.Fatalf("parse double negation of %q: %v", text, err)
		}
		for state := range 32 {
			for _, size := range []int64{0, 1, 10, 11, 1 << 20} {
				f := testFacts{state: state, size: size}
				want := a.eval("docs/readme.go", f)
				if got := c.eval("docs/readme.go", f); got != want {
					t.Fatalf("!!(%s) = %v, want %v (state %d size %d)", text, got, want, state, size)
				}
				if got := b.eval("docs/readme.go", f); got != !want {
					t.Fatalf("!(%s) = %v, want %v (state %d size %d)", text, got, !want, state, size)
				}
			}
		}
	}
	// Exhaust every atom and unary shape, then sample nested expressions.
	for _, a := range atoms {
		check(a)
		check("!(" + a + ")")
	}
	for range 60 {
		check(gen(3))
	}
}

// TestParseRoundTripProperties checks that a rule parses exactly as written
// once its comment and whitespace are stripped, and that its text re-parses
// to the same decision on every Facts state. A lossy String breaks manifests
// written after a rule has been edited.
func TestParseRoundTripProperties(t *testing.T) {
	rng := rand.New(rand.NewSource(0x726f756e64746970))
	atoms := []string{"tracked", "secret", "*.go", ".env.*", "a/b/**", "docs/[!a-z]*", "size >= 1KiB"}
	classes := []string{"source", "cache", "local", "hidden"}
	for i := range 250 {
		atom := atoms[rng.Intn(len(atoms))]
		if rng.Intn(2) == 0 {
			atom = "!(" + atom + ") | " + atoms[rng.Intn(len(atoms))]
		}
		class := classes[rng.Intn(len(classes))]
		text := "\t" + class + "   " + atom + "  # note " + strconv.Itoa(i)
		r, err := ParseLine(text, "test")
		if err != nil {
			t.Fatalf("ParseLine(%q): %v", text, err)
		}
		if want := class + " " + atom; r.String() != want {
			t.Fatalf("String() = %q, want %q", r.String(), want)
		}
		again, err := ParseLine(r.String(), "again")
		if err != nil {
			t.Fatalf("reparse %q: %v", r.String(), err)
		}
		for state := range 32 {
			f := testFacts{state: state, size: int64(rng.Intn(3000))}
			if got, want := again.Matches("a/b/c.go", f), r.Matches("a/b/c.go", f); got != want {
				t.Fatalf("reparsed rule differs at state %d: %v != %v", state, got, want)
			}
		}
	}
}

// TestClassifyProperties checks the ancestor-precedence contract of Classify
// against an independently written reference implementation. A rule that
// decides a directory must decide its whole subtree, even if a later prefix
// would match a different rule.
func TestClassifyProperties(t *testing.T) {
	lines := []string{
		"hidden .DS_Store | ._*",
		"local secret",
		"hidden dir & (.venv | .tox)",
		"cache dir & (node_modules | build)",
		"local ignored",
		"source *",
	}
	parsed, err := Parse(strings.Join(lines, "\n"), "test", 1)
	if err != nil {
		t.Fatal(err)
	}
	set := Set{Rules: parsed}
	// The reference works on path components alone, independent of Set.Match:
	// a deciding ancestor always wins over a rule on the leaf.
	decision := func(name string, dir bool) Class {
		switch {
		case name == ".DS_Store":
			return Hidden
		case name == ".env" && !dir: // the `secret` predicate matches credential files
			return Local
		case name == "ignored":
			return Local
		case dir && (name == ".venv" || name == ".tox"):
			return Hidden
		case dir && (name == "node_modules" || name == "build"):
			return Cache
		}
		return Source
	}
	reference := func(p string) Class {
		parts := strings.Split(p, "/")
		for i, name := range parts {
			if c := decision(name, i < len(parts)-1); c != Source {
				return c
			}
		}
		return Source
	}
	leaf := ""
	facts := func(prefix string) Facts {
		base := path.Base(prefix)
		state := 0
		if prefix != leaf {
			state |= 1 // real prefixes are directories; the leaf is a file
		}
		if base == "ignored" {
			state |= 4
		}
		return testFacts{state: state}
	}
	names := []string{"a", "b", "build", "node_modules", ".venv", "secret", "ignored", ".DS_Store", ".env", "c.txt"}
	for _, first := range names {
		for _, second := range names {
			for _, third := range names {
				p := first + "/" + second + "/" + third
				leaf = p
				got := set.Classify(p, facts)
				want := reference(p)
				if got.Class != want {
					t.Fatalf("Classify(%q) = %q at %q, want %q", p, got.Class, got.At, want)
				}
				if want == Source && got.At != p {
					t.Fatalf("Classify(%q) decided at %q, want %q", p, got.At, p)
				}
			}
		}
	}
}

// TestSecretPredicateProperties pins the class of credential names: a path's
// directory components must never make a file secret, and a known secret name
// must stay secret in any directory. This generalizes the hidden-rule fixes
// that classify inherited paths by their own name.
func TestSecretPredicateProperties(t *testing.T) {
	files := []string{".env", ".env.production", ".env.example", "credentials.json", "id_rsa", "server.key", "notes.txt", "README.md"}
	dirs := []string{".ssh", ".aws", "node_modules", "src"}
	for _, dir := range dirs {
		for _, name := range files {
			p := path.Join(dir, name)
			if got, want := IsSecret(p, false), IsSecret(name, false); got != want {
				t.Fatalf("IsSecret(%q) = %v, want %v", p, got, want)
			}
			r, err := ParseLine("local secret", "test")
			if err != nil {
				t.Fatal(err)
			}
			if got := r.Matches(p, testFacts{}); got != IsSecret(name, false) {
				t.Fatalf("secret predicate(%q) = %v, want %v", p, got, IsSecret(name, false))
			}
		}
	}
	var names []string
	for _, d := range dirs {
		for _, f := range files {
			names = append(names, path.Join(d, f))
		}
	}
	sort.Strings(names)
	for i := 1; i < len(names); i++ {
		if names[i] == names[i-1] {
			t.Fatalf("duplicate generated name %q", names[i])
		}
	}
}
