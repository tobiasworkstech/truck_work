// The full day against the fake platform, in both payment modes.
package main

import (
	"context"
	"io"
	"strings"
	"testing"
)

func fulldayConfig(url, payments string) Config {
	cfg := testConfig(url)
	cfg.Scenario, cfg.Jobs, cfg.Payments, cfg.Speed = "fullday", 30, payments, 1500
	return cfg
}

func TestFullDay(t *testing.T) {
	for _, mode := range []string{payNone, paySim} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			f, url := newFake(t)
			f.payments = mode == paySim
			report := runAgainstFake(t, fulldayConfig(url, mode))
			if report.Payments != mode {
				t.Errorf("observed payments %q", report.Payments)
			}
			for _, c := range report.Audit {
				if c.Status == statusSkip && (mode == paySim || !strings.Contains(c.Detail, "payments are off")) {
					t.Errorf("%s was not checked: %s", c.Name, c.Detail)
				}
			}
			if len(report.Notes) != 0 {
				t.Errorf("notes: %v", report.Notes)
			}
			t.Logf("exercised %s", counts(report.Exercised))
		})
	}
}

// A day in which something never happens must fail.
func TestFullDayFailsWhenABehaviourIsMissing(t *testing.T) {
	f, url := newFake(t)
	f.noLogins, f.offerTTL = true, 0 // no offer ever runs out
	s := New(fulldayConfig(url, payNone), io.Discard)
	report, err := s.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range report.Audit {
		if c.Name == checkBehaviours {
			if c.Status != statusFail || !strings.Contains(c.Detail, "offer_expired never happened") {
				t.Errorf("%s %s", c.Status, c.Detail)
			}
		} else if c.Status == statusFail {
			t.Errorf("%s: %s", c.Name, c.Detail)
		}
	}
	if report.Passed {
		t.Error("the run passed")
	}
}
