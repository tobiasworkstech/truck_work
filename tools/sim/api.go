package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"mime/multipart"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Job statuses used by the simulator, as dispatch-svc spells them.
const (
	stPending        = "pending"
	stOffered        = "offered"
	stAccepted       = "accepted"
	stRejected       = "rejected"
	stEnRoute        = "en_route"
	stOnSite         = "on_site"
	stEnRouteDropoff = "en_route_dropoff"
	stCompleted      = "completed"
	stCancelled      = "cancelled"
)

func terminal(status string) bool { return status == stCompleted || status == stCancelled }

type Job struct {
	ID          string    `json:"id"`
	CustomerID  string    `json:"customer_id"`
	DriverID    *string   `json:"driver_id,omitempty"`
	Status      string    `json:"status"`
	Pickup      string    `json:"pickup"`
	PickupLat   float64   `json:"pickup_lat"`
	PickupLng   float64   `json:"pickup_lng"`
	Dropoff     string    `json:"dropoff"`
	DropoffLat  float64   `json:"dropoff_lat"`
	DropoffLng  float64   `json:"dropoff_lng"`
	ScheduledAt time.Time `json:"scheduled_at"`

	OfferedAt      *time.Time `json:"offered_at,omitempty"`
	OfferExpiresAt *time.Time `json:"offer_expires_at,omitempty"`
	OrderID        *string    `json:"order_id,omitempty"`
	LoadNumber     *int       `json:"load_number,omitempty"`
	OpenIncidents  *int       `json:"open_incidents,omitempty"`
	UnreadMessages *int       `json:"unread_messages,omitempty"`
}

func (j Job) driver() string {
	if j.DriverID == nil {
		return ""
	}
	return *j.DriverID
}

type Ticket struct {
	ID          string     `json:"id"`
	JobID       string     `json:"job_id"`
	DriverID    string     `json:"driver_id"`
	Status      string     `json:"status"`
	Notes       string     `json:"notes"`
	PhotoKeys   []string   `json:"photo_keys"`
	CreatedAt   time.Time  `json:"created_at"`
	CompletedAt *time.Time `json:"completed_at,omitempty"`

	ReviewStatus    string `json:"review_status"`
	ResolvedOutcome string `json:"resolved_outcome,omitempty"`
}

type Invoice struct {
	ID         string    `json:"id"`
	CustomerID *string   `json:"customer_id"`
	JobID      *string   `json:"job_id"`
	Amount     float64   `json:"amount"`
	Status     string    `json:"status"`
	CreatedAt  time.Time `json:"created_at"`

	DetentionMinutes        *int         `json:"detention_minutes,omitempty"`
	DetentionSuggestedCents *int64       `json:"detention_suggested_cents,omitempty"`
	OnHold                  bool         `json:"on_hold"`
	Disputed                bool         `json:"disputed,omitempty"`
	Payable                 bool         `json:"payable"`
	Payment                 *PaymentInfo `json:"payment,omitempty"`
}

type Payout struct {
	ID        string    `json:"id"`
	DriverID  string    `json:"driver_id"`
	JobID     *string   `json:"job_id"`
	Amount    float64   `json:"amount"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`

	Kind                    string       `json:"kind"`
	ExpensesCents           int64        `json:"expenses_cents"`
	TotalCents              int64        `json:"total_cents"`
	DetentionMinutes        *int         `json:"detention_minutes,omitempty"`
	DetentionSuggestedCents *int64       `json:"detention_suggested_cents,omitempty"`
	Payable                 bool         `json:"payable"`
	Payment                 *PaymentInfo `json:"payment,omitempty"`
}

// total is what a payment of this payout transfers.
func (p Payout) total() int64 {
	if p.TotalCents != 0 {
		return p.TotalCents
	}
	return toCents(p.Amount)
}

func toCents(v float64) int64 { return int64(math.Round(v * 100)) }

// PaymentInfo is the latest payment attempt as a record shows it.
type PaymentInfo struct {
	State       string `json:"state"`
	Simulated   bool   `json:"simulated"`
	FailureCode string `json:"failure_code,omitempty"`
}

// Attempt is one line of a record's payment history (staff).
type Attempt struct {
	ID          string `json:"id"`
	State       string `json:"state"`
	FailureCode string `json:"failure_code,omitempty"`
	AmountCents int64  `json:"amount_cents"`
	TransferID  string `json:"provider_transfer_id,omitempty"`
}

// Booking is a haul a customer asked for through the API.
type Booking struct {
	ID         string  `json:"id"`
	CustomerID string  `json:"customer_id"`
	Pickup     string  `json:"pickup"`
	PickupLat  float64 `json:"pickup_lat"`
	PickupLng  float64 `json:"pickup_lng"`
	Status     string  `json:"status"`
	JobID      *string `json:"job_id,omitempty"`
}

// Order is several loads of one haul.
type Order struct {
	ID             string `json:"id"`
	CustomerID     string `json:"customer_id"`
	Status         string `json:"status"`
	LoadsOrdered   int    `json:"loads_ordered"`
	LoadsCompleted int    `json:"loads_completed"`
	LoadsActive    int    `json:"loads_active"`
	LoadsPending   int    `json:"loads_pending"`
	LoadsCancelled int    `json:"loads_cancelled"`
	Jobs           []struct {
		ID         string `json:"id"`
		LoadNumber int    `json:"load_number"`
		Status     string `json:"status"`
	} `json:"jobs,omitempty"`
}

type Schedule struct {
	ID     string `json:"id"`
	Active bool   `json:"active"`
}

type Incident struct {
	ID       string `json:"id"`
	JobID    string `json:"job_id"`
	Kind     string `json:"kind"`
	HasPhoto bool   `json:"has_photo"`
	Status   string `json:"status"`
}

type Message struct {
	ID     string `json:"id"`
	Sender string `json:"sender"`
	Text   string `json:"text"`
}

type Expense struct {
	ID          string  `json:"id"`
	JobID       string  `json:"job_id"`
	DriverID    string  `json:"driver_id"`
	AmountCents int64   `json:"amount_cents"`
	HasReceipt  bool    `json:"has_receipt"`
	Status      string  `json:"status"`
	PayoutID    *string `json:"payout_id,omitempty"`
}

type Truck struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	Status   string  `json:"status"`
	DriverID *string `json:"driver_id"`
}

type Inspection struct {
	ID     string `json:"id"`
	Unsafe bool   `json:"unsafe"`
}

type Detention struct {
	OnSiteMinutes   int   `json:"on_site_minutes"`
	FreeMinutes     int   `json:"free_minutes"`
	BillableMinutes int   `json:"billable_minutes"`
	CustomerCents   int64 `json:"customer_cents"`
	DriverCents     int64 `json:"driver_cents"`
	Running         bool  `json:"running"`
}

type Settlement struct {
	Lines []struct {
		PayoutID      string `json:"payout_id"`
		AmountCents   int64  `json:"amount_cents"`
		ExpensesCents int64  `json:"expenses_cents"`
	} `json:"lines"`
	Adjustments []struct {
		ID          string `json:"id"`
		AmountCents int64  `json:"amount_cents"`
	} `json:"adjustments"`
	Totals struct {
		AmountCents      int64 `json:"amount_cents"`
		ExpensesCents    int64 `json:"expenses_cents"`
		AdjustmentsCents int64 `json:"adjustments_cents"`
		TotalCents       int64 `json:"total_cents"`
	} `json:"totals"`
}

// Ping is the body of POST /tracking/ping.
type Ping struct {
	JobID     string    `json:"job_id"`
	DriverID  string    `json:"driver_id"` // ignored by the server when auth is on
	Latitude  float64   `json:"latitude"`
	Longitude float64   `json:"longitude"`
	Accuracy  float64   `json:"accuracy"`
	Speed     float64   `json:"speed"`
	PingedAt  time.Time `json:"pinged_at"`
}

// Position is a tracking-svc location. The service sends no JSON tags.
type Position struct {
	JobID     string
	DriverID  string
	Latitude  float64
	Longitude float64
	PingedAt  time.Time
}

type Person struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	OnDuty *bool  `json:"on_duty,omitempty"`
}

// API is the gateway as one role sees it: every call carries its token.
type API struct {
	c     *Client
	token string
}

func (a API) get(ctx context.Context, path, route string, out any) error {
	_, err := a.c.Do(ctx, Request{Token: a.token, Method: http.MethodGet, Path: path, Route: "GET " + route, Out: out, Idempotent: true})
	return err
}

func (a API) post(ctx context.Context, path, route string, body, out any, idempotent bool, expect ...int) (int, error) {
	return a.c.Do(ctx, Request{Token: a.token, Method: http.MethodPost, Path: path, Route: "POST " + route, Body: body, Out: out, Idempotent: idempotent, Expect: expect})
}

func (a API) put(ctx context.Context, path, route string, body, out any) error {
	_, err := a.c.Do(ctx, Request{Token: a.token, Method: http.MethodPut, Path: path, Route: "PUT " + route, Body: body, Out: out, Idempotent: true})
	return err
}

// listAll follows next_cursor. older reports that an item predates this run;
// the lists are newest first, so paging stops after the page that holds one.
func listAll[T any](ctx context.Context, a API, path, route, key string, older func(T) bool) ([]T, error) {
	var all []T
	cursor := ""
	seen := map[string]bool{}
	for {
		q := url.Values{"limit": {"20"}}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		sep := "?"
		if u, err := url.Parse(path); err == nil && u.RawQuery != "" {
			sep = "&"
		}
		var page map[string]json.RawMessage
		if err := a.get(ctx, path+sep+q.Encode(), route, &page); err != nil {
			return nil, err
		}
		var items []T
		if raw, ok := page[key]; ok {
			if err := json.Unmarshal(raw, &items); err != nil {
				return nil, fmt.Errorf("%s: decode %s: %w", route, key, err)
			}
		} else {
			return nil, fmt.Errorf("%s: response has no %q", route, key)
		}
		done := false
		for _, it := range items {
			if older != nil && older(it) {
				done = true
				continue
			}
			all = append(all, it)
		}
		var next string
		if raw, ok := page["next_cursor"]; ok {
			_ = json.Unmarshal(raw, &next)
		}
		if done || next == "" {
			return all, nil
		}
		if seen[next] {
			return nil, fmt.Errorf("%s: cursor repeats", route)
		}
		seen[next] = true
		cursor = next
	}
}

func (a API) Jobs(ctx context.Context, query string, since time.Time) ([]Job, error) {
	path := "dispatch/jobs"
	if query != "" {
		path += "?" + query
	}
	return listAll(ctx, a, path, "dispatch/jobs", "jobs", func(j Job) bool { return j.ScheduledAt.Before(since) })
}

func (a API) Job(ctx context.Context, id string) (Job, error) {
	var j Job
	err := a.get(ctx, "dispatch/jobs/"+id, "dispatch/jobs/{id}", &j)
	return j, err
}

func (a API) Tickets(ctx context.Context, since time.Time) ([]Ticket, error) {
	return listAll(ctx, a, "tickets/tickets", "tickets/tickets", "tickets", func(t Ticket) bool { return t.CreatedAt.Before(since) })
}

// JobTickets lists the tickets of one job that the caller may see.
func (a API) JobTickets(ctx context.Context, jobID string) ([]Ticket, error) {
	return listAll[Ticket](ctx, a, "tickets/tickets?job_id="+jobID, "tickets/tickets", "tickets", nil)
}

// Ticket reads one ticket and the photo URLs the service hands out with it.
func (a API) Ticket(ctx context.Context, id string) (Ticket, []string, error) {
	var raw json.RawMessage
	if err := a.get(ctx, "tickets/tickets/"+id, "tickets/tickets/{id}", &raw); err != nil {
		return Ticket{}, nil, err
	}
	var wrapped struct {
		Ticket    *Ticket  `json:"ticket"`
		PhotoURLs []string `json:"photo_urls"`
	}
	if err := json.Unmarshal(raw, &wrapped); err != nil {
		return Ticket{}, nil, err
	}
	if wrapped.Ticket != nil {
		return *wrapped.Ticket, wrapped.PhotoURLs, nil
	}
	var t Ticket
	err := json.Unmarshal(raw, &t)
	return t, nil, err
}

// Photo fetches one of a ticket's photo URLs, a path on the gateway.
func (a API) Photo(ctx context.Context, path string) error {
	_, err := a.c.Do(ctx, Request{
		Token: a.token, Method: http.MethodGet, Path: strings.TrimPrefix(path, "/api/"),
		Route: "GET tickets/tickets/{id}/photos/{n}", Idempotent: true,
	})
	return err
}

// TimelineEvent is one transition of a job.
type TimelineEvent struct {
	From      string `json:"from"`
	To        string `json:"to"`
	ActorRole string `json:"actor_role,omitempty"`
	DriverID  string `json:"driver_id,omitempty"`
	Reason    string `json:"reason,omitempty"`
	Note      string `json:"note,omitempty"`
}

func (a API) Timeline(ctx context.Context, jobID string) ([]TimelineEvent, error) {
	var out struct {
		Events []TimelineEvent `json:"events"`
	}
	err := a.get(ctx, "dispatch/jobs/"+jobID+"/timeline", "dispatch/jobs/{id}/timeline", &out)
	return out.Events, err
}

// form builds a multipart body; photo is sent under fileField when given.
func form(fields map[string]string, fileField string, photo []byte) ([]byte, string, error) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for _, k := range slices.Sorted(maps.Keys(fields)) {
		if err := w.WriteField(k, fields[k]); err != nil {
			return nil, "", err
		}
	}
	if photo != nil {
		part, err := w.CreateFormFile(fileField, "photo.jpg")
		if err != nil {
			return nil, "", err
		}
		if _, err := part.Write(photo); err != nil {
			return nil, "", err
		}
	}
	if err := w.Close(); err != nil {
		return nil, "", err
	}
	return buf.Bytes(), w.FormDataContentType(), nil
}

// UploadPhoto carries an Idempotency-Key, so a repeat adds nothing.
func (a API) UploadPhoto(ctx context.Context, ticketID, key string, photo []byte) error {
	body, ct, err := form(nil, "photo", photo)
	if err != nil {
		return err
	}
	_, err = a.c.Do(ctx, Request{
		Token: a.token, Method: http.MethodPost, Path: "tickets/tickets/" + ticketID + "/photo",
		Route: "POST tickets/tickets/{id}/photo", Raw: body, Type: ct, Key: key, Idempotent: key != "",
	})
	return err
}

// postForm sends a multipart body with an Idempotency-Key.
func (a API) postForm(ctx context.Context, path, route, key string, fields map[string]string, fileField string, photo []byte, out any, expect ...int) (int, error) {
	body, ct, err := form(fields, fileField, photo)
	if err != nil {
		return 0, err
	}
	return a.c.Do(ctx, Request{
		Token: a.token, Method: http.MethodPost, Path: path, Route: "POST " + route,
		Raw: body, Type: ct, Key: key, Idempotent: key != "", Out: out, Expect: expect,
	})
}

// status does a GET or POST only to learn how it is answered.
func (a API) status(ctx context.Context, method, path, route string, body any) (int, error) {
	return a.c.Do(ctx, Request{
		Token: a.token, Method: method, Path: path, Route: method + " " + route, Body: body,
		Idempotent: method == http.MethodGet,
		Expect:     []int{200, 201, 202, 400, 401, 403, 404, 409, 503},
	})
}

func (a API) Messages(ctx context.Context, jobID string) ([]Message, error) {
	var out struct {
		Messages []Message `json:"messages"`
	}
	err := a.get(ctx, "dispatch/jobs/"+jobID+"/messages?limit=500", "dispatch/jobs/{id}/messages", &out)
	return out.Messages, err
}

func (a API) Incidents(ctx context.Context, jobID string) ([]Incident, error) {
	var out struct {
		Incidents []Incident `json:"incidents"`
	}
	err := a.get(ctx, "dispatch/jobs/"+jobID+"/incidents", "dispatch/jobs/{id}/incidents", &out)
	return out.Incidents, err
}

func (a API) Expenses(ctx context.Context, query string, since time.Time) ([]Expense, error) {
	path := "payouts/expenses"
	if query != "" {
		path += "?" + query
	}
	return listAll[Expense](ctx, a, path, "payouts/expenses", "expenses", nil)
}

func (a API) Attempts(ctx context.Context, kind, id string) ([]Attempt, error) {
	var out struct {
		Payments []Attempt `json:"payments"`
	}
	err := a.get(ctx, kind+"s/"+kind+"s/"+id+"/payments", kind+"s/"+kind+"s/{id}/payments", &out)
	return out.Payments, err
}

func (a API) History(ctx context.Context, jobID string, expect ...int) ([]Position, error) {
	var out []Position
	_, err := a.c.Do(ctx, Request{
		Token: a.token, Method: http.MethodGet, Path: "tracking/tracking/history/" + jobID,
		Route: "GET tracking/tracking/history/{id}", Out: &out, Idempotent: true,
		Expect: append([]int{http.StatusOK}, expect...),
	})
	return out, err
}

func (a API) Invoices(ctx context.Context, since time.Time) ([]Invoice, error) {
	return listAll(ctx, a, "invoices/invoices", "invoices/invoices", "items", func(i Invoice) bool { return i.CreatedAt.Before(since) })
}

func (a API) Invoice(ctx context.Context, id string) (Invoice, error) {
	var i Invoice
	err := a.get(ctx, "invoices/invoices/"+id, "invoices/invoices/{id}", &i)
	return i, err
}

func (a API) Payouts(ctx context.Context, since time.Time) ([]Payout, error) {
	return listAll(ctx, a, "payouts/payouts", "payouts/payouts", "items", func(p Payout) bool { return p.CreatedAt.Before(since) })
}
