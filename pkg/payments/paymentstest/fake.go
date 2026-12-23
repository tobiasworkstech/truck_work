// Package paymentstest is a stand-in for the SIMULATED bank in tests. It keeps
// the bank's promise that a repeated idempotency key returns the same transfer.
package paymentstest

import (
	"context"
	"fmt"
	"sync"

	"github.com/tobiasworkstech/truck_work/pkg/payments"
)

// Fake is an in-memory payments.Provider.
type Fake struct {
	mu        sync.Mutex
	transfers map[string]*payments.Transfer // by id
	byKey     map[string]string
	keys      []string

	// State and FailureCode apply to new transfers; default pending.
	State       string
	FailureCode string
	// Down fails every call before anything happens.
	Down error
	// Lost makes the transfer and then fails, like a response that never
	// arrived.
	Lost error
	// During runs inside CreateTransfer, after the transfer exists.
	During func(payments.Transfer)
}

// New returns an empty Fake.
func New() *Fake {
	return &Fake{transfers: map[string]*payments.Transfer{}, byKey: map[string]string{}}
}

func (f *Fake) EnsureAccount(_ context.Context, kind, ownerRef, _ string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Down != nil {
		return "", f.Down
	}
	return "acct-" + kind + "-" + ownerRef, nil
}

func (f *Fake) CreateTransfer(_ context.Context, key string, req payments.TransferRequest) (payments.Transfer, error) {
	f.mu.Lock()
	if f.Down != nil {
		defer f.mu.Unlock()
		return payments.Transfer{}, f.Down
	}
	f.keys = append(f.keys, key)
	id, seen := f.byKey[key]
	if !seen {
		id = fmt.Sprintf("trf_%s", key)
		state := f.State
		if state == "" {
			state = payments.TransferPending
		}
		f.byKey[key] = id
		f.transfers[id] = &payments.Transfer{ID: id, From: req.From, To: req.To, Amount: req.Amount,
			Reference: req.Reference, State: state, FailureCode: f.FailureCode}
	}
	t, during, lost := *f.transfers[id], f.During, f.Lost
	f.mu.Unlock()
	if during != nil {
		during(t)
	}
	if lost != nil {
		return payments.Transfer{}, lost
	}
	return t, nil
}

func (f *Fake) Transfer(_ context.Context, id string) (payments.Transfer, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Down != nil {
		return payments.Transfer{}, f.Down
	}
	t, ok := f.transfers[id]
	if !ok {
		return payments.Transfer{}, fmt.Errorf("unknown transfer")
	}
	return *t, nil
}

// Set changes a transfer's state and returns it.
func (f *Fake) Set(id, state, failureCode string) payments.Transfer {
	f.mu.Lock()
	defer f.mu.Unlock()
	t := f.transfers[id]
	t.State, t.FailureCode = state, failureCode
	return *t
}

// Only returns the single transfer made, and whether there is exactly one.
func (f *Fake) Only() (payments.Transfer, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.transfers) != 1 {
		return payments.Transfer{}, false
	}
	for _, t := range f.transfers {
		return *t, true
	}
	return payments.Transfer{}, false
}

// All returns every transfer made, oldest first.
func (f *Fake) All() []payments.Transfer {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]payments.Transfer, 0, len(f.transfers))
	seen := map[string]bool{}
	for _, key := range f.keys {
		if id := f.byKey[key]; !seen[id] {
			seen[id] = true
			out = append(out, *f.transfers[id])
		}
	}
	return out
}

// Keys returns the idempotency key of every create call.
func (f *Fake) Keys() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.keys...)
}
