// Command bank-sim is a purely SIMULATED bank for local testing of Truck Work
// payments. It moves no real money and connects to no real institution.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	mrand "math/rand/v2"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"
)

func main() {
	healthcheck := flag.Bool("healthcheck", false, "probe the local /healthz and exit (for container health checks)")
	flag.Parse()
	if *healthcheck {
		if err := probe(os.Getenv("BANK_ADDR")); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if err := run(); err != nil {
		slog.Error("bank-sim stopped", "error", err)
		os.Exit(1)
	}
}

func probe(addr string) error {
	if addr == "" {
		addr = "127.0.0.1:8099"
	}
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get("http://" + net.JoinHostPort("127.0.0.1", port) + "/healthz")
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("healthz: %s", resp.Status)
	}
	return nil
}

func run() error {
	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		return fmt.Errorf("configuration: %w", err)
	}
	bank, err := NewBank(cfg.Options, realClock{}, mrand.NewPCG(cfg.Seed, 0), cfg.SnapshotPath)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	ln, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Handler:           NewHandler(bank, cfg.APIKey, cfg.SimControls),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	var wg sync.WaitGroup
	// Settlement and delivery run apart so a slow receiver cannot delay money.
	every := func(work func()) {
		wg.Go(func() {
			t := time.NewTicker(100 * time.Millisecond)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
					work()
				}
			}
		})
	}
	every(func() { _ = bank.Tick() }) // write failures are logged by the bank
	client := webhookClient()
	every(func() { bank.DeliverDue(ctx, client) })

	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	slog.Info("SIMULATED bank listening", "addr", ln.Addr().String(), "sim_controls", cfg.SimControls,
		"webhook_targets", len(cfg.Options.Webhooks.URLs), "snapshot", cfg.SnapshotPath != "")

	select {
	case err = <-served:
		stop()
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err = srv.Shutdown(shutdown)
	}
	wg.Wait()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
