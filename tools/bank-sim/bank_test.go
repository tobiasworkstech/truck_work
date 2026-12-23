package main

import (
	"errors"
	"fmt"
	mrand "math/rand/v2"
	"sync"
	"testing"
	"time"
)

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func newClock() *fakeClock { return &fakeClock{t: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)} }

func (c *fakeClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }

func (c *fakeClock) Add(d time.Duration) { c.mu.Lock(); defer c.mu.Unlock(); c.t = c.t.Add(d) }

func options() Options {
	return Options{SettleDelay: 2 * time.Second, ReturnDelay: 5 * time.Second,
		Webhooks: WebhookOptions{Secret: "s", MaxAttempts: 3, Backoff: time.Second, MaxBackoff: time.Minute, ReorderDelay: 3 * time.Second}}
}

type fixture struct {
	*Bank
	t                         *testing.T
	clock                     *fakeClock
	company, customer, driver string
}

func newFixture(t *testing.T, opt Options) *fixture {
	t.Helper()
	clock := newClock()
	b, err := NewBank(opt, clock, mrand.NewPCG(1, 0), "")
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{Bank: b, t: t, clock: clock}
	f.company = f.open(KindCompany, "co", 0)
	f.customer = f.open(KindCustomer, "cust", 10_000)
	f.driver = f.open(KindDriver, "drv", 0)
	return f
}

func (f *fixture) open(kind, owner string, cents int64) string {
	f.t.Helper()
	a, _, err := f.CreateAccount(NewAccount{OwnerRef: owner, Kind: kind, Name: owner, Opening: cents})
	if err != nil {
		f.t.Fatal(err)
	}
	return a.ID
}

func (f *fixture) send(key, from, to string, cents int64) Transfer {
	f.t.Helper()
	tr, _, err := f.CreateTransfer(key, NewTransfer{From: from, To: to, Amount: cents, Reference: key})
	if err != nil {
		f.t.Fatal(err)
	}
	return tr
}

func (f *fixture) pass(d time.Duration) {
	f.t.Helper()
	f.clock.Add(d)
	if err := f.Tick(); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) expect(id string, balance, available int64) {
	f.t.Helper()
	a, err := f.Account(id)
	if err != nil || a.Balance != balance || a.Available != available {
		f.t.Fatalf("account %s: balance %d available %d err %v, want %d / %d", a.Name, a.Balance, a.Available, err, balance, available)
	}
}

func (f *fixture) state(id, state, code string) {
	f.t.Helper()
	tr, err := f.Transfer(id)
	if err != nil || tr.State != state || tr.FailureCode != code {
		f.t.Fatalf("transfer: state %q code %q err %v, want %q %q", tr.State, tr.FailureCode, err, state, code)
	}
}

func (f *fixture) balanced() {
	f.t.Helper()
	c, err := f.Check()
	if err != nil || !c.Balanced || c.Total != 0 {
		f.t.Fatalf("ledger not balanced: %+v %v", c, err)
	}
}

func TestHoldsSettlementAndOverdraft(t *testing.T) {
	f := newFixture(t, options())
	tr := f.send("a", f.customer, f.company, 7_000)
	f.expect(f.customer, 10_000, 3_000)
	f.expect(f.company, 0, 0)

	over := f.send("b", f.customer, f.company, 3_001)
	f.state(over.ID, StateFailed, FailInsufficient)
	f.expect(f.customer, 10_000, 3_000) // a failed transfer holds nothing

	f.pass(time.Second)
	f.state(tr.ID, StatePending, "")
	f.pass(time.Second)
	f.state(tr.ID, StateSettled, "")
	f.expect(f.customer, 3_000, 3_000)
	f.expect(f.company, 7_000, 7_000)

	f.state(f.send("c", f.company, f.driver, 7_001).ID, StateFailed, FailInsufficient)
	f.state(f.send("d", f.driver, f.company, 1).ID, StateFailed, FailInsufficient)
	f.balanced()
}

func TestCompanyOverdraftLimitAndFees(t *testing.T) {
	opt := options()
	opt.OverdraftLimit, opt.FeeCents, opt.FeeBPS = 500, 10, 100
	f := newFixture(t, opt)

	// Incoming: the fee (10 + 1%) comes out of the company.
	in := f.send("in", f.customer, f.company, 1_000)
	if in.Fee != 20 {
		t.Fatalf("fee %d", in.Fee)
	}
	f.pass(2 * time.Second)
	f.expect(f.company, 980, 980)
	f.expect(f.customer, 9_000, 9_000)

	// Outgoing: amount and fee are both held.
	f.state(f.send("big", f.company, f.driver, 1_460).ID, StateFailed, FailInsufficient) // 1460+24 > 980+500
	out := f.send("out", f.company, f.driver, 1_450)                                     // 1450+24 <= 1480
	f.expect(f.company, 980, -494)
	f.pass(2 * time.Second)
	f.state(out.ID, StateSettled, "")
	f.expect(f.company, -494, -494)
	f.expect(feesID, 44, 44)
	f.balanced()
}

func TestValidation(t *testing.T) {
	f := newFixture(t, options())
	for name, req := range map[string]NewTransfer{
		"zero":     {From: f.customer, To: f.company, Amount: 0},
		"negative": {From: f.customer, To: f.company, Amount: -1},
		"overflow": {From: f.customer, To: f.company, Amount: 1<<63 - 1},
		"same":     {From: f.customer, To: f.customer, Amount: 1},
		"external": {From: externalID, To: f.customer, Amount: 1},
		"fees":     {From: f.customer, To: feesID, Amount: 1},
		"no from":  {To: f.company, Amount: 1},
	} {
		if _, _, err := f.CreateTransfer(name, req); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, _, err := f.CreateTransfer("", NewTransfer{From: f.customer, To: f.company, Amount: 1}); !errors.Is(err, ErrInvalid) {
		t.Errorf("no key: %v", err)
	}
	if _, _, err := f.CreateTransfer("x", NewTransfer{From: f.customer, To: "nope", Amount: 1}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown account: %v", err)
	}
	for name, req := range map[string]NewAccount{
		"negative": {OwnerRef: "n", Kind: KindDriver, Name: "n", Opening: -1},
		"huge":     {OwnerRef: "h", Kind: KindDriver, Name: "h", Opening: MaxCents + 1},
		"total":    {OwnerRef: "t", Kind: KindDriver, Name: "t", Opening: MaxCents},
		"kind":     {OwnerRef: "k", Kind: KindExternal, Name: "k"},
		"no owner": {Kind: KindDriver, Name: "k"},
	} {
		if _, _, err := f.CreateAccount(req); !errors.Is(err, ErrInvalid) {
			t.Errorf("account %s: %v", name, err)
		}
	}
	if _, _, err := f.CreateAccount(NewAccount{OwnerRef: "co2", Kind: KindCompany, Name: "x"}); !errors.Is(err, ErrConflict) {
		t.Errorf("second company: %v", err)
	}
	a, created, err := f.CreateAccount(NewAccount{OwnerRef: "cust", Kind: KindCustomer, Name: "cust", Opening: 10_000})
	if err != nil || created || a.ID != f.customer {
		t.Errorf("repeat: %v %v", created, err)
	}
	f.expect(f.customer, 10_000, 10_000)
	f.balanced()
}

func TestIdempotency(t *testing.T) {
	f := newFixture(t, options())
	req := NewTransfer{From: f.customer, To: f.company, Amount: 6_000, Reference: "invoice:1"}

	var wg sync.WaitGroup
	ids := make([]string, 50)
	created := make([]bool, 50)
	for i := range ids {
		wg.Go(func() {
			tr, c, err := f.CreateTransfer("k", req)
			if err != nil {
				t.Error(err)
			}
			ids[i], created[i] = tr.ID, c
		})
	}
	wg.Wait()
	n := 0
	for i := range ids {
		if ids[i] != ids[0] {
			t.Fatal("different transfers for one key")
		}
		if created[i] {
			n++
		}
	}
	if list, _ := f.Transfers("invoice:1"); n != 1 || len(list) != 1 {
		t.Fatalf("created %d, listed %d", n, len(list))
	}
	f.expect(f.customer, 10_000, 4_000)

	other := req
	other.Amount++
	if _, _, err := f.CreateTransfer("k", other); !errors.Is(err, ErrConflict) {
		t.Fatalf("conflict: %v", err)
	}
	f.pass(2 * time.Second)
	replay, c, err := f.CreateTransfer("k", req)
	if err != nil || c || replay.State != StateSettled {
		t.Fatalf("replay after settlement: %+v %v %v", replay, c, err)
	}
}

func TestParallelTransfersNeverOverdraw(t *testing.T) {
	f := newFixture(t, options())
	var wg sync.WaitGroup
	for i := range 200 {
		wg.Go(func() {
			if _, _, err := f.CreateTransfer(fmt.Sprint("p", i), NewTransfer{From: f.customer, To: f.driver, Amount: 300}); err != nil {
				t.Error(err)
			}
			if i%10 == 0 {
				if err := f.Tick(); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	f.pass(2 * time.Second)
	f.expect(f.customer, 100, 100) // 33 of 200 fit in 10000
	f.expect(f.driver, 9_900, 9_900)
	f.balanced()
}

func TestOutcomesFrozenClosedAndReturns(t *testing.T) {
	f := newFixture(t, options())

	if err := f.ForceOutcome(OutcomeFail, FailFrozen, ""); err != nil {
		t.Fatal(err)
	}
	a := f.send("fail", f.customer, f.company, 100)
	f.expect(f.customer, 10_000, 9_900)
	f.pass(2 * time.Second)
	f.state(a.ID, StateFailed, FailFrozen)
	f.expect(f.customer, 10_000, 10_000)

	// Frozen between creation and settlement releases the hold.
	b := f.send("freeze", f.customer, f.company, 100)
	if _, err := f.SetStatus(f.company, StatusFrozen); err != nil {
		t.Fatal(err)
	}
	f.pass(2 * time.Second)
	f.state(b.ID, StateFailed, FailFrozen)
	f.expect(f.customer, 10_000, 10_000)
	f.state(f.send("frozen", f.customer, f.company, 100).ID, StateFailed, FailFrozen)
	if _, err := f.SetStatus(f.company, StatusOpen); err != nil {
		t.Fatal(err)
	}
	if _, err := f.SetStatus(f.driver, StatusClosed); err != nil {
		t.Fatal(err)
	}
	f.state(f.send("closed", f.customer, f.driver, 100).ID, StateFailed, FailClosed)
	if _, err := f.SetStatus(f.driver, StatusOpen); !errors.Is(err, ErrConflict) {
		t.Fatalf("reopen: %v", err)
	}

	// A forced late return is a new reversing transaction.
	if err := f.ForceOutcome(OutcomeReturn, "", "ret"); err != nil {
		t.Fatal(err)
	}
	other := f.send("other", f.customer, f.company, 100) // the reference does not match
	r := f.send("ret", f.customer, f.company, 1_000)
	f.pass(2 * time.Second)
	f.state(r.ID, StateSettled, "")
	before, _ := f.Check()
	f.pass(5 * time.Second)
	f.state(r.ID, StateReturned, FailReturned)
	f.state(other.ID, StateSettled, "")
	after, _ := f.Check()
	if after.Transactions != before.Transactions+1 {
		t.Fatal("return must append a transaction")
	}
	f.expect(f.company, 100, 100)
	f.expect(f.customer, 9_900, 9_900)
	if _, err := f.Return(r.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("double return: %v", err)
	}
	f.balanced()
}

func TestReturnNeverOverdrawsRecipient(t *testing.T) {
	f := newFixture(t, options())
	in := f.send("in", f.customer, f.company, 1_000)
	f.pass(2 * time.Second)
	f.send("out", f.company, f.driver, 1_000)
	if _, err := f.Return(in.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("return with held funds: %v", err)
	}
	f.expect(f.company, 1_000, 0)
}

func TestSeededRates(t *testing.T) {
	opt := options()
	opt.FailureRate = 1
	f := newFixture(t, opt)
	a := f.send("a", f.customer, f.company, 1)
	f.pass(2 * time.Second)
	f.state(a.ID, StateFailed, FailInsufficient)

	opt = options()
	opt.ReturnRate = 1
	f = newFixture(t, opt)
	a = f.send("a", f.customer, f.company, 1)
	f.pass(2 * time.Second)
	f.pass(5 * time.Second)
	f.state(a.ID, StateReturned, FailReturned)
}

func TestStatementPaging(t *testing.T) {
	f := newFixture(t, options())
	for i := range 4 {
		f.send(fmt.Sprint(i), f.customer, f.company, int64(i+1))
	}
	f.pass(2 * time.Second)
	lines, next, err := f.Statement(f.customer, 0, 3)
	if err != nil || len(lines) != 3 || next == 0 || lines[0].BalanceAfter != 9_990 {
		t.Fatalf("page 1: %+v %d %v", lines, next, err)
	}
	lines, next, err = f.Statement(f.customer, next, 3)
	if err != nil || len(lines) != 2 || next != 0 || lines[1].Kind != "opening" {
		t.Fatalf("page 2: %+v %d %v", lines, next, err)
	}
}

// Random operation sequences keep the ledger at zero and every account above
// its floor.
func TestRandomOperationsKeepInvariants(t *testing.T) {
	for seed := range uint64(20) {
		opt := options()
		opt.FailureRate, opt.ReturnRate, opt.OverdraftLimit = 0.1, 0.2, 700
		opt.FeeCents, opt.FeeBPS = 7, 50
		f := newFixture(t, opt)
		rng := mrand.New(mrand.NewPCG(seed, 99))
		ids := []string{f.company, f.customer, f.driver, f.open(KindCustomer, "c2", 5_000), f.open(KindDriver, "d2", 0)}
		var made []string
		for op := range 600 {
			switch n := rng.IntN(20); {
			case n < 11:
				from, to := ids[rng.IntN(len(ids))], ids[rng.IntN(len(ids))]
				if from == to {
					continue
				}
				made = append(made, f.send(fmt.Sprint(seed, "-", op), from, to, 1+rng.Int64N(3_000)).ID)
			case n < 16:
				f.pass(time.Duration(rng.IntN(4)) * time.Second)
			case n < 18 && len(made) > 0:
				_, err := f.Return(made[rng.IntN(len(made))])
				if err != nil && !errors.Is(err, ErrConflict) {
					t.Fatal(err)
				}
			case n == 18:
				status := []string{StatusOpen, StatusFrozen}[rng.IntN(2)]
				if _, err := f.SetStatus(ids[rng.IntN(len(ids))], status); err != nil {
					t.Fatal(err)
				}
			}
			f.balanced()
			accounts, _ := f.Accounts("")
			for _, a := range accounts {
				if a.Kind == KindExternal {
					continue
				}
				floor := int64(0)
				if a.Kind == KindCompany {
					floor = -opt.OverdraftLimit
				}
				if a.Balance < floor || a.Available < floor {
					t.Fatalf("seed %d op %d: %s below floor: %d / %d", seed, op, a.Name, a.Balance, a.Available)
				}
			}
		}
	}
}
