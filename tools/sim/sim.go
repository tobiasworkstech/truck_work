package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The dev-login identities from pkg/auth/jwt.go (devClaims). There is no
// separate billing token, so billing and the auditor use the admin one.
const (
	tokenAdmin    = "truckwork-dev-admin"
	tokenCustomer = "truckwork-dev-customer"
	customerID    = "11111111-1111-1111-1111-111111111111"
)

type driverIdentity struct {
	Name, ID, Token string
}

type customerIdentity struct {
	Name, ID, Token string
}

var driverCast = []driverIdentity{
	{"bob", "22222222-2222-2222-2222-222222222222", "truckwork-dev-driver-bob"},
	{"joe", "55555555-5555-5555-5555-555555555555", "truckwork-dev-driver-joe"},
	{"peter", "77777777-7777-7777-7777-777777777777", "truckwork-dev-driver-peter"},
}

// Sim is one run.
type Sim struct {
	cfg    Config
	sc     Scenario
	pol    Policies
	client *Client
	rec    *Recorder

	runID  string
	start  time.Time
	authOn bool

	phone chan call
	radio *radio

	customers []customerIdentity // Carol first
	bank      *Bank
	bankStart time.Time
	company   int64      // the company's balance when the run began
	bankOK    bool       // the bank answered at setup
	bankMu    sync.Mutex // one payment starts at a time, so a forced outcome hits it
	mode      string     // payments as observed: "", none or sim

	trucks map[string]string // driver id to the truck made for this run
	replay *Recording
	record *Recording
	feed   *Feed

	docker      func(context.Context, ...string) error // replaced by tests
	composeFile func() (string, error)

	outMu sync.Mutex
	out   io.Writer
}

func New(cfg Config, out io.Writer) *Sim {
	sc := scenarios[cfg.Scenario]
	id := make([]byte, 4)
	_, _ = rand.Read(id)
	s := &Sim{
		cfg: cfg, sc: sc, pol: RulePolicies(sc), client: NewClient(cfg.Gateway), rec: NewRecorder(),
		runID: hex.EncodeToString(id), phone: make(chan call), radio: newRadio(), out: out,
		customers: []customerIdentity{{"carol", customerID, tokenCustomer}},
		bank:      NewBank(cfg.Bank, cfg.BankKey), trucks: map[string]string{},
		docker: runDocker, composeFile: findComposeFile,
	}
	s.client.onRetry = func(route string, attempt int, cause string) {
		s.debug("client", "retry", "", fmt.Sprintf("%s attempt %d after %s", route, attempt, cause))
	}
	return s
}

// Run performs setup, the working day and the audit. An error means the run
// could not start; a failed audit or a timeout is in the report.
func (s *Sim) Run(ctx context.Context) (*Report, error) {
	s.start = time.Now().UTC()
	if err := s.openFiles(); err != nil {
		return nil, err
	}
	if s.cfg.Feed != "" {
		stop, err := s.serveFeed(s.cfg.Feed)
		if err != nil {
			return nil, err
		}
		defer stop()
	}
	if err := s.setup(ctx); err != nil {
		return nil, err
	}
	defer s.cleanup()
	auth := "on"
	if !s.authOn {
		auth = "off"
	}
	s.log("sim", "start", "", fmt.Sprintf("run=%s seed=%d scenario=%s jobs=%d speed=%g auth=%s",
		s.runID, s.cfg.Seed, s.cfg.Scenario, s.cfg.Jobs, s.cfg.Speed, auth))

	runCtx, cancel := context.WithTimeout(ctx, s.cfg.Timeout)
	defer cancel()
	stopFaults := s.startFaults(runCtx)
	s.work(runCtx)
	stopFaults()
	s.readSettlements(runCtx)

	var audit []Check
	stopped := ""
	switch {
	case ctx.Err() != nil:
		stopped = "interrupted"
	case errors.Is(runCtx.Err(), context.DeadlineExceeded):
		stopped = "timeout after " + s.cfg.Timeout.String()
	}
	if ctx.Err() == nil {
		// Audit even after a timeout: it shows what is stuck.
		auditCtx, done := context.WithTimeout(ctx, s.cfg.AuditWait+s.cfg.AuditSettle+30*time.Second)
		defer done()
		audit = s.audit(auditCtx)
	}
	if err := s.saveRecording(); err != nil {
		return nil, err
	}
	return s.report(audit, stopped), nil
}

// plan lays the requests out from the seed: who asks, how, and when.
func (s *Sim) plan() []request {
	var out []request
	var at time.Duration
	for n := 1; n <= s.cfg.Jobs; {
		at += s.pol.Customer.Wait(deriveRNG(s.cfg.Seed, "customer", "wait", n))
		ask := s.pol.Customer.Ask(deriveRNG(s.cfg.Seed, "customer", "ask", n), n)
		haul := s.pol.Customer.Haul(deriveRNG(s.cfg.Seed, "customer", "haul", n), n)
		haul.Loads = max(1, min(ask.Loads, s.cfg.Jobs-n+1))
		if ask.Via == viaOrder && haul.Loads == 1 {
			ask.Via = viaPhone
		}
		out = append(out, request{Ask: ask, haul: haul, at: at})
		n += haul.Loads
	}
	return out
}

// work runs the agents until the dispatcher and billing are finished.
func (s *Sim) work(ctx context.Context) {
	driversCtx, stopDrivers := context.WithCancel(ctx)
	customerCtx, stopCustomer := context.WithCancel(ctx)
	defer stopDrivers()
	defer stopCustomer()

	var drivers, customers, billing sync.WaitGroup
	for _, d := range driverCast {
		drivers.Add(1)
		go func() {
			defer drivers.Done()
			s.newDriver(d).run(driversCtx)
		}()
	}
	plan := s.plan()
	start := time.Now()
	for i, who := range s.customers {
		var mine []request
		for k, r := range plan {
			if k%len(s.customers) == i {
				mine = append(mine, r)
			}
		}
		customers.Add(1)
		go func() {
			defer customers.Done()
			s.runCustomer(customerCtx, who, mine, start)
		}()
	}
	customersDone := make(chan struct{})
	go func() {
		customers.Wait()
		close(customersDone)
	}()
	dispatchDone := make(chan struct{})
	billing.Add(1)
	go func() {
		defer billing.Done()
		s.runBilling(ctx, dispatchDone, customersDone)
	}()

	d := s.runDispatcher(ctx)
	close(dispatchDone)
	stopDrivers()
	drivers.Wait()
	d.sweep(ctx)
	billing.Wait()

	// Give the customers a moment to see the last invoice, then hang up.
	select {
	case <-customersDone:
	case <-time.After(max(20*s.cfg.MinTick, s.wall(3*time.Minute))):
		stopCustomer()
		<-customersDone
	}
}

// prepare puts the drivers on duty with a truck each, and looks at the bank.
func (s *Sim) prepare(ctx context.Context) error {
	admin := API{s.client, tokenAdmin}
	for _, d := range driverCast {
		if err := admin.put(ctx, "dispatch/drivers/"+d.ID+"/duty", "dispatch/drivers/{id}/duty", map[string]bool{"on_duty": true}, nil); err != nil {
			return fmt.Errorf("put %s on duty: %w", d.Name, err)
		}
		var t Truck
		if _, err := admin.post(ctx, "trucks/trucks", "trucks/trucks", map[string]any{
			"name": "sim-" + s.runID + " " + d.Name, "type": "dump", "status": "available",
		}, &t, false); err != nil {
			return fmt.Errorf("add a truck for %s: %w", d.Name, err)
		}
		if err := admin.put(ctx, "trucks/trucks/"+t.ID+"/driver", "trucks/trucks/{id}/driver", map[string]string{"driver_id": d.ID}, nil); err != nil {
			return fmt.Errorf("give %s a truck: %w", d.Name, err)
		}
		s.trucks[d.ID] = t.ID
	}
	s.onboardCustomers(ctx)

	s.bankStart = time.Now().Add(-time.Second)
	company, _, err := s.bank.Company(ctx)
	switch {
	case err == nil:
		s.bankOK, s.company = true, company.Balance
		for _, c := range s.customers[1:] {
			if err := s.bank.Open(ctx, c.ID, 10_000_000); err != nil {
				return fmt.Errorf("open a bank account: %w", err)
			}
		}
	case s.cfg.Payments == paySim:
		return fmt.Errorf("-payments sim but the bank is not reachable: %w", err)
	}
	return nil
}

// cleanup leaves the drivers on duty and retires the run's trucks.
func (s *Sim) cleanup() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	admin := API{s.client, tokenAdmin}
	for _, d := range driverCast {
		_ = admin.put(ctx, "dispatch/drivers/"+d.ID+"/duty", "dispatch/drivers/{id}/duty", map[string]bool{"on_duty": true}, nil)
		if id := s.trucks[d.ID]; id != "" {
			_ = admin.put(ctx, "trucks/trucks/"+id+"/driver", "trucks/trucks/{id}/driver", map[string]any{"driver_id": nil}, nil)
			_, _ = admin.post(ctx, "trucks/trucks/"+id+"/status", "trucks/trucks/{id}/status",
				map[string]string{"status": "retired"}, nil, true, http.StatusOK, http.StatusConflict)
		}
	}
}

// setup checks the gateway, the auth mode and the dev identities.
func (s *Sim) setup(ctx context.Context) error {
	status, err := s.client.Do(ctx, Request{
		Method: http.MethodGet, Path: "dispatch/jobs?limit=1", Route: "GET dispatch/jobs",
		Expect: []int{http.StatusOK, http.StatusUnauthorized}, Idempotent: true,
	})
	if err != nil {
		return fmt.Errorf("cannot reach the gateway at %s: %w", s.client.base, err)
	}
	s.authOn = status == http.StatusUnauthorized

	admin := API{s.client, tokenAdmin}
	var drivers []Person
	if err := admin.get(ctx, "dispatch/drivers", "dispatch/drivers", &drivers); err != nil {
		if hasStatus(err, http.StatusUnauthorized) {
			return errors.New("auth is on but the gateway rejects the dev tokens: dev login is unavailable. " +
				"Start the stack with DEV_LOGIN_ENABLED=true INSECURE_ALLOW_DEV_LOGIN=true (make sim-up does), local use only")
		}
		return fmt.Errorf("list drivers: %w", err)
	}
	for _, want := range driverCast {
		if !slices.ContainsFunc(drivers, func(p Person) bool { return p.ID == want.ID }) {
			return fmt.Errorf("driver %s (%s) is not in the database; seed the dev identities (see tools/sim/README.md)", want.Name, want.ID)
		}
	}
	var customers []Person
	if err := admin.get(ctx, "dispatch/customers", "dispatch/customers", &customers); err != nil {
		return fmt.Errorf("list customers: %w", err)
	}
	if !slices.ContainsFunc(customers, func(p Person) bool { return p.ID == customerID }) {
		return fmt.Errorf("dev customer %s is not in the database", customerID)
	}
	return s.prepare(ctx)
}

// wall converts simulated time to real time.
func (s *Sim) wall(d time.Duration) time.Duration {
	return max(s.cfg.MinTick, time.Duration(float64(d)/s.cfg.Speed))
}

// offerTimeout is how long an offer stays open, in real time. It has its own
// floor so that a very high speed does not expire offers before a driver can
// have read them.
func (s *Sim) offerTimeout() time.Duration {
	return max(20*s.cfg.MinTick, s.wall(s.pol.Dispatcher.OfferTimeout()))
}

// answerAfter is the real time a driver waits before answering. A delay longer
// than the offer timeout stays longer after scaling.
func (s *Sim) answerAfter(d time.Duration) time.Duration {
	if t := s.pol.Dispatcher.OfferTimeout(); d > t {
		return time.Duration(float64(s.offerTimeout()) * float64(d) / float64(t))
	}
	return s.wall(d)
}

// label is the pickup text that marks a job as this run's.
func (s *Sim) label(n int, place string) string {
	return fmt.Sprintf("sim-%s #%d %s", s.runID, n, place)
}

// haulNumber returns the number of a job of this run; false for any other job.
// Agents act only on jobs for which this is true. The loads of an order share
// its label and count on from the first one's number.
func (s *Sim) haulNumber(j Job) (int, bool) {
	rest, ok := strings.CutPrefix(j.Pickup, "sim-"+s.runID+" #")
	if !ok {
		return 0, false
	}
	head, _, _ := strings.Cut(rest, " ")
	n, err := strconv.Atoi(head)
	if j.LoadNumber != nil {
		n += *j.LoadNumber - 1
	}
	return n, err == nil && n > 0
}

// since is the age limit for paging through server-stamped lists. The margin
// covers a container clock that drifts from the host's.
func (s *Sim) since() time.Time { return s.start.Add(-time.Hour) }

// runJobs lists this run's jobs as the caller sees them.
func (s *Sim) runJobs(ctx context.Context, a API, query string) ([]Job, error) {
	all, err := a.Jobs(ctx, query, s.start.Add(-time.Minute))
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(all, func(j Job) bool { _, ok := s.haulNumber(j); return !ok }), nil
}

func (s *Sim) log(agent, action, jobID, detail string) {
	s.feed.publish(Event{At: time.Now(), Agent: agent, Action: action, Job: short(jobID), Detail: detail})
	s.outMu.Lock()
	defer s.outMu.Unlock()
	fmt.Fprintf(s.out, "%s  %-13s %-16s %-8s %s\n", time.Now().Format("15:04:05.000"), agent, action, short(jobID), detail)
}

func (s *Sim) debug(agent, action, jobID, detail string) {
	if s.cfg.Verbose {
		s.log(agent, action, jobID, detail)
	}
}

// act logs and counts something an agent did.
func (s *Sim) act(agent, action, jobID, detail string) {
	s.rec.Action(agent, action)
	s.log(agent, action, jobID, detail)
}

// fail logs an unexpected API answer. A cancelled context is not one.
func (s *Sim) fail(ctx context.Context, agent, jobID string, err error) {
	if ctx.Err() == nil {
		s.log(agent, "error", jobID, err.Error())
	}
}

func short(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	if id == "" {
		return "-"
	}
	return id
}

// uid is a UUID that names one thing of this run, for Idempotency-Key.
func (s *Sim) uid(parts ...any) string {
	sum := sha256.Sum256([]byte(s.runID + "|" + fmt.Sprintln(parts...)))
	sum[6], sum[8] = sum[6]&0x0f|0x40, sum[8]&0x3f|0x80
	h := hex.EncodeToString(sum[:16])
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

// extraLabel marks a booking request that must not become a job. It is not a
// haul of the run, so haulNumber is false for it.
func (s *Sim) extraLabel(kind string, n int) string {
	return fmt.Sprintf("sim-%s %s #%d", s.runID, kind, n)
}

// offer is what the dispatcher says over the radio when offering a job. The
// number lets the driver's decision depend on the job's history and not on
// goroutine scheduling.
type offer struct {
	driverID string
	number   int
	lapse    bool // the dispatcher waits for this one to run out
}

// radio is what passes between the agents outside the API.
type radio struct {
	mu        sync.Mutex
	m         map[string]offer
	flags     map[string]bool
	abandoned map[int]bool // jobs the customer gave up asking for
}

func newRadio() *radio {
	return &radio{m: map[string]offer{}, flags: map[string]bool{}, abandoned: map[int]bool{}}
}

func (r *radio) announce(jobID string, o offer) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.m[jobID] = o
}

func (r *radio) read(jobID string) (offer, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	o, ok := r.m[jobID]
	return o, ok
}

func (r *radio) raise(flag string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.flags[flag] = true
}

// take reports a raised flag and lowers it.
func (r *radio) take(flag string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	up := r.flags[flag]
	delete(r.flags, flag)
	return up
}

func (r *radio) raised(flag string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.flags[flag]
}

func (r *radio) abandon(first, loads int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for n := first; n < first+loads; n++ {
		r.abandoned[n] = true
	}
}

func (r *radio) gaveUp() []int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Collect(maps.Keys(r.abandoned))
}
