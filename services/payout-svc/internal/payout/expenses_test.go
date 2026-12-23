package payout

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/tobiasworkstech/truck_work/pkg/auth"
)

func TestDecidePlacement(t *testing.T) {
	jp := func(status string) *jobPayout { return &jobPayout{id: uuid.New(), kind: KindJob, status: status} }
	underWay, completed := jobState{underWay: true}, jobState{}
	for _, c := range []struct {
		name string
		st   jobState
		jp   *jobPayout
		want placement
		// The job's payout is another driver's.
		others bool
	}{
		{name: "draft job payout", st: completed, jp: jp(StatusDraft), want: placeJobPayout},
		{name: "pending job payout", st: completed, jp: jp(StatusPending), want: placeJobPayout},
		{name: "processing", st: completed, jp: jp("processing"), want: placeSent},
		{name: "paid", st: completed, jp: jp(StatusPaid), want: placeSent},
		{name: "returned", st: completed, jp: jp("payment_returned"), want: placeSent},
		{name: "job under way", st: underWay, jp: nil, want: placeWait},
		{name: "completed, payout not drafted yet", st: completed, jp: nil, want: placeWait},
		{name: "completed, payout is another's", st: completed, jp: nil, want: placeSeparate, others: true},
		{name: "taken from the driver", st: jobState{gone: true}, jp: jp(StatusPaid), want: placeSeparate},
		{name: "taken, payout open", st: jobState{gone: true}, jp: jp(StatusPending), want: placeSeparate},
		{name: "cancelled", st: jobState{cancelled: true}, jp: nil, want: placeSeparate},
	} {
		if got := decide(c.st, c.jp, c.jp != nil || c.others); got != c.want {
			t.Errorf("%s = %d, want %d", c.name, got, c.want)
		}
	}
}

func TestParsePeriod(t *testing.T) {
	chicago, err := time.LoadLocation("America/Chicago")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		from, to string
		ok       bool
	}{
		{"2026-03-01", "2026-03-01", true},
		{"2026-01-01", "2026-04-02", true},  // 92 days, across the clock change
		{"2026-01-01", "2026-04-03", false}, // 93
		{"2026-03-02", "2026-03-01", false},
		{"", "2026-03-01", false},
		{"2026-3-1", "2026-03-01", false},
		{"2026-02-30", "2026-03-01", false},
	} {
		if _, msg := parsePeriod(c.from, c.to, chicago); (msg == "") != c.ok {
			t.Errorf("%s..%s: %q", c.from, c.to, msg)
		}
	}
	p, _ := parsePeriod("2026-03-08", "2026-03-08", chicago)
	if p.End.Sub(p.Start) != 23*time.Hour {
		t.Errorf("day of the clock change lasts %s", p.End.Sub(p.Start))
	}
}

func TestExpenseAndAdjustmentValidation(t *testing.T) {
	long := strings.Repeat("x", 501)
	for name, msg := range map[string]string{
		"kind": invalidExpense("meals", 100, ""), "zero": invalidExpense("fuel", 0, ""),
		"too much": invalidExpense("fuel", 1_000_001, ""), "note": invalidExpense("fuel", 1, long),
		"adj zero": invalidAdjustment(0, "r", "2026-01-01"), "adj big": invalidAdjustment(-100_000_001, "r", "2026-01-01"),
		"adj reason": invalidAdjustment(1, "", "2026-01-01"), "adj date": invalidAdjustment(1, "r", "today"),
	} {
		if msg == "" {
			t.Errorf("%s accepted", name)
		}
	}
	if m := invalidExpense("toll", 1_000_000, ""); m != "" {
		t.Error(m)
	}
	if m := invalidAdjustment(-500, "advance", "2026-01-31"); m != "" {
		t.Error(m)
	}
	for cents, want := range map[int64]string{0: "$0.00", 5: "$0.05", -1234: "-$12.34"} {
		if got := money(cents); got != want {
			t.Errorf("money(%d) = %s", cents, got)
		}
	}
}

func TestSettlementPDF(t *testing.T) {
	job := uuid.New()
	s := Settlement{DriverID: uuid.New(), From: "2026-01-01", To: "2026-01-31",
		Lines:       []SettlementLine{{PayoutID: uuid.New(), JobID: &job, AmountCents: 100}, {PayoutID: uuid.New()}},
		Adjustments: []Adjustment{{AmountCents: -5, Reason: "avance — señor 漢", Date: "2026-01-02"}},
	}
	b, err := settlementPDF(s)
	if err != nil || !strings.HasPrefix(string(b), "%PDF-") {
		t.Fatalf("pdf: %v", err)
	}
}

// The service is nil: every case must be refused before it is reached.
func TestExpenseRoutesRBAC(t *testing.T) {
	mux := http.NewServeMux()
	NewHandler(nil, slog.New(slog.NewTextHandler(io.Discard, nil))).Register(mux, auth.NewDevVerifier().Middleware)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	const (
		admin    = "truckwork-dev-admin"
		driver   = "truckwork-dev-driver"
		customer = "truckwork-dev-customer"
		id       = "/expenses/11111111-1111-1111-1111-111111111111"
	)
	for _, c := range []struct {
		method, path, token, body string
		want                      int
	}{
		{"POST", "/expenses", "", "", 401},
		{"GET", "/expenses", "", "", 401},
		{"GET", id + "/receipt", "", "", 401},
		{"POST", id + "/approve", "", "", 401},
		{"POST", id + "/reject", "", "", 401},
		{"GET", "/settlements", "", "", 401},
		{"GET", "/settlements/pdf", "", "", 401},
		{"POST", "/settlement-adjustments", "", "", 401},
		{"POST", "/expenses", admin, "", 403},
		{"POST", "/expenses", customer, "", 403},
		{"GET", "/expenses", customer, "", 403},
		{"GET", id + "/receipt", customer, "", 403},
		{"POST", id + "/approve", driver, "", 403},
		{"POST", id + "/approve", customer, "", 403},
		{"POST", id + "/reject", driver, `{"note":"x"}`, 403},
		{"GET", "/settlements", customer, "", 403},
		{"GET", "/settlements/pdf", customer, "", 403},
		{"POST", "/settlement-adjustments", driver, "{}", 403},
		{"POST", "/settlement-adjustments", customer, "{}", 403},
		{"POST", "/expenses", driver, "not multipart", 400},
		{"GET", "/expenses?status=x", admin, "", 400},
		{"GET", "/expenses?job_id=x", admin, "", 400},
		{"GET", "/expenses?cursor=%25", driver, "", 400},
		{"GET", "/expenses/nope/receipt", driver, "", 400},
		{"POST", id + "/reject", admin, "", 400},
		{"POST", id + "/reject", admin, `{"note":" "}`, 400},
		{"POST", id + "/approve", admin, `nope`, 400},
		{"GET", "/settlements?from=2026-01-01&to=2026-01-02", admin, "", 400},
		{"GET", "/settlements?from=x", driver, "", 400},
		{"POST", "/settlement-adjustments", admin, `{}`, 400},
	} {
		req, err := http.NewRequest(c.method, srv.URL+c.path, strings.NewReader(c.body))
		if err != nil {
			t.Fatal(err)
		}
		if c.token != "" {
			req.Header.Set("Authorization", "Bearer "+c.token)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != c.want {
			t.Errorf("%s %s %s = %d, want %d", c.token, c.method, c.path, resp.StatusCode, c.want)
		}
	}
}
