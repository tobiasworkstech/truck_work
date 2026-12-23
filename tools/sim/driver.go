package main

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"time"
)

type pendingOffer struct {
	number   int
	n        int
	answerAt time.Time
	decision OfferDecision
}

type driver struct {
	s     *Sim
	me    driverIdentity
	agent string
	api   API
	at    Place
	// offers seen but not yet answered, by job id
	offers  map[string]pendingOffer
	lapsed  map[string]bool // offers left to run out, by job id
	checked map[string]bool // jobs whose pre-trip check is done
}

func (s *Sim) newDriver(me driverIdentity) *driver {
	at := places[0]
	for i, c := range driverCast {
		if c.ID == me.ID {
			at = places[i%len(places)]
		}
	}
	return &driver{s: s, me: me, agent: "driver/" + me.Name, api: API{s.client, me.Token}, at: at, offers: map[string]pendingOffer{},
		lapsed: map[string]bool{}, checked: map[string]bool{}}
}

func (d *driver) run(ctx context.Context) {
	for sleep(ctx, d.s.wall(10*time.Second)) {
		d.poll(ctx)
	}
}

func (d *driver) poll(ctx context.Context) {
	s := d.s
	jobs, err := s.runJobs(ctx, d.api, "")
	if err != nil {
		s.fail(ctx, d.agent, "", err)
		return
	}
	offered := map[string]bool{}
	for _, j := range jobs {
		if j.driver() != d.me.ID { // the server scopes this only when auth is on
			continue
		}
		n, _ := s.haulNumber(j)
		switch j.Status {
		case stAccepted, stEnRoute, stOnSite, stEnRouteDropoff:
			d.work(ctx, j.ID, n)
			return
		case stOffered:
			o, ok := s.radio.read(j.ID)
			if !ok || o.driverID != d.me.ID {
				continue
			}
			offered[j.ID] = true
			if o.lapse {
				d.lapsed[j.ID] = true
				continue
			}
			if p, ok := d.offers[j.ID]; ok && p.number == o.number {
				continue
			}
			dec := s.pol.Driver.Offer(deriveRNG(s.cfg.Seed, "driver", "offer", n, o.number), n, o.number)
			s.rec.Decision(n, "offer %d accept=%t after %s", o.number, dec.Accept, dec.Delay.Round(time.Second))
			d.offers[j.ID] = pendingOffer{number: o.number, n: n, decision: dec, answerAt: time.Now().Add(s.answerAfter(dec.Delay))}
		}
	}
	d.acceptLate(ctx, offered)
	for id, p := range d.offers {
		if !offered[id] {
			delete(d.offers, id) // taken back before we answered
			s.act(d.agent, "offer_lost", id, "answered too slowly or job cancelled")
			continue
		}
		if time.Now().Before(p.answerAt) {
			continue
		}
		delete(d.offers, id)
		if d.answer(ctx, id, p) {
			for _, j := range jobs {
				if j.ID == id {
					n, _ := s.haulNumber(j)
					d.work(ctx, id, n)
				}
			}
			return
		}
	}
}

// acceptLate tries to accept an offer after it ran out, as a driver who looks
// at the phone too late would. The server must refuse.
func (d *driver) acceptLate(ctx context.Context, offered map[string]bool) {
	s := d.s
	for id := range d.lapsed {
		if offered[id] {
			continue
		}
		delete(d.lapsed, id)
		// With auth off the server cannot tell who answers, so the accept
		// would take whatever offer is open now.
		if !s.authOn {
			continue
		}
		status, err := d.api.post(ctx, "dispatch/jobs/"+id+"/accept", "dispatch/jobs/{id}/accept", nil, nil, false,
			http.StatusOK, http.StatusForbidden, http.StatusNotFound, http.StatusConflict)
		if err != nil {
			s.fail(ctx, d.agent, id, err)
			continue
		}
		s.act(d.agent, "late_accept", id, "answered "+strconv.Itoa(status))
		if status != http.StatusOK {
			continue
		}
		for _, h := range s.rec.Hauls() {
			if h.JobID == id {
				s.rec.Update(h.N, func(h *Haul) { h.LateAccepted = true })
			}
		}
	}
}

// answer reports whether the job is now this driver's.
func (d *driver) answer(ctx context.Context, jobID string, p pendingOffer) bool {
	s := d.s
	verb, body := "reject", any(map[string]string{"reason": p.decision.Reason, "note": p.decision.Note})
	if p.decision.Accept {
		verb, body = "accept", nil
	}
	var job Job
	// 403 and 409: the dispatcher moved on before the answer arrived.
	status, err := d.api.post(ctx, "dispatch/jobs/"+jobID+"/"+verb, "dispatch/jobs/{id}/"+verb, body, &job, false,
		http.StatusOK, http.StatusForbidden, http.StatusNotFound, http.StatusConflict)
	if err != nil {
		s.fail(ctx, d.agent, jobID, err)
		return false // if it was applied, the next poll shows it
	}
	if status != http.StatusOK {
		s.act(d.agent, "too_late", jobID, verb+" refused")
		return false
	}
	s.act(d.agent, verb, jobID, "")
	if !p.decision.Accept {
		s.rec.Update(p.n, func(h *Haul) { h.Rejections = append(h.Rejections, p.decision.Reason) })
		s.rec.Did("offer_rejected_reason")
	}
	return p.decision.Accept
}

// work takes an accepted job to the end. It is driven by the job's status, so
// a lost answer, a cancellation or a reassignment is picked up on the next look.
func (d *driver) work(ctx context.Context, jobID string, n int) {
	s := d.s
	trip := s.pol.Driver.Trip(deriveRNG(s.cfg.Seed, "driver", "trip", n), n)
	s.rec.Decision(n, "trip loss_leg=%d from=%d pings=%d double_ticket=%t double_job=%t",
		trip.LossLeg, trip.LossFrom, trip.LossPings, trip.DoubleTapTicket, trip.DoubleTapJob)
	s.rec.Decision(n, "trip incident=%q photo=%t message=%t expense=%d unsafe=%t break=%s",
		trip.Incident, trip.IncidentPhoto, trip.Message, trip.Expense.Cents, trip.Unsafe, trip.Break.Round(time.Second))
	s.rec.Update(n, func(h *Haul) { h.Accepted = true })

	for ctx.Err() == nil {
		job, err := d.api.Job(ctx, jobID)
		if err != nil {
			if hasStatus(err, http.StatusNotFound) {
				s.act(d.agent, "stand_down", jobID, "job taken away")
				return
			}
			s.fail(ctx, d.agent, jobID, err)
			if !sleep(ctx, s.wall(30*time.Second)) {
				return
			}
			continue
		}
		if job.driver() != d.me.ID {
			return
		}
		pickup := Place{Lat: job.PickupLat, Lng: job.PickupLng}
		dropoff := Place{Lat: job.DropoffLat, Lng: job.DropoffLng}
		switch job.Status {
		case stAccepted:
			if !d.checked[jobID] {
				d.checked[jobID] = true
				d.inspect(ctx, "pre", n, trip.Unsafe)
				d.claim(ctx, jobID, n, trip.Expense)
				if trip.Message {
					d.message(ctx, jobID, n)
				}
			}
			d.setStatus(ctx, jobID, stEnRoute)
		case stEnRoute:
			if trip.Incident != "" {
				d.report(ctx, jobID, n, trip)
			}
			if d.drive(ctx, jobID, n, 1, pickup, trip) {
				d.setStatus(ctx, jobID, stOnSite)
			}
		case stOnSite:
			if t, ok := d.ticket(ctx, jobID); ok {
				d.photo(ctx, t, n, 1, "pickup_photo")
				d.note(ctx, t, trip.Note)
			}
			d.readMessages(ctx, job)
			// Loading takes a while; the waiting time is charged for.
			if !sleep(ctx, s.wall(90*time.Second)) {
				return
			}
			d.setStatus(ctx, jobID, stEnRouteDropoff)
		case stEnRouteDropoff:
			if !d.drive(ctx, jobID, n, 2, dropoff, trip) {
				continue
			}
			if t, ok := d.ticket(ctx, jobID); ok {
				d.photo(ctx, t, n, 2, "dropoff_photo")
				d.closeTicket(ctx, t.ID, jobID, n, trip)
			}
			if trip.PostTrip {
				d.inspect(ctx, "post", n, false)
			}
			if d.setStatus(ctx, jobID, stCompleted) {
				if trip.DoubleTapJob {
					d.doubleTapJob(ctx, jobID)
				}
				if trip.Break > 0 {
					d.rest(ctx, trip.Break)
				}
				return
			}
		default:
			if job.Status == stCancelled {
				s.act(d.agent, "stand_down", jobID, "job cancelled")
			}
			return
		}
		if !sleep(ctx, s.wall(10*time.Second)) {
			return
		}
	}
}

// inspect checks the driver's truck. An unsafe truck is left alone until staff
// have returned it to service.
func (d *driver) inspect(ctx context.Context, kind string, n int, unsafe bool) {
	s := d.s
	var mine struct {
		Trucks []Truck `json:"trucks"`
	}
	if err := d.api.get(ctx, "trucks/trucks/mine?driver_id="+d.me.ID, "trucks/trucks/mine", &mine); err != nil {
		s.fail(ctx, d.agent, "", err)
		return
	}
	truckID := s.trucks[d.me.ID]
	if !slices.ContainsFunc(mine.Trucks, func(t Truck) bool { return t.ID == truckID }) {
		s.log(d.agent, "no_truck", truckID, "my truck is not on my list")
		return
	}
	items := []map[string]any{{"code": "lights", "ok": true}, {"code": "tires", "ok": true}, {"code": "brakes", "ok": !unsafe}}
	if unsafe {
		items[2]["note"] = "pedal goes to the floor"
	}
	var out Inspection
	if _, err := d.api.c.Do(ctx, Request{
		Token: d.api.token, Method: http.MethodPost, Path: "trucks/trucks/" + truckID + "/inspections",
		Route: "POST trucks/trucks/{id}/inspections", Out: &out, Key: s.uid("inspect", truckID, n, kind), Idempotent: true,
		Body: map[string]any{"kind": kind, "items": items, "unsafe": unsafe},
	}); err != nil {
		s.fail(ctx, d.agent, truckID, err)
		return
	}
	s.rec.Run(func(rr *RunRecord) {
		rr.Inspections[truckID] = addOnce(rr.Inspections[truckID], out.ID)
		rr.Unsafe[truckID] = rr.Unsafe[truckID] || unsafe
	})
	s.act(d.agent, "inspect_"+kind, truckID, "")
	s.rec.Did("inspection")
	if !unsafe {
		return
	}
	s.rec.Did("unsafe_truck")
	s.radio.raise("down " + truckID)
	for range 100 {
		if !sleep(ctx, s.wall(20*time.Second)) || !s.radio.raised("down "+truckID) {
			return
		}
	}
}

// claim submits an expense with its receipt.
func (d *driver) claim(ctx context.Context, jobID string, n int, p ExpensePlan) {
	s := d.s
	if p.Cents == 0 {
		return
	}
	var receipt []byte
	if p.Receipt {
		var err error
		if receipt, err = photoJPEG(n * 7); err != nil {
			s.fail(ctx, d.agent, jobID, err)
			return
		}
	}
	key := s.uid("expense", jobID, d.me.ID)
	sends := 1
	if p.Repeat {
		sends = 2
	}
	for range sends {
		var e Expense
		status, err := d.api.postForm(ctx, "payouts/expenses", "payouts/expenses", key, map[string]string{
			"driver_id": d.me.ID, "job_id": jobID, "kind": p.Kind, "amount_cents": strconv.FormatInt(p.Cents, 10), "note": "paid at the pump",
		}, "receipt", receipt, &e, http.StatusOK, http.StatusCreated, http.StatusNotFound)
		if err != nil {
			s.fail(ctx, d.agent, jobID, err)
			return
		}
		if status == http.StatusNotFound {
			// payout-svc has not heard of the job yet, or it is no longer ours.
			if !sleep(ctx, s.wall(30*time.Second)) {
				return
			}
			continue
		}
		s.rec.Update(n, func(h *Haul) { h.Claimed = addOnce(h.Claimed, e.ID) })
		s.act(d.agent, "expense", jobID, money(float64(p.Cents)/100)+" "+p.Kind)
	}
}

// report tells dispatch about a problem. The key makes a repeat harmless.
func (d *driver) report(ctx context.Context, jobID string, n int, trip Trip) {
	s := d.s
	var photo []byte
	if trip.IncidentPhoto {
		var err error
		if photo, err = photoJPEG(n * 11); err != nil {
			s.fail(ctx, d.agent, jobID, err)
			return
		}
	}
	var i Incident
	status, err := d.api.postForm(ctx, "dispatch/jobs/"+jobID+"/incidents", "dispatch/jobs/{id}/incidents",
		s.uid("incident", jobID, d.me.ID), map[string]string{"kind": trip.Incident, "note": "slow going"}, "photo", photo, &i,
		http.StatusOK, http.StatusCreated, http.StatusNotFound)
	if err != nil {
		s.fail(ctx, d.agent, jobID, err)
		return
	}
	if status == http.StatusNotFound {
		return
	}
	s.rec.Update(n, func(h *Haul) { h.Incidents = addOnce(h.Incidents, i.ID) })
	if status == http.StatusCreated {
		s.act(d.agent, "incident", jobID, trip.Incident)
		s.rec.Did("incident")
	}
}

func (d *driver) message(ctx context.Context, jobID string, n int) {
	s := d.s
	var m Message
	status, err := d.api.c.Do(ctx, Request{
		Token: d.api.token, Method: http.MethodPost, Path: "dispatch/jobs/" + jobID + "/messages",
		Route: "POST dispatch/jobs/{id}/messages", Body: map[string]string{"text": "starting out now"}, Out: &m,
		Key: s.uid("message", jobID, d.me.ID), Idempotent: true,
		Expect: []int{http.StatusOK, http.StatusCreated, http.StatusNotFound},
	})
	if err != nil {
		s.fail(ctx, d.agent, jobID, err)
		return
	}
	if status != http.StatusNotFound {
		s.rec.Update(n, func(h *Haul) { h.Messages = addOnce(h.Messages, m.ID) })
		s.act(d.agent, "message", jobID, "")
		s.rec.Did("message_driver")
	}
}

func (d *driver) readMessages(ctx context.Context, job Job) {
	if job.UnreadMessages == nil || *job.UnreadMessages == 0 {
		return
	}
	s := d.s
	msgs, err := d.api.Messages(ctx, job.ID)
	if err == nil {
		_, err = d.api.post(ctx, "dispatch/jobs/"+job.ID+"/messages/read", "dispatch/jobs/{id}/messages/read", nil, nil, true)
	}
	if err != nil {
		s.fail(ctx, d.agent, job.ID, err)
		return
	}
	s.act(d.agent, "read_messages", job.ID, strconv.Itoa(len(msgs)))
}

// rest is a break off duty. The server is asked afterwards what it believes.
func (d *driver) rest(ctx context.Context, length time.Duration) {
	s := d.s
	duty := func(ctx context.Context, on bool) bool {
		var me Person
		err := d.api.put(ctx, "dispatch/drivers/me/duty", "dispatch/drivers/me/duty",
			map[string]any{"on_duty": on, "driver_id": d.me.ID}, nil)
		if err == nil {
			err = d.api.get(ctx, "dispatch/drivers/me?driver_id="+d.me.ID, "dispatch/drivers/me", &me)
		}
		if err != nil || me.OnDuty == nil || *me.OnDuty != on {
			s.log(d.agent, "error", d.me.ID, fmt.Sprintf("duty is not %t: %v", on, err))
			return false
		}
		return true
	}
	if duty(ctx, false) {
		s.act(d.agent, "off_duty", "", "break")
		s.rec.Did("duty_off")
		sleep(ctx, s.wall(length))
	}
	// Back even when the run is ending.
	if duty(context.WithoutCancel(ctx), true) {
		s.act(d.agent, "on_duty", "", "")
		s.rec.Did("duty_on")
	}
}

func (d *driver) setStatus(ctx context.Context, jobID, status string) bool {
	s := d.s
	code, err := d.api.post(ctx, "dispatch/jobs/"+jobID+"/status", "dispatch/jobs/{id}/status",
		map[string]string{"status": status}, nil, true,
		http.StatusOK, http.StatusForbidden, http.StatusNotFound, http.StatusConflict)
	if err != nil {
		s.fail(ctx, d.agent, jobID, err)
		return false
	}
	if code != http.StatusOK {
		return false
	}
	s.act(d.agent, status, jobID, "")
	return true
}

// drive reports positions along the way. It returns false when the job was
// cancelled or the run ended.
func (d *driver) drive(ctx context.Context, jobID string, n, leg int, to Place, trip Trip) bool {
	s := d.s
	var buf PingBuffer
	for i, step := range s.leg(n, leg, d.at, to) {
		if !sleep(ctx, s.wall(step.after)) {
			return false
		}
		p := step.at
		job, err := d.api.Job(ctx, jobID)
		if hasStatus(err, http.StatusNotFound) || (err == nil && (terminal(job.Status) || job.driver() != d.me.ID)) {
			return false
		}
		d.at = p
		lost := trip.Lost(leg, i)
		if lost && !trip.Lost(leg, i-1) {
			s.act(d.agent, "signal_lost", jobID, "buffering positions")
		}
		s.record.add(n, leg, step)
		out := buf.Add(Ping{
			JobID: jobID, DriverID: d.me.ID, Latitude: p.Lat, Longitude: p.Lng,
			Accuracy: 8, Speed: truckKmh / 3.6, PingedAt: time.Now().UTC().Truncate(time.Microsecond),
		}, lost)
		if len(out) > 1 {
			s.act(d.agent, "signal_back", jobID, "sending "+strconv.Itoa(len(out))+" positions")
		}
		d.send(ctx, n, out)
	}
	d.send(ctx, n, buf.Flush())
	return ctx.Err() == nil
}

func (d *driver) send(ctx context.Context, n int, pings []Ping) {
	s := d.s
	for _, p := range pings {
		// 404 means tracking-svc has not yet consumed the assignment; the
		// ping was not stored, so sending it again is safe.
		for try := 0; ; try++ {
			status, err := d.api.post(ctx, "tracking/tracking/ping", "tracking/tracking/ping", p, nil, false,
				http.StatusCreated, http.StatusNotFound)
			if err != nil {
				s.fail(ctx, d.agent, p.JobID, err)
				break
			}
			if status == http.StatusCreated {
				s.rec.Update(n, func(h *Haul) { h.Pings = append(h.Pings, p.PingedAt) })
				s.rec.Action(d.agent, "ping")
				s.debug(d.agent, "ping", p.JobID, "")
				break
			}
			// Or it never will: the job went to another driver.
			if job, err := d.api.Job(ctx, p.JobID); hasStatus(err, http.StatusNotFound) || (err == nil && job.driver() != d.me.ID) {
				break
			}
			if try >= 100 || !sleep(ctx, s.cfg.MinTick) {
				s.log(d.agent, "ping_dropped", p.JobID, "tracking-svc does not know the assignment")
				break
			}
		}
	}
}

// ticket waits for ticket-svc to have created the job's ticket.
func (d *driver) ticket(ctx context.Context, jobID string) (Ticket, bool) {
	s := d.s
	deadline := time.Now().Add(30 * time.Second)
	for {
		tickets, err := d.api.JobTickets(ctx, jobID)
		if err != nil {
			s.fail(ctx, d.agent, jobID, err)
		}
		for _, t := range tickets {
			if t.JobID == jobID {
				return t, true
			}
		}
		if time.Now().After(deadline) || !sleep(ctx, 3*s.cfg.MinTick) {
			s.log(d.agent, "no_ticket", jobID, "giving up waiting for the ticket")
			return Ticket{}, false
		}
	}
}

// photo uploads unless the ticket already has that many.
func (d *driver) photo(ctx context.Context, t Ticket, n, want int, action string) {
	s := d.s
	img, err := photoJPEG(n*2 + want)
	if err != nil {
		s.fail(ctx, d.agent, t.JobID, err)
		return
	}
	for len(t.PhotoKeys) < want {
		if err := d.api.UploadPhoto(ctx, t.ID, s.uid("photo", t.ID, len(t.PhotoKeys)), img); err != nil {
			s.fail(ctx, d.agent, t.JobID, err)
			return
		}
		s.act(d.agent, action, t.JobID, "")
		t.PhotoKeys = append(t.PhotoKeys, "")
	}
}

func (d *driver) note(ctx context.Context, t Ticket, note string) {
	_, err := d.s.client.Do(ctx, Request{
		Token: d.api.token, Method: http.MethodPatch, Path: "tickets/tickets/" + t.ID,
		Route: "PATCH tickets/tickets/{id}", Body: map[string]string{"notes": note}, Idempotent: true,
	})
	if err != nil {
		d.s.fail(ctx, d.agent, t.JobID, err)
		return
	}
	d.s.act(d.agent, "note", t.JobID, note)
}

func (d *driver) closeTicket(ctx context.Context, ticketID, jobID string, n int, trip Trip) {
	s := d.s
	// 409: the ticket is already closed.
	complete := func() (int, error) {
		// A repeat answers 409, so it is safe to send again.
		return d.api.post(ctx, "tickets/tickets/"+ticketID+"/complete", "tickets/tickets/{id}/complete",
			map[string]string{}, nil, true, http.StatusOK, http.StatusConflict)
	}
	if _, err := complete(); err != nil {
		s.fail(ctx, d.agent, jobID, err)
		return
	}
	s.act(d.agent, "close_ticket", jobID, "")
	if !trip.DoubleTapTicket {
		return
	}
	status, err := complete()
	if err != nil {
		s.fail(ctx, d.agent, jobID, err)
		return
	}
	s.act(d.agent, "double_tap", jobID, "close ticket again: "+strconv.Itoa(status))
	s.rec.Update(n, func(h *Haul) {
		h.TicketRetaps++
		h.TicketRetapAccepted = h.TicketRetapAccepted || status != http.StatusConflict
	})
}

// doubleTapJob repeats the completion. The answer is 200; the auditor checks
// on the timeline that it completed the job only once.
func (d *driver) doubleTapJob(ctx context.Context, jobID string) {
	s := d.s
	status, err := d.api.post(ctx, "dispatch/jobs/"+jobID+"/status", "dispatch/jobs/{id}/status",
		map[string]string{"status": stCompleted}, nil, true)
	if err != nil {
		s.fail(ctx, d.agent, jobID, err)
		return
	}
	s.act(d.agent, "double_tap", jobID, "complete job again: "+strconv.Itoa(status))
}

// statementRange is the run, with a day to spare for time zones.
func (s *Sim) statementRange() string {
	return "from=" + s.start.AddDate(0, 0, -1).Format(time.DateOnly) + "&to=" + time.Now().UTC().AddDate(0, 0, 1).Format(time.DateOnly)
}

// readSettlements is each driver reading their statement at the end of the day.
func (s *Sim) readSettlements(ctx context.Context) {
	for _, me := range driverCast {
		api := API{s.client, me.Token}
		query := "?driver_id=" + me.ID + "&" + s.statementRange()
		var st Settlement
		err := api.get(ctx, "payouts/settlements"+query, "payouts/settlements", &st)
		if err == nil {
			_, err = api.status(ctx, http.MethodGet, "payouts/settlements/pdf"+query, "payouts/settlements/pdf", nil)
		}
		if err != nil {
			s.fail(ctx, "driver/"+me.Name, "", err)
			continue
		}
		s.act("driver/"+me.Name, "settlement", "", money(float64(st.Totals.TotalCents)/100))
		s.rec.Did("settlement_read")
	}
}
