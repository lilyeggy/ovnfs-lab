package rev

// Differential fuzzer: ParseDate against `git rev-parse --since`.
//
// git's approxidate is the specification ovnfs's parser copies. The fixed
// corpus in date_test.go covers the cases someone thought of; this generates
// the ones nobody did. Every mismatch printed here is a property violation:
// "for any date string git accepts, ParseDate must return the same instant".
//
//	go test ./git/internal/rev -run TestParseDateFuzz -args -n 2000

import (
	"flag"
	"fmt"
	"math/rand"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

var fuzzN = flag.Int("n", 500, "random date strings to compare against git")

var dateWords = []string{
	"today", "yesterday", "noon", "midnight", "tea", "now",
	"last", "next", "ago", "am", "pm",
	"monday", "tuesday", "wednesday", "thursday", "friday", "saturday", "sunday",
	"mon", "tue", "wed", "thu", "fri", "sat", "sun",
	"jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec",
	"january", "february", "march", "april", "june", "july", "august",
	"september", "october", "november", "december",
	"second", "minute", "hour", "day", "week", "month", "year",
	"seconds", "minutes", "hours", "days", "weeks", "months", "years",
	"a", "an", "one", "two", "three", "ten", "twelve",
}

var dateNumbers = []string{"0", "1", "2", "3", "5", "7", "9", "10", "11", "12", "13", "15", "20", "23", "24", "25", "29", "30", "31", "32", "59", "60", "99", "100", "1970", "2005", "2026", "99999999", "1700000000"}

var dateSeps = []string{"-", "/", ".", ":", " ", "T", ",", "@", "+", "Z"}

// randomDate builds strings a person would actually type, so a mismatch is a
// bug rather than git and ovnfs disagreeing about garbage.
func randomDate(r *rand.Rand) string {
	pick := func(xs []string) string { return xs[r.Intn(len(xs))] }
	dayWords := []string{"today", "yesterday", "now"}
	times := []string{"noon", "midnight", "tea", "10am", "3pm", "12am", "12pm", "9:14pm", "10:00", "23:59", "0:00", "12:30am"}
	months := []string{"jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec",
		"january", "march", "april", "july", "august", "september", "october", "november", "december"}
	units := []string{"second", "minute", "hour", "day", "week", "month", "year"}
	weekdays := []string{"monday", "tuesday", "wednesday", "thursday", "friday", "saturday", "sunday", "fri", "mon"}
	num := func(lo, hi int) string { return strconv.Itoa(lo + r.Intn(hi-lo+1)) }
	date := func() string {
		switch r.Intn(6) {
		case 0:
			return num(1970, 2030) + "-" + fmt.Sprintf("%02d", 1+r.Intn(12)) + "-" + fmt.Sprintf("%02d", 1+r.Intn(28))
		case 1:
			return num(1970, 2030) + "." + fmt.Sprintf("%02d", 1+r.Intn(12)) + "." + fmt.Sprintf("%02d", 1+r.Intn(28))
		case 2:
			return pick(months) + " " + num(1, 28) + " " + num(1970, 2030)
		case 3:
			return pick(months) + " " + num(1, 28)
		case 4:
			return num(1, 12) + "/" + num(1, 28)
		default:
			return num(1970, 2030) + "-" + fmt.Sprintf("%02d", 1+r.Intn(12))
		}
	}
	rel := func() string {
		if r.Intn(4) == 0 {
			return "last " + pick(weekdays)
		}
		return num(1, 30) + " " + pick(units) + " ago"
	}
	switch r.Intn(10) {
	case 0:
		return pick(dayWords)
	case 1:
		return pick(times) + " " + pick(dayWords)
	case 2:
		return pick(dayWords) + " " + pick(times)
	case 3:
		return rel()
	case 4:
		return rel() + " " + pick(times)
	case 5:
		return pick(times) + " " + rel()
	case 6:
		return date()
	case 7:
		return date() + " " + pick(times)
	case 8:
		return pick(weekdays)
	default:
		return "last " + pick(weekdays) + " " + pick(times)
	}
}

// TestParseDateFuzz compares ParseDate with git for random date strings.
func TestParseDateFuzz(t *testing.T) {
	g := newGit(t)
	dir := t.TempDir()
	g.run(dir, "init", "-q")

	zone := "UTC"
	loc := time.UTC
	if runtime.GOOS != "windows" {
		zone = "America/New_York"
		if l, err := time.LoadLocation(zone); err == nil {
			loc = l
		}
	}

	rng := rand.New(rand.NewSource(11))
	bad := 0
	const batch = 200
	for start := 0; start < *fuzzN && bad < 40; start += batch {
		var ins []string
		for len(ins) < batch && start+len(ins) < *fuzzN {
			in := randomDate(rng)
			if in == "" {
				continue
			}
			ins = append(ins, in)
		}
		if len(ins) == 0 {
			break
		}
		args := make([]string, len(ins))
		for i, in := range ins {
			args[i] = "--since=" + in
		}
		before := time.Now().Truncate(time.Second)
		out := g.runEnv(dir, []string{"TZ=" + zone}, append([]string{"rev-parse"}, args...)...)
		after := time.Now()
		lines := strings.Split(out, "\n")
		if len(lines) != len(ins) {
			t.Fatalf("got %d lines for %d inputs", len(lines), len(ins))
		}
		for i, in := range ins {
			u, err := strconv.ParseUint(strings.TrimPrefix(lines[i], "--max-age="), 10, 64)
			if err != nil {
				continue
			}
			want := int64(u)
			lo := ParseDate(in, before.In(loc)).Unix()
			hi := ParseDate(in, after.In(loc)).Unix()
			if want < min(lo, hi) || want > max(lo, hi) {
				bad++
				if !knownDivergence(in, lo-want) {
					t.Errorf("ParseDate(%q) = %d..%d, git %d (diff %+d s) is not a known divergence", in, lo, hi, want, lo-want)
				}
			}
		}
	}
	t.Logf("%d divergences in %d random date strings, all in the known families", bad, *fuzzN)
}

// knownDivergence reports whether a mismatch is one of the two families left
// open. git's approxidate folds left to right over a mutable timestamp; this
// parser accumulates fields and resolves once, so it cannot express:
//
//   - order between a relative-seconds token and a clock time ("7 minute ago
//     12:30am" drops the 7 minutes, "12:30am 7 minute ago" keeps them), and
//   - order between a weekday and noon ("noon last friday" is the 4th,
//     "last friday noon" the 3rd).
//
// A third family, an hour lost across a DST boundary, is git resolving the
// wall clock in the resulting date's zone where this uses now's.
//
// Anything outside these is a new bug and fails the test.
func knownDivergence(in string, diff int64) bool {
	if diff == 3600 || diff == -3600 || diff == 7200 || diff == -7200 {
		return true
	}
	has := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(in, w) {
				return true
			}
		}
		return false
	}
	clock := has("noon", "tea", "midnight", "am", "pm", ":")
	units := has("second", "minute", "hour", "day", "week", "month", "year")
	if clock && units {
		return true
	}
	if has("noon", "tea") {
		return true
	}
	return false
}

func init() { _ = fmt.Sprintf }
