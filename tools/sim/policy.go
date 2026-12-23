package main

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"time"
)

// deriveRNG returns the generator for one decision. It depends only on the
// seed and the parts, never on what other goroutines have drawn.
func deriveRNG(seed int64, parts ...any) *rand.Rand {
	sum := sha256.Sum256([]byte(fmt.Sprint(seed) + "|" + fmt.Sprintln(parts...)))
	return rand.New(rand.NewPCG(binary.LittleEndian.Uint64(sum[:8]), binary.LittleEndian.Uint64(sum[8:16])))
}

// HaulRequest is what the customer asks the dispatcher for.
type HaulRequest struct {
	N       int // the number of the first job of the request, 1..jobs
	Loads   int // above 1 it is an order
	Pickup  Place
	Dropoff Place
}

// How a haul is asked for.
const (
	viaPhone   = "phone"   // the in-process call; the dispatcher creates the job
	viaBooking = "booking" // a booking request through the API
	viaOrder   = "order"   // the call asks for several loads
)

// Extra booking requests that must never become a job.
const (
	extraDeclined  = "declined"
	extraWithdrawn = "withdrawn"
)

// Ask is how a customer goes about one request.
type Ask struct {
	Via   string
	Loads int
	Extra string
}

// PayPlan is how a customer pays one invoice when payments are on.
type PayPlan struct {
	Delay     time.Duration // simulated time before paying
	Unfunded  bool          // the first attempt finds no funds
	DoubleTap bool          // the pay button is tapped twice
	Return    bool          // the bank returns the payment later
}

// What a customer does with a completed ticket.
const (
	reviewNone    = ""
	reviewConfirm = "confirm"
	reviewDispute = "dispute"
)

// CustomerPolicy decides when a haul is needed, what it is, and what the
// customer does about the result.
type CustomerPolicy interface {
	Wait(r *rand.Rand) time.Duration
	Haul(r *rand.Rand, n int) HaulRequest
	Ask(r *rand.Rand, n int) Ask
	Review(r *rand.Rand, n int) string
	Pay(r *rand.Rand, n int) PayPlan
}

// CancelStage is the job status at which the dispatcher cancels.
type CancelStage string

const (
	CancelNever    CancelStage = ""
	CancelPending  CancelStage = stPending
	CancelOffered  CancelStage = stOffered
	CancelAccepted CancelStage = stAccepted
	CancelEnRoute  CancelStage = stEnRoute
	CancelOnSite   CancelStage = stOnSite
)

var (
	cancelReasons = []string{"customer_request", "weather", "site_closed", "no_driver", "duplicate", "other"}
	rejectReasons = []string{"too_far", "schedule_conflict", "vehicle_issue", "hours", "other"}
	incidentKinds = []string{"delay", "breakdown", "site_closed", "load_refused", "other"}
	expenseKinds  = []string{"fuel", "toll", "scale", "other"}
	outcomes      = []string{"upheld", "adjusted", "declined"}
)

// DriverLoad is what the dispatcher knows about one driver.
type DriverLoad struct {
	Driver  Person
	Open    int // jobs offered to or held by this driver
	Offers  int // offers made to this driver so far
	Rank    int // place in the server's suggestion, 0 is best
	OffDuty bool
}

// DispatcherPolicy decides who gets a job and whether it is called off.
type DispatcherPolicy interface {
	Cancel(r *rand.Rand, n int) (CancelStage, string)
	CancelOrder(r *rand.Rand, n int) bool
	// Reassign moves the job to another driver once it is under way.
	Reassign(r *rand.Rand, n int) bool
	// LetExpire leaves the first offer unanswered until the server takes it back.
	LetExpire(r *rand.Rand, n int) bool
	// Schedule sets up a repeating order, which is paused again at once.
	Schedule(r *rand.Rand) bool
	// Choose picks among the free drivers; false means wait.
	Choose(r *rand.Rand, loads []DriverLoad, previous string) (Person, bool)
	OfferTimeout() time.Duration
	MaxOffers() int
}

// OfferDecision is a driver's answer to one offer.
type OfferDecision struct {
	Accept bool
	Delay  time.Duration // simulated time before answering
	Reason string        // why not, when rejecting
	Note   string
}

// ExpensePlan is a cost the driver claims; Cents 0 means none.
type ExpensePlan struct {
	Kind    string
	Cents   int64
	Receipt bool
	Repeat  bool // the form is sent twice with one key
}

// Trip is how a driver behaves while working one job.
type Trip struct {
	LossLeg         int // 1 or 2 when the signal drops on that leg, else 0
	LossFrom        int // first ping without signal
	LossPings       int // how many pings go unsent
	DoubleTapTicket bool
	DoubleTapJob    bool
	Note            string

	Incident      string // kind of the problem reported, or ""
	IncidentPhoto bool
	Message       bool // the driver writes to the dispatcher
	Expense       ExpensePlan
	Unsafe        bool          // the pre-trip check finds the truck unsafe
	PostTrip      bool          // a check after the trip too
	Break         time.Duration // simulated time off duty afterwards
}

// Lost reports whether ping i of the leg has no signal.
func (t Trip) Lost(leg, i int) bool {
	return t.LossLeg == leg && i >= t.LossFrom && i < t.LossFrom+t.LossPings
}

// DriverPolicy decides how a driver answers and works.
type DriverPolicy interface {
	Offer(r *rand.Rand, n, offer int) OfferDecision
	Trip(r *rand.Rand, n int) Trip
}

// PayoutPlan is how billing pays one driver when payments are on.
type PayoutPlan struct {
	DoubleTap bool
	Return    bool // the bank returns it; staff reopen and pay again
}

// BillingPolicy prices a finished job and takes the staff decisions after it.
type BillingPolicy interface {
	Amounts(r *rand.Rand) (invoice, payout float64)
	// AddWaiting adds the suggested waiting charge to the invoice.
	AddWaiting(r *rand.Rand, n int) bool
	ApproveExpense(r *rand.Rand, n int) bool
	Outcome(r *rand.Rand, n int) string
	Payout(r *rand.Rand, n int) PayoutPlan
	// Adjustment is a correction on a statement, in cents; 0 means none.
	Adjustment(r *rand.Rand) int64
}

// Policies is one implementation per role. This is the seam for other
// decision makers, such as a language model (not implemented).
type Policies struct {
	Customer   CustomerPolicy
	Dispatcher DispatcherPolicy
	Driver     DriverPolicy
	Billing    BillingPolicy
}

// RulePolicies returns the probability-based implementation.
func RulePolicies(sc Scenario) Policies {
	r := rules{sc}
	return Policies{Customer: r, Dispatcher: r, Driver: r, Billing: r}
}

type rules struct{ sc Scenario }

// The fullday scenario gives these jobs a set part, so that every behaviour
// happens at least once whatever the seed. Other jobs are left to chance.
var fulldayScript = map[int]string{
	1:  "booking confirm expense",
	2:  "booking dispute unfunded",
	3:  "booking reassign incident message expense",
	4:  "phone expire",
	5:  "booking reject break",
	6:  "order3",
	9:  "booking cancel expense",
	10: "booking unsafe",
	11: "booking photo refuse",
	12: "booking late doubletap",
	13: "booking returninvoice",
	14: "booking returnpayout withdrawn",
	15: "order3 cancelorder",
	18: "booking declined message",
}

// part reports whether the script sets job n, and whether it has word.
func (p rules) part(n int, word string) (scripted, has bool) {
	if !p.sc.Script {
		return false, false
	}
	words, ok := fulldayScript[n]
	return ok, slices.Contains(strings.Fields(words), word)
}

// chance is true for a scripted part, false for a scripted job without it, and
// otherwise drawn with probability q. It always draws once, so that the script
// does not shift later decisions.
func (p rules) chance(r *rand.Rand, n int, word string, q float64) bool {
	drawn := r.Float64() < q
	if scripted, has := p.part(n, word); scripted {
		return has
	}
	return drawn
}

var driverNotes = []string{
	"gate code given at site",
	"waited for the loader",
	"material covered",
	"site entrance on the side street",
}

func (p rules) Wait(r *rand.Rand) time.Duration {
	return time.Duration((0.5 + r.Float64()) * float64(p.sc.ArrivalMean))
}

func (p rules) Haul(r *rand.Rand, n int) HaulRequest {
	from := r.IntN(len(places))
	to := (from + 1 + r.IntN(len(places)-1)) % len(places)
	return HaulRequest{N: n, Loads: 1, Pickup: places[from], Dropoff: places[to]}
}

func (p rules) Ask(r *rand.Rand, n int) Ask {
	a := Ask{Via: viaPhone, Loads: 1}
	x, size, extra := r.Float64(), 2+r.IntN(2), r.Float64()
	switch {
	case x < 0.5:
		a.Via = viaBooking
	case x < 0.5+p.sc.Feature/2:
		a.Via, a.Loads = viaOrder, size
	}
	switch {
	case extra < p.sc.Feature/3:
		a.Extra = extraDeclined
	case extra < 2*p.sc.Feature/3:
		a.Extra = extraWithdrawn
	}
	if scripted, _ := p.part(n, ""); scripted {
		a = Ask{Via: viaBooking, Loads: 1}
		if _, has := p.part(n, "phone"); has {
			a.Via = viaPhone
		}
		if _, has := p.part(n, "order3"); has {
			a.Via, a.Loads = viaOrder, 3
		}
		for _, e := range []string{extraDeclined, extraWithdrawn} {
			if _, has := p.part(n, e); has {
				a.Extra = e
			}
		}
	}
	return a
}

func (p rules) Review(r *rand.Rand, n int) string {
	confirm := p.chance(r, n, "confirm", 0.3)
	dispute := p.chance(r, n, "dispute", p.sc.Feature/2)
	switch {
	case dispute:
		return reviewDispute
	case confirm:
		return reviewConfirm
	}
	return reviewNone
}

func (p rules) Pay(r *rand.Rand, n int) PayPlan {
	plan := PayPlan{Delay: time.Duration(r.Float64() * float64(2*time.Minute))}
	if p.chance(r, n, "late", p.sc.Feature) {
		plan.Delay += 10 * time.Minute
	}
	plan.Unfunded = p.chance(r, n, "unfunded", p.sc.Feature)
	plan.DoubleTap = p.chance(r, n, "doubletap", p.sc.DoubleTap)
	plan.Return = p.chance(r, n, "returninvoice", p.sc.Feature/4)
	return plan
}

func (p rules) Cancel(r *rand.Rand, n int) (CancelStage, string) {
	wanted := p.chance(r, n, "cancel", p.sc.Cancel)
	stages := []CancelStage{CancelPending, CancelOffered, CancelAccepted, CancelEnRoute, CancelOnSite}
	stage, reason := stages[r.IntN(len(stages))], cancelReasons[r.IntN(len(cancelReasons))]
	if !wanted {
		return CancelNever, ""
	}
	if _, has := p.part(n, "cancel"); has {
		stage = CancelEnRoute // late enough for the driver to have claimed an expense
	}
	return stage, reason
}

func (p rules) CancelOrder(r *rand.Rand, n int) bool {
	return p.chance(r, n, "cancelorder", p.sc.Cancel)
}

func (p rules) Reassign(r *rand.Rand, n int) bool {
	return p.chance(r, n, "reassign", p.sc.Feature/2)
}

func (p rules) LetExpire(r *rand.Rand, n int) bool {
	return p.chance(r, n, "expire", p.sc.Feature/4)
}

func (p rules) Schedule(r *rand.Rand) bool {
	drawn := r.Float64() < p.sc.Feature
	return drawn || p.sc.Script
}

// Choose follows the server's suggestion among the free drivers on duty, but
// passes over one who already has had two offers more than another, so work
// spreads out. The driver who just turned the job down or ignored it is not
// asked again straight away.
func (p rules) Choose(r *rand.Rand, loads []DriverLoad, previous string) (Person, bool) {
	var free []DriverLoad
	fewest := math.MaxInt
	for _, l := range loads {
		if l.Open > 0 || l.OffDuty || (l.Driver.ID == previous && len(loads) > 1) {
			continue
		}
		free = append(free, l)
		fewest = min(fewest, l.Offers)
	}
	free = slices.DeleteFunc(free, func(l DriverLoad) bool { return l.Offers > fewest+1 })
	if len(free) == 0 {
		return Person{}, false
	}
	best := slices.MinFunc(free, func(a, b DriverLoad) int { return a.Rank - b.Rank })
	ties := slices.DeleteFunc(free, func(l DriverLoad) bool { return l.Rank != best.Rank })
	return ties[r.IntN(len(ties))].Driver, true
}

func (p rules) OfferTimeout() time.Duration { return p.sc.OfferTimeout }

func (p rules) MaxOffers() int { return 6 }

func (p rules) Offer(r *rand.Rand, n, offer int) OfferDecision {
	d := OfferDecision{Accept: true, Delay: 5*time.Second + time.Duration(r.Float64()*float64(25*time.Second))}
	slow, reject := r.Float64(), r.Float64()
	reason := rejectReasons[r.IntN(len(rejectReasons))]
	if offer >= p.MaxOffers()-1 {
		return d // late offers are taken, so a job does not bounce for ever
	}
	if slow < p.sc.Slow {
		d.Delay = p.sc.OfferTimeout * 8 / 5
	}
	d.Accept = reject >= p.sc.Reject
	if _, has := p.part(n, "reject"); has && offer == 1 {
		d.Accept, d.Delay = false, 10*time.Second
	}
	if !d.Accept {
		d.Reason, d.Note = reason, "cannot take this one"
	}
	return d
}

func (p rules) Trip(r *rand.Rand, n int) Trip {
	t := Trip{Note: driverNotes[r.IntN(len(driverNotes))]}
	if r.Float64() < p.sc.SignalLoss {
		t.LossLeg = 1 + r.IntN(2)
		t.LossFrom = r.IntN(3)
		t.LossPings = 2 + r.IntN(4)
	}
	t.DoubleTapTicket = r.Float64() < p.sc.DoubleTap
	t.DoubleTapJob = r.Float64() < p.sc.DoubleTap

	kind := incidentKinds[r.IntN(len(incidentKinds))]
	if p.chance(r, n, "incident", p.sc.Feature) {
		t.Incident = kind
	}
	photo := r.Float64() < 0.5
	if _, has := p.part(n, "photo"); has {
		t.Incident, photo = kind, true
	}
	t.IncidentPhoto = t.Incident != "" && photo
	t.Message = p.chance(r, n, "message", p.sc.Feature)

	expense := ExpensePlan{
		Kind: expenseKinds[r.IntN(len(expenseKinds))], Cents: 500 + r.Int64N(4000),
		Receipt: r.Float64() < 0.7, Repeat: r.Float64() < p.sc.DoubleTap,
	}
	claimed := p.chance(r, n, "expense", p.sc.Feature)
	if _, has := p.part(n, "refuse"); has {
		claimed = true
	}
	if claimed {
		if scripted, _ := p.part(n, ""); scripted {
			expense.Receipt, expense.Repeat = true, true
		}
		t.Expense = expense
	}
	t.Unsafe = p.chance(r, n, "unsafe", p.sc.Feature/5)
	t.PostTrip = r.Float64() < 0.3
	rest := time.Duration(2+r.IntN(5)) * time.Minute
	if p.chance(r, n, "break", p.sc.Feature/2) {
		t.Break = rest
	}
	return t
}

func (p rules) Amounts(r *rand.Rand) (float64, float64) {
	cents := func(f float64) float64 { return math.Round(f*100) / 100 }
	invoice := cents(120 + r.Float64()*880)
	return invoice, cents(invoice * (0.55 + r.Float64()*0.2))
}

func (p rules) AddWaiting(r *rand.Rand, n int) bool { return r.Float64() < 0.5 }

func (p rules) ApproveExpense(r *rand.Rand, n int) bool {
	drawn := r.Float64() >= p.sc.Feature
	if scripted, refuse := p.part(n, "refuse"); scripted {
		return !refuse
	}
	return drawn
}

func (p rules) Outcome(r *rand.Rand, n int) string {
	drawn := outcomes[r.IntN(len(outcomes))]
	if _, has := p.part(n, "dispute"); has {
		return "adjusted"
	}
	return drawn
}

func (p rules) Payout(r *rand.Rand, n int) PayoutPlan {
	return PayoutPlan{
		DoubleTap: r.Float64() < p.sc.DoubleTap,
		Return:    p.chance(r, n, "returnpayout", p.sc.Feature/4),
	}
}

func (p rules) Adjustment(r *rand.Rand) int64 {
	cents := 100 + r.Int64N(2000)
	if r.Float64() < p.sc.Feature || p.sc.Script {
		return cents
	}
	return 0
}
