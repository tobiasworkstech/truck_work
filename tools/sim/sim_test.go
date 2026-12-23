package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func testConfig(gateway string) Config {
	return Config{
		Gateway: gateway, Bank: gateway, BankKey: simBankKey, Keycloak: gateway, Redirect: simRedirect,
		Jobs: 8, Seed: 3, Scenario: "trouble", Speed: 3000, Timeout: 90 * time.Second,
		MinTick: 3 * time.Millisecond, AuditWait: 500 * time.Millisecond, AuditSettle: 10 * time.Millisecond,
	}
}

func decisionsOf(policies Policies, seed int64) []any {
	var out []any
	for n := 1; n <= 20; n++ {
		invoice, payout := policies.Billing.Amounts(deriveRNG(seed, "billing", n))
		out = append(out,
			policies.Customer.Wait(deriveRNG(seed, "customer", "wait", n)),
			policies.Customer.Haul(deriveRNG(seed, "customer", "haul", n), n),
			policies.Customer.Ask(deriveRNG(seed, "customer", "ask", n), n),
			policies.Customer.Review(deriveRNG(seed, "customer", "review", n), n),
			policies.Customer.Pay(deriveRNG(seed, "customer", "pay", n), n),
			fmt.Sprint(policies.Dispatcher.Cancel(deriveRNG(seed, "dispatcher", "cancel", n), n)),
			policies.Dispatcher.Reassign(deriveRNG(seed, "dispatcher", "reassign", n), n),
			policies.Dispatcher.LetExpire(deriveRNG(seed, "dispatcher", "expire", n), n),
			policies.Driver.Offer(deriveRNG(seed, "driver", "offer", n, 1), n, 1),
			policies.Driver.Trip(deriveRNG(seed, "driver", "trip", n), n),
			policies.Billing.ApproveExpense(deriveRNG(seed, "billing", "expense", n), n),
			policies.Billing.Outcome(deriveRNG(seed, "billing", "outcome", n), n),
			policies.Billing.Payout(deriveRNG(seed, "billing", "payout", n), n),
			invoice, payout)
	}
	return out
}

func TestPolicyDeterminism(t *testing.T) {
	p := RulePolicies(scenarios["trouble"])
	first := decisionsOf(p, 42)
	if !reflect.DeepEqual(first, decisionsOf(p, 42)) {
		t.Fatal("same seed gave different decisions")
	}
	if reflect.DeepEqual(first, decisionsOf(p, 43)) {
		t.Fatal("different seeds gave the same decisions")
	}
	// A job's decision must not depend on what was drawn for others before.
	want := p.Driver.Trip(deriveRNG(42, "driver", "trip", 7), 7)
	deriveRNG(42, "driver", "trip", 1).Uint64()
	if got := p.Driver.Trip(deriveRNG(42, "driver", "trip", 7), 7); got != want {
		t.Fatalf("trip of job 7 changed: %+v != %+v", got, want)
	}
}

func TestLateOffersAreAccepted(t *testing.T) {
	p := RulePolicies(Scenario{Reject: 1, Slow: 1, OfferTimeout: time.Minute})
	if d := p.Driver.Offer(deriveRNG(1), 1, 1); d.Accept || d.Delay <= time.Minute {
		t.Errorf("first offer: %+v", d)
	}
	if d := p.Driver.Offer(deriveRNG(1), 1, 5); !d.Accept || d.Delay >= time.Minute {
		t.Errorf("late offer: %+v", d)
	}
}

func TestChooseDriver(t *testing.T) {
	p := RulePolicies(scenarios["steady"])
	loads := []DriverLoad{
		{Driver: Person{ID: "a"}, Open: 1},
		{Driver: Person{ID: "b"}, Offers: 2},
		{Driver: Person{ID: "c"}, Offers: 5},
	}
	got, ok := p.Dispatcher.Choose(deriveRNG(1), loads, "")
	if !ok || got.ID != "b" {
		t.Errorf("want the free driver with fewest offers, got %+v %t", got, ok)
	}
	got, ok = p.Dispatcher.Choose(deriveRNG(1), loads, "b")
	if !ok || got.ID != "c" {
		t.Errorf("want another driver than the previous one, got %+v %t", got, ok)
	}
	loads[2].Open = 1
	if _, ok = p.Dispatcher.Choose(deriveRNG(1), loads, "b"); ok {
		t.Error("want to wait when only the previous driver is free")
	}
}

func TestFlags(t *testing.T) {
	cfg, err := parseFlags(nil, io.Discard)
	if err != nil {
		t.Fatalf("defaults: %v", err)
	}
	if cfg.Gateway != "http://localhost:18090" || cfg.Scenario != "steady" {
		t.Errorf("defaults: %+v", cfg)
	}
	for _, args := range [][]string{
		{"-scenario", "chaos"}, {"-jobs", "0"}, {"-jobs", "1001"}, {"-speed", "0"}, {"-speed", "NaN"},
		{"-timeout", "0s"}, {"-gateway", "localhost:18090"}, {"-gateway", "http://example.com"}, {"extra"},
	} {
		if _, err := parseFlags(args, io.Discard); err == nil {
			t.Errorf("%v: accepted", args)
		}
	}
	for _, name := range scenarioNames() {
		if _, err := parseFlags([]string{"-scenario", name}, io.Discard); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestLoopbackGuard(t *testing.T) {
	for _, ok := range []string{"http://localhost:18090", "http://127.0.0.1:1", "https://[::1]:8090", "http://127.5.5.5"} {
		if err := checkGateway(ok, false); err != nil {
			t.Errorf("%s refused: %v", ok, err)
		}
	}
	for _, bad := range []string{
		"http://10.0.0.5", "http://localhost.example.com", "http://127.0.0.1.example.com",
		"http://localhost@example.com", "ftp://localhost", "http://0.0.0.0",
	} {
		if err := checkGateway(bad, false); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
	if err := checkGateway("https://gateway.example.com", true); err != nil {
		t.Errorf("-allow-remote: %v", err)
	}
}

func TestSetupErrorExitCode(t *testing.T) {
	if got := realMain([]string{"-gateway", "http://example.com"}, io.Discard, io.Discard); got != exitSetup {
		t.Errorf("remote gateway: exit %d", got)
	}
	noDevLogin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer noDevLogin.Close()
	var errOut strings.Builder
	if got := realMain([]string{"-gateway", noDevLogin.URL}, io.Discard, &errOut); got != exitSetup {
		t.Errorf("no dev login: exit %d", got)
	}
	if !strings.Contains(errOut.String(), "dev login is unavailable") {
		t.Errorf("message: %s", errOut.String())
	}
}

func TestMovement(t *testing.T) {
	a, b := places[0], places[4]
	if got := interpolate(a, b, 0.5); got.Lat != (a.Lat+b.Lat)/2 || got.Lng != (a.Lng+b.Lng)/2 {
		t.Errorf("midpoint: %+v", got)
	}
	if got := interpolate(a, b, 2); got.Lat != b.Lat || got.Lng != b.Lng {
		t.Errorf("not clamped: %+v", got)
	}
	pts := legPoints(a, b)
	if len(pts) < minLegPings || len(pts) > maxLegPings {
		t.Fatalf("%d points", len(pts))
	}
	last := pts[len(pts)-1]
	if distanceKm(last, b) > 0.001 {
		t.Errorf("leg ends %f km short", distanceKm(last, b))
	}
	for i := 1; i < len(pts); i++ {
		if distanceKm(pts[i], b) >= distanceKm(pts[i-1], b) {
			t.Errorf("point %d is not closer to the target", i)
		}
	}
	if d := distanceKm(a, b); d < 5 || d > 20 {
		t.Errorf("distance %f km", d)
	}
}

func TestPingBufferKeepsOrder(t *testing.T) {
	var b PingBuffer
	trip := Trip{LossLeg: 1, LossFrom: 1, LossPings: 3}
	var sent []float64
	for i := range 6 {
		for _, p := range b.Add(Ping{Latitude: float64(i)}, trip.Lost(1, i)) {
			sent = append(sent, p.Latitude)
		}
		if i == 3 && len(sent) != 1 {
			t.Fatalf("sent during signal loss: %v", sent)
		}
	}
	if !slices.Equal(sent, []float64{0, 1, 2, 3, 4, 5}) {
		t.Errorf("order: %v", sent)
	}
	b.Add(Ping{Latitude: 9}, true)
	if got := b.Flush(); len(got) != 1 || len(b.Flush()) != 0 {
		t.Errorf("flush: %v", got)
	}
}

func TestPhotoIsAJPEG(t *testing.T) {
	img, err := photoJPEG(3)
	if err != nil || http.DetectContentType(img) != "image/jpeg" {
		t.Fatalf("%v %s", err, http.DetectContentType(img))
	}
}

func TestRunFiltering(t *testing.T) {
	f, url := newFake(t)
	f.jobs = []*Job{
		{ID: "old", CustomerID: customerID, Pickup: "sim-ffffffff #1 yard", ScheduledAt: time.Now()},
		{ID: "other", CustomerID: customerID, Pickup: "Pickup 4", ScheduledAt: time.Now()},
	}
	s := New(testConfig(url), io.Discard)
	s.start = time.Now().Add(-time.Second)
	f.jobs = append(f.jobs, &Job{ID: "mine", CustomerID: customerID, Pickup: s.label(12, "yard"), ScheduledAt: time.Now()})
	got, err := s.runJobs(context.Background(), API{s.client, tokenAdmin}, "")
	if err != nil || len(got) != 1 || got[0].ID != "mine" {
		t.Fatalf("got %+v, %v", got, err)
	}
	if n, ok := s.haulNumber(got[0]); !ok || n != 12 {
		t.Errorf("number %d %t", n, ok)
	}
}

func TestListAllFollowsCursors(t *testing.T) {
	f, url := newFake(t)
	for i := range 11 {
		f.jobs = append(f.jobs, &Job{ID: f.newID(), Pickup: "x", ScheduledAt: time.Now().Add(time.Duration(i) * time.Second)})
	}
	got, err := API{NewClient(url), tokenAdmin}.Jobs(context.Background(), "", time.Time{})
	if err != nil || len(got) != 11 {
		t.Fatalf("%d jobs, %v", len(got), err)
	}
}

func TestClientRetries(t *testing.T) {
	calls := 0
	status := http.StatusTooManyRequests
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls++; calls < 3 {
			w.WriteHeader(status)
		}
	}))
	defer srv.Close()
	for _, tc := range []struct {
		status     int
		idempotent bool
		calls      int
	}{
		{http.StatusTooManyRequests, false, 3}, // rejected before processing
		{http.StatusBadGateway, true, 3},
		{http.StatusBadGateway, false, 1}, // may have been applied
		{http.StatusConflict, true, 1},
	} {
		calls, status = 0, tc.status
		c := NewClient(srv.URL)
		c.backoff = time.Millisecond
		_, _ = c.Do(context.Background(), Request{Method: http.MethodPost, Route: "POST x", Idempotent: tc.idempotent})
		if calls != tc.calls {
			t.Errorf("status %d idempotent %t: %d calls, want %d", tc.status, tc.idempotent, calls, tc.calls)
		}
		if got := c.Routes()[0]; got.Retries != tc.calls-1 {
			t.Errorf("status %d: %d retries counted", tc.status, got.Retries)
		}
	}
}

func TestPercentile(t *testing.T) {
	var d []time.Duration
	for i := 1; i <= 100; i++ {
		d = append(d, time.Duration(i))
	}
	if got := percentile(d, 95); got != 95 {
		t.Errorf("p95 = %d", got)
	}
}

// auditFixture is one completed, billed job with everything in order.
func auditFixture(t *testing.T) (*fakeGateway, *Sim) {
	t.Helper()
	f, url := newFake(t)
	cfg := testConfig(url)
	cfg.Jobs = 1
	s := New(cfg, io.Discard)
	s.start, s.authOn = time.Now().Add(-time.Second), true

	drv, cust := driverCast[0].ID, customerID
	job := &Job{ID: f.newID(), CustomerID: cust, DriverID: &drv, Status: stCompleted, Pickup: s.label(1, "yard"), ScheduledAt: time.Now()}
	f.jobs = append(f.jobs, job)
	f.addTicket(job)
	f.tickets[0].PhotoKeys = []string{"a", "b"}
	f.events = map[string][]TimelineEvent{job.ID: {{From: stEnRoute, To: stOnSite}, {From: stOnSite, To: stCompleted}}}
	f.draftMoney(job)
	f.invoices[0].Amount, f.invoices[0].Status = 250, "pending"
	f.payouts[0].Amount, f.payouts[0].Status = 150, "paid"
	at := time.Now().UTC().Truncate(time.Microsecond)
	f.pings = append(f.pings, Position{JobID: job.ID, DriverID: drv, PingedAt: at})
	s.rec.Update(1, func(h *Haul) {
		h.JobID, h.Accepted, h.Pings = job.ID, true, []time.Time{at}
		h.Priced, h.InvoiceAmount, h.PayoutAmount = true, 250, 150
	})
	return f, s
}

func failed(checks []Check) []string {
	var out []string
	for _, c := range checks {
		if c.Status == statusFail {
			out = append(out, c.Name)
		}
	}
	return out
}

func TestAuditor(t *testing.T) {
	cancel := func(f *fakeGateway) { f.jobs[0].Status = stCancelled }
	for name, tc := range map[string]struct {
		break_ func(*fakeGateway)
		want   []string
	}{
		"all in order":     {func(*fakeGateway) {}, nil},
		"missing invoice":  {func(f *fakeGateway) { f.invoices = nil }, []string{checkMoney}},
		"duplicate ticket": {func(f *fakeGateway) { f.addTicket(f.jobs[0]) }, []string{checkTickets}},
		"leaked access":    {func(f *fakeGateway) { f.leakToDriver = true }, []string{checkDriverACL}},
		"wrong amount":     {func(f *fakeGateway) { f.invoices[0].Amount = 1 }, []string{checkMoney, checkCustomer}},
		"unpaid payout":    {func(f *fakeGateway) { f.payouts[0].Status = "pending" }, []string{checkMoney}},
		"lost position":    {func(f *fakeGateway) { f.pings = nil }, []string{checkHistory}},
		"stuck job":        {func(f *fakeGateway) { f.jobs[0].Status = stRejected }, []string{checkTerminal}},
		"billed cancelled": {cancel, []string{checkCancelled}},
		"completed twice": {func(f *fakeGateway) {
			f.events[f.jobs[0].ID] = append(f.events[f.jobs[0].ID], TimelineEvent{From: stCompleted, To: stCompleted})
		}, []string{checkOnce}},
		"internal photo link": {func(f *fakeGateway) { f.absoluteURLs = true }, []string{checkPhotos}},
	} {
		t.Run(name, func(t *testing.T) {
			f, s := auditFixture(t)
			tc.break_(f)
			checks := s.audit(context.Background())
			if got := failed(checks); !slices.Equal(got, tc.want) {
				t.Errorf("failed %v, want %v\n%+v", got, tc.want, checks)
			}
		})
	}
}

// What agents were told when they repeated themselves.
func TestAuditorFailsOnAcceptedRepeats(t *testing.T) {
	_, s := auditFixture(t)
	s.rec.Update(1, func(h *Haul) {
		h.TicketRetaps, h.TicketRetapAccepted, h.RejectedCancelRefused = 1, true, true
	})
	if got, want := failed(s.audit(context.Background())), []string{checkRetap, checkRejCancel}; !slices.Equal(got, want) {
		t.Errorf("failed %v, want %v", got, want)
	}
}

func TestAuditorSkipsAccessChecksWithoutAuth(t *testing.T) {
	f, s := auditFixture(t)
	f.authOff, s.authOn = true, false
	skipped := 0
	for _, c := range s.audit(context.Background()) {
		switch c.Name {
		case checkDriverACL, checkCustList, checkCustJob, checkCustomer:
			if c.Status != statusSkip {
				t.Errorf("%s: %s", c.Name, c.Status)
			}
			skipped++
		}
	}
	if skipped != 4 {
		t.Errorf("%d access checks reported", skipped)
	}
	if len(f.jobs) != 1 {
		t.Error("the auditor created a job with auth off")
	}
}

func runAgainstFake(t *testing.T, cfg Config) *Report {
	t.Helper()
	var log strings.Builder
	s := New(cfg, &log)
	report, err := s.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !report.Passed {
		var summary strings.Builder
		report.Print(&summary)
		t.Fatalf("run failed\n%s\n%s", log.String(), summary.String())
	}
	return report
}

func TestFullRun(t *testing.T) {
	_, url := newFake(t)
	cfg := testConfig(url)
	report := runAgainstFake(t, cfg)

	if report.Outcomes[stCompleted]+report.Outcomes[stCancelled] != cfg.Jobs || report.Outcomes[stCompleted] == 0 {
		t.Errorf("outcomes: %v", report.Outcomes)
	}
	for _, c := range report.Audit {
		if c.Status == statusFail {
			t.Errorf("%s: %s %s", c.Name, c.Status, c.Detail)
		}
	}
	for _, agent := range []string{agentCustomer, agentDispatcher, agentBilling} {
		if len(report.Agents[agent]) == 0 {
			t.Errorf("%s did nothing", agent)
		}
	}
	if len(report.Findings) != 0 {
		t.Errorf("findings: %v", report.Findings)
	}
	if err := report.WriteJSON(filepath.Join(t.TempDir(), "r.json")); err != nil {
		t.Error(err)
	}

	// Decisions that do not depend on timing repeat with the seed.
	fixed := func(r *Report) []string {
		return slices.DeleteFunc(slices.Clone(r.Decisions), func(d string) bool {
			return !strings.Contains(d, ": haul ") && !strings.Contains(d, ": ask ")
		})
	}
	_, url = newFake(t)
	cfg.Gateway = url
	if again := runAgainstFake(t, cfg); !slices.Equal(fixed(report), fixed(again)) {
		t.Errorf("decisions differ:\n%v\n%v", fixed(report), fixed(again))
	}
}

func TestTimeoutFailsTheRun(t *testing.T) {
	_, url := newFake(t)
	cfg := testConfig(url)
	cfg.Timeout = 50 * time.Millisecond
	report, err := New(cfg, io.Discard).Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if report.Passed || !strings.HasPrefix(report.Stopped, "timeout") {
		t.Errorf("passed=%t stopped=%q", report.Passed, report.Stopped)
	}
}
