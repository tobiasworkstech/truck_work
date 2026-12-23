package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const testKey = "test-api-key"

func call(h http.Handler, method, path, body string, header ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+testKey)
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func TestAuth(t *testing.T) {
	h := NewHandler(newFixture(t, options()).Bank, testKey, true)
	for _, path := range []string{"/", "/v1/ledger/check", "/v1/accounts", "/v1/sim/clock", "/nope"} {
		for _, auth := range []string{"", "Bearer wrong", testKey, "Bearer "} {
			if w := call(h, "GET", path, "", "Authorization", auth); w.Code != http.StatusUnauthorized {
				t.Errorf("%s with %q: %d", path, auth, w.Code)
			}
		}
	}
	if w := call(h, "GET", "/healthz", "", "Authorization", ""); w.Code != http.StatusOK {
		t.Errorf("healthz: %d", w.Code)
	}
	basic := func(method, path, password string) int {
		req := httptest.NewRequest(method, path, nil)
		req.SetBasicAuth("anyone", password)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w.Code
	}
	if basic("GET", "/", testKey) != 200 || basic("GET", "/", "wrong") != 401 {
		t.Error("page basic auth")
	}
	if basic("GET", "/v1/accounts", testKey) != 401 || basic("POST", "/v1/transfers", testKey) != 401 {
		t.Error("the API must not accept basic auth")
	}
}

func TestSimControlsOffByDefault(t *testing.T) {
	f := newFixture(t, options())
	h := NewHandler(f.Bank, testKey, false)
	for _, path := range []string{"/v1/sim/clock", "/v1/sim/outcome", "/v1/sim/accounts/" + f.driver + "/freeze"} {
		if w := call(h, "POST", path, `{"advance":"1h","outcome":"fail"}`); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d", path, w.Code)
		}
	}
}

func TestAPIFlow(t *testing.T) {
	f := newFixture(t, options())
	h := NewHandler(f.Bank, testKey, true)
	body := `{"from":"` + f.customer + `","to":"` + f.company + `","amount_cents":2500,"reference":"invoice:7"}`
	check := func(w *httptest.ResponseRecorder, code int) map[string]any {
		t.Helper()
		var m map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil || w.Code != code || m["notice"] != Notice {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		return m
	}
	first := check(call(h, "POST", "/v1/transfers", body, "Idempotency-Key", "k1"), 201)
	again := call(h, "POST", "/v1/transfers", body, "Idempotency-Key", "k1")
	if check(again, 200)["id"] != first["id"] || again.Header().Get("Idempotent-Replayed") != "true" {
		t.Fatal("replay")
	}
	check(call(h, "POST", "/v1/transfers", strings.Replace(body, "2500", "2501", 1), "Idempotency-Key", "k1"), 409)
	check(call(h, "POST", "/v1/transfers", body), 400)
	for _, bad := range []string{
		strings.Replace(body, "2500", "25.5", 1),
		strings.Replace(body, "2500", "1e30", 1),
		strings.Replace(body, "2500", "99999999999999999999", 1),
		strings.Replace(body, "2500", `"2500"`, 1),
		strings.Replace(body, `"reference"`, `"fee_cents":0,"reference"`, 1),
		body + body, "", strings.Repeat(" ", 5000) + body,
	} {
		check(call(h, "POST", "/v1/transfers", bad, "Idempotency-Key", "k2"), 400)
	}
	check(call(h, "POST", "/v1/sim/clock", `{"advance":"2s"}`), 200)
	if got := check(call(h, "GET", "/v1/transfers/"+first["id"].(string), ""), 200); got["state"] != StateSettled {
		t.Fatalf("%v", got)
	}
	if got := check(call(h, "GET", "/v1/transfers?reference=invoice:7", ""), 200); len(got["transfers"].([]any)) != 1 {
		t.Fatalf("%v", got)
	}
	check(call(h, "GET", "/v1/transfers", ""), 400)
	check(call(h, "GET", "/v1/transfers/nope", ""), 404)
	if got := check(call(h, "GET", "/v1/accounts?owner_ref=cust", ""), 200); len(got["accounts"].([]any)) != 1 {
		t.Fatalf("%v", got)
	}
	if got := check(call(h, "GET", "/v1/accounts/"+f.customer, ""), 200); got["balance_cents"] != 7500.0 {
		t.Fatalf("%v", got)
	}
	check(call(h, "GET", "/v1/accounts/"+f.customer+"/statement?limit=1", ""), 200)
	check(call(h, "GET", "/v1/accounts/"+f.customer+"/statement?cursor=x", ""), 400)
	check(call(h, "POST", "/v1/accounts", `{"owner_ref":"c9","kind":"customer","name":"n"}`), 201)
	check(call(h, "POST", "/v1/accounts", `{"owner_ref":"c9","kind":"customer","name":"n"}`), 200)
	check(call(h, "POST", "/v1/sim/outcome", `{"outcome":"bogus"}`), 400)
	check(call(h, "POST", "/v1/sim/outcome", `{"outcome":"fail","failure_code":"account_closed"}`), 200)
	check(call(h, "POST", "/v1/sim/transfers/"+first["id"].(string)+"/return", ""), 200)
	check(call(h, "POST", "/v1/sim/accounts/"+f.driver+"/freeze", ""), 200)
	check(call(h, "POST", "/v1/sim/accounts/"+f.driver+"/unfreeze", ""), 200)
	check(call(h, "POST", "/v1/sim/accounts/"+f.driver+"/close", ""), 200)
	if got := check(call(h, "GET", "/v1/ledger/check", ""), 200); got["balanced"] != true || got["total_cents"] != 0.0 {
		t.Fatalf("%v", got)
	}
}

func TestPageEscapesAndSaysSimulated(t *testing.T) {
	f := newFixture(t, options())
	evil := `<script>alert(1)</script>`
	id := f.open(KindCustomer, `"><img src=x>`, 5)
	f.byID[id].Name = evil
	if _, _, err := f.CreateTransfer("k", NewTransfer{From: id, To: f.company, Amount: 1, Reference: evil}); err != nil {
		t.Fatal(err)
	}
	w := call(NewHandler(f.Bank, testKey, false), "GET", "/", "")
	html := w.Body.String()
	if w.Code != 200 || !strings.Contains(html, "SIMULATED") || !strings.Contains(html, "&lt;script&gt;") {
		t.Fatalf("%d %s", w.Code, html)
	}
	if strings.Contains(html, "<script") || strings.Contains(html, "<img") {
		t.Fatal("unescaped input")
	}
	if w.Header().Get("Content-Security-Policy") == "" {
		t.Fatal("no CSP")
	}
}

func TestUSD(t *testing.T) {
	for in, want := range map[int64]string{0: "$0.00", 5: "$0.05", 123456: "$1234.56", -101: "-$1.01"} {
		if got := usd(in); got != want {
			t.Errorf("%d: %s", in, got)
		}
	}
}
