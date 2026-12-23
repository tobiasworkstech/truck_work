package main

import (
	"context"
	"math/rand/v2"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

type booking struct {
	n      int
	id     string
	cancel CancelStage

	offers    int
	driver    string // the driver last offered the job
	offeredAt time.Time
	status    string
	giveUp    bool

	why        string // cancel reason code
	reassign   bool
	lapse      bool // leave the first offer to run out
	lapsing    bool // and doing so now
	replied    bool
	reassigned bool
}

// orderRun is an order of this run.
type orderRun struct {
	id        string
	first     int
	cancel    bool
	cancelled bool
}

type dispatcher struct {
	s      *Sim
	api    API
	open   []*booking
	offers map[string]int // per driver
	failed map[int]int    // failed bookings per request
	closed map[int]bool   // jobs booked, or given up on by the caller
	orders []*orderRun
}

// maxCalls is how often the customer rings for one haul.
const maxCalls = 3

const agentDispatcher = "dispatcher"

// maxLapse is the longest offer lifetime (OFFER_TTL) the dispatcher waits out.
const maxLapse = 2 * time.Minute

// runDispatcher returns when every expected job was booked and each one is
// completed or cancelled.
func (s *Sim) runDispatcher(ctx context.Context) *dispatcher {
	d := &dispatcher{s: s, api: API{s.client, tokenAdmin}, offers: map[string]int{}, failed: map[int]int{}, closed: map[int]bool{}}
	tick := time.NewTicker(s.wall(20 * time.Second))
	defer tick.Stop()
	d.schedule(ctx)
	for ticks := 1; ; ticks++ {
		select {
		case <-ctx.Done():
			return d
		case c := <-s.phone:
			c.reply <- d.book(ctx, c.req, c.customer)
		case <-tick.C:
			d.answerRequests(ctx)
			for _, n := range s.radio.gaveUp() {
				d.closed[n] = true
			}
			for _, b := range d.open {
				d.manage(ctx, b)
			}
			d.cancelOrders(ctx)
			d.returnTrucks(ctx)
			d.prune()
			if ticks%10 == 0 && len(d.open) > 0 {
				d.watchMap(ctx)
			}
		}
		if len(d.closed) == s.cfg.Jobs && len(d.open) == 0 {
			return d
		}
	}
}

func (d *dispatcher) prune() {
	kept := d.open[:0]
	for _, b := range d.open {
		if !terminal(b.status) {
			kept = append(kept, b)
		}
	}
	d.open = kept
}

// book creates the job, or the order. A POST that may or may not have been
// applied is looked up by its label before anyone tries again.
func (d *dispatcher) book(ctx context.Context, req HaulRequest, customer string) string {
	s := d.s
	label := s.label(req.N, req.Pickup.Name)
	body := map[string]any{
		"customer_id": customer,
		"pickup":      label, "pickup_lat": req.Pickup.Lat, "pickup_lng": req.Pickup.Lng,
		"dropoff": req.Dropoff.Name, "dropoff_lat": req.Dropoff.Lat, "dropoff_lng": req.Dropoff.Lng,
		"scheduled_at": time.Now().UTC(),
	}
	if req.Loads > 1 {
		return d.bookOrder(ctx, req, customer, body)
	}
	var job Job
	_, err := d.api.post(ctx, "dispatch/jobs", "dispatch/jobs", body, &job, false)
	if err != nil {
		s.fail(ctx, agentDispatcher, "", err)
		jobs, listErr := s.runJobs(ctx, d.api, "")
		if listErr != nil {
			s.fail(ctx, agentDispatcher, "", listErr)
		}
		job = Job{}
		for _, j := range jobs {
			if j.Pickup == label {
				job = j
			}
		}
		if job.ID == "" {
			d.bookingFailed(req)
			return ""
		}
	}
	d.track(req.N, job)
	s.act(agentDispatcher, "create_job", job.ID, "request "+strconv.Itoa(req.N))
	return job.ID
}

func (d *dispatcher) bookingFailed(req HaulRequest) {
	d.s.rec.Action(agentDispatcher, "booking_failed")
	if d.failed[req.N]++; d.failed[req.N] >= maxCalls {
		d.s.radio.abandon(req.N, req.Loads) // the customer will not ring again
	}
}

func (d *dispatcher) bookOrder(ctx context.Context, req HaulRequest, customer string, body map[string]any) string {
	s := d.s
	body["loads_ordered"], body["material"], body["notes"] = req.Loads, "gravel", "gate 2"
	var order Order
	if _, err := d.api.post(ctx, "dispatch/orders", "dispatch/orders", body, &order, false); err != nil {
		s.fail(ctx, agentDispatcher, "", err)
		d.bookingFailed(req)
		return ""
	}
	if err := d.api.get(ctx, "dispatch/orders/"+order.ID, "dispatch/orders/{id}", &order); err != nil {
		s.fail(ctx, agentDispatcher, "", err)
		return ""
	}
	for _, load := range order.Jobs {
		n := req.N + load.LoadNumber - 1
		job, err := d.api.Job(ctx, load.ID)
		if err != nil {
			s.fail(ctx, agentDispatcher, load.ID, err)
			job = Job{ID: load.ID, Status: load.Status}
		}
		s.rec.Update(n, func(h *Haul) { h.OrderID = order.ID })
		d.track(n, job)
	}
	cancel := s.pol.Dispatcher.CancelOrder(deriveRNG(s.cfg.Seed, "dispatcher", "cancelorder", req.N), req.N)
	s.rec.Decision(req.N, "order cancel=%t", cancel)
	d.orders = append(d.orders, &orderRun{id: order.ID, first: req.N, cancel: cancel})
	s.rec.Run(func(rr *RunRecord) { rr.Orders[order.ID] = OrderRecord{CustomerID: customer} })
	s.act(agentDispatcher, "create_order", order.ID, strconv.Itoa(req.Loads)+" loads")
	s.rec.Did("order_loads")
	return order.ID
}

// track takes a new job into the dispatcher's book, with what is planned for it.
func (d *dispatcher) track(n int, job Job) {
	s := d.s
	d.closed[n] = true
	rng := func(what string) *rand.Rand { return deriveRNG(s.cfg.Seed, "dispatcher", what, n) }
	cancel, why := s.pol.Dispatcher.Cancel(rng("cancel"), n)
	if cancel != CancelNever {
		s.rec.Decision(n, "cancel at %s for %s", cancel, why)
	}
	b := &booking{n: n, id: job.ID, cancel: cancel, why: why, status: job.Status,
		reassign: s.pol.Dispatcher.Reassign(rng("reassign"), n), lapse: s.pol.Dispatcher.LetExpire(rng("expire"), n)}
	s.rec.Decision(n, "reassign=%t expire=%t", b.reassign, b.lapse)
	s.rec.Update(n, func(h *Haul) { h.JobID = job.ID })
	d.open = append(d.open, b)
}

// answerRequests approves the booking requests of this run that wait, and
// declines the ones meant to be declined.
func (d *dispatcher) answerRequests(ctx context.Context) {
	s := d.s
	pending, err := listAll[Booking](ctx, d.api, "dispatch/booking-requests?status=pending", "dispatch/booking-requests", "booking_requests", nil)
	if err != nil {
		s.fail(ctx, agentDispatcher, "", err)
		return
	}
	for _, br := range pending {
		n, ours := s.haulNumber(Job{Pickup: br.Pickup})
		switch {
		case strings.HasPrefix(br.Pickup, "sim-"+s.runID+" "+extraDeclined+" "), ours && d.closed[n]:
			// The second is a request sent twice after a lost answer.
			if d.decline(ctx, br.ID) && !ours {
				s.rec.Did("booking_declined")
			}
		case ours:
			var out struct {
				Job Job `json:"job"`
			}
			status, err := d.api.post(ctx, "dispatch/booking-requests/"+br.ID+"/approve", "dispatch/booking-requests/{id}/approve",
				map[string]any{}, &out, false, http.StatusOK, http.StatusConflict)
			if err != nil {
				s.fail(ctx, agentDispatcher, "", err)
				continue
			}
			if status != http.StatusOK {
				continue
			}
			s.rec.Update(n, func(h *Haul) { h.BookingID = br.ID })
			d.track(n, out.Job)
			s.act(agentDispatcher, "approve_request", out.Job.ID, "request "+strconv.Itoa(n))
			s.rec.Did("booking_approved")
		}
	}
}

func (d *dispatcher) decline(ctx context.Context, id string) bool {
	status, err := d.api.post(ctx, "dispatch/booking-requests/"+id+"/decline", "dispatch/booking-requests/{id}/decline",
		map[string]string{"reason": "no truck for that"}, nil, false, http.StatusOK, http.StatusConflict)
	if err != nil {
		d.s.fail(ctx, agentDispatcher, "", err)
		return false
	}
	if status != http.StatusOK {
		return false
	}
	d.s.act(agentDispatcher, "decline_request", "", "")
	return true
}

// schedule sets up a repeating order far in the future and pauses it, so it
// creates nothing.
func (d *dispatcher) schedule(ctx context.Context) {
	s := d.s
	if !s.pol.Dispatcher.Schedule(deriveRNG(s.cfg.Seed, "dispatcher", "schedule")) {
		return
	}
	var sc Schedule
	_, err := d.api.post(ctx, "dispatch/order-schedules", "dispatch/order-schedules", map[string]any{
		"template": map[string]any{
			"customer_id": customerID, "pickup": s.extraLabel("schedule", 0), "dropoff": places[1].Name, "loads_ordered": 2,
		},
		"weekdays": []int{1}, "local_time": "06:00", "timezone": "UTC", "start_date": "2099-01-05",
	}, &sc, false)
	if err == nil {
		s.rec.Run(func(rr *RunRecord) { rr.Schedules = append(rr.Schedules, sc.ID) })
		_, err = d.api.post(ctx, "dispatch/order-schedules/"+sc.ID+"/pause", "dispatch/order-schedules/{id}/pause", nil, nil, true)
	}
	if err != nil {
		s.fail(ctx, agentDispatcher, "", err)
		return
	}
	s.act(agentDispatcher, "schedule", sc.ID, "weekly, paused")
	s.rec.Did("order_schedule")
}

// cancelOrders calls off an order once one of its loads is on the road.
func (d *dispatcher) cancelOrders(ctx context.Context) {
	s := d.s
	for _, o := range d.orders {
		if !o.cancel || o.cancelled {
			continue
		}
		loads := map[string]bool{}
		for _, h := range s.rec.Hauls() {
			if h.OrderID == o.id {
				loads[h.JobID] = true
			}
		}
		if !slices.ContainsFunc(d.open, func(b *booking) bool { return loads[b.id] && reached(b.status, CancelEnRoute) }) {
			continue
		}
		var order Order
		status, err := d.api.post(ctx, "dispatch/orders/"+o.id+"/cancel", "dispatch/orders/{id}/cancel",
			map[string]string{"reason": "customer_request"}, &order, true, http.StatusOK, http.StatusConflict)
		if err == nil {
			o.cancelled = true
			if status != http.StatusOK {
				continue
			}
			err = d.api.get(ctx, "dispatch/orders/"+o.id, "dispatch/orders/{id}", &order)
		}
		if err != nil {
			s.fail(ctx, agentDispatcher, o.id, err)
			continue
		}
		for _, load := range order.Jobs {
			if load.Status == stCancelled {
				s.rec.Update(o.first+load.LoadNumber-1, func(h *Haul) {
					if h.CancelReason == "" {
						h.CancelReason = "customer_request"
					}
				})
			}
		}
		s.rec.Run(func(rr *RunRecord) {
			r := rr.Orders[o.id]
			r.Cancelled = true
			rr.Orders[o.id] = r
		})
		s.act(agentDispatcher, "cancel_order", o.id, "")
		s.rec.Did("order_cancelled")
	}
}

// returnTrucks puts a truck a driver reported unsafe back into service, once
// the driver has seen it taken out.
func (d *dispatcher) returnTrucks(ctx context.Context) {
	s := d.s
	for _, me := range driverCast {
		id := s.trucks[me.ID]
		if !s.radio.take("down " + id) {
			continue
		}
		var t Truck
		err := d.api.get(ctx, "trucks/trucks/"+id, "trucks/trucks/{id}", &t)
		if err == nil && t.Status == "maintenance" {
			s.rec.Run(func(rr *RunRecord) { rr.SeenDown[id] = true })
		}
		if err == nil {
			_, err = d.api.post(ctx, "trucks/trucks/"+id+"/status", "trucks/trucks/{id}/status",
				map[string]string{"status": "available"}, nil, true, http.StatusOK)
		}
		if err != nil {
			s.fail(ctx, agentDispatcher, id, err)
			s.radio.raise("down " + id)
			continue
		}
		s.act(agentDispatcher, "return_truck", id, "repaired")
		s.rec.Did("truck_returned")
	}
}

// sweep reads what arrived after a job had left the dispatcher's book.
func (d *dispatcher) sweep(ctx context.Context) {
	jobs, err := d.s.runJobs(ctx, d.api, "")
	if err != nil {
		d.s.fail(ctx, agentDispatcher, "", err)
		return
	}
	for _, j := range jobs {
		n, _ := d.s.haulNumber(j)
		d.desk(ctx, &booking{n: n, id: j.ID, replied: true}, j)
	}
}

// desk handles what drivers sent about a job: messages and problems.
func (d *dispatcher) desk(ctx context.Context, b *booking, job Job) {
	s := d.s
	if job.UnreadMessages != nil && *job.UnreadMessages > 0 {
		_, err := d.api.Messages(ctx, job.ID)
		if err == nil {
			_, err = d.api.post(ctx, "dispatch/jobs/"+job.ID+"/messages/read", "dispatch/jobs/{id}/messages/read", nil, nil, true)
		}
		if err == nil && !b.replied && d.send(ctx, b, "noted, carry on") {
			b.replied = true
		}
		if err != nil {
			s.fail(ctx, agentDispatcher, job.ID, err)
		}
	}
	if job.OpenIncidents == nil || *job.OpenIncidents == 0 {
		return
	}
	incidents, err := d.api.Incidents(ctx, job.ID)
	if err != nil {
		s.fail(ctx, agentDispatcher, job.ID, err)
		return
	}
	for _, i := range incidents {
		if i.Status != "open" {
			continue
		}
		if _, err := d.api.post(ctx, "dispatch/incidents/"+i.ID+"/resolve", "dispatch/incidents/{id}/resolve",
			map[string]string{"note": "handled by phone"}, nil, true); err != nil {
			s.fail(ctx, agentDispatcher, job.ID, err)
			continue
		}
		s.act(agentDispatcher, "resolve_incident", job.ID, i.Kind)
		s.rec.Did("incident_resolved")
	}
}

// send writes to the job's driver.
func (d *dispatcher) send(ctx context.Context, b *booking, text string) bool {
	s := d.s
	var m Message
	if _, err := d.api.post(ctx, "dispatch/jobs/"+b.id+"/messages", "dispatch/jobs/{id}/messages",
		map[string]string{"text": text}, &m, false); err != nil {
		s.fail(ctx, agentDispatcher, b.id, err)
		return false
	}
	s.rec.Update(b.n, func(h *Haul) { h.Messages = addOnce(h.Messages, m.ID) })
	s.act(agentDispatcher, "message", b.id, "")
	s.rec.Did("message_staff")
	return true
}

// expired looks on the timeline for an offer the server took back.
func (d *dispatcher) expired(ctx context.Context, b *booking) {
	s := d.s
	events, err := d.api.Timeline(ctx, b.id)
	if err != nil {
		s.fail(ctx, agentDispatcher, b.id, err)
		return
	}
	if slices.ContainsFunc(events, func(e TimelineEvent) bool { return e.Reason == "offer_expired" && e.To == stPending }) {
		s.rec.Update(b.n, func(h *Haul) { h.Expired = true })
		s.act(agentDispatcher, "offer_expired", b.id, "")
		s.rec.Did("offer_expired")
	}
	b.lapsing = false
}

// reassign takes a job on the road from its driver and offers it to another.
func (d *dispatcher) reassign(ctx context.Context, b *booking, job Job) {
	s := d.s
	var next *DriverLoad
	for _, l := range d.loads(ctx, b) {
		if l.Driver.ID != job.driver() && !l.OffDuty && (next == nil || l.Open < next.Open) {
			next = &l
		}
	}
	if next == nil {
		return // nobody to give it to; try again next round
	}
	// What has been said so far is not for the next driver.
	if !d.send(ctx, b, "another job needs you") {
		return
	}
	before, err := d.api.Messages(ctx, b.id)
	if err != nil {
		s.fail(ctx, agentDispatcher, b.id, err)
		return
	}
	number := b.offers + 1
	s.radio.announce(b.id, offer{driverID: next.Driver.ID, number: number})
	var out Job
	status, err := d.api.post(ctx, "dispatch/jobs/"+b.id+"/reassign", "dispatch/jobs/{id}/reassign",
		map[string]string{"driver_id": next.Driver.ID, "reason": "truck needed elsewhere"}, &out, false,
		http.StatusOK, http.StatusConflict)
	if err != nil {
		s.fail(ctx, agentDispatcher, b.id, err)
		return
	}
	if status != http.StatusOK {
		return
	}
	old := job.driver()
	s.rec.Update(b.n, func(h *Haul) {
		h.OldDrivers = addOnce(h.OldDrivers, old)
		for _, m := range before {
			h.OldMessages = addOnce(h.OldMessages, m.ID)
		}
	})
	b.reassigned, b.replied = true, false
	b.offers, b.driver, b.offeredAt, b.status = number, next.Driver.ID, time.Now(), out.Status
	d.offers[next.Driver.ID]++
	s.act(agentDispatcher, "reassign", b.id, "to "+next.Driver.Name)
	s.rec.Did("reassigned")
}

// reached says whether the job has got to, or past, the cancel stage.
func reached(status string, stage CancelStage) bool {
	rank := map[string]int{stPending: 0, stOffered: 1, stRejected: 1, stAccepted: 2, stEnRoute: 3, stOnSite: 4, stEnRouteDropoff: 5}
	return stage != CancelNever && rank[status] >= rank[string(stage)]
}

func (d *dispatcher) manage(ctx context.Context, b *booking) {
	s := d.s
	job, err := d.api.Job(ctx, b.id)
	if err != nil {
		s.fail(ctx, agentDispatcher, b.id, err)
		return
	}
	newlyRejected := job.Status == stRejected && b.status != stRejected
	if newlyRejected {
		s.act(agentDispatcher, "sees_rejection", b.id, "")
	}
	b.status = job.Status
	d.desk(ctx, b, job)
	if b.lapsing {
		switch {
		case job.Status == stOffered && time.Since(b.offeredAt) <= maxLapse:
			return
		case job.Status == stPending:
			d.expired(ctx, b)
		default:
			b.lapsing = false
		}
	}
	switch {
	case terminal(job.Status):
		return
	case job.Status != stRejected && (b.giveUp || reached(job.Status, b.cancel)):
		d.cancel(ctx, b)
	case b.reassign && !b.reassigned && reached(job.Status, CancelEnRoute):
		d.reassign(ctx, b, job)
	case job.Status == stPending:
		d.offer(ctx, b)
	case job.Status == stRejected:
		// Would the dispatcher call it off now rather than re-offer?
		wanted := b.cancel == CancelPending || b.cancel == CancelOffered || b.cancel == CancelAccepted
		if newlyRejected && wanted {
			d.tryCancelRejected(ctx, b)
		}
		if !terminal(b.status) {
			d.offer(ctx, b)
		}
	case job.Status == stOffered:
		if time.Since(b.offeredAt) > s.offerTimeout() {
			s.debug(agentDispatcher, "offer_timeout", b.id, "")
			d.offer(ctx, b)
		}
	}
}

// loads is what the dispatcher knows about each driver: its own book, and the
// server's suggestion for this job. The server is only asked when a driver
// other than the job's own is free, so a waiting job is not asked about for
// ever.
func (d *dispatcher) loads(ctx context.Context, except *booking) []DriverLoad {
	s := d.s
	out := make([]DriverLoad, 0, len(driverCast))
	free := false
	for _, c := range driverCast {
		l := DriverLoad{Driver: Person{ID: c.ID, Name: c.Name}, Offers: d.offers[c.ID]}
		for _, b := range d.open {
			// A rejected job, or one whose offer ran out, holds nobody.
			if b != except && b.driver == c.ID && !terminal(b.status) && b.status != stRejected && b.status != stPending {
				l.Open++
			}
		}
		free = free || (l.Open == 0 && c.ID != except.driver)
		out = append(out, l)
	}
	if !free {
		return out
	}
	var suggested struct {
		Items []struct {
			DriverID string `json:"driver_id"`
			OnDuty   bool   `json:"on_duty"`
		} `json:"items"`
	}
	if err := d.api.get(ctx, "dispatch/jobs/"+except.id+"/suggested-drivers", "dispatch/jobs/{id}/suggested-drivers", &suggested); err != nil {
		s.fail(ctx, agentDispatcher, except.id, err)
		return out
	}
	for i := range out {
		out[i].Rank = len(suggested.Items)
		for rank, item := range suggested.Items {
			if item.DriverID == out[i].Driver.ID {
				out[i].Rank, out[i].OffDuty = rank, !item.OnDuty
			}
		}
	}
	if len(suggested.Items) > 0 {
		s.rec.Did("suggested_used")
	}
	return out
}

func (d *dispatcher) offer(ctx context.Context, b *booking) {
	s := d.s
	if b.offers >= s.pol.Dispatcher.MaxOffers() {
		b.giveUp = true
		if b.status != stRejected {
			return
		}
	}
	rng := deriveRNG(s.cfg.Seed, "dispatcher", "choose", b.n, b.offers+1)
	driver, ok := s.pol.Dispatcher.Choose(rng, d.loads(ctx, b), b.driver)
	if !ok {
		return // everyone is busy; try again next round
	}
	number := b.offers + 1
	lapse := b.lapse && b.offers == 0
	if !lapse {
		s.radio.announce(b.id, offer{driverID: driver.ID, number: number})
	}
	var job Job
	// 409: the previous driver accepted while we were choosing.
	status, err := d.api.post(ctx, "dispatch/jobs/"+b.id+"/assign", "dispatch/jobs/{id}/assign",
		map[string]string{"driver_id": driver.ID}, &job, true, http.StatusOK, http.StatusConflict)
	if err != nil {
		s.fail(ctx, agentDispatcher, b.id, err)
		return
	}
	if status == http.StatusConflict {
		return
	}
	action := "offer"
	if b.offers > 0 {
		action = "re_offer"
	}
	b.offers, b.driver, b.offeredAt, b.status = number, driver.ID, time.Now(), job.Status
	d.offers[driver.ID]++
	s.act(agentDispatcher, action, b.id, "to "+driver.Name)
	if !lapse {
		return
	}
	// Only an offer that runs out soon is worth waiting for.
	b.lapse = false
	b.lapsing = job.OfferExpiresAt != nil && job.OfferedAt != nil && job.OfferExpiresAt.Sub(*job.OfferedAt) <= maxLapse
	if !b.lapsing {
		s.rec.Note("offer expiry: offers last too long here to wait for (set OFFER_TTL, for example 20s)")
	}
	s.radio.announce(b.id, offer{driverID: driver.ID, number: number, lapse: b.lapsing})
}

func (d *dispatcher) cancel(ctx context.Context, b *booking) {
	s := d.s
	var job Job
	status, err := d.api.post(ctx, "dispatch/jobs/"+b.id+"/status", "dispatch/jobs/{id}/status",
		map[string]string{"status": stCancelled, "reason": b.reason(), "note": "called off"}, &job, true, http.StatusOK, http.StatusConflict)
	if err != nil {
		s.fail(ctx, agentDispatcher, b.id, err)
		return
	}
	if status == http.StatusConflict {
		s.debug(agentDispatcher, "cancel_late", b.id, "job already finished")
		b.cancel = CancelNever
		return
	}
	was := b.status
	b.status = job.Status
	d.cancelled(b)
	s.act(agentDispatcher, "cancel", b.id, "while "+was)
	// It leaves the book now: see what the driver sent in the meantime.
	if now, err := d.api.Job(ctx, b.id); err == nil {
		d.desk(ctx, b, now)
	}
}

// reason is the code to cancel with; a job given up on has its own.
func (b *booking) reason() string {
	if b.why == "" {
		return "no_driver"
	}
	return b.why
}

func (d *dispatcher) cancelled(b *booking) {
	d.s.rec.Update(b.n, func(h *Haul) { h.CancelReason = b.reason() })
	d.s.rec.Did("job_cancelled_reason")
}

// tryCancelRejected cancels a rejected job. A refusal is left for the auditor;
// the dispatcher then offers the job again.
func (d *dispatcher) tryCancelRejected(ctx context.Context, b *booking) {
	s := d.s
	var job Job
	status, err := d.api.post(ctx, "dispatch/jobs/"+b.id+"/status", "dispatch/jobs/{id}/status",
		map[string]string{"status": stCancelled, "reason": b.reason()}, &job, true, http.StatusOK, http.StatusConflict)
	switch {
	case err != nil:
		s.fail(ctx, agentDispatcher, b.id, err)
	case status == http.StatusConflict:
		s.rec.Update(b.n, func(h *Haul) { h.RejectedCancelRefused = true })
	default:
		b.status = job.Status
		d.cancelled(b)
		s.act(agentDispatcher, "cancel", b.id, "while rejected")
	}
}

// watchMap is the dispatcher glancing at the live map.
func (d *dispatcher) watchMap(ctx context.Context) {
	var live []Position
	if err := d.api.get(ctx, "tracking/tracking/live", "tracking/tracking/live", &live); err != nil {
		d.s.fail(ctx, agentDispatcher, "", err)
		return
	}
	mine := 0
	for _, p := range live {
		for _, b := range d.open {
			if b.id == p.JobID {
				mine++
			}
		}
	}
	d.s.rec.Action(agentDispatcher, "watch_map")
	d.s.debug(agentDispatcher, "watch_map", "", strconv.Itoa(mine)+" of this run's open jobs on the map")
}
