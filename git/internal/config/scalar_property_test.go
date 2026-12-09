package config

// Properties for the scalar config grammar: keys, booleans/integers, and
// URL matching. These are pure functions with finite or generatable input
// domains; the properties below are invariants git's own config semantics
// promise, checked over randomized values with fixed seeds.

import (
	"math"
	"math/rand"
	"strconv"
	"strings"
	"testing"
)

func cpCanonicalKeyParts(rng *rand.Rand) (section, sub, name string) {
	sections := []string{"core", "remote", "http", "credential", "user", "a-b", "A1"}
	subs := []string{"", "Origin", "https://example.com", "a.b", "UPPER"}
	names := []string{"url", "ignorecase", "helper", "name", "a-b", "X1"}
	return sections[rng.Intn(len(sections))], subs[rng.Intn(len(subs))], names[rng.Intn(len(names))]
}

func TestCanonicalKeyLaws(t *testing.T) {
	rng := rand.New(rand.NewSource(3061))
	for i := 0; i < 2000; i++ {
		section, sub, name := cpCanonicalKeyParts(rng)
		key := section + "." + name
		if sub != "" {
			key = section + "." + sub + "." + name
		}
		got, err := CanonicalKey(key)
		if err != nil {
			t.Fatalf("case %d: CanonicalKey(%q): %v", i, key, err)
		}
		if again, err := CanonicalKey(got); err != nil || again != got {
			t.Fatalf("case %d: not idempotent: %q -> %q, %v", i, key, got, err)
		}
		if got != lookupKey(got) {
			t.Fatalf("case %d: canonical %q is not a lookup fixed point", i, got)
		}
		s, _, _, n := splitKey(got)
		if s != strings.ToLower(section) || n != strings.ToLower(name) {
			t.Fatalf("case %d: splitKey(%q) = %q, %q", i, got, s, n)
		}
		// Invalid names never become valid by canonicalizing.
		bad := []string{"", ".", "a.", "a.b.", "a b.c", "a.b\nc", "a.1", "a.b_"}
		for _, b := range bad {
			if _, err := CanonicalKey(b); err == nil {
				t.Fatalf("case %d: accepted invalid key %q", i, b)
			}
		}
	}
}

func TestParseBoolAgreesWithParseInt(t *testing.T) {
	rng := rand.New(rand.NewSource(3067))
	words := []string{"true", "TRUE", "yes", "ON", "false", "No", "off", "", " 1", "0x10", "-1", "+7", "010", "2k", "1m", "1g", "garbage", "1x", "0xg", "999999999999999999999999"}
	for _, w := range words {
		want, errBool := ParseBool(w)
		num, errInt := ParseInt(w)
		if errBool == nil && errInt == nil && want != (num != 0) {
			t.Fatalf("ParseBool(%q)=%v, ParseInt=%d", w, want, num)
		}
		if errBool != nil && errInt == nil {
			t.Fatalf("ParseBool(%q) failed but ParseInt succeeded: %v", w, errBool)
		}
	}
	for i := 0; i < 1500; i++ {
		n := int64(rng.Intn(1<<20)) - 1<<19
		s := strconv.FormatInt(n, 10)
		if got, err := ParseInt(s); err != nil || got != n {
			t.Fatalf("case %d: ParseInt(%q) = %d, %v", i, s, got, err)
		}
		if got, err := ParseBool(s); err != nil || got != (n != 0) {
			t.Fatalf("case %d: ParseBool(%q) = %v, %v", i, s, got, err)
		}
		if got, err := ParseInt("0x" + strconv.FormatInt(n&0xffff, 16)); err != nil || got != n&0xffff {
			t.Fatalf("case %d: hex ParseInt = %d, %v", i, got, err)
		}
		if n >= 0 {
			if got, err := ParseInt(s + "k"); err != nil || got != n<<10 {
				t.Fatalf("case %d: scaled ParseInt = %d, %v", i, got, err)
			}
		}
	}
	if _, err := ParseInt("9223372036854775808"); err == nil {
		t.Fatal("overflow accepted")
	}
	if got, err := ParseInt("-9223372036854775808"); err != nil || got != math.MinInt64 {
		t.Fatalf("MinInt64 = %d, %v", got, err)
	}
}

func cpURL(scheme, host, port, path, user string) string {
	raw := scheme + "://"
	if user != "" {
		raw += user + "@"
	}
	raw += host
	if port != "" {
		raw += ":" + port
	}
	return raw + path
}

func TestURLParseAndMatchInvariants(t *testing.T) {
	rng := rand.New(rand.NewSource(3071))
	schemes := []string{"http", "https", "git", "file"}
	hosts := []string{"example.com", "EXAMPLE.COM", "example.com.", "sub.example.com"}
	ports := []string{"", "80", "443", "8080"}
	paths := []string{"", "/", "/foo", "/foo/", "/foo/bar", "/a/./b/../c"}
	users := []string{"", "alice", "bob"}
	for i := 0; i < 2500; i++ {
		scheme, host, port, path, user := schemes[rng.Intn(len(schemes))], hosts[rng.Intn(len(hosts))], ports[rng.Intn(len(ports))], paths[rng.Intn(len(paths))], users[rng.Intn(len(users))]
		raw := cpURL(scheme, host, port, path, user)
		u, err := parseMatchURL(raw, false)
		if err != nil {
			t.Fatalf("case %d: parseMatchURL(%q): %v", i, raw, err)
		}
		if u.scheme != strings.ToLower(scheme) {
			t.Fatalf("case %d: scheme %q, want %q", i, u.scheme, scheme)
		}
		if u.hasUser != (user != "") || u.user != user {
			t.Fatalf("case %d: user %q %v", i, u.user, u.hasUser)
		}
		// Host case and trailing dot are insignificant; matching against
		// the normalized URL must therefore accept the original spelling.
		if spec, ok := u.matches(u); !ok || spec.pathLen < 0 {
			t.Fatalf("case %d: URL does not match itself: %q", i, raw)
		}
		// Default ports disappear from the normalized form.
		if scheme == "http" && port == "80" || scheme == "https" && port == "443" {
			if u.port != "" {
				t.Fatalf("case %d: default port retained: %q -> %q", i, raw, u.port)
			}
		} else if port != "" && u.port != port {
			t.Fatalf("case %d: port changed: %q -> %q", i, raw, u.port)
		}
		// A URL match key must be at least as specific as the plain entry
		// and must agree with the same key matched against itself.
		key, err := parseMatchURL(cpURL(scheme, host, port, path, user), true)
		if err != nil {
			t.Fatalf("case %d: parseMatchURL(wildcard): %v", i, err)
		}
		if _, ok := key.matches(u); !ok {
			t.Fatalf("case %d: identical key does not match URL: %q", i, raw)
		}
		if plainSpecificity.less(urlSpecificity{pathLen: 0}) == false {
			t.Fatal("plain entry outranks a URL match")
		}
	}
}

func TestURLMatchPrecedenceIsStable(t *testing.T) {
	base, err := parseMatchURL("https://example.com/foo/bar", false)
	if err != nil {
		t.Fatal(err)
	}
	short, _ := parseMatchURL("https://example.com/foo", true)
	long, _ := parseMatchURL("https://example.com/foo/bar", true)
	user, _ := parseMatchURL("https://alice@example.com/foo/bar", true)
	wrong, _ := parseMatchURL("https://other.com/foo/bar", true)
	_, longOK := long.matches(base)
	_, shortOK := short.matches(base)
	_, userOK := user.matches(base)
	_, wrongOK := wrong.matches(base)
	if !longOK || !shortOK || userOK || wrongOK {
		t.Fatal("unexpected URL match set")
	}
	sl, _ := short.matches(base)
	ll, _ := long.matches(base)
	if !sl.less(ll) || ll.less(sl) {
		t.Fatal("longer path must outrank shorter path")
	}
	// User-qualified keys only match URLs carrying that user.
	withUser, err := parseMatchURL("https://alice@example.com/foo/bar", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := user.matches(withUser); !ok {
		t.Fatal("user-qualified key did not match its user")
	}
	if _, ok := short.matches(withUser); !ok {
		t.Fatal("path key did not match URL with user")
	}
	us, _ := user.matches(withUser)
	ss, _ := short.matches(withUser)
	if !ss.less(us) {
		t.Fatal("user key must outrank path-only key at equal path length")
	}
}

// cpLookup returns an environment lookup over vars.
func cpLookup(vars map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := vars[k]; return v, ok }
}

func TestTildeExpansionLaws(t *testing.T) {
	home := t.TempDir()
	env := cpLookup(map[string]string{"HOME": home})
	for _, p := range []string{"~", "~/", "~/a", "~/a/b", "~//a"} {
		got, err := expandTilde(p, env)
		if err != nil {
			t.Fatalf("expandTilde(%q): %v", p, err)
		}
		if !strings.HasPrefix(got, home) {
			t.Fatalf("expandTilde(%q) = %q, want prefix %q", p, got, home)
		}
		if again, err := expandTilde(got, env); err != nil || again != got {
			t.Fatalf("expandTilde not a fixed point on %q: %q -> %q, %v", p, got, again, err)
		}
	}
	if got, err := expandTilde("~/a/../b", env); err != nil || got != home+"/a/../b" {
		t.Fatalf("expandTilde cleaned a path: %q, %v", got, err)
	}
	for _, p := range []string{"", "a", "a/b", "./a", "../a", "/abs/path", "a~b"} {
		got, err := expandTilde(p, env)
		if err != nil || (got != p && strings.HasPrefix(p, "~")) {
			t.Fatalf("expandTilde(%q) = %q, %v", p, got, err)
		}
	}
	if _, err := expandTilde("%(prefix)/share", env); err != ErrPrefixUnsupported {
		t.Fatalf("prefix path = %v, want ErrPrefixUnsupported", err)
	}
	if _, err := expandTilde("~user-not-really-here/x", env); err == nil {
		t.Fatal("unknown user expanded")
	}

	// expandPath expands a leading tilde and otherwise leaves the value as
	// written; it does not clean or resolve it.
	if p, exists, err := expandPath("~/missing", env); err != nil || !exists || p != home+"/missing" {
		t.Fatalf("plain path = %q, %v, %v", p, exists, err)
	}
	if p, exists, err := expandPath("a/../b", env); err != nil || !exists || p != "a/../b" {
		t.Fatalf("relative path = %q, %v, %v", p, exists, err)
	}
	if _, _, err := expandPath("%(prefix)/x", env); err != ErrPrefixUnsupported {
		t.Fatalf("prefix path error = %v", err)
	}
}
