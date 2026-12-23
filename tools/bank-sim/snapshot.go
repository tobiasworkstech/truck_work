package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"time"
)

const snapshotVersion = 1

// snapshot is the persisted state. Balances and holds are not stored; they are
// rebuilt from the ledger and the pending transfers.
type snapshot struct {
	Simulated  string             `json:"notice"`
	Version    int                `json:"version"`
	Offset     time.Duration      `json:"clock_offset_ns"`
	RNG        []byte             `json:"rng"`
	Accounts   []*Account         `json:"accounts"`
	Txns       []Txn              `json:"transactions"`
	Transfers  []*transferRec     `json:"transfers"`
	Idem       map[string]idemRec `json:"idempotency_keys"`
	Forced     []forced           `json:"forced_outcomes"`
	Deliveries []*Delivery        `json:"undelivered_webhooks"`
}

// save writes the snapshot atomically: a temporary file in the same directory,
// synced, then renamed over the old one. The caller holds b.mu.
func (b *Bank) save() error {
	if b.path == "" {
		return nil
	}
	err := b.write()
	b.dirty = err != nil
	if err != nil {
		slog.Error("snapshot write failed", "error", err)
	}
	return err
}

func (b *Bank) write() (err error) {
	rng, err := b.src.MarshalBinary()
	if err != nil {
		return err
	}
	raw, err := json.Marshal(snapshot{
		Simulated: Notice, Version: snapshotVersion, Offset: b.offset, RNG: rng,
		Accounts: b.accounts, Txns: b.txns, Transfers: b.transfers,
		Idem: b.idem, Forced: b.forced, Deliveries: b.deliveries,
	})
	if err != nil {
		return err
	}
	dir := filepath.Dir(b.path)
	f, err := os.CreateTemp(dir, ".bank-snapshot-*") // mode 0600
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			f.Close()
			os.Remove(f.Name())
		}
	}()
	if _, err = f.Write(raw); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = os.Rename(f.Name(), b.path); err != nil {
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// load restores the snapshot. A missing file means a fresh bank; anything
// unreadable or inconsistent is an error, never a silent reset.
func (b *Bank) load() (bool, error) {
	raw, err := os.ReadFile(b.path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err == nil {
		err = b.restore(raw)
	}
	if err != nil {
		return false, fmt.Errorf("snapshot %s is unusable (fix or remove it): %w", b.path, err)
	}
	return true, nil
}

func (b *Bank) restore(raw []byte) error {
	var s snapshot
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return fmt.Errorf("decode: %w", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("trailing data")
	}
	if s.Version != snapshotVersion {
		return fmt.Errorf("version %d is not supported", s.Version)
	}
	if err := b.src.UnmarshalBinary(s.RNG); err != nil {
		return fmt.Errorf("rng state: %w", err)
	}
	for _, a := range s.Accounts {
		if a == nil || a.ID == "" || b.byID[a.ID] != nil {
			return errors.New("missing or duplicate account")
		}
		b.addAccount(a)
		if a.Opening < 0 || a.Opening > MaxCents-b.issued {
			return errors.New("opening balances out of range")
		}
		b.issued += a.Opening
	}
	if b.byID[externalID] == nil || b.byID[feesID] == nil {
		return errors.New("system accounts are missing")
	}
	for _, t := range s.Txns {
		var sum int64
		for _, e := range t.Entries {
			if b.byID[e.AccountID] == nil || e.Amount > MaxCents || e.Amount < -MaxCents {
				return fmt.Errorf("transaction %s has a bad entry", t.ID)
			}
			sum += e.Amount
		}
		if sum != 0 {
			return fmt.Errorf("transaction %s does not sum to zero", t.ID)
		}
		b.post(t)
	}
	for _, t := range s.Transfers {
		if t == nil || t.ID == "" || b.trByID[t.ID] != nil || b.byID[t.From] == nil || b.byID[t.To] == nil ||
			(t.CompanyID != "" && b.byID[t.CompanyID] == nil) || t.Amount <= 0 || t.Amount > MaxCents ||
			!slices.Contains([]string{StatePending, StateSettled, StateFailed, StateReturned}, t.State) {
			return errors.New("bad transfer")
		}
		b.transfers = append(b.transfers, t)
		b.trByID[t.ID] = t
		if t.State == StatePending {
			b.hold(t, 1)
		}
	}
	for key, rec := range s.Idem {
		if b.trByID[rec.TransferID] == nil {
			return errors.New("idempotency key without a transfer")
		}
		b.idem[key] = rec
	}
	b.offset, b.forced = s.Offset, s.Forced
	// Targets come from configuration only: drop deliveries to any other URL.
	for _, d := range s.Deliveries {
		if d != nil && slices.Contains(b.opt.Webhooks.URLs, d.URL) {
			b.deliveries = append(b.deliveries, d)
		} else {
			slog.Warn("dropping a webhook whose target is no longer configured")
		}
	}
	return nil
}
