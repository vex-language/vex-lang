package tests

import (
	"testing"
	"time"
)

func TestParseProgramTimeout(t *testing.T) {
	for _, c := range []struct {
		value string
		want  time.Duration
		from  string
	}{
		{"", 3 * time.Minute, "the default"},
		{"8m", 8 * time.Minute, "VEX_PROGRAM_TIMEOUT"},
		{"90s", 90 * time.Second, "VEX_PROGRAM_TIMEOUT"},
	} {
		got, from, err := parseProgramTimeout(c.value)
		if err != nil || got != c.want || from != c.from {
			t.Errorf("%q: got %v from %q, %v; want %v from %q", c.value, got, from, err, c.want, c.from)
		}
	}
	// A value that doesn't parse, or isn't positive, is an error, never
	// the default.
	for _, value := range []string{"8", "eight minutes", "0s", "-1m", " 8m"} {
		if got, _, err := parseProgramTimeout(value); err == nil {
			t.Errorf("%q: got %v and no error", value, got)
		}
	}
}
