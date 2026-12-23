// -faults interrupts services of the throwaway sim stack while the agents work:
// each one is stopped and started again once. It touches the compose project
// truck_work_sim and no other.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// The services that come back with their state. postgres and keycloak keep
// theirs in the container and are left alone.
var faultServices = []string{
	"api-gateway", "bank-sim", "dispatch-svc", "invoice-svc", "nats", "notification-svc",
	"payout-svc", "ticket-svc", "tracking-svc", "truck-svc",
}

var composeName = regexp.MustCompile(`(?m)^name:\s*` + simProject + `\s*$`)

const simComposeFile = "docker-compose.sim.yml"

func (c Config) faultList() []string {
	if c.Faults == "" {
		return nil
	}
	return strings.Split(c.Faults, ",")
}

func (c Config) checkFaults() error {
	if c.Faults == "" {
		return nil
	}
	if c.Project != simProject {
		return fmt.Errorf("-faults only works on compose project %s, not %q", simProject, c.Project)
	}
	if c.AllowRemote {
		return errors.New("-faults cannot be used with -allow-remote")
	}
	if host := os.Getenv("DOCKER_HOST"); host != "" && !strings.HasPrefix(host, "unix://") {
		return errors.New("-faults refuses a remote DOCKER_HOST")
	}
	for _, name := range c.faultList() {
		if !slices.Contains(faultServices, name) {
			return fmt.Errorf("-faults: %q is not one of %s", name, strings.Join(faultServices, ", "))
		}
	}
	return nil
}

// findComposeFile looks upward from the working directory for the sim stack's
// file and checks that it names the sim project.
func findComposeFile() (string, error) {
	dir := "."
	for range 4 {
		path := filepath.Join(dir, simComposeFile)
		if data, err := os.ReadFile(path); err == nil {
			if !composeName.Match(data) {
				return "", fmt.Errorf("%s does not name project %s", simComposeFile, simProject)
			}
			return path, nil
		}
		dir = filepath.Join(dir, "..")
	}
	return "", errors.New(simComposeFile + " not found; run from the repository")
}

func runDocker(ctx context.Context, args ...string) error {
	out, err := exec.CommandContext(ctx, "docker", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("docker: %w: %s", err, snippet(out))
	}
	return nil
}

// interrupt takes one service down for a while. NATS keeps its streams in
// memory, so it is paused, not stopped.
func (s *Sim) interrupt(ctx context.Context, file, name string) {
	down, up := "stop", "start"
	if name == "nats" {
		down, up = "pause", "unpause"
	}
	compose := []string{"compose", "--env-file", os.DevNull, "-p", simProject, "-f", file}
	if err := s.docker(ctx, append(slices.Clone(compose), down, name)...); err != nil {
		s.rec.Note("fault on " + name + " failed: " + err.Error())
		return
	}
	s.act("faults", down, "", name)
	sleep(ctx, s.cfg.FaultDown)
	// Always bring it back, also when the run is being stopped.
	back, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	if err := s.docker(back, append(slices.Clone(compose), up, name)...); err != nil {
		s.rec.Note("could not " + up + " " + name + ": " + err.Error())
		return
	}
	s.act("faults", up, "", name)
	s.rec.Did("fault")
}

// startFaults interrupts the services one after the other and returns a
// function that stops starting new ones and waits for the current one.
func (s *Sim) startFaults(ctx context.Context) func() {
	names := s.cfg.faultList()
	if len(names) == 0 {
		return func() {}
	}
	file, err := s.composeFile()
	if err != nil {
		s.rec.Note("faults not run: " + err.Error())
		return func() {}
	}
	s.client.attempts = 15 // ride out an outage
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for _, name := range names {
			if !sleep(ctx, s.wall(5*time.Minute)) {
				return
			}
			s.interrupt(ctx, file, name)
		}
	}()
	return func() {
		cancel()
		<-done
	}
}
