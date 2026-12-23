// The SIMULATED bank (tools/bank-sim) as the simulator sees it: no real money.
// Agents use it for two things only: billing looks at the company account
// before it pays, and the test controls make the unhappy payments happen. The
// auditor reads the ledger.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Bank is a client of the bank's own API.
type Bank struct {
	base, key string
	http      *http.Client
}

type BankAccount struct {
	ID        string `json:"id"`
	Balance   int64  `json:"balance_cents"`
	Available int64  `json:"available_cents"`
}

type Transfer struct {
	ID        string `json:"id"`
	From      string `json:"from"`
	To        string `json:"to"`
	Amount    int64  `json:"amount_cents"`
	Fee       int64  `json:"fee_cents"`
	Reference string `json:"reference"`
	State     string `json:"state"`
}

type Entry struct {
	Cursor     int       `json:"cursor"`
	TransferID string    `json:"transfer_id,omitempty"`
	Kind       string    `json:"kind"`
	Amount     int64     `json:"amount_cents"`
	At         time.Time `json:"at"`
}

func NewBank(base, key string) *Bank {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	return &Bank{base: strings.TrimRight(base, "/"), key: key, http: &http.Client{
		Timeout: 10 * time.Second, Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

var errBankStatus = errors.New("bank answered")

func (b *Bank) do(ctx context.Context, method, path string, body, out any) error {
	var raw []byte
	if body != nil {
		var err error
		if raw, err = json.Marshal(body); err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, b.base+path, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+b.key)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := b.http.Do(req)
	if err != nil {
		return fmt.Errorf("bank %s %s: %w", method, path, err)
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		return fmt.Errorf("bank %s %s: %w %d", method, path, errBankStatus, res.StatusCode)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(out)
}

// Open opens a customer account with money in it; the bank has no deposits.
func (b *Bank) Open(ctx context.Context, ownerRef string, cents int64) error {
	return b.do(ctx, http.MethodPost, "/v1/accounts", map[string]any{
		"owner_ref": ownerRef, "kind": "customer", "name": "Sim customer (SIMULATED)", "opening_balance_cents": cents,
	}, nil)
}

// Company returns the company's account; false when there is none yet.
func (b *Bank) Company(ctx context.Context) (BankAccount, bool, error) {
	var out struct {
		Accounts []BankAccount `json:"accounts"`
	}
	if err := b.do(ctx, http.MethodGet, "/v1/accounts?owner_ref=company", nil, &out); err != nil {
		return BankAccount{}, false, err
	}
	if len(out.Accounts) == 0 {
		return BankAccount{}, false, nil
	}
	return out.Accounts[0], true, nil
}

func (b *Bank) Transfer(ctx context.Context, id string) (Transfer, error) {
	var t Transfer
	err := b.do(ctx, http.MethodGet, "/v1/transfers/"+url.PathEscape(id), nil, &t)
	return t, err
}

func (b *Bank) ByReference(ctx context.Context, ref string) ([]Transfer, error) {
	var out struct {
		Transfers []Transfer `json:"transfers"`
	}
	err := b.do(ctx, http.MethodGet, "/v1/transfers?reference="+url.QueryEscape(ref), nil, &out)
	return out.Transfers, err
}

// StatementSince returns an account's entries after start, newest first.
func (b *Bank) StatementSince(ctx context.Context, id string, start time.Time) ([]Entry, error) {
	var all []Entry
	cursor := ""
	for range 500 {
		var out struct {
			Entries []Entry `json:"entries"`
			Next    any     `json:"next_cursor"`
		}
		path := "/v1/accounts/" + url.PathEscape(id) + "/statement?limit=100"
		if cursor != "" {
			path += "&cursor=" + url.QueryEscape(cursor)
		}
		if err := b.do(ctx, http.MethodGet, path, nil, &out); err != nil {
			return nil, err
		}
		for _, e := range out.Entries {
			if e.At.Before(start) {
				return all, nil
			}
			all = append(all, e)
		}
		switch v := out.Next.(type) {
		case float64:
			cursor = strconv.Itoa(int(v))
		case string:
			cursor = v
		default:
			cursor = ""
		}
		if cursor == "" || cursor == "0" {
			return all, nil
		}
	}
	return nil, errors.New("bank statement does not end")
}

func (b *Bank) Ledger(ctx context.Context) (balanced bool, total int64, err error) {
	var out struct {
		Balanced bool  `json:"balanced"`
		Total    int64 `json:"total_cents"`
	}
	err = b.do(ctx, http.MethodGet, "/v1/ledger/check", nil, &out)
	return out.Balanced, out.Total, err
}

// failNext makes the next new transfer fail for lack of funds.
func (b *Bank) failNext(ctx context.Context) error {
	return b.do(ctx, http.MethodPost, "/v1/sim/outcome",
		map[string]string{"outcome": "fail", "failure_code": "insufficient_funds"}, nil)
}

// forceReturn returns the settled transfer of a record, as a late bank return.
func (s *Sim) forceReturn(ctx context.Context, kind, recordID string) error {
	attempts, err := (API{s.client, tokenAdmin}).Attempts(ctx, kind, recordID)
	if err != nil {
		return err
	}
	for _, a := range attempts {
		if a.State == "settled" && a.TransferID != "" {
			return s.bank.do(ctx, http.MethodPost, "/v1/sim/transfers/"+url.PathEscape(a.TransferID)+"/return", nil, nil)
		}
	}
	return errors.New("no settled transfer to return")
}
