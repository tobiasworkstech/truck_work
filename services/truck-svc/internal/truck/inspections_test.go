package truck

import (
	"strings"
	"testing"
)

func TestInspectionInput(t *testing.T) {
	yes, no := true, false
	item := func(code string, ok *bool, note string) InspectionItem {
		return InspectionItem{Code: code, OK: ok, Note: note}
	}
	for name, tc := range map[string]struct {
		in    InspectionInput
		valid bool
	}{
		"all good":            {InspectionInput{Kind: "pre", Items: []InspectionItem{item("brakes", &yes, "")}}, true},
		"failed with note":    {InspectionInput{Kind: "post", Items: []InspectionItem{item("tires", &no, "worn")}, Unsafe: true}, true},
		"bad kind":            {InspectionInput{Kind: "daily", Items: []InspectionItem{item("brakes", &yes, "")}}, false},
		"no items":            {InspectionInput{Kind: "pre"}, false},
		"unknown code":        {InspectionInput{Kind: "pre", Items: []InspectionItem{item("wings", &yes, "")}}, false},
		"code twice":          {InspectionInput{Kind: "pre", Items: []InspectionItem{item("horn", &yes, ""), item("horn", &yes, "")}}, false},
		"ok missing":          {InspectionInput{Kind: "pre", Items: []InspectionItem{item("horn", nil, "")}}, false},
		"failed, no note":     {InspectionInput{Kind: "pre", Items: []InspectionItem{item("horn", &no, "  ")}}, false},
		"long note":           {InspectionInput{Kind: "pre", Items: []InspectionItem{item("horn", &no, strings.Repeat("x", 501))}}, false},
		"unsafe, none failed": {InspectionInput{Kind: "pre", Items: []InspectionItem{item("horn", &yes, "")}, Unsafe: true}, false},
	} {
		if msg := tc.in.normalise(); (msg == "") != tc.valid {
			t.Errorf("%s: %q, want valid=%v", name, msg, tc.valid)
		}
	}
}

func TestParseDriverBody(t *testing.T) {
	const id = "22222222-2222-2222-2222-222222222222"
	for body, want := range map[string]string{
		`{"driver_id":"` + id + `"}`: id,
		`{"driver_id":null}`:         "none",
		``:                           "bad",
		`{}`:                         "bad",
		`{"driver_id":""}`:           "bad",
		`{"driver_id":"x"}`:          "bad",
		`{"driver_id":5}`:            "bad",
		`[]`:                         "bad",
	} {
		got, ok := parseDriverBody(strings.NewReader(body))
		res := "bad"
		if ok && got == nil {
			res = "none"
		} else if ok {
			res = got.String()
		}
		if res != want {
			t.Errorf("%q = %s, want %s", body, res, want)
		}
	}
}

func TestStage3RoutesRBAC(t *testing.T) {
	srv := newTestServer()
	defer srv.Close()
	const (
		admin    = "truckwork-dev-admin"
		driver   = "truckwork-dev-driver"
		customer = "truckwork-dev-customer"
	)
	for _, c := range []struct {
		method, path, token, body string
		want                      int
	}{
		{"GET", "/trucks/mine", "", "", 401},
		{"GET", "/trucks/mine", customer, "", 403},
		{"GET", "/trucks/mine", admin, "", 403},
		{"PUT", truckID + "/driver", "", "{}", 401},
		{"PUT", truckID + "/driver", driver, `{"driver_id":null}`, 403},
		{"PUT", truckID + "/driver", customer, `{"driver_id":null}`, 403},
		{"PUT", truckID + "/driver", admin, "{}", 400},
		{"PUT", "/trucks/nope/driver", admin, `{"driver_id":null}`, 400},
		{"POST", truckID + "/inspections", "", "{}", 401},
		{"POST", truckID + "/inspections", customer, "{}", 403},
		{"POST", truckID + "/inspections", driver, "{}", 400},
		{"POST", "/trucks/nope/inspections", admin, "{}", 400},
		{"GET", truckID + "/inspections", "", "", 401},
		{"GET", truckID + "/inspections", customer, "", 403},
		{"GET", "/trucks/nope/inspections", driver, "", 400},
	} {
		if code := do(t, srv, c.method, c.path, c.token, c.body); code != c.want {
			t.Errorf("%s %s %s = %d, want %d", c.token, c.method, c.path, code, c.want)
		}
	}
}
