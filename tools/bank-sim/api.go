package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"html/template"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type obj = map[string]any

// NewHandler serves the API and the read-only page. The test controls exist
// only when simControls is set.
func NewHandler(b *Bank, apiKey string, simControls bool) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		if !b.Healthy() {
			writeError(w, http.StatusServiceUnavailable, ErrUnavailable.Error())
			return
		}
		writeJSON(w, http.StatusOK, obj{"status": "ok"})
	})

	mux.HandleFunc("POST /v1/accounts", func(w http.ResponseWriter, r *http.Request) {
		var req NewAccount
		if !decode(w, r, &req) {
			return
		}
		a, created, err := b.CreateAccount(req)
		respond(w, createdStatus(created), accountBody(a), err)
	})
	mux.HandleFunc("GET /v1/accounts/{id}", func(w http.ResponseWriter, r *http.Request) {
		a, err := b.Account(r.PathValue("id"))
		respond(w, http.StatusOK, accountBody(a), err)
	})
	mux.HandleFunc("GET /v1/accounts", func(w http.ResponseWriter, r *http.Request) {
		list, err := b.Accounts(r.URL.Query().Get("owner_ref"))
		respond(w, http.StatusOK, obj{"accounts": list}, err)
	})
	mux.HandleFunc("GET /v1/accounts/{id}/statement", func(w http.ResponseWriter, r *http.Request) {
		cursor, ok1 := queryInt(r, "cursor", 0)
		limit, ok2 := queryInt(r, "limit", 50)
		if !ok1 || !ok2 || limit < 1 {
			writeError(w, http.StatusBadRequest, "bad cursor or limit")
			return
		}
		lines, next, err := b.Statement(r.PathValue("id"), cursor, min(limit, 200))
		nextCursor := ""
		if next > 0 {
			nextCursor = strconv.Itoa(next)
		}
		respond(w, http.StatusOK, obj{"entries": lines, "next_cursor": nextCursor}, err)
	})

	mux.HandleFunc("POST /v1/transfers", func(w http.ResponseWriter, r *http.Request) {
		var req NewTransfer
		if !decode(w, r, &req) {
			return
		}
		t, created, err := b.CreateTransfer(r.Header.Get("Idempotency-Key"), req)
		if err == nil && !created {
			w.Header().Set("Idempotent-Replayed", "true")
		}
		respond(w, createdStatus(created), transferBody(t), err)
	})
	mux.HandleFunc("GET /v1/transfers/{id}", func(w http.ResponseWriter, r *http.Request) {
		t, err := b.Transfer(r.PathValue("id"))
		respond(w, http.StatusOK, transferBody(t), err)
	})
	mux.HandleFunc("GET /v1/transfers", func(w http.ResponseWriter, r *http.Request) {
		ref := r.URL.Query().Get("reference")
		if ref == "" {
			writeError(w, http.StatusBadRequest, "reference is required")
			return
		}
		list, err := b.Transfers(ref)
		respond(w, http.StatusOK, obj{"transfers": list}, err)
	})
	mux.HandleFunc("GET /v1/ledger/check", func(w http.ResponseWriter, _ *http.Request) {
		c, err := b.Check()
		respond(w, http.StatusOK, struct {
			Notice string `json:"notice"`
			LedgerCheck
		}{Notice, c}, err)
	})

	if simControls {
		simRoutes(mux, b)
	}
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) { writePage(w, b) })

	return protect(mux, apiKey)
}

func simRoutes(mux *http.ServeMux, b *Bank) {
	mux.HandleFunc("POST /v1/sim/clock", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Advance string `json:"advance"`
		}
		if !decode(w, r, &req) {
			return
		}
		d, err := time.ParseDuration(req.Advance)
		if err != nil {
			writeError(w, http.StatusBadRequest, "advance must be a duration such as 90s or 24h")
			return
		}
		now, err := b.Advance(d)
		respond(w, http.StatusOK, obj{"now": now}, err)
	})
	for action, status := range map[string]string{"freeze": StatusFrozen, "unfreeze": StatusOpen, "close": StatusClosed} {
		mux.HandleFunc("POST /v1/sim/accounts/{id}/"+action, func(w http.ResponseWriter, r *http.Request) {
			a, err := b.SetStatus(r.PathValue("id"), status)
			respond(w, http.StatusOK, accountBody(a), err)
		})
	}
	mux.HandleFunc("POST /v1/sim/outcome", func(w http.ResponseWriter, r *http.Request) {
		var req forced
		if !decode(w, r, &req) {
			return
		}
		err := b.ForceOutcome(req.Outcome, req.Code, req.Reference)
		respond(w, http.StatusOK, obj{"queued": req.Outcome}, err)
	})
	mux.HandleFunc("POST /v1/sim/transfers/{id}/return", func(w http.ResponseWriter, r *http.Request) {
		t, err := b.Return(r.PathValue("id"))
		respond(w, http.StatusOK, transferBody(t), err)
	})
}

// protect requires the API key on everything but /healthz. The API takes a
// Bearer token only; the page also takes it as a Basic auth password, so a
// browser can show it. Browser-cached Basic credentials therefore cannot be
// used to change anything.
func protect(next http.Handler, apiKey string) http.Handler {
	want := sha256.Sum256([]byte(apiKey))
	match := func(got string) bool {
		sum := sha256.Sum256([]byte(got))
		return subtle.ConstantTimeCompare(sum[:], want[:]) == 1
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Bank-Simulated", Notice)
		h.Set("Cache-Control", "no-store")
		h.Set("X-Content-Type-Options", "nosniff")
		if r.URL.Path != "/healthz" {
			token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			ok = ok && match(token)
			if !ok && r.URL.Path == "/" {
				_, password, basic := r.BasicAuth()
				ok = basic && match(password)
				if !ok {
					h.Set("WWW-Authenticate", `Basic realm="SIMULATED bank", charset="UTF-8"`)
				}
			}
			if !ok {
				writeError(w, http.StatusUnauthorized, "unauthorized")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func decode(w http.ResponseWriter, r *http.Request, into any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	if err := dec.Decode(into); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return false
	}
	if _, err := dec.Token(); err != io.EOF {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return false
	}
	return true
}

func queryInt(r *http.Request, name string, def int) (int, bool) {
	s := r.URL.Query().Get(name)
	if s == "" {
		return def, true
	}
	n, err := strconv.Atoi(s)
	return n, err == nil && n >= 0
}

func createdStatus(created bool) int {
	if created {
		return http.StatusCreated
	}
	return http.StatusOK
}

func accountBody(a AccountView) any {
	return struct {
		Notice string `json:"notice"`
		AccountView
	}{Notice, a}
}

func transferBody(t Transfer) any {
	return struct {
		Notice string `json:"notice"`
		Transfer
	}{Notice, t}
}

func respond(w http.ResponseWriter, status int, body any, err error) {
	switch {
	case err == nil:
		if m, ok := body.(obj); ok {
			m["notice"] = Notice
		}
		writeJSON(w, status, body)
	case errors.Is(err, ErrInvalid):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, ErrConflict):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, ErrUnavailable):
		writeError(w, http.StatusServiceUnavailable, "temporarily unavailable")
	default:
		slog.Error("request failed", "error", err)
		writeError(w, http.StatusInternalServerError, "internal error")
	}
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, obj{"notice": Notice, "error": msg})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	if m, ok := body.(obj); ok {
		m["notice"] = Notice
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		slog.Debug("write response", "error", err)
	}
}

var page = template.Must(template.New("page").Funcs(template.FuncMap{"usd": usd}).Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta http-equiv="refresh" content="5">
<title>SIMULATED bank</title>
<style>
body { font-family: system-ui, sans-serif; margin: 1.5rem; }
.banner { background: #b91c1c; color: #fff; padding: .75rem 1rem; font-weight: 700; }
table { border-collapse: collapse; margin-bottom: 2rem; }
th, td { border: 1px solid #ccc; padding: .3rem .6rem; text-align: left; }
td.num { text-align: right; font-variant-numeric: tabular-nums; }
</style>
</head>
<body>
<div class="banner">SIMULATED &mdash; no real bank, money or accounts</div>
<h2>Balances</h2>
<table>
<tr><th>Name</th><th>Kind</th><th>Owner</th><th>Status</th><th>Balance</th><th>Available</th></tr>
{{range .Accounts}}<tr><td>{{.Name}}</td><td>{{.Kind}}</td><td>{{.OwnerRef}}</td><td>{{.Status}}</td><td class="num">{{usd .Balance}}</td><td class="num">{{usd .Available}}</td></tr>
{{end}}</table>
<h2>Recent transfers</h2>
<table>
<tr><th>Created</th><th>Reference</th><th>From</th><th>To</th><th>Amount</th><th>Fee</th><th>State</th><th>Failure</th></tr>
{{range .Transfers}}<tr><td>{{.CreatedAt.Format "2006-01-02 15:04:05"}}</td><td>{{.Reference}}</td><td>{{index $.Names .From}}</td><td>{{index $.Names .To}}</td><td class="num">{{usd .Amount}}</td><td class="num">{{usd .Fee}}</td><td>{{.State}}</td><td>{{.FailureCode}}</td></tr>
{{end}}</table>
</body>
</html>
`))

func usd(c int64) string {
	sign := ""
	if c < 0 {
		sign, c = "-", -c
	}
	cents := strconv.FormatInt(c%100+100, 10)[1:]
	return sign + "$" + strconv.FormatInt(c/100, 10) + "." + cents
}

func writePage(w http.ResponseWriter, b *Bank) {
	accounts, transfers := b.Recent(50)
	names := map[string]string{}
	for _, a := range accounts {
		names[a.ID] = a.Name
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'")
	err := page.Execute(w, struct {
		Accounts  []AccountView
		Transfers []Transfer
		Names     map[string]string
	}{accounts, transfers, names})
	if err != nil {
		slog.Debug("render page", "error", err)
	}
}
