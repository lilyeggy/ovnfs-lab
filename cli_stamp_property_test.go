package main

import (
	"math/rand"
	"regexp"
	"strings"
	"testing"
	"time"
)

// TestStampIsOneWordProperty checks that every table time is local, to the
// minute and a single blank-delimited word, so later columns, PATH included,
// stay where a script splitting rows on blanks expects them (d40c999).
func TestStampIsOneWordProperty(t *testing.T) {
	if got := stamp(time.Time{}); got != "-" {
		t.Fatalf("stamp(zero) = %q, want -", got)
	}
	oneWord := regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}$`)
	rng := rand.New(rand.NewSource(0x5354414d504553))
	// A bounded domain of instants: 1970 through 2100, any second, plus
	// offsets from a few zones so the local conversion is exercised.
	zones := []*time.Location{time.UTC, time.FixedZone("east", 14*60*60), time.FixedZone("west", -12*60*60), time.Local}
	lo := time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC).Unix()
	hi := time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC).Unix()
	for i := 0; i < 200; i++ {
		loc := zones[rng.Intn(len(zones))]
		at := time.Unix(lo+rng.Int63n(hi-lo), rng.Int63n(int64(time.Second))).In(loc)
		got := stamp(at)
		want := at.Local().Format("2006-01-02T15:04")
		if got != want {
			t.Fatalf("stamp(%v) = %q, want %q", at, got, want)
		}
		if !oneWord.MatchString(got) || len(strings.Fields(got)) != 1 || strings.ContainsAny(got, " \t\n") {
			t.Fatalf("stamp(%v) = %q, want one word like 2006-01-02T15:04", at, got)
		}
		// The same local minute renders the same cell regardless of seconds.
		lt := at.Local()
		sameMinute := time.Date(lt.Year(), lt.Month(), lt.Day(), lt.Hour(), lt.Minute(), rng.Intn(60), rng.Intn(int(time.Second)), lt.Location())
		if stamp(sameMinute) != want {
			t.Fatalf("stamp(%v) and stamp(%v) differ within one minute: %q, %q", at, sameMinute, got, stamp(sameMinute))
		}
	}
}
