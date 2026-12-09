package rev

// Deterministic properties for ParseDate, covering 9b20037 ("read a slash
// date past the month's end as last year's, as git does").
//
// The existing Tests are a fixed corpus and a differential fuzzer against
// git. These check the rule itself over every month, with no subprocess and
// a frozen clock, so they run in CI on any machine.

import (
	"math/rand"
	"strconv"
	"testing"
	"time"
)

// TestParseDateMonthRolloverProperty checks git's approximate rule "a month
// after now's, named without a year, is last year's" for every month. The
// named-month spelling is never subject to the ten-day slash-date guard, so
// the rule must hold for any day of the month.
func TestParseDateMonthRolloverProperty(t *testing.T) {
	now := time.Date(2026, time.November, 23, 10, 0, 0, 0, time.UTC)
	for m := 1; m <= 12; m++ {
		for _, day := range []int{1, 2, 7, 15, 23, 28, 31} {
			in := monthNames[m-1] + " " + strconv.Itoa(day)
			wantYear := now.Year()
			if m > int(now.Month()) {
				wantYear--
			}
			want := time.Date(wantYear, time.Month(m), day, 10, 0, 0, 0, time.UTC)
			if got := ParseDate(in, now); !got.Equal(want) {
				t.Fatalf("ParseDate(%q) = %v, want %v", in, got, want)
			}
		}
	}
}

// TestParseDateSlashRolloverProperty checks the same month rule for slash
// dates that the ten-day rule lets through. On 23 November, "12/1" is eight
// days ahead and so accepted as last December's first (the 9b20037 case);
// earlier months are this year's.
func TestParseDateSlashRolloverProperty(t *testing.T) {
	now := time.Date(2026, time.November, 23, 10, 0, 0, 0, time.UTC)
	for m := 1; m <= 12; m++ {
		in := strconv.Itoa(m) + "/1"
		wantYear := now.Year()
		if m > int(now.Month()) {
			wantYear--
		}
		want := time.Date(wantYear, time.Month(m), 1, 10, 0, 0, 0, time.UTC)
		if got := ParseDate(in, now); !got.Equal(want) {
			t.Fatalf("ParseDate(%q) = %v, want %v", in, got, want)
		}
	}
}

// TestParseDateRelativeDaysProperty pins the calendar arithmetic of "N days
// ago": in UTC with a frozen clock it must be exactly AddDate(0, 0, -N),
// including across month and year boundaries.
func TestParseDateRelativeDaysProperty(t *testing.T) {
	now := time.Date(2026, time.December, 31, 10, 0, 0, 0, time.UTC)
	for n := 0; n <= 400; n++ {
		in := strconv.Itoa(n) + " days ago"
		want := now.AddDate(0, 0, -n)
		if got := ParseDate(in, now); !got.Equal(want) {
			t.Fatalf("ParseDate(%q) = %v, want %v", in, got, want)
		}
	}
}

// TestParseDateNeverFailsProperty checks the documented total-function
// contract: arbitrary input, including garbage, never panics and parses to
// the same instant twice. git's approxidate never fails, and neither may the
// port.
func TestParseDateNeverFailsProperty(t *testing.T) {
	now := time.Date(2026, time.November, 23, 10, 0, 0, 0, time.UTC)
	alphabet := []byte("0123456789abcXYZ-/.:@,+ \t()[]|&!")
	rng := rand.New(rand.NewSource(0x9b20037))
	for range 3000 {
		n := rng.Intn(40)
		b := make([]byte, n)
		for i := range b {
			b[i] = alphabet[rng.Intn(len(alphabet))]
		}
		if rng.Intn(10) == 0 {
			// A UTF-8 rune the tokenizer must ignore rather than split badly.
			b = append(b, "é "[0:2]...)
		}
		in := string(b)
		first := ParseDate(in, now)
		if second := ParseDate(in, now); !first.Equal(second) {
			t.Fatalf("ParseDate(%q) not deterministic: %v then %v", in, first, second)
		}
	}
}
