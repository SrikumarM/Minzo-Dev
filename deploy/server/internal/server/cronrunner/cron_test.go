// SPDX-License-Identifier: Apache-2.0

package cronrunner

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func at(s string) time.Time {
	t, err := time.Parse("2006-01-02 15:04", s)
	if err != nil {
		panic(err)
	}
	return t
}

func TestMatches(t *testing.T) {
	// 2026-10-18 is a Sunday, 2026-10-19 a Monday, 2026-10-24 a Saturday.
	tests := []struct {
		cron string
		at   string
		want bool
	}{
		{"*/15 * * * *", "2026-10-22 07:00", true},
		{"*/15 * * * *", "2026-10-22 07:15", true},
		{"*/15 * * * *", "2026-10-22 07:30", true},
		{"*/15 * * * *", "2026-10-22 07:45", true},
		{"*/15 * * * *", "2026-10-22 07:20", false},
		{"0 2 * * 1-5", "2026-10-19 02:00", true},
		{"0 2 * * 1-5", "2026-10-23 02:00", true},
		{"0 2 * * 1-5", "2026-10-24 02:00", false},
		{"0 2 * * 1-5", "2026-10-18 02:00", false},
		{"0 2 * * 1-5", "2026-10-19 03:00", false},
		{"0 2 * * 1-5", "2026-10-19 02:01", false},
		{"30 18 * * 0", "2026-10-18 18:30", true},
		{"30 18 * * 7", "2026-10-18 18:30", true},
		{"30 18 * * 7", "2026-10-19 18:30", false},
		{"30 18 * * 5-7", "2026-10-18 18:30", true},
		// Vixie: both day fields restricted, either one fires.
		{"0 0 1 * 1", "2026-11-01 00:00", true}, // a Sunday, the 1st
		{"0 0 1 * 1", "2026-10-19 00:00", true}, // a Monday
		{"0 0 1 * 1", "2026-10-20 00:00", false},
		// A field that starts with * is not restricted, so both must match.
		{"0 0 */2 * 1", "2026-10-19 00:00", true},  // Monday the 19th
		{"0 0 */2 * 1", "2026-10-26 00:00", false}, // Monday the 26th
		{"0 0 */2 * 1", "2026-10-21 00:00", false}, // Wednesday the 21st
		{"0 0 1 * *", "2026-10-19 00:00", false},
		{"0 0 * * 1", "2026-11-01 00:00", false},
		{"0 0 1 1,7 *", "2026-07-01 00:00", true},
		{"0 0 1 1,7 *", "2026-06-01 00:00", false},
		{"5,10-12,50-59/3 * * * *", "2026-10-22 01:11", true},
		{"5,10-12,50-59/3 * * * *", "2026-10-22 01:53", true},
		{"5,10-12,50-59/3 * * * *", "2026-10-22 01:54", false},
		{"0 9-17/4 * * *", "2026-10-22 13:00", true},
		{"0 9-17/4 * * *", "2026-10-22 15:00", false},
		{"0  0\t* * *", "2026-10-22 00:00", true},
	}
	for _, tt := range tests {
		t.Run(tt.cron+"@"+tt.at, func(t *testing.T) {
			s, err := Parse(tt.cron)
			if err != nil {
				t.Fatal(err)
			}
			if got := s.Matches(at(tt.at)); got != tt.want {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestParseHugeStepDoesNotOverflow(t *testing.T) {
	// A step past the field span must not wrap v negative and panic on 1<<v; it hits only lo.
	s, err := Parse("* * */9223372036854775807 * *")
	if err != nil {
		t.Fatal(err)
	}
	if !s.Matches(at("2026-10-01 00:00")) { // day of month 1 (the field min) matches
		t.Fatal("day 1 must match")
	}
	if s.Matches(at("2026-10-02 00:00")) {
		t.Fatal("day 2 must not match")
	}
}

func TestMatchesUsesUTC(t *testing.T) {
	s, err := Parse("0 2 * * *")
	if err != nil {
		t.Fatal(err)
	}
	kl := time.FixedZone("UTC+8", 8*3600)
	if !s.Matches(time.Date(2026, 10, 22, 10, 0, 0, 0, kl)) {
		t.Fatal("10:00 at UTC+8 is 02:00 UTC and must match")
	}
	if s.Matches(time.Date(2026, 10, 22, 2, 0, 0, 0, kl)) {
		t.Fatal("02:00 at UTC+8 is 18:00 UTC and must not match")
	}
}

func TestParseErrors(t *testing.T) {
	tests := []struct {
		cron string
		pos  int
		want string
	}{
		{"61 * * * *", 0, "minute"},
		{"* * *", 5, "five fields"},
		{"* * * * * *", 10, "five fields"},
		{"*/0 * * * *", 0, "step"},
		{"* 24 * * *", 2, "hour"},
		{"* * 0 * *", 4, "day of month"},
		{"* * * 13 *", 6, "month"},
		{"* * * * 8", 8, "day of week"},
		{"0 0 * * 5-3", 8, "day of week"},
		{"0 0 * * MON", 8, "day of week"},
		{"0 0 * * 1,", 8, "day of week"},
		{"0 0 * * -1", 8, "day of week"},
		{"0 0 * * 1/2", 8, "day of week"},
		{"é 0 * * *", 0, "minute"},
		{"0 é * * *", 2, "hour"},
		{"", 0, "five fields"},
	}
	for _, tt := range tests {
		t.Run(tt.cron, func(t *testing.T) {
			_, err := Parse(tt.cron)
			var e *Error
			if !errors.As(err, &e) {
				t.Fatalf("got %v, want *Error", err)
			}
			if e.Pos != tt.pos || !strings.Contains(e.Msg, tt.want) {
				t.Fatalf("got %d %q, want %d %q", e.Pos, e.Msg, tt.pos, tt.want)
			}
		})
	}
}
