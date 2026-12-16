package main

import (
	"strings"
	"testing"
	"time"
)

// The line an operator reads: what is spent, what the cap is, what stays free and when the period
// turns over.
func TestDescribeTrafficLine(t *testing.T) {
	t.Parallel()
	end := time.Date(2027, 1, 15, 0, 0, 0, 0, time.UTC)
	line := describeTrafficLine(jsonTraffic{
		Cap: 100 << 30, Reserve: 5 << 30, Used: 12<<30 + 512<<20, PeriodEnd: end,
	})
	for _, want := range []string{"12.5 GiB", "100 GiB", "5 GiB", "2027-01-15"} {
		if !strings.Contains(line, want) {
			t.Errorf("line = %q, want it to hold %q", line, want)
		}
	}
	limited := describeTrafficLine(jsonTraffic{Cap: 100 << 30, Used: 95 << 30, PeriodEnd: end, Limited: true})
	if !strings.Contains(limited, "proxying is off until 2027-01-15") {
		t.Errorf("limited line = %q", limited)
	}
}

// Sizes are rounded for the eye and never shown as a raw byte count above a kibibyte.
func TestHumanBytes(t *testing.T) {
	t.Parallel()
	cases := map[uint64]string{
		0:         "0 B",
		512:       "512 B",
		1536:      "1.5 KiB",
		5 << 30:   "5 GiB",
		13 << 40:  "13 TiB",
		7<<20 + 0: "7 MiB",
	}
	for in, want := range cases {
		if got := humanBytes(in); got != want {
			t.Errorf("humanBytes(%d) = %q, want %q", in, got, want)
		}
	}
}
