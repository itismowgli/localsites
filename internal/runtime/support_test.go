package runtime

import (
	"testing"
	"time"
)

func TestPHPSupport(t *testing.T) {
	at := func(s string) time.Time { d, _ := time.Parse(time.DateOnly, s); return d.Add(12 * time.Hour) }
	for _, c := range [][3]string{{"8.2", "2026-12-31", "security fixes until December 2026"}, {"8.2", "2027-01-01", "no security fixes since December 2026"},
		{"7.4", "2026-12-25", "no security fixes since November 2022"}, {"9.9", "2026-12-25", ""}} {
		if got := PHPSupport(c[0], at(c[1])); got != c[2] {
			t.Errorf("%s on %s: %q", c[0], c[1], got)
		}
	}
}
