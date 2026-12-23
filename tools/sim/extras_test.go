package main

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestNewFlags(t *testing.T) {
	cfg, err := parseFlags([]string{"-scenario", "fullday", "-payments", "sim", "-feed", "127.0.0.1:0"}, io.Discard)
	if err != nil || cfg.Jobs != 30 {
		t.Fatalf("%d jobs, %v", cfg.Jobs, err)
	}
	for _, args := range [][]string{
		{"-payments", "real"}, {"-bank", "http://bank.example.com"}, {"-keycloak", "http://10.0.0.1"},
		{"-feed", "0.0.0.0:8099"}, {"-feed", ":8099"}, {"-feed", "example.com:80"},
		{"-faults", "nats", "-faults-project", "truck_work"}, {"-faults", "postgres"},
		{"-faults", "nats", "-allow-remote"},
	} {
		if _, err := parseFlags(args, io.Discard); err == nil {
			t.Errorf("%v: accepted", args)
		}
	}
	t.Setenv("DOCKER_HOST", "tcp://build.example.com:2376")
	if _, err := parseFlags([]string{"-faults", "nats"}, io.Discard); err == nil {
		t.Error("faults with a remote DOCKER_HOST accepted")
	}
}

func TestFaults(t *testing.T) {
	cfg := testConfig("http://127.0.0.1:1")
	cfg.Faults, cfg.Project, cfg.FaultDown, cfg.Speed = "nats,payout-svc", simProject, time.Millisecond, 1e6
	if err := cfg.checkFaults(); err != nil {
		t.Fatal(err)
	}
	s := New(cfg, io.Discard)
	var ran []string
	s.docker = func(ctx context.Context, args ...string) error {
		if ctx.Err() != nil {
			t.Error("docker called with a cancelled context")
		}
		ran = append(ran, strings.Join(args, " "))
		return nil
	}
	s.composeFile = func() (string, error) { return "sim.yml", nil }
	stop := s.startFaults(context.Background())
	for deadline := time.Now().Add(5 * time.Second); s.rec.Done()["fault"] < 2 && time.Now().Before(deadline); {
		time.Sleep(time.Millisecond)
	}
	stop()
	var verbs []string
	for _, line := range ran {
		if !strings.HasPrefix(line, "compose --env-file "+os.DevNull+" -p truck_work_sim -f sim.yml ") {
			t.Errorf("not limited to the sim project: %s", line)
		}
		f := strings.Fields(line)
		verbs = append(verbs, f[len(f)-2]+" "+f[len(f)-1])
	}
	want := []string{"pause nats", "unpause nats", "stop payout-svc", "start payout-svc"}
	if !slices.Equal(verbs, want) {
		t.Errorf("ran %v, want %v", verbs, want)
	}

	// Stopping the run while a service is down still brings it back.
	ran = nil
	ctx, cancel := context.WithCancel(context.Background())
	s.cfg.FaultDown = time.Hour
	s.docker = func(_ context.Context, args ...string) error {
		ran = append(ran, args[len(args)-2])
		cancel()
		return nil
	}
	s.interrupt(ctx, "sim.yml", "ticket-svc")
	if !slices.Equal(ran, []string{"stop", "start"}) {
		t.Errorf("ran %v", ran)
	}
}

func TestComposeFileMustNameTheSimProject(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	if _, err := findComposeFile(); err == nil {
		t.Error("found a file in an empty directory")
	}
	write := func(body string) {
		if err := os.WriteFile(filepath.Join(dir, simComposeFile), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("name: truck_work\nservices: {}\n")
	if _, err := findComposeFile(); err == nil {
		t.Error("accepted another project's file")
	}
	write("name: truck_work_sim\nservices: {}\n")
	if _, err := findComposeFile(); err != nil {
		t.Error(err)
	}
}

func TestFeed(t *testing.T) {
	f := NewFeed()
	f.publish(Event{Agent: "customer", Action: "call"})
	srv := httptest.NewServer(f.handler())
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	get := func(path, host, method string) *http.Response {
		req, err := http.NewRequestWithContext(ctx, method, srv.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if host != "" {
			req.Host = host
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	for _, tc := range []struct {
		path, host, method string
		status             int
	}{
		{"/", "", http.MethodGet, 200},
		{"/", "attacker.example.com", http.MethodGet, 403},
		{"/events", "attacker.example.com:80", http.MethodGet, 403},
		{"/", "", http.MethodPost, 405},
		{"/other", "", http.MethodGet, 404},
	} {
		res := get(tc.path, tc.host, tc.method)
		res.Body.Close()
		if res.StatusCode != tc.status {
			t.Errorf("%s %s as %q: %d", tc.method, tc.path, tc.host, res.StatusCode)
		}
	}

	res := get("/events", "", http.MethodGet)
	defer res.Body.Close()
	lines := bufio.NewScanner(res.Body)
	next := func() Event {
		for lines.Scan() {
			if data, ok := strings.CutPrefix(lines.Text(), "data: "); ok {
				var e Event
				if err := json.Unmarshal([]byte(data), &e); err != nil {
					t.Fatal(err)
				}
				return e
			}
		}
		t.Fatal("the stream ended")
		return Event{}
	}
	if e := next(); e.Action != "call" {
		t.Errorf("history: %+v", e)
	}
	f.publish(Event{Agent: "billing", Action: "price_invoice"})
	if e := next(); e.Action != "price_invoice" {
		t.Errorf("live: %+v", e)
	}
	for range 3 * feedHistory { // a slow watcher never blocks the agents
		f.publish(Event{})
	}
	if recent, _, stop := f.watch(); len(recent) != feedHistory {
		t.Errorf("kept %d events", len(recent))
	} else {
		stop()
	}
	var none *Feed
	none.publish(Event{}) // no -feed
}

func TestRecordAndReplay(t *testing.T) {
	file := filepath.Join(t.TempDir(), "trips.json")
	run := func(change func(*Config)) []Position {
		f, url := newFake(t)
		cfg := testConfig(url)
		cfg.Scenario, cfg.Jobs = "steady", 4
		change(&cfg)
		runAgainstFake(t, cfg)
		return f.pings
	}
	run(func(c *Config) { c.Record = file })
	rec, err := readRecording(file)
	if err != nil || len(rec.legs) == 0 {
		t.Fatalf("%v", err)
	}
	// Move every recorded point but the last, to tell replay from computing.
	var data recordingFile
	raw, err := os.ReadFile(file)
	if err == nil {
		err = json.Unmarshal(raw, &data)
	}
	if err != nil {
		t.Fatal(err)
	}
	for _, trip := range data.Trips {
		for i := range trip.Points[:len(trip.Points)-1] {
			trip.Points[i].Lat = 10
		}
	}
	raw, _ = json.Marshal(data)
	if err := os.WriteFile(file, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	replayed := run(func(c *Config) { c.Replay = file })
	if !slices.ContainsFunc(replayed, func(p Position) bool { return p.Latitude == 10 }) {
		t.Error("no recorded position was driven again")
	}

	for name, body := range map[string]string{
		"not json": "x",
		"version":  `{"version":9}`,
		"place":    `{"version":1,"trips":[{"job":1,"leg":1,"points":[{"lat":91,"lng":0}]}]}`,
		"time":     `{"version":1,"trips":[{"job":1,"leg":1,"points":[{"lat":1,"lng":1,"after_ms":-1}]}]}`,
		"size":     strings.Repeat(" ", maxRecording+1),
	} {
		if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := readRecording(file); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// Nothing a user signs in with may reach the log, the feed or the report.
func TestExtraCustomersSignInWithoutLeakingSecrets(t *testing.T) {
	f, url := newFake(t)
	cfg := testConfig(url)
	var log strings.Builder
	s := New(cfg, &log)
	s.feed = NewFeed()
	report, err := s.Run(context.Background())
	if err != nil || !report.Passed {
		t.Fatalf("%v\n%s", err, log.String())
	}
	if len(s.customers) != 3 || len(report.Notes) != 0 {
		t.Fatalf("%d customers, notes %v", len(s.customers), report.Notes)
	}
	out, _ := json.Marshal(report)
	events, _, stop := s.feed.watch()
	stop()
	feed, _ := json.Marshal(events)
	secrets := slices.Clone(f.keycloakSeen)
	for token := range f.tokens {
		if strings.HasPrefix(token, "access-") {
			secrets = append(secrets, token)
		}
	}
	if len(secrets) < 6 {
		t.Fatalf("only %d secrets to look for", len(secrets))
	}
	for _, secret := range secrets {
		for where, text := range map[string]string{"log": log.String(), "report": string(out), "feed": string(feed)} {
			if strings.Contains(text, secret) {
				t.Errorf("a password or token is in the %s", where)
			}
		}
	}
}

func TestWithoutExtraCustomersTheRunSaysSo(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(*fakeGateway, *Config)
		note   string
	}{
		"no keycloak":  {func(_ *fakeGateway, c *Config) { c.Keycloak = "http://127.0.0.1:1" }, "not reachable"},
		"no logins":    {func(f *fakeGateway, _ *Config) { f.noLogins = true }, "KEYCLOAK_ADMIN_URL"},
		"auth is off":  {func(f *fakeGateway, _ *Config) { f.authOff = true }, "auth is off"},
		"flag cleared": {func(_ *fakeGateway, c *Config) { c.Keycloak = "" }, "no -keycloak"},
	} {
		t.Run(name, func(t *testing.T) {
			f, url := newFake(t)
			cfg := testConfig(url)
			tc.change(f, &cfg)
			report := runAgainstFake(t, cfg)
			notes := strings.Join(report.Notes, "\n")
			if !strings.Contains(notes, tc.note) || !strings.Contains(notes, "Carol alone") {
				t.Errorf("notes: %v", report.Notes)
			}
		})
	}
}

func TestSessionRefreshes(t *testing.T) {
	f, url := newFake(t)
	f.features.logins["x@sim.invalid"] = &fakeLogin{sub: "x", password: "temp"}
	sess, err := signIn(context.Background(), url, simRedirect, "x@sim.invalid", "temp")
	if err != nil {
		t.Fatal(err)
	}
	first, _ := sess.token(context.Background())
	sess.expires = time.Now()
	second, err := sess.token(context.Background())
	if err != nil || second == first || second == "" {
		t.Errorf("not refreshed: %v", err)
	}
	if _, err := signIn(context.Background(), url, simRedirect, "x@sim.invalid", "temp"); err == nil {
		t.Error("the temporary password worked twice")
	}
}

func TestBillingPaysOnlyWhatTheAccountCovers(t *testing.T) {
	f, url := newFake(t)
	s := New(testConfig(url), io.Discard)
	b := &billing{s: s}
	company := f.bank.accounts["company"]
	company.Available = 999
	if b.covered(context.Background(), 1000) {
		t.Error("covered with too little money")
	}
	if !b.covered(context.Background(), 999) {
		t.Error("not covered with just enough")
	}
}

func TestPaymentsSimNeedsTheBank(t *testing.T) {
	_, url := newFake(t)
	cfg := testConfig(url)
	cfg.Payments, cfg.Bank = paySim, "http://127.0.0.1:1"
	if _, err := New(cfg, io.Discard).Run(context.Background()); err == nil || !strings.Contains(err.Error(), "bank") {
		t.Errorf("err %v", err)
	}
}
