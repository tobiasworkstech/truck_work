// Command sim drives a running Truck Work stack as customers, a dispatcher,
// three drivers and a billing clerk, then audits the result through the API.
// See README.md in this directory.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
)

const (
	exitPass  = 0
	exitFail  = 1
	exitSetup = 2
)

func main() {
	os.Exit(realMain(os.Args[1:], os.Stdout, os.Stderr))
}

func realMain(args []string, stdout, stderr io.Writer) int {
	cfg, err := parseFlags(args, stderr)
	if errors.Is(err, flag.ErrHelp) {
		return exitPass
	}
	if err != nil {
		fmt.Fprintln(stderr, "sim:", err)
		return exitSetup
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	sim := New(cfg, stdout)
	report, err := sim.Run(ctx)
	if err != nil {
		fmt.Fprintln(stderr, "sim:", err)
		return exitSetup
	}
	report.Print(stdout)
	if cfg.ReportPath != "" {
		if err := report.WriteJSON(cfg.ReportPath); err != nil {
			fmt.Fprintln(stderr, "sim: write report:", err)
			return exitSetup
		}
	}
	if !report.Passed {
		return exitFail
	}
	return exitPass
}
