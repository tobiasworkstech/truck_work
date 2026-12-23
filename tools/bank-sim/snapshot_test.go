package main

import (
	"errors"
	mrand "math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSnapshotRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bank.json")
	clock := newClock()
	opt := options()
	r := newReceiver(t)
	opt.Webhooks.URLs = []string{r.srv.URL}
	start := func() *fixture {
		b, err := NewBank(opt, clock, mrand.NewPCG(1, 0), path)
		if err != nil {
			t.Fatal(err)
		}
		return &fixture{Bank: b, t: t, clock: clock}
	}

	f := start()
	f.company = f.open(KindCompany, "co", 0)
	f.customer = f.open(KindCustomer, "cust", 1_000)
	f.driver = f.open(KindDriver, "drv", 0)
	failed := f.send("broke", f.driver, f.company, 5) // leaves an undelivered webhook
	pending := f.send("p", f.customer, f.company, 600)
	if _, err := f.Advance(time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := f.ForceOutcome(OutcomeFail, "", "later"); err != nil {
		t.Fatal(err)
	}

	g := start()
	g.company, g.customer, g.driver = f.company, f.customer, f.driver
	g.expect(g.customer, 1_000, 400)
	g.state(failed.ID, StateFailed, FailInsufficient)
	replay, created, err := g.CreateTransfer("p", NewTransfer{From: g.customer, To: g.company, Amount: 600, Reference: "p"})
	if err != nil || created || replay.ID != pending.ID {
		t.Fatalf("replay: %v %v", created, err)
	}
	if g.Pending() != 1 || g.offset != time.Millisecond || len(g.forced) != 1 {
		t.Fatalf("pending %d offset %v forced %d", g.Pending(), g.offset, len(g.forced))
	}
	g.pass(2 * time.Second)
	g.state(pending.ID, StateSettled, "")
	g.deliver()
	if len(r.events) != 2 || start().Pending() != 0 {
		t.Fatalf("%d events", len(r.events))
	}
	g.balanced()

	left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".bank-snapshot-*"))
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 || len(left) != 0 {
		t.Fatalf("mode or leftovers: %v %v", err, left)
	}
}

func TestSnapshotDropsUnconfiguredWebhookTargets(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bank.json")
	opt := options()
	opt.Webhooks.URLs = []string{"http://127.0.0.1:1/hook"}
	b, err := NewBank(opt, newClock(), mrand.NewPCG(1, 0), path)
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{Bank: b, t: t}
	f.send("broke", f.open(KindDriver, "d", 0), f.open(KindCustomer, "c", 0), 1)
	opt.Webhooks.URLs = nil
	again, err := NewBank(opt, newClock(), mrand.NewPCG(1, 0), path)
	if err != nil || again.Pending() != 0 {
		t.Fatalf("%v", err)
	}
}

func TestCorruptSnapshotIsAnError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bank.json")
	b, err := NewBank(options(), newClock(), mrand.NewPCG(1, 0), path)
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{Bank: b, t: t}
	f.open(KindCustomer, "c", 123)
	good, _ := os.ReadFile(path)
	for name, content := range map[string]string{
		"empty":      "",
		"truncated":  string(good[:len(good)/2]),
		"trailing":   string(good) + "{}",
		"unbalanced": strings.Replace(string(good), `"amount_cents":123`, `"amount_cents":124`, 1),
		"version":    strings.Replace(string(good), `"version":1`, `"version":9`, 1),
		"not ours":   `{"hello":1}`,
	} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := NewBank(options(), newClock(), mrand.NewPCG(1, 0), path)
		if err == nil || !strings.Contains(err.Error(), "unusable") {
			t.Errorf("%s: %v", name, err)
		}
		if now, _ := os.ReadFile(path); string(now) != content {
			t.Errorf("%s: the snapshot was overwritten", name)
		}
	}
}

func TestUnwritableSnapshotRefusesWork(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "d")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	b, err := NewBank(options(), newClock(), mrand.NewPCG(1, 0), filepath.Join(dir, "bank.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	req := NewAccount{OwnerRef: "c", Kind: KindCustomer, Name: "c"}
	if _, _, err := b.CreateAccount(req); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("write: %v", err)
	}
	if _, err := b.Accounts(""); !errors.Is(err, ErrUnavailable) || b.Healthy() {
		t.Fatalf("read while behind: %v", err)
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, created, err := b.CreateAccount(req); err != nil || created || !b.Healthy() {
		t.Fatalf("recovery: %v %v", created, err)
	}
}
