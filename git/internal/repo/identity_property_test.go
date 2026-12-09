package repo

// Properties for the committer identity chain (fix fd79425: git-for-Windows
// discovery/init/identity). The chain is a precedence list: an explicit
// environment value must survive any config, a set-but-empty committer.*
// value is skipped while an empty user.* value counts, and sanitization must
// be idempotent. Fixed seeds keep counterexamples reproducible.

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"

	"github.com/stencil-hq/ovnfs/git/internal/config"
)

// cpEnv returns a lookup function over a small map.
func cpEnv(vars map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := vars[k]; return v, ok }
}

func cpConfig(t *testing.T, entries map[string]string) *config.Config {
	t.Helper()
	var b strings.Builder
	section := ""
	for _, k := range []string{"committer.name", "committer.email", "user.name", "user.email"} {
		v, ok := entries[k]
		if !ok {
			continue
		}
		s := strings.Split(k, ".")[0]
		if s != section {
			fmt.Fprintf(&b, "[%s]\n", s)
			section = s
		}
		fmt.Fprintf(&b, "\t%s = %q\n", strings.Split(k, ".")[1], v)
	}
	cfg, err := config.Parse([]byte(b.String()), "property")
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestCommitterPrecedenceProperty(t *testing.T) {
	rng := rand.New(rand.NewSource(3081))
	now := time.Unix(1700000000, 0)
	names := []string{"Explicit Name", "configured", "", "<bad>\nname", "  spaced  "}
	emails := []string{"a@example.com", "", "b@example.com", "<x>\ny", `"quoted"`}
	for i := 0; i < 1200; i++ {
		env := map[string]string{}
		entries := map[string]string{}
		if rng.Intn(3) == 0 {
			env["GIT_COMMITTER_NAME"] = []string{"Env Name", "", "  spaced  "}[rng.Intn(3)]
		}
		if rng.Intn(3) == 0 {
			env["GIT_COMMITTER_EMAIL"] = []string{"env@example.com", "", "<x>"}[rng.Intn(3)]
		}
		if rng.Intn(3) == 0 {
			env["GIT_COMMITTER_DATE"] = []string{"1700001234 +0530", "2020-01-02T03:04:05Z"}[rng.Intn(2)]
		}
		for _, k := range []string{"committer.name", "committer.email", "user.name", "user.email"} {
			if rng.Intn(2) == 0 {
				vals := names
				if strings.HasSuffix(k, "email") {
					vals = emails
				}
				entries[k] = vals[rng.Intn(len(vals))]
			}
		}
		cfg := cpConfig(t, entries)
		got, err := committer(cfg, cpEnv(env), now)
		if err != nil {
			t.Fatalf("case %d: %v", i, err)
		}
		if strings.ContainsAny(got.Name, "<>\n") || strings.ContainsAny(got.Email, "<>\n") {
			t.Fatalf("case %d: unsanitized identity %+v", i, got)
		}
		// An empty email is legal when explicitly set; an empty name is
		// always replaced by the account name.
		if got.Name == "" {
			t.Fatalf("case %d: empty name %+v", i, got)
		}
		if when, ok := env["GIT_COMMITTER_DATE"]; ok && when != "" {
			if !strings.HasPrefix(when, "1700") && got.When.Equal(now) {
				t.Fatalf("case %d: GIT_COMMITTER_DATE %q ignored", i, when)
			}
		} else if !got.When.Equal(now) {
			t.Fatalf("case %d: default date changed: %v", i, got.When)
		}
		// Changing an ignored lower-priority value cannot change the result.
		lower := make(map[string]string, len(entries))
		for k, v := range entries {
			lower[k] = v
		}
		if _, ok := env["GIT_COMMITTER_NAME"]; ok {
			lower["user.name"] = "totally different"
			lower["committer.name"] = "another"
			again, err := committer(cpConfig(t, lower), cpEnv(env), now)
			if err != nil || again.Name != got.Name {
				t.Fatalf("case %d: env name not authoritative: %+v vs %+v (%v)", i, got, again, err)
			}
		}
	}
}

func TestSanitizeIsIdempotentAndDropsOnlyEdgeJunk(t *testing.T) {
	rng := rand.New(rand.NewSource(3083))
	alphabet := []string{"a", "B", " ", "\t", "\n", "<", ">", ",", ":", ";", `"`, "'", "\\", "é"}
	for i := 0; i < 2000; i++ {
		var b strings.Builder
		for j := 0; j < 1+rng.Intn(8); j++ {
			b.WriteString(alphabet[rng.Intn(len(alphabet))])
		}
		in := b.String()
		once := sanitize(in)
		twice := sanitize(once)
		if once != twice {
			t.Fatalf("case %d: sanitize not idempotent %q -> %q -> %q", i, in, once, twice)
		}
		if strings.ContainsAny(once, "<>\n") {
			t.Fatalf("case %d: forbidden character in %q", i, once)
		}
		if once != "" {
			first, last := once[0], once[len(once)-1]
			if first <= ' ' || last <= ' ' || strings.ContainsRune(",:;\"'\\", rune(first)) || strings.ContainsRune(",:;\"'\\", rune(last)) {
				t.Fatalf("case %d: edge junk survived: %q -> %q", i, in, once)
			}
		}
	}
}

func TestParseInternalDatesRoundTrip(t *testing.T) {
	rng := rand.New(rand.NewSource(3087))
	zones := []string{"", " +0000", " -0330", " +0530", " +1400"}
	for i := 0; i < 2000; i++ {
		sec := int64(rng.Intn(2_000_000_000))
		zone := zones[rng.Intn(len(zones))]
		in := fmt.Sprintf("@%d%s", sec, zone)
		got, err := parseDate(in)
		if err != nil {
			t.Fatalf("case %d: parseDate(%q): %v", i, in, err)
		}
		if got.Unix() != sec {
			t.Fatalf("case %d: parseDate(%q) = %v", i, in, got)
		}
		if _, err := parseDate(in + " garbage"); err == nil {
			t.Fatalf("case %d: accepted trailing garbage", i)
		}
	}
}
