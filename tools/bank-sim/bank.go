// The simulated bank's domain: accounts, an append-only double-entry ledger,
// transfers with holds, idempotency and settlement. Nothing here talks to a
// real bank; every amount is a simulated integer number of US cents.
package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	mrand "math/rand/v2"
	"slices"
	"sync"
	"time"
)

// Notice marks every response, page and webhook as simulated.
const Notice = "SIMULATED"

// MaxCents bounds every amount, fee, overdraft limit and the total money ever
// issued, so no balance or fee computation can overflow int64.
const MaxCents int64 = 100_000_000_000_000

const (
	KindCompany  = "company"
	KindCustomer = "customer"
	KindDriver   = "driver"
	KindFees     = "fees"
	KindExternal = "external"

	StatusOpen   = "open"
	StatusFrozen = "frozen"
	StatusClosed = "closed"

	StatePending  = "pending"
	StateSettled  = "settled"
	StateFailed   = "failed"
	StateReturned = "returned"

	FailInsufficient = "insufficient_funds"
	FailFrozen       = "account_frozen"
	FailClosed       = "account_closed"
	FailReturned     = "returned"

	OutcomeSettle = "settle"
	OutcomeFail   = "fail"
	OutcomeReturn = "return"

	externalID = "acct_external"
	feesID     = "acct_fees"
)

var (
	ErrInvalid     = errors.New("invalid request")
	ErrNotFound    = errors.New("not found")
	ErrConflict    = errors.New("conflict")
	ErrUnavailable = errors.New("snapshot cannot be written")
)

func invalid(msg string) error  { return fmt.Errorf("%w: %s", ErrInvalid, msg) }
func conflict(msg string) error { return fmt.Errorf("%w: %s", ErrConflict, msg) }

// Clock is injected so tests never sleep.
type Clock interface{ Now() time.Time }

type realClock struct{}

func (realClock) Now() time.Time { return time.Now().UTC() }

type Account struct {
	ID       string `json:"id"`
	OwnerRef string `json:"owner_ref"`
	Kind     string `json:"kind"`
	Name     string `json:"name"`
	Status   string `json:"status"`
	Opening  int64  `json:"opening_balance_cents"`
}

// AccountView is an account with its derived balances.
type AccountView struct {
	Account
	Balance   int64 `json:"balance_cents"`
	Available int64 `json:"available_cents"`
}

type Entry struct {
	AccountID string `json:"account_id"`
	Amount    int64  `json:"amount_cents"`
	Kind      string `json:"kind"` // opening, transfer, fee, return
}

// Txn is one ledger transaction. Its entries sum to zero and it is never edited.
type Txn struct {
	ID         string    `json:"id"`
	TransferID string    `json:"transfer_id,omitempty"`
	At         time.Time `json:"at"`
	Entries    []Entry   `json:"entries"`
}

type Transfer struct {
	ID          string     `json:"id"`
	From        string     `json:"from"`
	To          string     `json:"to"`
	Amount      int64      `json:"amount_cents"`
	Fee         int64      `json:"fee_cents"`
	Reference   string     `json:"reference"`
	State       string     `json:"state"`
	FailureCode string     `json:"failure_code,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	SettledAt   *time.Time `json:"settled_at,omitempty"`
	ReturnedAt  *time.Time `json:"returned_at,omitempty"`
}

type transferRec struct {
	Transfer
	Outcome     string     `json:"outcome"`
	ForcedCode  string     `json:"forced_code,omitempty"`
	SettleAt    time.Time  `json:"settle_at"`
	ReturnAt    *time.Time `json:"return_at,omitempty"`
	CompanyID   string     `json:"company_id,omitempty"` // payer of the fee
	CompanyHold int64      `json:"company_hold_cents,omitempty"`
}

type idemRec struct {
	Hash       string `json:"hash"`
	TransferID string `json:"transfer_id"`
}

type forced struct {
	Outcome   string `json:"outcome"`
	Code      string `json:"failure_code,omitempty"`
	Reference string `json:"reference,omitempty"`
}

// Options are the bank's behaviour settings.
type Options struct {
	SettleDelay    time.Duration
	ReturnDelay    time.Duration
	FailureRate    float64
	ReturnRate     float64
	OverdraftLimit int64 // company account only
	FeeCents       int64
	FeeBPS         int64
	Webhooks       WebhookOptions
}

// Bank holds all state behind one mutex.
type Bank struct {
	mu    sync.Mutex
	opt   Options
	clock Clock
	src   *mrand.PCG
	rng   *mrand.Rand
	path  string // snapshot file, empty when disabled

	offset     time.Duration // simulated clock advance
	accounts   []*Account
	byID       map[string]*Account
	txns       []Txn
	transfers  []*transferRec
	trByID     map[string]*transferRec
	idem       map[string]idemRec
	forced     []forced
	deliveries []*Delivery
	issued     int64

	posted map[string]int64 // cache of the entry sums
	held   map[string]int64 // cache of the pending holds
	dirty  bool             // state differs from the snapshot after a failed write
}

// NewBank builds a bank, restoring the snapshot at path when one exists.
func NewBank(opt Options, clock Clock, src *mrand.PCG, path string) (*Bank, error) {
	b := &Bank{
		opt: opt, clock: clock, src: src, rng: mrand.New(src), path: path,
		byID: map[string]*Account{}, trByID: map[string]*transferRec{},
		idem: map[string]idemRec{}, posted: map[string]int64{}, held: map[string]int64{},
	}
	if path != "" {
		loaded, err := b.load()
		if err != nil {
			return nil, err
		}
		if loaded {
			return b, nil
		}
	}
	b.addAccount(&Account{ID: externalID, OwnerRef: KindExternal, Kind: KindExternal, Name: "External (" + Notice + ")", Status: StatusOpen})
	b.addAccount(&Account{ID: feesID, OwnerRef: KindFees, Kind: KindFees, Name: "Bank fees (" + Notice + ")", Status: StatusOpen})
	if err := b.save(); err != nil {
		return nil, err
	}
	return b, nil
}

func (b *Bank) addAccount(a *Account) {
	b.accounts = append(b.accounts, a)
	b.byID[a.ID] = a
}

func newID(prefix string) string {
	var raw [12]byte
	rand.Read(raw[:]) // never fails since Go 1.24
	return prefix + "_" + hex.EncodeToString(raw[:])
}

// now is the bank's time: the injected clock plus any simulated advance.
func (b *Bank) now() time.Time { return b.clock.Now().Add(b.offset) }

func (b *Bank) post(t Txn) {
	b.txns = append(b.txns, t)
	for _, e := range t.Entries {
		b.posted[e.AccountID] += e.Amount
	}
}

func (b *Bank) limit(a *Account) int64 {
	if a.Kind == KindCompany {
		return b.opt.OverdraftLimit
	}
	return 0
}

// canDebit reports whether cents can leave the account without breaking its floor.
func (b *Bank) canDebit(a *Account, cents int64) bool {
	return cents <= 0 || b.posted[a.ID]-b.held[a.ID]+b.limit(a) >= cents
}

func (b *Bank) view(a *Account) AccountView {
	return AccountView{Account: *a, Balance: b.posted[a.ID], Available: b.posted[a.ID] - b.held[a.ID]}
}

func (b *Bank) company() *Account {
	for _, a := range b.accounts {
		if a.Kind == KindCompany {
			return a
		}
	}
	return nil
}

// ready refuses work while the snapshot is behind the in-memory state, so no
// caller is told about something a restart would lose.
func (b *Bank) ready() error {
	if b.dirty && b.save() != nil {
		return ErrUnavailable
	}
	return nil
}

// commit persists after a change.
func (b *Bank) commit() error {
	if err := b.save(); err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return nil
}

// Healthy reports whether the snapshot is current.
func (b *Bank) Healthy() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.ready() == nil
}

type NewAccount struct {
	OwnerRef string `json:"owner_ref"`
	Kind     string `json:"kind"`
	Name     string `json:"name"`
	Opening  int64  `json:"opening_balance_cents"`
}

// CreateAccount opens an account. Repeating the same request returns the
// existing account with created=false.
func (b *Bank) CreateAccount(req NewAccount) (AccountView, bool, error) {
	var none AccountView
	switch {
	case req.Kind != KindCompany && req.Kind != KindCustomer && req.Kind != KindDriver:
		return none, false, invalid("kind must be company, customer or driver")
	case req.OwnerRef == "" || len(req.OwnerRef) > 100:
		return none, false, invalid("owner_ref must be 1 to 100 bytes")
	case req.Name == "" || len(req.Name) > 200:
		return none, false, invalid("name must be 1 to 200 bytes")
	case req.Opening < 0 || req.Opening > MaxCents:
		return none, false, invalid("opening_balance_cents out of range")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.ready(); err != nil {
		return none, false, err
	}
	for _, a := range b.accounts {
		if a.Kind == req.Kind && a.OwnerRef == req.OwnerRef {
			if a.Name != req.Name || a.Opening != req.Opening {
				return none, false, conflict("account exists with a different name or opening balance")
			}
			return b.view(a), false, nil
		}
	}
	if req.Kind == KindCompany && b.company() != nil {
		return none, false, conflict("a company account already exists")
	}
	if req.Opening > MaxCents-b.issued {
		return none, false, invalid("total money issued would exceed the simulator's limit")
	}
	a := &Account{ID: newID("acct"), OwnerRef: req.OwnerRef, Kind: req.Kind, Name: req.Name, Status: StatusOpen, Opening: req.Opening}
	b.addAccount(a)
	if req.Opening > 0 {
		b.issued += req.Opening
		b.post(Txn{ID: newID("txn"), At: b.now(), Entries: []Entry{
			{AccountID: externalID, Amount: -req.Opening, Kind: "opening"},
			{AccountID: a.ID, Amount: req.Opening, Kind: "opening"},
		}})
	}
	return b.view(a), true, b.commit()
}

func (b *Bank) Account(id string) (AccountView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.ready(); err != nil {
		return AccountView{}, err
	}
	a, ok := b.byID[id]
	if !ok {
		return AccountView{}, ErrNotFound
	}
	return b.view(a), nil
}

// Accounts lists all accounts, or those of one owner.
func (b *Bank) Accounts(ownerRef string) ([]AccountView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.ready(); err != nil {
		return nil, err
	}
	out := []AccountView{}
	for _, a := range b.accounts {
		if ownerRef == "" || a.OwnerRef == ownerRef {
			out = append(out, b.view(a))
		}
	}
	return out, nil
}

type StatementLine struct {
	Cursor       int       `json:"cursor"`
	TxnID        string    `json:"transaction_id"`
	TransferID   string    `json:"transfer_id,omitempty"`
	Kind         string    `json:"kind"`
	Amount       int64     `json:"amount_cents"`
	BalanceAfter int64     `json:"balance_after_cents"`
	At           time.Time `json:"at"`
}

// Statement returns an account's entries newest first. cursor is the value
// returned as next by the previous page; 0 starts at the newest.
func (b *Bank) Statement(id string, cursor, limit int) (lines []StatementLine, next int, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.ready(); err != nil {
		return nil, 0, err
	}
	if _, ok := b.byID[id]; !ok {
		return nil, 0, ErrNotFound
	}
	all := []StatementLine{}
	var balance int64
	for _, t := range b.txns {
		for _, e := range t.Entries {
			if e.AccountID != id {
				continue
			}
			balance += e.Amount
			all = append(all, StatementLine{Cursor: len(all) + 1, TxnID: t.ID, TransferID: t.TransferID,
				Kind: e.Kind, Amount: e.Amount, BalanceAfter: balance, At: t.At})
		}
	}
	end := len(all)
	if cursor > 0 {
		end = min(end, cursor-1)
	}
	start := max(0, end-limit)
	lines = slices.Clone(all[start:end])
	slices.Reverse(lines)
	if start > 0 {
		next = start + 1
	}
	return lines, next, nil
}

type NewTransfer struct {
	From      string `json:"from"`
	To        string `json:"to"`
	Amount    int64  `json:"amount_cents"`
	Reference string `json:"reference"`
}

func (r NewTransfer) hash() string {
	raw, _ := json.Marshal(r)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// CreateTransfer records a transfer and holds its funds. A transfer that cannot
// be funded or touches a frozen or closed account is recorded as failed. The
// same key and request return the original transfer with created=false.
func (b *Bank) CreateTransfer(key string, req NewTransfer) (Transfer, bool, error) {
	var none Transfer
	switch {
	case key == "" || len(key) > 255:
		return none, false, invalid("Idempotency-Key header must be 1 to 255 bytes")
	case req.Amount <= 0 || req.Amount > MaxCents:
		return none, false, invalid("amount_cents out of range")
	case req.From == "" || req.To == "":
		return none, false, invalid("from and to are required")
	case req.From == req.To:
		return none, false, invalid("from and to must differ")
	case len(req.Reference) > 200:
		return none, false, invalid("reference is longer than 200 bytes")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.ready(); err != nil {
		return none, false, err
	}
	if prev, ok := b.idem[key]; ok {
		if prev.Hash != req.hash() {
			return none, false, conflict("Idempotency-Key was used with a different request")
		}
		return b.trByID[prev.TransferID].Transfer, false, nil
	}
	from, to := b.byID[req.From], b.byID[req.To]
	if from == nil || to == nil {
		return none, false, ErrNotFound
	}
	for _, a := range []*Account{from, to} {
		if a.Kind == KindExternal || a.Kind == KindFees {
			return none, false, invalid("system accounts cannot be used in transfers")
		}
	}
	fee := b.opt.FeeCents + req.Amount*b.opt.FeeBPS/10_000
	company := b.company()
	if fee > 0 && company == nil {
		return none, false, conflict("fees are configured but there is no company account")
	}

	now := b.now()
	t := &transferRec{
		Transfer: Transfer{ID: newID("trf"), From: from.ID, To: to.ID, Amount: req.Amount, Fee: fee,
			Reference: req.Reference, State: StatePending, CreatedAt: now},
		SettleAt: now.Add(b.opt.SettleDelay),
	}
	// What the fee payer must have set aside on top of the sender's amount.
	if fee > 0 {
		t.CompanyID = company.ID
		switch company.ID {
		case from.ID:
			t.CompanyHold = fee
		case to.ID:
			t.CompanyHold = max(0, fee-req.Amount)
		default:
			t.CompanyHold = fee
		}
	}

	// Always draw both numbers so the sequence depends only on the order of
	// transfers.
	fail, ret := b.rng.Float64(), b.rng.Float64()
	switch {
	case fail < b.opt.FailureRate:
		t.Outcome = OutcomeFail
	case ret < b.opt.ReturnRate:
		t.Outcome = OutcomeReturn
	default:
		t.Outcome = OutcomeSettle
	}
	for i, f := range b.forced {
		if f.Reference == "" || f.Reference == req.Reference {
			t.Outcome, t.ForcedCode = f.Outcome, f.Code
			b.forced = slices.Delete(b.forced, i, i+1)
			break
		}
	}

	code := statusCode(from, to)
	need := req.Amount
	if t.CompanyID == from.ID {
		need += t.CompanyHold
	}
	if code == "" && (!b.canDebit(from, need) || (t.CompanyID != "" && t.CompanyID != from.ID && !b.canDebit(company, t.CompanyHold))) {
		code = FailInsufficient
	}

	b.transfers = append(b.transfers, t)
	b.trByID[t.ID] = t
	b.idem[key] = idemRec{Hash: req.hash(), TransferID: t.ID}
	if code != "" {
		t.State, t.FailureCode = StateFailed, code
		b.emit(t)
	} else {
		b.hold(t, 1)
	}
	return t.Transfer, true, b.commit()
}

func statusCode(accounts ...*Account) string {
	for _, a := range accounts {
		switch a.Status {
		case StatusFrozen:
			return FailFrozen
		case StatusClosed:
			return FailClosed
		}
	}
	return ""
}

// hold places (sign 1) or releases (sign -1) a pending transfer's holds.
func (b *Bank) hold(t *transferRec, sign int64) {
	b.held[t.From] += sign * t.Amount
	if t.CompanyID != "" {
		b.held[t.CompanyID] += sign * t.CompanyHold
	}
}

func (b *Bank) Transfer(id string) (Transfer, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.ready(); err != nil {
		return Transfer{}, err
	}
	t, ok := b.trByID[id]
	if !ok {
		return Transfer{}, ErrNotFound
	}
	return t.Transfer, nil
}

// Transfers returns the transfers with a reference, oldest first.
func (b *Bank) Transfers(reference string) ([]Transfer, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.ready(); err != nil {
		return nil, err
	}
	out := []Transfer{}
	for _, t := range b.transfers {
		if t.Reference == reference {
			out = append(out, t.Transfer)
		}
	}
	return out, nil
}

// Tick settles every due pending transfer and posts every due return.
func (b *Bank) Tick() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.ready(); err != nil {
		return err
	}
	if !b.process() {
		return nil
	}
	return b.commit()
}

func (b *Bank) process() (changed bool) {
	now := b.now()
	for _, t := range b.transfers {
		switch {
		case t.State == StatePending && !t.SettleAt.After(now):
			b.settle(t, now)
			changed = true
		case t.State == StateSettled && t.ReturnAt != nil && !t.ReturnAt.After(now):
			if !b.giveBack(t, now) {
				// The recipient spent the money; try again later rather than
				// overdraw them.
				later := now.Add(max(b.opt.ReturnDelay, time.Second))
				t.ReturnAt = &later
			}
			changed = true
		}
	}
	return changed
}

func (b *Bank) settle(t *transferRec, now time.Time) {
	b.hold(t, -1)
	code := statusCode(b.byID[t.From], b.byID[t.To])
	if code == "" && t.Outcome == OutcomeFail {
		if code = t.ForcedCode; code == "" {
			code = FailInsufficient
		}
	}
	if code != "" {
		t.State, t.FailureCode = StateFailed, code
		b.emit(t)
		return
	}
	entries := []Entry{
		{AccountID: t.From, Amount: -t.Amount, Kind: "transfer"},
		{AccountID: t.To, Amount: t.Amount, Kind: "transfer"},
	}
	if t.Fee > 0 {
		entries = append(entries,
			Entry{AccountID: t.CompanyID, Amount: -t.Fee, Kind: "fee"},
			Entry{AccountID: feesID, Amount: t.Fee, Kind: "fee"})
	}
	b.post(Txn{ID: newID("txn"), TransferID: t.ID, At: now, Entries: entries})
	t.State, t.SettledAt = StateSettled, &now
	if t.Outcome == OutcomeReturn {
		at := now.Add(b.opt.ReturnDelay)
		t.ReturnAt = &at
	}
	b.emit(t)
}

// giveBack posts a reversing transaction. The fee is not refunded. It reports
// false when the recipient cannot cover it.
func (b *Bank) giveBack(t *transferRec, now time.Time) bool {
	if !b.canDebit(b.byID[t.To], t.Amount) {
		return false
	}
	b.post(Txn{ID: newID("txn"), TransferID: t.ID, At: now, Entries: []Entry{
		{AccountID: t.To, Amount: -t.Amount, Kind: "return"},
		{AccountID: t.From, Amount: t.Amount, Kind: "return"},
	}})
	t.State, t.FailureCode, t.ReturnedAt, t.ReturnAt = StateReturned, FailReturned, &now, nil
	b.emit(t)
	return true
}

type LedgerCheck struct {
	Balanced     bool  `json:"balanced"`
	Total        int64 `json:"total_cents"`
	Accounts     int   `json:"accounts"`
	Transactions int   `json:"transactions"`
}

// Check recomputes balances from the entries.
func (b *Bank) Check() (LedgerCheck, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.ready(); err != nil {
		return LedgerCheck{}, err
	}
	res := LedgerCheck{Balanced: true, Accounts: len(b.accounts), Transactions: len(b.txns)}
	sums := map[string]int64{}
	for _, t := range b.txns {
		var sum int64
		for _, e := range t.Entries {
			sum += e.Amount
			sums[e.AccountID] += e.Amount
		}
		res.Total += sum
		res.Balanced = res.Balanced && sum == 0
	}
	for _, a := range b.accounts {
		res.Balanced = res.Balanced && sums[a.ID] == b.posted[a.ID]
	}
	res.Balanced = res.Balanced && res.Total == 0
	return res, nil
}

// Test controls.

// Advance moves the bank's clock forward and processes what became due.
func (b *Bank) Advance(d time.Duration) (time.Time, error) {
	if d <= 0 || d > 366*24*time.Hour {
		return time.Time{}, invalid("advance must be positive and at most 366 days")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.ready(); err != nil {
		return time.Time{}, err
	}
	if b.offset > 100*366*24*time.Hour {
		return time.Time{}, invalid("the clock cannot be advanced further")
	}
	b.offset += d
	b.process()
	return b.now(), b.commit()
}

// SetStatus freezes, unfreezes or closes a user account. Closing is final.
func (b *Bank) SetStatus(id, status string) (AccountView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.ready(); err != nil {
		return AccountView{}, err
	}
	a, ok := b.byID[id]
	switch {
	case !ok:
		return AccountView{}, ErrNotFound
	case a.Kind == KindExternal || a.Kind == KindFees:
		return AccountView{}, invalid("system accounts cannot change status")
	case a.Status == StatusClosed && status != StatusClosed:
		return AccountView{}, conflict("account is closed")
	}
	a.Status = status
	return b.view(a), b.commit()
}

// ForceOutcome decides the outcome of the next new transfer, or of the next one
// with the given reference.
func (b *Bank) ForceOutcome(outcome, code, reference string) error {
	switch outcome {
	case OutcomeSettle, OutcomeReturn:
		if code != "" {
			return invalid("failure_code applies to the fail outcome only")
		}
	case OutcomeFail:
		if code != "" && code != FailInsufficient && code != FailFrozen && code != FailClosed {
			return invalid("unknown failure_code")
		}
	default:
		return invalid("outcome must be settle, fail or return")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.ready(); err != nil {
		return err
	}
	if len(b.forced) >= 1000 {
		return conflict("too many queued outcomes")
	}
	b.forced = append(b.forced, forced{Outcome: outcome, Code: code, Reference: reference})
	return b.commit()
}

// Return posts a late return of a settled transfer now.
func (b *Bank) Return(id string) (Transfer, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.ready(); err != nil {
		return Transfer{}, err
	}
	t, ok := b.trByID[id]
	switch {
	case !ok:
		return Transfer{}, ErrNotFound
	case t.State != StateSettled:
		return Transfer{}, conflict("only a settled transfer can be returned")
	case !b.giveBack(t, b.now()):
		return Transfer{}, conflict("the recipient cannot cover the return")
	}
	return t.Transfer, b.commit()
}

// Recent returns up to n transfers, newest first, and every account.
func (b *Bank) Recent(n int) ([]AccountView, []Transfer) {
	b.mu.Lock()
	defer b.mu.Unlock()
	accounts := make([]AccountView, 0, len(b.accounts))
	for _, a := range b.accounts {
		accounts = append(accounts, b.view(a))
	}
	transfers := []Transfer{}
	for i := len(b.transfers) - 1; i >= 0 && len(transfers) < n; i-- {
		transfers = append(transfers, b.transfers[i].Transfer)
	}
	return accounts, transfers
}
