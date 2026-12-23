package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	"time"
)

// Report is the result of a run.
type Report struct {
	RunID     string                    `json:"run_id"`
	Seed      int64                     `json:"seed"`
	Scenario  string                    `json:"scenario"`
	Jobs      int                       `json:"jobs"`
	Speed     float64                   `json:"speed"`
	Auth      bool                      `json:"auth"`
	Seconds   float64                   `json:"seconds"`
	Stopped   string                    `json:"stopped,omitempty"`
	Outcomes  map[string]int            `json:"outcomes"`
	Agents    map[string]map[string]int `json:"agents"`
	Routes    []RouteReport             `json:"routes"`
	Audit     []Check                   `json:"audit"`
	Findings  []Finding                 `json:"findings"`
	Payments  string                    `json:"payments"` // none or sim, as observed
	Exercised map[string]int            `json:"exercised"`
	Notes     []string                  `json:"notes"`
	Decisions []string                  `json:"decisions"`
	Passed    bool                      `json:"passed"`
}

func (s *Sim) report(audit []Check, stopped string) *Report {
	r := &Report{
		RunID: s.runID, Seed: s.cfg.Seed, Scenario: s.cfg.Scenario, Jobs: s.cfg.Jobs, Speed: s.cfg.Speed,
		Auth: s.authOn, Seconds: time.Since(s.start).Round(100 * time.Millisecond).Seconds(), Stopped: stopped,
		Outcomes: map[string]int{}, Audit: audit,
	}
	// Outcomes come from the platform, not from the agents' memory.
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	jobs, err := s.runJobs(ctx, API{s.client, tokenAdmin}, "")
	if err != nil {
		r.Outcomes["unknown"] = s.cfg.Jobs
	} else {
		for _, j := range jobs {
			r.Outcomes[j.Status]++
		}
		if missing := s.cfg.Jobs - len(jobs); missing > 0 {
			r.Outcomes["not_created"] = missing
		}
	}
	r.Agents, r.Routes = s.rec.Actions(), s.client.Routes()
	r.Findings, r.Decisions = s.rec.Findings(), s.rec.Decisions()
	r.Payments, r.Exercised, r.Notes = s.mode, s.rec.Done(), s.rec.RunRecord().Notes
	r.Passed = stopped == "" && len(audit) > 0 &&
		!slices.ContainsFunc(audit, func(c Check) bool { return c.Status == statusFail })
	return r
}

func counts(m map[string]int) string {
	parts := make([]string, 0, len(m))
	for _, k := range slices.Sorted(maps.Keys(m)) {
		parts = append(parts, fmt.Sprintf("%s=%d", k, m[k]))
	}
	return strings.Join(parts, " ")
}

// Print writes the final summary.
func (r *Report) Print(w io.Writer) {
	fmt.Fprintf(w, "\n== summary: run %s, scenario %s, seed %d, %d jobs, %.1fs\n", r.RunID, r.Scenario, r.Seed, r.Jobs, r.Seconds)
	fmt.Fprintf(w, "outcomes: %s\n", counts(r.Outcomes))

	fmt.Fprintln(w, "\nagent actions")
	for _, a := range slices.Sorted(maps.Keys(r.Agents)) {
		fmt.Fprintf(w, "  %-13s %s\n", a, counts(r.Agents[a]))
	}

	var calls, errs, retries int
	fmt.Fprintf(w, "\n%-44s %7s %6s %7s %8s\n", "route", "calls", "errors", "retries", "p95 ms")
	for _, rt := range r.Routes {
		calls, errs, retries = calls+rt.Calls, errs+rt.Errors, retries+rt.Retries
		fmt.Fprintf(w, "%-44s %7d %6d %7d %8.1f\n", rt.Route, rt.Calls, rt.Errors, rt.Retries, rt.P95ms)
	}
	fmt.Fprintf(w, "%-44s %7d %6d %7d\n", "total", calls, errs, retries)

	fmt.Fprintf(w, "\npayments: %s\n", map[string]string{"": "not observed", payNone: "off", paySim: "SIMULATED bank"}[r.Payments])
	fmt.Fprintf(w, "exercised: %s\n", counts(r.Exercised))
	for _, n := range r.Notes {
		fmt.Fprintf(w, "note: %s\n", n)
	}

	fmt.Fprintln(w, "\naudit")
	if len(r.Audit) == 0 {
		fmt.Fprintln(w, "  not run")
	}
	for _, c := range r.Audit {
		fmt.Fprintf(w, "  %-4s  %s (%s)\n", c.Status, c.Name, c.Detail)
	}

	fmt.Fprintln(w, "\nknown issues observed (these do not fail the run)")
	if len(r.Findings) == 0 {
		fmt.Fprintln(w, "  none")
	}
	for _, f := range r.Findings {
		fmt.Fprintf(w, "  %s x%d: %s [%s]\n", f.ID, f.Count, f.Text, f.Example)
	}

	result := "PASS"
	if !r.Passed {
		result = "FAIL"
		if r.Stopped != "" {
			result += " (" + r.Stopped + ")"
		}
	}
	fmt.Fprintf(w, "\nresult: %s\n", result)
}

// WriteJSON saves the report.
func (r *Report) WriteJSON(path string) error {
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o644)
}
