// -record saves the trips of a run, positions with their timing; -replay
// drives them again. The positions are made up from the demo places.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"sync"
	"time"
)

type recordedPoint struct {
	Lat     float64 `json:"lat"`
	Lng     float64 `json:"lng"`
	AfterMS int64   `json:"after_ms"` // simulated time since the one before
}

type recordedLeg struct {
	Job    int             `json:"job"`
	Leg    int             `json:"leg"`
	Points []recordedPoint `json:"points"`
}

type recordingFile struct {
	Version int           `json:"version"`
	Note    string        `json:"note"`
	Seed    int64         `json:"seed"`
	Trips   []recordedLeg `json:"trips"`
}

const (
	recordingVersion = 1
	maxRecording     = 8 << 20
	maxLegPoints     = 1000
)

// Recording holds legs by job number and leg. A nil one records and replays
// nothing.
type Recording struct {
	mu   sync.Mutex
	legs map[[2]int][]recordedPoint
}

func newRecording() *Recording { return &Recording{legs: map[[2]int][]recordedPoint{}} }

// begin forgets an earlier drive of the leg, as after a reassignment.
func (r *Recording) begin(job, leg int) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.legs, [2]int{job, leg})
}

func (r *Recording) add(job, leg int, s step) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	k := [2]int{job, leg}
	r.legs[k] = append(r.legs[k], recordedPoint{s.at.Lat, s.at.Lng, s.after.Milliseconds()})
}

// step is one move of a truck.
type step struct {
	at    Place
	after time.Duration // simulated time it takes
}

// leg is the way from a to b: the recorded one when it ends there, else the
// straight line.
func (s *Sim) leg(job, leg int, a, b Place) []step {
	s.record.begin(job, leg)
	if s.replay != nil {
		points := s.replay.legs[[2]int{job, leg}] // only read while running
		if n := len(points); n > 0 && distanceKm(Place{Lat: points[n-1].Lat, Lng: points[n-1].Lng}, b) < 0.1 {
			out := make([]step, n)
			for i, p := range points {
				out[i] = step{Place{Lat: p.Lat, Lng: p.Lng}, time.Duration(p.AfterMS) * time.Millisecond}
			}
			return out
		}
		s.rec.Note("replay: some legs are not in the file and were computed")
	}
	points := legPoints(a, b)
	out := make([]step, len(points))
	for i, p := range points {
		out[i] = step{p, pingInterval}
	}
	return out
}

func readRecording(path string) (*Recording, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxRecording+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxRecording {
		return nil, errors.New("file too large")
	}
	var file recordingFile
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, err
	}
	if file.Version != recordingVersion {
		return nil, fmt.Errorf("version %d is not supported", file.Version)
	}
	r := newRecording()
	for _, t := range file.Trips {
		if len(t.Points) > maxLegPoints {
			return nil, fmt.Errorf("job %d leg %d has too many points", t.Job, t.Leg)
		}
		for _, p := range t.Points {
			if p.Lat < -90 || p.Lat > 90 || p.Lng < -180 || p.Lng > 180 || p.AfterMS < 0 || p.AfterMS > time.Hour.Milliseconds() {
				return nil, fmt.Errorf("job %d leg %d has a point out of range", t.Job, t.Leg)
			}
		}
		r.legs[[2]int{t.Job, t.Leg}] = t.Points
	}
	return r, nil
}

func (s *Sim) openFiles() error {
	if s.cfg.Replay != "" {
		r, err := readRecording(s.cfg.Replay)
		if err != nil {
			return fmt.Errorf("-replay: %w", err)
		}
		s.replay = r
	}
	if s.cfg.Record != "" {
		s.record = newRecording()
	}
	return nil
}

func (s *Sim) saveRecording() error {
	if s.record == nil {
		return nil
	}
	s.record.mu.Lock()
	defer s.record.mu.Unlock()
	file := recordingFile{Version: recordingVersion, Note: "Truck Work simulator trips; made-up demo positions", Seed: s.cfg.Seed}
	for k, points := range s.record.legs {
		file.Trips = append(file.Trips, recordedLeg{Job: k[0], Leg: k[1], Points: points})
	}
	slices.SortFunc(file.Trips, func(a, b recordedLeg) int {
		if a.Job != b.Job {
			return a.Job - b.Job
		}
		return a.Leg - b.Leg
	})
	data, err := json.Marshal(file)
	if err != nil {
		return err
	}
	if err := os.WriteFile(s.cfg.Record, data, 0o644); err != nil {
		return fmt.Errorf("-record: %w", err)
	}
	return nil
}
