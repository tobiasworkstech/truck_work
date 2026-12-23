package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/url"
	"sort"
	"strings"
	"time"
)

// Config holds the flags plus a few timings that only tests change.
type Config struct {
	Gateway     string
	Jobs        int
	Seed        int64
	Scenario    string
	Speed       float64
	Timeout     time.Duration
	ReportPath  string
	AllowRemote bool
	Verbose     bool

	Payments  string // auto, none or sim
	Bank      string // SIMULATED bank base URL
	BankKey   string
	Keycloak  string // sim stack Keycloak, for the extra customers
	Redirect  string // redirect URI registered for that sign-in
	Feed      string // loopback address of the live page
	Record    string // write the trips to this file
	Replay    string // drive the trips of this file
	Faults    string // services to stop and start during the run
	Project   string // compose project of the faults
	FaultDown time.Duration

	// MinTick is the shortest real wait between two actions, whatever
	// the speed. It keeps polling from turning into a busy loop.
	MinTick time.Duration
	// AuditWait is how long the auditor waits for event consumers.
	AuditWait time.Duration
	// AuditSettle is the pause before the auditor's confirming pass, so
	// that a late duplicate or unwanted record still shows up.
	AuditSettle time.Duration
}

// Scenario is the set of probabilities and pacing the policies work from.
type Scenario struct {
	Name         string
	ArrivalMean  time.Duration // simulated time between customer calls
	Reject       float64       // driver turns an offer down
	Slow         float64       // driver does not answer before the offer times out
	SignalLoss   float64       // driver loses signal during a trip
	DoubleTap    float64       // driver taps a complete button twice
	Cancel       float64       // dispatcher cancels the job
	Feature      float64       // how often the rarer features are used
	Script       bool          // every behaviour must happen, see fulldayScript
	OfferTimeout time.Duration // simulated time before the dispatcher re-offers
}

var scenarios = map[string]Scenario{
	"steady":  {Name: "steady", ArrivalMean: 2 * time.Minute, Reject: 0.05, Slow: 0.02, SignalLoss: 0.05, DoubleTap: 0.05, Cancel: 0.05, Feature: 0.10, OfferTimeout: 5 * time.Minute},
	"busy":    {Name: "busy", ArrivalMean: 15 * time.Second, Reject: 0.10, Slow: 0.05, SignalLoss: 0.10, DoubleTap: 0.10, Cancel: 0.10, Feature: 0.15, OfferTimeout: 5 * time.Minute},
	"trouble": {Name: "trouble", ArrivalMean: 45 * time.Second, Reject: 0.30, Slow: 0.20, SignalLoss: 0.40, DoubleTap: 0.50, Cancel: 0.25, Feature: 0.25, OfferTimeout: 5 * time.Minute},
	"fullday": {Name: "fullday", ArrivalMean: 45 * time.Second, Reject: 0.05, SignalLoss: 0.10, DoubleTap: 0.10, Feature: 0.10, Script: true, OfferTimeout: 5 * time.Minute},
}

// Payment modes.
const (
	payAuto = "auto"
	payNone = "none"
	paySim  = "sim"
)

// Defaults of the throwaway sim stack (docker-compose.sim.yml).
const (
	simProject  = "truck_work_sim"
	simBankKey  = "sim-bank-throwaway-key"
	simRedirect = "http://localhost:18090/oauth/callback"
)

func scenarioNames() []string {
	names := make([]string, 0, len(scenarios))
	for n := range scenarios {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

func parseFlags(args []string, out io.Writer) (Config, error) {
	cfg := Config{MinTick: 100 * time.Millisecond, AuditWait: 60 * time.Second, AuditSettle: 3 * time.Second, Redirect: simRedirect}
	fs := flag.NewFlagSet("sim", flag.ContinueOnError)
	fs.SetOutput(out)
	fs.StringVar(&cfg.Gateway, "gateway", "http://localhost:18090", "api-gateway base URL")
	fs.IntVar(&cfg.Jobs, "jobs", 10, "number of hauls the customer asks for")
	fs.Int64Var(&cfg.Seed, "seed", 1, "seed for every agent decision")
	fs.StringVar(&cfg.Scenario, "scenario", "steady", "one of: "+strings.Join(scenarioNames(), ", "))
	fs.Float64Var(&cfg.Speed, "speed", 60, "time compression: simulated seconds per real second")
	fs.DurationVar(&cfg.Timeout, "timeout", 10*time.Minute, "real time limit for the run")
	fs.StringVar(&cfg.ReportPath, "report", "", "write a JSON report to this path")
	fs.BoolVar(&cfg.AllowRemote, "allow-remote", false, "allow a gateway that is not on this machine")
	fs.BoolVar(&cfg.Verbose, "v", false, "also log pings, follow-ups and retries")
	fs.StringVar(&cfg.Payments, "payments", payAuto, "auto, none or sim: how the stack takes payment")
	fs.StringVar(&cfg.Bank, "bank", "http://127.0.0.1:18099", "SIMULATED bank base URL")
	fs.StringVar(&cfg.BankKey, "bank-key", simBankKey, "API key of the SIMULATED bank")
	fs.StringVar(&cfg.Keycloak, "keycloak", "http://127.0.0.1:18081", "Keycloak of the sim stack, for the extra customers; empty for Carol alone")
	fs.StringVar(&cfg.Feed, "feed", "", "serve a live page on this loopback address, e.g. 127.0.0.1:18100")
	fs.StringVar(&cfg.Record, "record", "", "write the trips (positions and timing) to this file")
	fs.StringVar(&cfg.Replay, "replay", "", "drive the trips recorded in this file")
	fs.StringVar(&cfg.Faults, "faults", "", "sim stack only: comma separated services to interrupt once each")
	fs.StringVar(&cfg.Project, "faults-project", simProject, "compose project of -faults; anything else is refused")
	fs.DurationVar(&cfg.FaultDown, "fault-down", 8*time.Second, "how long an interrupted service stays down")
	if err := fs.Parse(args); err != nil {
		return cfg, err
	}
	if fs.NArg() > 0 {
		return cfg, fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	// The full day needs its thirty jobs unless the caller says otherwise.
	jobsSet := false
	fs.Visit(func(f *flag.Flag) { jobsSet = jobsSet || f.Name == "jobs" })
	if cfg.Scenario == "fullday" && !jobsSet {
		cfg.Jobs = 30
	}
	return cfg, cfg.Validate()
}

// Validate checks the values and the loopback guard.
func (c Config) Validate() error {
	if c.Jobs < 1 || c.Jobs > 1000 {
		return errors.New("-jobs must be between 1 and 1000")
	}
	if _, ok := scenarios[c.Scenario]; !ok {
		return fmt.Errorf("unknown scenario %q (want one of: %s)", c.Scenario, strings.Join(scenarioNames(), ", "))
	}
	// Written this way so that NaN fails too.
	if !(c.Speed >= 1 && c.Speed <= 1e6) {
		return errors.New("-speed must be between 1 and 1000000")
	}
	if c.Timeout <= 0 {
		return errors.New("-timeout must be above 0")
	}
	switch c.Payments {
	case "", payAuto, payNone, paySim:
	default:
		return fmt.Errorf("-payments must be auto, none or sim, not %q", c.Payments)
	}
	if err := checkGateway(c.Gateway, c.AllowRemote); err != nil {
		return err
	}
	// The bank key and the sign-ins never leave this machine.
	for flagName, raw := range map[string]string{"-bank": c.Bank, "-keycloak": c.Keycloak} {
		if raw != "" && checkGateway(raw, false) != nil {
			return fmt.Errorf("%s %q is not a loopback http(s) URL", flagName, raw)
		}
	}
	if c.Feed != "" {
		if err := checkFeedAddr(c.Feed); err != nil {
			return err
		}
	}
	return c.checkFaults()
}

// checkGateway refuses anything but this machine unless the caller says so:
// the simulator creates jobs, money amounts and paid payouts.
func checkGateway(raw string, allowRemote bool) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return fmt.Errorf("-gateway %q is not an http(s) URL", raw)
	}
	if allowRemote {
		return nil
	}
	host := u.Hostname()
	if strings.EqualFold(host, "localhost") {
		return nil
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return nil
	}
	return fmt.Errorf("gateway host %q is not loopback; pass -allow-remote if you mean it", host)
}
