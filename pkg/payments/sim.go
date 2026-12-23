package payments

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// SimClient talks to the SIMULATED bank (tools/bank-sim).
type SimClient struct {
	base string
	key  string
	http *http.Client
}

// NewSimClient builds a client for the bank at baseURL.
func NewSimClient(baseURL, apiKey string) *SimClient {
	return &SimClient{
		base: strings.TrimRight(baseURL, "/"),
		key:  apiKey,
		http: &http.Client{
			Timeout: 5 * time.Second,
			// The API key must not follow a redirect elsewhere.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

type statusError struct{ code int }

func (e statusError) Error() string { return fmt.Sprintf("bank returned %d", e.code) }

func (c *SimClient) do(ctx context.Context, method, path, idemKey string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encode request: %w", err)
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if idemKey != "" {
		req.Header.Set("Idempotency-Key", idemKey)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("bank %s: %w", method, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return statusError{resp.StatusCode}
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(out); err != nil {
		return fmt.Errorf("decode bank response: %w", err)
	}
	return nil
}

type account struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
}

func (c *SimClient) find(ctx context.Context, kind, ownerRef string) (string, error) {
	var out struct {
		Accounts []account `json:"accounts"`
	}
	if err := c.do(ctx, http.MethodGet, "/v1/accounts?owner_ref="+url.QueryEscape(ownerRef), "", nil, &out); err != nil {
		return "", err
	}
	for _, a := range out.Accounts {
		if a.Kind == kind {
			return a.ID, nil
		}
	}
	return "", nil
}

// EnsureAccount looks the account up first, so one that was opened elsewhere
// (with a balance) is used as it is.
func (c *SimClient) EnsureAccount(ctx context.Context, kind, ownerRef, name string) (string, error) {
	if id, err := c.find(ctx, kind, ownerRef); err != nil || id != "" {
		return id, err
	}
	var a account
	err := c.do(ctx, http.MethodPost, "/v1/accounts", "",
		map[string]any{"owner_ref": ownerRef, "kind": kind, "name": name, "opening_balance_cents": 0}, &a)
	if se := (statusError{}); errors.As(err, &se) && se.code == http.StatusConflict {
		// Someone else opened it in between.
		if id, ferr := c.find(ctx, kind, ownerRef); ferr == nil && id != "" {
			return id, nil
		}
	}
	if err != nil {
		return "", err
	}
	return a.ID, nil
}

// CreateTransfer marks 400 and 404 as ErrRejected: the bank answers those
// without recording anything under the key. A 409 means the key is in use.
func (c *SimClient) CreateTransfer(ctx context.Context, key string, req TransferRequest) (Transfer, error) {
	var t Transfer
	err := c.do(ctx, http.MethodPost, "/v1/transfers", key, req, &t)
	if se := (statusError{}); errors.As(err, &se) &&
		(se.code == http.StatusBadRequest || se.code == http.StatusNotFound) {
		return Transfer{}, fmt.Errorf("%w: %v", ErrRejected, err)
	}
	return t, err
}

func (c *SimClient) Transfer(ctx context.Context, id string) (Transfer, error) {
	var t Transfer
	err := c.do(ctx, http.MethodGet, "/v1/transfers/"+url.PathEscape(id), "", nil, &t)
	return t, err
}
