# Truck Work — Low-Level Design

Companion to [`README.md`](./README.md) (operational guide). This document describes the internals: package boundaries, request paths, persistence, NATS contracts, RBAC enforcement, and observability hooks.

It reflects what is actually implemented today (`pkg/*`, plus all 7 Go services, web/admin, web/customer, and the mobile/apps/{driver,customer} Flutter apps; drivers are mobile-only after the legacy web/driver SPA was retired) and sketches the contracts any future services should adopt so they stay consistent with the platform.

**Status legend used throughout:** ✅ implemented and exercised end-to-end · ⏳ partial / wired but feature-incomplete · 📋 planned, not yet started.

---

## 1. Module topology

The repo is a Go workspace (`go.work`) with one shared library module and one module per service.

```mermaid
flowchart LR
  subgraph Workspace["go.work"]
    Pkg["pkg/<br/>shared module"]
    Svc["services/<br/>api-gateway, dispatch, ticket, tracking,<br/>truck, invoice, payout, notification"]
  end
  subgraph Web["web/"]
    Admin["admin<br/>React + Vite"]
    Customer["customer<br/>React + Vite"]
  end
  subgraph Mobile["mobile/"]
    Apps["apps/driver, apps/customer<br/>Flutter"]
    Core["packages/core"]
  end

  Svc --> Pkg
  Admin -.HTTP.-> Svc
  Customer -.HTTP.-> Svc
  Apps -.HTTP.-> Svc
  Apps --> Core
```

All web and mobile requests go through the api-gateway.

**Why a single shared module instead of one per cross-cutting concern:** the surface area is small (auth, log, pg, natsx, events, metrics) and every service uses all of them. A single module avoids per-package versioning churn during MVP. Split if/when one of the libs grows independent semantics or the workspace gets a non-Go consumer.

### `pkg/` packages

| Package | Public types/functions | Notes |
|---------|------------------------|-------|
| `pkg/log` | `New(service string) *slog.Logger` | JSON logger; `LOG_LEVEL` env switches debug/info/warn/error; adds `trace_id`. |
| `pkg/pg` | `Connect(ctx, dsn) (*pgxpool.Pool, error)` | Pings before returning so startup fails fast. |
| `pkg/natsx` | `Connect(url, name) (*nats.Conn, jetstream.JetStream, error)` | Always opens a JetStream context; closes the connection on error. |
| `pkg/auth` | `NewVerifier`, `Verifier.Middleware`, `ClaimsFromContext`, `HasRole` | Wraps `coreos/go-oidc`. Claims are stashed in request context via an unexported key. |
| `pkg/events` | `Envelope`, `Publisher`, `EnsureStreams`, job + ticket + invoice + payout + payment payloads, `Subject*` constants | CloudEvents-style envelope, JetStream streams `JOBS`/`TICKETS`/`TRACKING`/`INVOICES`/`PAYOUTS`/`PAYMENTS`. |
| `pkg/metrics` | `Registry`, `Registry.Middleware(route)`, `Registry.Handler()`, `Registry.ObservePublish` | Standard Go + process collectors plus three custom metric families. |
| `pkg/migrate` | `Run(ctx, pool, fs.FS, dir)` | Generic embed-FS migration loader; `schema_migrations` bookkeeping. Each service supplies its own SQL files. |
| `pkg/objstore` | `New`, `Client.Put`, `Client.PresignGet`, `Client.Get` | minio-go v7 wrapper; auto-creates bucket on connect. `Get` returns a `ReadCloser` + content-type + size for proxied serving. |

---

## 2. dispatch-svc internal layout ✅

dispatch-svc currently owns **three aggregates**: `jobs` (the original — full repo/service/handler/NATS), `customers` ✅, and `drivers` ✅. The latter two are simple CRUD over Postgres with no NATS publishes today.

```mermaid
flowchart TB
  Main["cmd/dispatch-svc/main.go"]
  Cfg["internal/config<br/>env loader"]
  Store["internal/store<br/>embedded migrations<br/>(0001_jobs, 0002_users, 0003_seed_data)"]
  JobsRepo["internal/jobs/Repo<br/>SQL"]
  JobsSvc["internal/jobs/Service<br/>tx + events"]
  JobsHTTP["internal/jobs/Handler<br/>routing + RBAC"]
  CustHTTP["internal/customers ✅<br/>repo + http (CRUD)"]
  DrvHTTP["internal/drivers ✅<br/>repo + http (CRUD)"]

  Main --> Cfg
  Main --> Store
  Main --> JobsRepo
  Main --> JobsSvc
  Main --> JobsHTTP
  Main --> CustHTTP
  Main --> DrvHTTP
  JobsSvc --> JobsRepo
  JobsHTTP --> JobsSvc
```

Three-layer split inside the bounded context:

- **Repo** is the only place that knows about pgx and SQL. Returns domain types or `ErrNotFound`.
- **Service** orchestrates the repo and side effects (NATS publish). It does *not* know about HTTP.
- **Handler** owns request parsing, status codes, and authorization. No DB access.

This shape is the template every future service should follow.

## 2.1.1 Driver client — Flutter (mobile/apps/driver) ✅

The driver is mobile-only — there is **no web driver SPA** (the legacy
`web/driver` React app was retired). Bob/Joe run the Flutter app on
iPhone simulators, Peter on an Android emulator. Shared auth + theme
live in the `truck_work_core` Dart package under `mobile/packages/core`.

Key behaviours:

- **Server-side scoping.** The Flutter API client never passes
  `driver_id`. dispatch-svc rewrites the filter to `claims.sub`
  whenever the only role is `driver`; ticket-svc does the same.
- **State machine via milestone buttons.** `trip_controller.dart`
  walks the driver through `accepted → en_route → on_site →
  en_route_dropoff → completed` one button at a time. The legacy
  next-status dropdown is gone.
- **Photo gate.** Closing a ticket requires ≥2 photos (pickup + dropoff).
  `image_picker` opens the device camera; gallery is the fallback on
  simulators that don't expose one.
- **Live GPS.** `location_tracker.dart` streams pings to
  tracking-svc `/tracking/ping` while the trip is active, also in the
  background: a foreground service with a notification on Android, the
  `location` background mode and indicator on iOS. Pings made offline
  are not queued (FR.md MOB-02).
- **Sign-in.** AppAuth with PKCE and `offline_access`; the access token is
  renewed from the refresh token, so users need the `offline_access` role.
  TLS is skipped only for an `http://` issuer.
- **Offline queue and problems.** Trip steps, notes, photos, ticket
  completion and problem reports are queued per driver and replayed in
  order per job.
- **Notes mid-trip.** A new PATCH `/tickets/{id}` endpoint persists
  driver notes without closing the ticket — the textbox saves on
  demand rather than only on `/complete`.

### Driver flow (admin offers → driver accepts → driver delivers)

```mermaid
sequenceDiagram
  autonumber
  participant Adm as Admin (web/admin)
  participant D as dispatch-svc
  participant J as JetStream
  participant T as ticket-svc
  participant Drv as Driver (mobile/apps/driver)
  participant M as MinIO

  Adm->>D: POST /jobs/{id}/assign {driver_id: bob}
  D-->>Adm: job(status=offered)
  Drv->>D: GET /jobs (Bearer bob)
  D->>D: filter driver_id = claims.sub (=bob)
  D-->>Drv: [offered job ...]
  Drv->>D: POST /jobs/{id}/accept
  D->>J: jobs.assigned
  J->>T: deliver
  T->>T: create ticket(job_id, driver_id=bob)
  T->>J: tickets.created

  Drv->>D: POST /jobs/{id}/status {status: en_route}
  D->>J: jobs.status_changed
  Drv->>T: GET /tickets (Bearer bob)
  T-->>Drv: [ticket ...]
  Drv->>T: POST /tickets/{id}/photo (multipart)
  T->>M: PutObject
  Drv->>T: POST /tickets/{id}/complete {notes}
  T->>J: tickets.completed
```

---

## 2.1 ticket-svc internal layout ✅

```mermaid
flowchart TB
  Main["cmd/ticket-svc/main.go"]
  Cfg["internal/config<br/>env loader"]
  Store["internal/store<br/>embedded migrations"]
  TRepo["internal/tickets/Repo<br/>SQL"]
  TSvc["internal/tickets/Service<br/>tx + events + objstore"]
  THTTP["internal/tickets/Handler<br/>multipart + RBAC"]
  TCons["internal/tickets/Consumer<br/>JetStream pull on jobs.assigned"]
  Obj["pkg/objstore (MinIO)"]

  Main --> Cfg
  Main --> Store
  Main --> TRepo
  Main --> TSvc
  Main --> THTTP
  Main --> TCons
  TSvc --> TRepo
  TSvc --> Obj
  THTTP --> TSvc
  TCons --> TSvc
```

The shape mirrors dispatch-svc with two additions:

- A **JetStream consumer** is started at boot (`Consumer.Run`). It owns a durable named `ticket-svc-jobs-assigned`, filters subject `jobs.assigned`, ack policy `AckExplicit`. Failures are NAK'd so JetStream redelivers.
- The **Service** holds an `objstore.Client` and is the only layer that touches MinIO. The handler uses `Service.ObjectStore()` for upload + presign; the repo never sees object bytes.

## 2.2 web/admin internal layout ✅

```mermaid
flowchart TB
  Main["src/main.tsx"]
  App["src/App.tsx<br/>routes"]
  Layout["components/Layout.tsx<br/>nav + token UI"]
  Token["auth/token.ts<br/>localStorage + listeners"]
  Client["api/client.ts<br/>fetch wrapper"]
  Disp["api/dispatch.ts"]
  Tix["api/tickets.ts"]
  Pages["pages/<br/>Dashboard, Jobs*, Tickets*"]

  Main --> App
  App --> Layout
  App --> Pages
  Layout --> Token
  Pages --> Disp
  Pages --> Tix
  Disp --> Client
  Tix --> Client
  Client --> Token
```

- **TanStack Query** caches every list/detail under a stable key (`['jobs']`, `['job', id]`, `['tickets']`, `['ticket', id]`); mutations invalidate the right keys so the UI auto-refreshes.
- **Gateway-direct fetches** — both SPAs target the api-gateway origin (`VITE_GATEWAY_URL`, default `http://localhost:8090`) and send `credentials: 'include'` on every request so the HttpOnly session cookie set by `/oauth/callback` rides along cross-origin same-site. The Vite proxy still exists but is no longer in the request path.
- **Session module** (`auth/session.ts`) exposes `useSession()`, `loginRedirect(returnTo)`, and `logoutRedirect(returnTo)`. `useSession` first checks the `tokenStore` bearer (decodes JWT or recognises `truckwork-dev-*` literals client-side for dev shortcuts) and falls back to `GET /oauth/me`. The fetch wrapper still sends an `Authorization: Bearer …` header when the store has one, so the gateway's `SessionMiddleware` lets bearer callers (mobile, curl, dev-login) win over the cookie.
- **Ended sessions.** A `401` on a cookie request makes the session module ask `/oauth/me` once; if that also says `401`, the page is replaced by a sign-in prompt, which stops its polling. Any other failure of `/oauth/me` leaves the user signed in.
- **Errors** flow as `ApiError(status, message)` from the wrapper, are shown by `ErrorBox`, and never silently swallowed.

### End-to-end flow exercised by the UI

```mermaid
sequenceDiagram
  autonumber
  participant U as Operator
  participant A as web/admin
  participant V as Vite dev proxy
  participant D as dispatch-svc
  participant J as JetStream
  participant T as ticket-svc
  participant M as MinIO

  U->>A: New job form → submit
  A->>V: POST /api/dispatch/jobs
  V->>D: POST /jobs
  D-->>V: 201 Job
  V-->>A: Job
  D->>J: publish jobs.created

  U->>A: Assign driver
  A->>V: POST /api/dispatch/jobs/{id}/assign
  V->>D: POST /jobs/{id}/assign
  D-->>V: Job (assigned)
  D->>J: publish jobs.assigned
  J->>T: deliver jobs.assigned
  T->>T: ticket created (idempotent)
  T->>J: publish tickets.created

  U->>A: Open ticket detail
  A->>V: GET /api/tickets/tickets/{id}
  V->>T: GET /tickets/{id}
  T-->>V: {ticket, photo_urls}
  V-->>A: {ticket, photo_urls}

  U->>A: Upload photo
  A->>V: POST /api/tickets/tickets/{id}/photo (multipart)
  V->>T: POST /tickets/{id}/photo
  T->>M: PutObject
  M-->>T: ok
  T-->>V: 200 + key
  V-->>A: refresh
```

---

## 2.3 tracking-svc internal layout ✅

```mermaid
flowchart TB
  Main["cmd/tracking-svc/main.go"]
  Cfg["internal/config"]
  Store["internal/store<br/>embedded migrations<br/>(0001_tracking)"]
  Repo["internal/tracking/Repo ✅"]
  Svc["internal/tracking/Service ✅<br/>persist + publish tracking.pinged"]
  H["internal/tracking/Handler ✅"]
  Pub["pkg/events.Publisher → JetStream TRACKING"]

  Main --> Cfg
  Main --> Store
  Main --> Repo
  Main --> Svc
  Main --> H
  Svc --> Repo
  Svc --> Pub
  H --> Svc
```

Routes (all ✅): `POST /tracking/ping` (driver), `GET /tracking/live` (admin map), `GET /tracking/history/{id}` (per-job timeline), `GET /tracking/eta/{id}` (arrival time: OSRM when `OSRM_BASE_URL` is set, else straight line x 1.3 at 45 km/h; cached 30 s; stale after 5 min), plus `POST/GET/DELETE /tracking/geofences` for admin polygon authoring. The handler validates and forwards to `Service.Ping`, which inside one transaction writes the row, enqueues `tracking.pinged`, and runs `detectGeofences` — diffs the new point's containment against the `driver_zone_state` row from the previous ping, emits `tracking.geofence_entered` / `tracking.geofence_exited` for each transition, upserts state. The admin **LiveMap** ✅ (MapLibre + OSM) polls `/tracking/live` to render trucks.

## 2.4 truck-svc internal layout ✅

```mermaid
flowchart TB
  Main["cmd/truck-svc/main.go"]
  Cfg["internal/config"]
  Store["internal/store<br/>embedded migrations<br/>(0001_trucks, 0002_seed_trucks,<br/>0003_truck_inspections, 0004_truck_outbox)"]
  TR["internal/truck/Repo ✅"]
  TS["internal/truck/Service ✅"]
  TH["internal/truck/Handler ✅"]

  Main --> Cfg
  Main --> Store
  Main --> TR
  Main --> TS
  Main --> TH
  TS --> TR
  TH --> TS
```

Routes (all ✅): `GET /trucks`, `POST /trucks`, `GET /trucks/{id}`, `POST /trucks/{id}/status`, `PUT /trucks/{id}/driver`, `GET /trucks/mine`, `POST` and `GET /trucks/{id}/inspections`. An unsafe inspection sets `maintenance` and writes `trucks.defect_reported` to the outbox in the same transaction. Linking trucks to job assignments (e.g. consume `jobs.assigned`, set `in_use`) is 📋 planned.

## 2.5 invoice-svc internal layout ✅

```mermaid
flowchart TB
  Main["cmd/invoice-svc/main.go"]
  Cfg["internal/config"]
  Store["internal/store<br/>embedded migrations<br/>(0001_invoices, 0002_invoice_job_unique)"]
  IR["internal/invoice/Repo ✅"]
  IS["internal/invoice/Service ✅"]
  IH["internal/invoice/Handler ✅"]
  IC["internal/invoice/Consumer ✅<br/>durable: invoice-svc-jobs-completed"]
  PDF["internal/invoice/pdf.go ✅<br/>PDF rendering"]

  Main --> Cfg
  Main --> Store
  Main --> IR
  Main --> IS
  Main --> IH
  Main --> IC
  IS --> IR
  IS --> PDF
  IH --> IS
  IC --> IS
```

Routes (all ✅; payment routes in §2.6.1): `GET/POST /invoices`, `GET /invoices/{id}`, `GET /invoices/{id}/pdf`, `GET /invoices/export/csv`. Invoices can be manually created from the admin UI **and** are auto-created by the `jobs.completed` NATS consumer. A `UNIQUE(job_id)` constraint (`0002_invoice_job_unique.sql`) makes the consumer idempotent — replays of `jobs.completed` hit the constraint and the service treats it as a no-op.

## 2.6 payout-svc internal layout ✅

```mermaid
flowchart TB
  Main["cmd/payout-svc/main.go"]
  Cfg["internal/config"]
  Store["internal/store<br/>embedded migrations<br/>(0001_payouts, 0002_payout_job_unique)"]
  PR["internal/payout/Repo ✅"]
  PS["internal/payout/Service ✅"]
  PH["internal/payout/Handler ✅<br/>driver-scoped GET /payouts"]
  PC["internal/payout/Consumer ✅<br/>durable: payout-svc-jobs-completed"]

  Main --> Cfg
  Main --> Store
  Main --> PR
  Main --> PS
  Main --> PH
  Main --> PC
  PS --> PR
  PH --> PS
  PC --> PS
```

Routes: `GET /payouts` (admin/dispatcher sees all; driver sees own only — `filter.DriverID` rewritten to `claims.sub`), `GET /payouts/{id}` (driver gets 404 if `payout.DriverID != claims.sub`). Payouts are auto-created by the `jobs.completed` consumer via `Service.CreateFromJob`; `UNIQUE(job_id)` ensures idempotency.

Settlement statements count their days in `SETTLEMENT_TIMEZONE` (default `UTC`).

## 2.6.1 Payments (`pkg/payments`) ✅ simulated only

`PAYMENT_PROVIDER=none` (default) or `sim` (`tools/bank-sim`; needs `INSECURE_ALLOW_SIM_BANK=true`). `payments.Provider` is the seam for another provider; none exists. invoice-svc and payout-svc each run one `payments.Engine`, adapted by `PaymentSubject` in the service (lock the record, set its status, publish).

```mermaid
sequenceDiagram
  participant C as Caller
  participant S as invoice-svc / payout-svc
  participant DB as Postgres
  participant B as bank-sim (SIMULATED)
  C->>S: POST .../{id}/pay
  S->>DB: tx: lock record, insert attempt, status=processing
  S->>B: POST /v1/transfers (Idempotency-Key = attempt)
  Note over S,DB: no transaction is open during this call
  S->>DB: tx: store transfer id
  B-->>S: webhook transfer.settled (signed)
  S->>DB: tx: lock record and attempt, settled, paid, outbox event
```

- Response, webhook and poll all go through `Engine.Apply`: it locks the record, then the attempt, and only moves forward (`processing` to `settled` or `failed`, `settled` to `returned`). That makes order irrelevant and publishes each event once.
- A partial unique index allows one `processing` or `settled` attempt per record. A new attempt is a new row and a new key; a retry of the same attempt reuses its key.
- The amount is read from the record under the lock and converted to cents once.
- The poller sends attempts the bank may never have received and asks about the others every `PAYMENT_POLL_INTERVAL`; settled ones, for 30 days, ten times less often, to catch a late return.
- Only a `400` or `404` from the bank fails an attempt without a transfer (`provider_unavailable`); anything else leaves it `processing`.
- With a provider, a payout for a job starts only once `payout_job_drivers.completed` is set for its driver (else `409`; `payable` false, `awaiting_completion` true for staff). Jobs completed before that was stored are marked by migration `0009_payout_completed_backfill` (from draft payouts and the audit log) and by the durable consumer `payout-svc-jobs-completion`, which re-reads the retained `jobs.completed` events. A job completed longer ago than the stream keeps, whose payout was entered by hand before completion, stays unmarked.
- A payout that is `processing` or `paid` stays with its driver. If another driver completed the job meanwhile, it moves to them as a draft once it is unpaid again (failure, or reopen after a return). `payout_job_drivers.completed` records that.
- Webhook: `POST /internal/bank/webhook`, HMAC over the raw body, 5 minute tolerance, deduplicated by `event_id` in `invoice_payment_events` / `payout_payment_events`. The gateway never proxies `/internal/`.

Tables `invoice_payments`, `payout_payments` (migrations `0006_invoice_payments`, `0008_payout_payments`, `0009_payout_completed_backfill`): `id, subject_id, provider_transfer_id unique, amount_cents, state, prev_status, party_id, failure_code, idempotency_key unique, client_key, created_at, updated_at, next_check_at`. Record statuses gain `processing` and `payment_returned`.

## 2.7 notification-svc internal layout ✅

```mermaid
flowchart TB
  Main["cmd/notification-svc/main.go"]
  Cfg["internal/config"]
  Store["internal/store<br/>notification_log"]
  NP["internal/notification/Processor<br/>jobs.created, invoices.created, invoices.paid,<br/>payouts.paid, payments.returned"]
  Contacts["HTTPContacts<br/>dispatch-svc /internal/contacts/{sub}"]
  Router["pkg/notify.Router<br/>SMTP, Twilio, FCM, Log"]

  Main --> Cfg
  Main --> Store
  Main --> NP
  NP --> Store
  NP --> Contacts
  NP --> Router
```

The processor sends a message for a new job, for an invoice once it has an amount (`invoices.created` with `amount` above 0) for a paid payout, a receipt for a paid invoice (`invoices.paid`), and a notice to `STAFF_EMAIL` for a returned payment (`payments.returned`). A channel without credentials falls back to the log provider. See FR.md BUG-06 (redelivery can send twice) and BUG-08 (push).

---

## 3. Data model

### 3.1 Jobs (dispatch-svc) ✅

```mermaid
erDiagram
  JOBS {
    UUID id PK
    UUID customer_id
    UUID driver_id
    TEXT status
    TEXT pickup
    TEXT dropoff
    TIMESTAMPTZ scheduled_at
    TIMESTAMPTZ offered_at "null unless offered"
    TIMESTAMPTZ offer_expires_at "null unless offered, or no expiry"
    TIMESTAMPTZ created_at
    TIMESTAMPTZ updated_at
  }
  JOB_EVENTS {
    BIGSERIAL id PK
    UUID job_id FK
    TEXT from_status "empty on creation"
    TEXT to_status
    TEXT actor_sub
    TEXT actor_role "staff, driver, system"
    UUID driver_id
    TEXT reason
    TEXT note
    TIMESTAMPTZ at
  }
  DRIVERS {
    UUID id PK
    TEXT name
    TEXT status
    BOOLEAN on_duty "default true"
    TIMESTAMPTZ duty_changed_at
  }
  BOOKING_REQUESTS {
    UUID id PK
    UUID customer_id FK
    TEXT pickup
    TEXT dropoff
    TEXT material
    TEXT notes
    TIMESTAMPTZ requested_at_time "JSON: requested_for"
    TEXT status "pending, approved, declined, withdrawn"
    TEXT decline_reason
    UUID job_id "UNIQUE, set on approval"
    TIMESTAMPTZ decided_at
    TEXT decided_by
  }
  JOBS ||--o{ JOB_EVENTS : has
  JOBS |o--o| BOOKING_REQUESTS : "created from"
  SCHEMA_MIGRATIONS {
    TEXT version PK
    TIMESTAMPTZ applied_at
  }
```

- `status` is constrained by a CHECK to `pending | assigned | offered | accepted | rejected | en_route | on_site | en_route_dropoff | completed | cancelled` (migration `0006_en_route_dropoff.sql` adds the explicit second-leg state).
- Indexes: `jobs_status_idx`, `jobs_driver_idx` (partial, where `driver_id IS NOT NULL`), `jobs_customer_idx`.
- `customer_id` and `driver_id` reference identities issued by Keycloak; intentionally **not** FKs because the dispatch-svc Postgres schema does not own those tables.

### 3.2 Status transitions

```mermaid
stateDiagram-v2
  [*] --> pending: POST /jobs
  pending --> offered: POST /jobs/{id}/assign
  pending --> cancelled: POST /jobs/{id}/status
  offered --> accepted: POST /jobs/{id}/accept
  offered --> rejected: POST /jobs/{id}/reject
  accepted --> en_route: driver "Start driving to pickup"
  accepted --> cancelled: dispatcher/admin
  en_route --> on_site: driver "Arrived at pickup"
  on_site --> en_route_dropoff: driver "Start driving to dropoff"
  on_site --> completed: driver (shortcut — no second leg)
  en_route_dropoff --> completed: driver "Complete trip"
  offered --> pending: offer expired (sweeper only)
  rejected --> offered: POST /jobs/{id}/assign
  rejected --> cancelled: dispatcher/admin
  completed --> [*]
  cancelled --> [*]
```

The service **enforces** transition legality server-side: `validTransition` (`internal/jobs/jobs.go`) is checked inside `UpdateStatusTx` under the `SELECT … FOR UPDATE` row lock, so an illegal edge returns `ErrInvalidTransition` → HTTP 409 and never publishes a `jobs.status_changed` event. The full legal/illegal matrix is locked down by `internal/jobs/domain_test.go`.

- **Same status.** A request for the current status returns the job and writes no event and no timeline row.
- **Accepted.** `POST /jobs/{id}/status` with `accepted` goes through the accept path, so it also publishes `jobs.assigned`.
- **Timeline.** Every transition, including creation, offer and expiry, inserts a `job_events` row in the same transaction. Existing jobs were not backfilled.
- **Offer expiry.** `OFFER_TTL` (default 15 m, 0 = off) sets `offer_expires_at`. Accepting after it is 409 whether or not the sweeper has run. The sweeper runs every 30 s (or TTL/4 if shorter), locks due rows with `FOR UPDATE SKIP LOCKED` so replicas do not collide, and returns them to `pending` with no driver.
- **Repeat offer.** Assigning the driver who already holds the unexpired offer changes and publishes nothing.

### 3.2.1 Orders, incidents, waiting time, reassignment ✅

- **Orders.** `orders` holds the haul and `loads_ordered`; each load is a job with `order_id`, `load_number`, `material`. The transaction that ends an order's last open load closes it: `completed` if any load was delivered, else `cancelled`. Lock order is jobs, then orders.
- **Schedules.** `order_schedules` is checked every `ORDER_SCHEDULE_INTERVAL`. `UNIQUE(schedule_id, run_date)` makes a run happen once across restarts and replicas. A local time skipped by daylight saving moves forward; a repeated one runs once.
- **Incidents.** `job_incidents`; photos are stored in MinIO under `incidents/{job_id}/`. Reporting never changes the job status.
- **Waiting time.** Computed from the `on_site` intervals in `job_events`; billable minutes round up, cents round half up. The customer figure adds up every visit; the driver figure only the completing driver's, with the free allowance applied to their own time. `jobs.completed` carries the result; invoice-svc and payout-svc keep it as a suggestion shown to staff only and never change an amount.
- **Reassignment.** The job returns to `offered` for the new driver and `jobs.unassigned` is published at once. `seq` (the `job_events.id` of the transition) orders `jobs.assigned`, `jobs.unassigned` and `jobs.status_changed`: consumers apply an event only if its `seq` is not older than the stored one, so a redelivery cannot give access back. ticket-svc keeps the one ticket (a completed ticket stays with its driver); payout-svc keeps the one payout, hides it from the removed driver, refuses to pay it while reassigned, and gives it to the driver who completes. A paid payout is not changed.
- **Clients.** The admin app has the orders, problems, reassignment and suggestion screens; the customer web and mobile apps show order progress and the arrival time and never receive incidents or suggested charges. The driver app queues problem reports in a lane of their own per job, so a refused trip step does not hold them back; a refusal for a job that is no longer the driver's says so. The apps poll on timers and have no lifecycle handling: on the iOS simulator requests stopped because the system suspended the app.
- **Driver positions.** dispatch-svc keeps the latest position per driver from `tracking.pinged`; suggestions ignore positions older than 30 minutes.

### 3.3 Tickets (ticket-svc) ✅

```mermaid
erDiagram
  TICKETS {
    UUID id PK
    UUID job_id "UNIQUE"
    UUID driver_id
    TEXT status
    TEXT notes
    TEXT_ARRAY photo_keys
    TIMESTAMPTZ created_at
    TIMESTAMPTZ updated_at
    TIMESTAMPTZ completed_at
  }
  TICKET_PHOTO_UPLOADS {
    UUID ticket_id PK
    UUID key PK "Idempotency-Key"
    TEXT object_key
  }
```

- `status` CHECK: `pending | in_progress | completed`. A second completion is 409 and emits nothing.
- `ticket_photo_uploads` makes a photo upload repeatable: the claim and the append share one transaction.
- `photo_urls` are gateway-rooted paths (`/api/tickets/tickets/{id}/photos/{index}`); no request header goes into them.
- `job_id` is `UNIQUE` so the JetStream consumer is naturally idempotent — replays of the same `jobs.assigned` collide on the index and the repo returns `ErrAlreadyExists`, which the service treats as a no-op.
- `photo_keys TEXT[]` stores MinIO object keys; the photo bytes never enter Postgres. Photo bytes are served back through the proxy route `/tickets/{id}/photos/{index}` ✅, which streams from MinIO via `objstore.Client.Get` so clients only need a single Keycloak-protected origin. Presigning (`PresignGet`, 15 min TTL) is still available for any future direct-fetch flow.

```mermaid
stateDiagram-v2
  [*] --> pending: jobs.assigned consumer
  pending --> in_progress: first photo uploaded
  in_progress --> completed: POST /tickets/{id}/complete
  pending --> completed: complete with no photos (allowed)
  completed --> [*]
```

### 3.4 Migrations

Each service has an `internal/store` package whose only job is to embed its `migrations/*.sql` and call `pkg/migrate.Run`. The shared runner:

1. Ensures `schema_migrations(version, applied_at)`.
2. Reads `migrations/*.sql` from the supplied `fs.FS`, sorted lexicographically.
3. Each unapplied file runs in its own transaction, then a row is inserted into `schema_migrations`.

All services share the **same** `schema_migrations` table because they currently share the `truckwork` database, so a file name must be unique across services. Two pairs in payout-svc and ticket-svc are not (identical content, so harmless today; FR.md BUG-20).

Some migrations read another service's tables. `migrate.Await` holds them until those tables exist (polling, at most two minutes): ticket-svc waits for `jobs`, and tracking-svc, when upgrading, waits for `job_events` before its backfill.

Migrations are **forward-only**. No down migrations; rollbacks are by writing a new migration. This is intentional for an MVP — when the catalog grows, swap in `golang-migrate` without changing call sites.

---

### 3.5 Stage 3 records: inspections, messages, reviews, expenses ✅

| Table | Service | Notes |
|-------|---------|-------|
| `truck_inspections` | truck | checklist items as JSON; unique per driver and `Idempotency-Key` |
| `job_messages`, `job_message_reads`, `jobs.driver_since` | dispatch | a driver reads messages from `driver_since` on; no events, no audit of text |
| `tickets.review_status` and dispute columns | ticket | `confirm` / `dispute` by the owner, `resolve` by staff, under a row lock |
| `invoice_job_holds` | invoice | keyed by job, so events may arrive early, late or twice; a resolved hold never reopens |
| `expenses`, `payout_cancelled_jobs`, `settlement_adjustments`, `payouts.kind` | payout | one `job` payout per job; `expenses` payouts are extra |

**Invoice hold.** The dispute consumer locks the invoice row before it writes the hold; `SetAmount` and the payment start read the hold in a statement after taking the same lock. So a dispute and a payment happen one after the other: a payment that started first runs to its end, and nothing starts after the hold is recorded.

**Expense placement.** An approved expense carries at most one `payout_id`. Changes take a per-job advisory lock, then the job's payout rows `FOR UPDATE`. A payment start locks its payout row and then sums the expenses, which fixes the amount; only draft and pending payouts gain or lose expenses. After a reassignment, cancellation or completion, `settleExpenses` moves unsent expenses to the job payout or to an `expenses` payout of the driver who spent the money.

---

## 4. HTTP layer

### 4.1 Routing tree (`go 1.22+` mux patterns)

```
GET  /healthz                        → liveness (200 ok)
GET  /metrics                        → Prometheus exposition
GET  /jobs                           → list (filter: status, driver_id; rows carry customer_name, driver_name)
POST /jobs                           → create
GET  /jobs/{id}                      → fetch (with customer_name, driver_name)
POST /jobs/{id}/assign               → offer job to driver
POST /jobs/{id}/accept               → accept offered job
POST /jobs/{id}/reject               → reject offered job (optional reason, note)
GET  /jobs/{id}/timeline             → transitions, filtered by role
GET|PUT /drivers/me[/duty]           → the driver's own record and duty
PUT  /drivers/{id}/duty              → staff sets duty
POST|GET /booking-requests[/{id}]    → customer requests a haul
POST /booking-requests/{id}/approve|decline|withdraw
POST /jobs/{id}/status               → transition status
POST /jobs/{id}/reassign             → move a job under way to another driver
GET  /jobs/{id}/detention|suggested-drivers
POST|GET /jobs/{id}/incidents, GET /incidents[/{id}/photo], POST /incidents/{id}/resolve
POST|GET /orders[/{id}], POST /orders/{id}/cancel
POST|GET /order-schedules, POST /order-schedules/{id}/pause|resume
```

### 4.2 Middleware chain

`/jobs*` routes are wrapped, outside-in:

```
metrics.Middleware("/jobs")
  └─ auth.Verifier.Middleware    (skipped if OIDC unreachable at boot)
      └─ roleGuard(roles…)       (per-handler)
          └─ handler             (parsing → service → JSON response)
```

- `metrics.Middleware` is the outermost wrapper so it observes 401/403 responses too.
- `auth.Verifier` parses the bearer token, runs OIDC verification, decodes `Claims`, and stores them in `context.Context`.
- `roleGuard` reads claims from context. If no claims are present (dev mode without Keycloak), it lets the request through unchanged — production deployments must always have a verifier configured.
- Drivers are scoped at the handler layer:
  - `GET /jobs` rewrites `driver_id` to `claims.sub` if the caller is *only* a driver.
  - `POST /jobs/{id}/accept` and `POST /jobs/{id}/reject` verify the offer belongs to the driver.
  - `POST /jobs/{id}/status` restricts targets to `en_route|on_site|en_route_dropoff|completed` for drivers; the service-level `validTransition()` enforces the FSM regardless of caller role.

### 4.3 Request flow — create job

```mermaid
sequenceDiagram
  autonumber
  participant C as Client (Admin/Dispatcher)
  participant KC as Keycloak
  participant H as dispatch-svc HTTP
  participant S as jobs.Service
  participant R as jobs.Repo
  participant PG as Postgres
  participant J as JetStream (jobs.created)

  C->>KC: OIDC token request
  KC-->>C: id_token (JWT)
  C->>H: POST /jobs (Bearer JWT)
  H->>H: verifier.Middleware → claims
  H->>H: roleGuard(dispatcher|admin)
  H->>S: Create(input)
  S->>R: INSERT INTO jobs ...
  R-->>S: Job{id, created_at, ...}
  S-->>J: Publish jobs.created (envelope)
  S-->>H: Job
  H-->>C: 201 + JSON
```

### 4.4 Request flow — driver advances status

```mermaid
sequenceDiagram
  autonumber
  participant D as Driver app
  participant H as dispatch-svc HTTP
  participant S as jobs.Service
  participant R as jobs.Repo
  participant PG as Postgres
  participant J as JetStream (jobs.status_changed)

  D->>H: POST /jobs/{id}/status {status: en_route}
  H->>H: roleGuard(driver|dispatcher|admin)
  H->>H: driver-only target check
  H->>S: UpdateStatus(id, en_route)
  S->>R: BEGIN, then SELECT ... FOR UPDATE
  R->>PG: lock row, read current status
  PG-->>R: from=assigned
  R->>PG: UPDATE jobs SET status=...
  PG-->>R: row
  R-->>S: from=assigned, job{...}
  S-->>J: jobs.status_changed{from,to}
  S-->>H: Job
  H-->>D: 200 + JSON
```

The `SELECT … FOR UPDATE` matters: two concurrent transitions on the same job would otherwise both observe the same `from` and double-publish. The lock is released on commit.

### 4.5 Request flow — ticket-svc photo upload

```mermaid
sequenceDiagram
  autonumber
  participant D as Driver app
  participant H as ticket-svc HTTP
  participant S as tickets.Service
  participant M as MinIO
  participant R as tickets.Repo
  participant PG as Postgres

  D->>H: POST /tickets/{id}/photo (multipart "photo")
  H->>H: roleGuard(driver|dispatcher|admin)
  H->>H: parse multipart, build key tickets/{id}/{uuid}.{ext}
  H->>M: PutObject(bucket=tickets, key, body, content-type)
  M-->>H: 200
  H->>S: AppendPhoto(id, key)
  S->>R: UPDATE photo_keys = array_append(...), status: pending→in_progress
  R->>PG: row
  PG-->>R: updated
  R-->>S: Ticket
  S-->>H: Ticket
  H-->>D: 200 + {ticket, key}
```

`GET /tickets/{id}` walks `photo_keys` and returns proxy URLs of the form `/tickets/{id}/photos/{index}`. `GET /tickets/{id}/photos/{index}` ✅ streams the underlying object from MinIO (`objstore.Client.Get`) back to the client with the original content-type and size. The MinIO bucket is never public, and presigning is still available via `objstore.Client.PresignGet` for any future direct-fetch flow.

The proxy approach was preferred over presigned URLs for the mobile and SPA clients because it keeps photo access behind the same Keycloak-protected origin as the rest of the ticket payload, removes the need for clients to cope with separate presign expirations, and lets the service add per-ticket RBAC (driver scoping) on top of object retrieval if/when needed.

### 4.4 `PATCH /tickets/{id}` — notes mid-trip ✅

Drivers can checkpoint their notes any time during the trip via `PATCH /tickets/{id}` with body `{"notes": "…"}`. This was added because the original flow only persisted notes through `POST /complete`, so anything typed earlier was lost on app restart or screen navigation.

- Repo `UpdateNotes()` overwrites the `notes` column without touching `status`.
- `/complete` still accepts notes too; its `notes = COALESCE(NULLIF($2,''), notes)` pattern means a final close with empty notes preserves whatever the driver PATCHed earlier.
- Auth: driver / dispatcher / admin (same `callerOwns()` check as `/complete`).

---

## 5. NATS contracts

### 5.1 Streams

| Stream | Subjects | Retention | Storage | Max age | Status |
|--------|----------|-----------|---------|---------|:------:|
| `JOBS` | `jobs.>` | Limits | File | 30 days | ✅ |
| `TICKETS` | `tickets.>` | Limits | File | 30 days | ✅ |
| `TRACKING` | `tracking.>` | Limits | File | 7 days | ✅ |
| `INVOICES` | `invoices.>` | Limits | File | 30 days | ✅ |
| `PAYOUTS` | `payouts.>` | Limits | File | 30 days | ✅ |
| `BOOKINGS` | `bookings.>` | Limits | File | 30 days | ✅ |
| `PAYMENTS` | `payments.>` | Limits | File | 30 days | ✅ |
| `TRUCKS` | `trucks.>` | Limits | File | 30 days | ✅ |

Streams are created with `CreateOrUpdateStream` so re-running a service on a fresh JetStream is idempotent and config drift is corrected on boot.

### 5.2 Envelope

Every message is a JSON CloudEvents-flavored envelope:

```json
{
  "id":          "uuid",
  "type":        "jobs.created",
  "source":      "dispatch-svc",
  "time":        "2026-05-02T12:34:56Z",
  "specversion": "1.0",
  "data":        { ...payload... }
}
```

`type` equals the NATS subject so consumers can route on either field.

### 5.3 Subjects and payloads

| Subject | Producer | Payload | Status |
|---------|----------|---------|:------:|
| `jobs.created` | dispatch-svc | `{job_id, customer_id, pickup, dropoff, scheduled_at, order_id?, load_number?, loads_ordered?}`; one SMS per order, not per load | ✅ |
| `jobs.assigned` | dispatch-svc | `{job_id, driver_id, seq, ...}` after driver acceptance | ✅ |
| `jobs.unassigned` | dispatch-svc | `{job_id, driver_id, seq}`; the job was moved away from this driver | ✅ |
| `jobs.status_changed` | dispatch-svc | `{job_id, from, to, reason?, driver_id?, customer_id?, seq}` | ✅ |
| `jobs.offered` | dispatch-svc | `{job_id, driver_id, customer_id, pickup, dropoff, scheduled_at, expires_at?}` | ✅ |
| `bookings.requested` | dispatch-svc | `{booking_request_id, customer_id, pickup, dropoff, requested_for}` | ✅ |
| `bookings.declined` | dispatch-svc | `{booking_request_id, customer_id, reason}` | ✅ |
| `jobs.completed` | dispatch-svc | `{job_id, driver_id, customer_id, seq, detention_minutes?, detention_customer_cents?, detention_driver_minutes?, detention_driver_cents?}` published when status transitions to `completed` | ✅ |
| `tickets.created` | ticket-svc | `{ticket_id, job_id, driver_id}` | ✅ |
| `tickets.completed` | ticket-svc | `{ticket_id, job_id, driver_id, photo_keys[]}` | ✅ |
| `tickets.disputed` | ticket-svc | `{ticket_id, job_id, customer_id, at}`; no reason text | ✅ |
| `tickets.dispute_resolved` | ticket-svc | `{ticket_id, job_id, customer_id, outcome, at}`; no note | ✅ |
| `trucks.defect_reported` | truck-svc | `{inspection_id, truck_id, truck_name, driver_id, failed_codes[], at}` | ✅ |
| `tracking.pinged` | tracking-svc | `{location_id, job_id, driver_id, lat, lng, accuracy, heading, speed, pinged_at}` | ✅ |
| `invoices.created` | invoice-svc | `{invoice_id, job_id, customer_id, amount}`; `amount` is 0 for a draft, and it is published again when the draft first gets an amount | ✅ |
| `payouts.paid` | payout-svc | `{payout_id, job_id, driver_id, amount, expenses_cents?}`; `amount` is what was paid, expenses included | ✅ |
| `invoices.paid` | invoice-svc | `{invoice_id, customer_id, amount, amount_cents, paid_at}`; once, when the transfer settles | ✅ |
| `payments.returned` | invoice-svc, payout-svc | `{payment_id, kind, subject_id, party_id, amount_cents}` | ✅ |

### 5.4 Expected consumers

```mermaid
flowchart LR
  J[[JetStream]]
  J -- "jobs.assigned, jobs.unassigned" --> T[ticket-svc]
  J -- "jobs.created, assigned, unassigned, status_changed" --> Trk[tracking-svc]
  J -- tracking.pinged --> D[dispatch-svc]
  J -- "jobs.completed, tickets.disputed, tickets.dispute_resolved" --> Inv[invoice-svc]
  J -- "jobs.assigned, unassigned, completed, status_changed" --> Pay[payout-svc]
  J -- "jobs.created, jobs.offered, bookings.declined, invoices.created, invoices.paid, payouts.paid, payments.returned, trucks.defect_reported, tickets.disputed" --> N[notification-svc]
```

Consumers use `AckExplicit`.

Consumers are **durable** (named) JetStream consumers with `AckExplicit` policy and `DeliverAll` replay, so a restart picks up missed events. Each consumer's at-least-once delivery means handlers must be idempotent — ticket-svc relies on the `tickets.job_id` UNIQUE constraint; future consumers can dedupe on `envelope.id` if their write isn't naturally idempotent.

### 5.5 Consumer flow — ticket-svc on jobs.assigned

```mermaid
sequenceDiagram
  autonumber
  participant D as dispatch-svc
  participant J as JetStream stream JOBS
  participant C as ticket-svc.Consumer
  participant S as tickets.Service
  participant R as tickets.Repo
  participant PG as Postgres
  participant T as JetStream stream TICKETS

  D->>J: publish jobs.assigned (envelope)
  J-->>C: deliver msg (durable: ticket-svc-jobs-assigned)
  C->>C: parse envelope + payload
  C->>S: EnsureForAssignedJob(jobID, driverID)
  S->>R: INSERT ... ON CONFLICT (job_id) DO NOTHING
  alt new row
    R-->>S: Ticket{...}
    S-->>T: publish tickets.created
    S-->>C: created=true
  else duplicate (replay or double-assign)
    R-->>S: ErrAlreadyExists
    S-->>C: created=false (no publish)
  end
  C-->>J: Ack
```

If the handler returns an error before Ack, the message is NAK'd and JetStream redelivers per `AckWait` (30s). The `ON CONFLICT DO NOTHING` clause is what makes redelivery safe.

---

## 6. Authentication and authorization

### 6.1 Token verification

```mermaid
sequenceDiagram
  participant Svc as Service boot
  participant KC as Keycloak
  Svc->>KC: GET /.well-known/openid-configuration
  KC-->>Svc: issuer + jwks_uri
  Svc->>KC: GET jwks
  KC-->>Svc: signing keys
  Note over Svc: oidc.Provider built once,<br/>verifier reused per request
```

Per request: `Bearer` header → `verifier.Verify` → claim decode → context. Failures map to `401`. `SkipClientIDCheck` is enabled when `OIDC_CLIENT_ID` is empty so dev tokens issued for arbitrary clients still validate against signature + issuer.

### 6.2 Roles

Keycloak realm roles (`admin`, `dispatcher`, `driver`, `customer`) flow through the `realm_access.roles` JWT claim. `auth.HasRole` does a linear scan — fine for the realm size (<10 roles).

### 6.3 Per-route authorization matrix

Already in [`README.md`](./README.md). The handler-level checks are defense in depth: even if the gateway forgets to enforce roles, the service refuses the request.

### 6.4 Driver scoping

In `Handler.list`, the rule is:

```
if claims.HasRole("driver") &&
  !claims.HasRole("dispatcher") && !claims.HasRole("admin"):
    filter.driver_id = uuid.Parse(claims.sub)
```

This means a driver listing `/jobs?driver_id=<other>` cannot see another driver's queue — the filter is overwritten before hitting the repo.

---

## 7. Observability

### 7.1 Metrics families (all in namespace `truckwork`, labelled with `service`)

| Metric | Type | Labels | Emitted from |
|--------|------|--------|--------------|
| `truckwork_http_requests_total` | counter | `method`, `route`, `status` | `metrics.Middleware` |
| `truckwork_http_request_duration_ms` | histogram | `method`, `route`, `status` | `metrics.Middleware` |
| `truckwork_nats_published_total` | counter | `subject`, `result` | `events.Publisher` via `OnPublish` hook |

| `truckwork_jobs`, `_jobs_late`, `_incidents_open`, `_completed_jobs_without_invoice`, `_completed_jobs_without_payout` | gauge | `status` on the first | dispatch-svc, every 30s |
| `truckwork_offer_accept_seconds` | histogram | | dispatch-svc |
| `truckwork_payments`, `_payments_oldest_processing_seconds` | gauge | `kind`, `state` | invoice-svc, payout-svc, every 30s |

Buckets: `1, 5, 10, 25, 50, 100, 250, 500, 1000, 2500, 5000` ms. Tuned for HTTP, not background jobs.

### 7.2 Logs

`pkg/log` produces JSON via `slog` with a `service` field set on every line. Handlers log internal errors at `Error`; user-visible responses always carry a generic message ("internal error", "not found"). Never log raw JWTs, full request bodies, or DB rows containing PII (none yet, but a constraint as the schema grows).

### 7.3 Tracing ✅

`pkg/tracing.Init(ctx, "<svc>")` is called from every `cmd/<svc>/main.go` after the postgres connect. It reads `OTEL_EXPORTER_OTLP_ENDPOINT` (default in docker-compose: `otel-collector:4317`) and installs a global `sdktrace.TracerProvider` with an OTLP gRPC exporter. Empty endpoint = no-op so the same binary runs with traces off.

Topology:

```
service → otel-collector (4317 gRPC) → tempo (4317 gRPC) → grafana
```

- **Span naming**: `tracing.WrapHandler(mux)` wraps the HTTP server in `otelhttp.NewHandler` with a custom `SpanNameFormatter` that emits `"METHOD /path"` (e.g. `GET /jobs`) instead of the default `"http.server"`.
- **Resource**: schemaless attribute set with just `service.name` — avoids the cross-version conflict between `resource.Default()` (schema 1.40) and our `semconv/v1.26.0` import.
- **Sampler**: `AlwaysSample` by default; override with `OTEL_TRACES_SAMPLER_ARG=0.1` for a 10% ratio sampler.
- **Propagation**: composite of `TraceContext` + `Baggage` is registered globally, so any outbound HTTP client that uses `otelhttp.NewTransport` will propagate the trace.

Backend layout:

- **otel-collector** (`deploy/otel/otel-collector.yml`): single OTLP receiver, fans out to a `debug` exporter (smoke check) **and** `otlp/tempo` → `tempo:4317`, both via a shared `batch` processor.
- **tempo** (`deploy/tempo/tempo.yml`): single-binary monolithic mode, local block + WAL storage on `/var/tempo`, `trace_idle_period=10s` so spans appear within seconds in dev. Query API on `:3200`.

Grafana wiring (`deploy/grafana/provisioning/datasources/datasources.yml`):

- **Tempo** datasource (`uid: tempo`) with `tracesToLogsV2` jumping to Loki filtered on `service.name` (±1 minute window, `filterByTraceID: true`). `serviceMap` is enabled against Prometheus, and `nodeGraph: true`.
- **Loki** datasource adds a `derivedFields` rule that matches `trace_id=([a-f0-9]+)` in any log line and renders a clickable Tempo link. (Today no service logs the `trace_id` automatically — that requires a context-aware slog handler, planned.)

NATS publishes carry trace context inside the envelope (not on the JetStream message headers). `newEnvelope` calls `otel.GetTextMapPropagator().Inject` to copy `traceparent`/`tracestate` onto the JSON, and every consumer calls `events.StartConsumeSpan(ctx, env, "<service>")` which extracts the context and starts a `consume <subject>` span with `kind=consumer`. Result: Tempo shows `dispatch-svc POST /jobs/.../status` → `invoice-svc consume jobs.completed` + `payout-svc consume jobs.completed` + `notification-svc consume invoices.created` in a single trace.

### 7.4 Log shipping ✅

Services write JSON via `slog` to stdout/stderr. **Vector** (`timberio/vector:0.64.0-alpine`, Docker Compose profile `logs`) collects logs from the Docker socket, extracts the `service` label from compose metadata, parses the `level` field from `slog` JSON bodies, and ships everything to **Loki** (`:3100`). Grafana is provisioned to query Loki — `{service="dispatch-svc"}` returns structured log entries with correct `level`, `stream`, and `job` labels.

`deploy/vector/vector.toml`:
- Source: `docker_logs`, filtered to `com.docker.compose.project=truck_work`
- Transform: VRL remap — `service` from compose label, `level` from `slog` JSON or stream fallback
- Sink: Loki JSON codec, labels `service`, `level`, `stream`, `job=docker`

Note: Vector collects from the moment it starts (not historical). Services that were already running when Vector booted need a restart (or a fresh request) to appear in Loki.

### 7.5 Grafana datasources & dashboards ✅

Four datasources are provisioned (`deploy/grafana/provisioning/datasources/datasources.yml`):

| UID | Type | URL (in-network) | Purpose |
|-----|------|------------------|---------|
| `prometheus` (default) | prometheus | `prometheus:9090` | service `/metrics` |
| `loki` | loki | `loki:3100` | service stdout/stderr via Vector |
| `tempo` | tempo | `tempo:3200` | OTLP spans from every service |
| `postgres` | postgres | `postgres:5432` | **read-only** `grafana_ro` role on the shared `truckwork` DB |

The Postgres role is created in `deploy/postgres/init.sql` (`CREATE ROLE grafana_ro LOGIN`, `GRANT SELECT`, `ALTER DEFAULT PRIVILEGES` so new service migrations grant automatically). The init script only runs on a clean data dir — existing dev DBs need a manual `\i init.sql` once.

Seven dashboards live under `deploy/grafana/provisioning/dashboards/`:

| File | UID | Backend(s) |
|------|-----|------------|
| `truck_work_overview.json` | `truck-work-overview` | **all four** — Postgres KPIs + Prometheus HTTP/NATS + Loki logs + Tempo traces. Set as `GF_DASHBOARDS_DEFAULT_HOME_DASHBOARD_PATH`. |
| `business_overview.json` | `business-overview` | Postgres — jobs/tickets/invoices/payouts/notifications, driver leaderboard, recent jobs table |
| `http_overview.json` | `truckwork-http` | Prometheus |
| `nats_overview.json` | `truckwork-nats` | Prometheus |
| `customer_dashboard.json` | see file | Postgres: one customer's jobs, invoices and notifications |
| `driver_dashboard.json` | see file | Postgres: one driver's jobs, pay and positions |
| `traces_overview.json` | `tempo-traces` | Tempo |

Plugins are installed via `GF_PLUGINS_PREINSTALL`: `grafana-graphviz-panel` and `grafana-assistant-app`. The assistant app exposes an LLM-backed chat panel that can author panels and run queries against the wired datasources.

---

## 8. Configuration

The full list of variables is in the [README](./README.md#configuration).

Two layers, in precedence order **env > YAML > Go default**:

1. A repo-root **`config.yml`** parsed by `pkg/config.Load`. Holds cross-cutting toggles only (auth, TLS); resolution walks up to 3 parent directories so services running from `services/<svc>/` find it without needing `CONFIG_FILE` set. If no file is found, the defaults below apply.
2. Per-service env vars in each service's `internal/config.Load()`. These override anything from `config.yml` and supply service-specific knobs (HTTP addr, DSNs, MinIO creds).

### Root `config.yml`

```yaml
auth:
  enabled: false                       # default
  dev_login:
    enabled: false                     # fixed dev tokens; see README
  oidc:
    issuer: "http://localhost:8080/realms/truckwork"
    client_id: "truckwork-api"
tls:
  enabled: false                       # reserved placeholder for per-service TLS;
                                        # gateway TLS uses TLS_CERT_FILE/TLS_KEY_FILE env
  cert_file: ""
  key_file: ""
```

When `auth.enabled` is false the verifier is never built — services don't even contact Keycloak. When true, OIDC discovery runs at boot and a discovery error is now a **hard exit** (fail-closed posture); previously it logged a warning and continued.

Env overrides: `AUTH_ENABLED` and `DEV_LOGIN_ENABLED` (`true|false|1|yes`), plus `OIDC_ISSUER` and `OIDC_CLIENT_ID`. With auth on, dev login is refused unless `INSECURE_ALLOW_DEV_LOGIN=true` (`pkg/auth.CheckDevLogin`).

### Shared env vars

| Var | Purpose |
|-----|---------|
| `CONFIG_FILE` | Explicit path to `config.yml` (else auto-resolved) |
| `AUTH_ENABLED` | Override `auth.enabled` |
| `OIDC_ISSUER` | Override `auth.oidc.issuer` |
| `OIDC_CLIENT_ID` | Override `auth.oidc.client_id` |
| `POSTGRES_DSN` | pgxpool DSN |
| `NATS_URL` | NATS endpoint |
| `LOG_LEVEL` | `debug|info|warn|error` |

### dispatch-svc

| Var | Default |
|-----|---------|
| `HTTP_ADDR` | `:8081` |
| `OFFER_TTL` | `15m` (Go duration, `0` = offers never expire) |
| `DETENTION_FREE_MINUTES` | `30` |
| `DETENTION_RATE_CENTS_PER_HOUR`, `DETENTION_DRIVER_RATE_CENTS_PER_HOUR` | `0` |
| `ORDER_SCHEDULE_INTERVAL` | `1m` |
| `MESSAGE_RETENTION_DAYS` | `90` (`0` = keep) |
| `MINIO_*` | as ticket-svc; incident photos |

### ticket-svc

| Var | Default |
|-----|---------|
| `HTTP_ADDR` | `:8082` |
| `MINIO_ENDPOINT` | `localhost:9000` |
| `MINIO_ACCESS_KEY` | `minioadmin` |
| `MINIO_SECRET_KEY` | `minioadmin` |
| `MINIO_BUCKET` | `tickets` |
| `MINIO_USE_SSL` | `false` |
| `MINIO_REGION` | `us-east-1` |

Production deployments must set `OIDC_CLIENT_ID` so tokens stolen from another audience are rejected.

### 8.1 Local bootstrap and seed (`rebuild.sh`)

`./rebuild.sh` is the canonical "wipe & relaunch the dev stack" entrypoint. It runs in three ordered phases:

1. **Infra core**: brings up Postgres, the 3-node NATS cluster (`nats-1/2/3`), Keycloak, MinIO via `scripts/compose-up.sh up -d`. The Keycloak `truckwork` realm is **auto-imported** from `deploy/keycloak/realm-export.json` via `--import-realm` on first boot (idempotent on subsequent boots). No manual `kcadm.sh` realm setup is required.
2. **Auth (when `AUTH_ENABLED=true`)**: waits until the truckwork realm answers. The seed users have fixed UUIDs in the realm file, so none are looked up.
3. **Application services + DB seed**: builds and starts every Go service via `compose-up.sh up --build -d`, then runs an idempotent `INSERT … ON CONFLICT DO UPDATE` block against `truck_work-postgres-1` to create one customer (Acme Construction / Carol), three drivers (Bob, Joe, Peter) and three trucks, one for each driver.

Default flags: `AUTH_ENABLED=true`, `DEV_LOGIN_ENABLED=true`, `MOBILE=true` (boots iOS sim + Android emulator and launches driver+customer Flutter apps on both platforms). Set `MOBILE=false` to skip the mobile phase.

The seed UUIDs are deterministic so screenshots and curl examples line up across runs:

| Entity | Linked to | UUID |
|--------|-----------|------|
| Customer (Carol) | Keycloak `carol.sub` when auth on, else fallback | `11111111-1111-1111-1111-111111111111` |
| Driver (Bob) | Keycloak `bob.sub` when auth on, else fallback | `22222222-2222-2222-2222-222222222222` |
| Truck | Driver (Bob) | `33333333-3333-3333-3333-333333333333` |

When `AUTH_ENABLED=true`, the script swaps the customer and driver UUIDs for the actual Keycloak user IDs (looked up via `kcadm.sh get users --fields id`) so JWT `sub`-based driver scoping (§6.4) lines up automatically with the seeded rows. Truck ID is fixed regardless of auth mode.

---

## 9. Failure modes

| Scenario | Behaviour |
|----------|-----------|
| Postgres unreachable at boot | `pg.Connect` ping fails, service exits 1. |
| NATS unreachable at boot | `natsx.Connect` returns error, service exits 1. |
| Keycloak unreachable at boot, `auth.enabled=true` | Discovery is retried for about 75 seconds, then the service exits 1 (`pkg/auth` discovery). Compose also waits for a healthy Keycloak. |
| Keycloak unreachable at boot, `auth.enabled=false` | Service starts normally, logs `auth disabled — all routes are unauthenticated`. Intentional dev posture. |
| JetStream stream config conflict | `EnsureStreams` logs a warning; service still starts. |
| NATS publish fails after a successful DB write | **Mitigated by the transactional outbox (§10 #14).** The envelope was committed to `outbox_events` in the same tx as the data row, so the `Drainer` retries it with backoff — the event is not lost. `truckwork_nats_published_total{result="error"}` now counts transient retries, not dropped events. |
| Two transitions arrive concurrently | `SELECT … FOR UPDATE` serializes them; both succeed in order, two `jobs.status_changed` events are published. |
| MinIO unreachable at boot (ticket-svc) | `objstore.New` returns error; service starts with `obj=nil` and uploads return `503 service unavailable`. Reads (`GET /tickets/{id}`) still work but skip presign. |
| `jobs.assigned` redelivery in ticket-svc | `INSERT … ON CONFLICT (job_id) DO NOTHING` collapses duplicates; second delivery returns `ErrAlreadyExists` and acks without publishing `tickets.created` again. |
| Photo uploaded but DB write fails | Object remains in MinIO (orphan). Mitigation: a janitor that lists `tickets/<id>/*` and removes keys not present in `photo_keys`. Not implemented. |

---

## 10. Known gaps and follow-ups

1. ~~**Production-fail-closed auth.**~~ ✅ Done — when `auth.enabled=true`, OIDC discovery failure exits the service.
2. ~~**Tracking service.**~~ ✅ Done — tracking-svc ships GPS pings, publishes `tracking.pinged`. Admin LiveMap renders pings.
3. ~~**Truck inventory.**~~ ✅ Done — truck-svc CRUD + status transitions + admin Trucks page.
4. ~~**Invoice CRUD + PDF + CSV.**~~ ✅ Done. ~~**Invoice event-driven creation.**~~ ✅ Done — `jobs.completed` consumer drafts invoices automatically with `UNIQUE(job_id)` idempotency.
5. ~~**payout-svc, notification-svc.**~~ ✅ Done — payout-svc auto-creates payouts from `jobs.completed`; notification-svc logs all events and has stub integration points for FCM/email/SMS.
6. ~~**Payout driver scoping.**~~ ✅ Done — `list` rewrites `filter.DriverID` to `claims.sub` for the `driver` role; `get` returns 404 if payout doesn't belong to the caller.
7. ~~**notification-svc database layer.**~~ ✅ Done — `notification_log` table, `store.LogNotification`, migrations wired.
8. ~~**EnsureStreams missing in payout/notification.**~~ ✅ Done — both services call `events.EnsureStreams` at boot.
9. ~~**Loki log shipping.**~~ ✅ Done — Vector collects Docker logs and ships to Loki (see §7.4).
10. ~~**Keycloak realm bootstrap.**~~ ✅ Done — `deploy/keycloak/realm-export.json` auto-imported via `--import-realm`; `rebuild.sh` Keycloak bootstrap block removed.
11. ~~**No Grafana dashboards.**~~ ✅ Done — HTTP overview + NATS overview dashboards provisioned under `deploy/grafana/provisioning/dashboards/`.
12. ~~**No Prometheus alert rules.**~~ ✅ Done — `deploy/prometheus/rules.yml` with `ServiceDown`, `HighHTTPErrorRate`, `SlowHTTPRequests`, `NATSPublishErrors`.
13. **State-machine enforcement.** ✅ `jobs.validTransition` enforces the full `from→to` map under the `SELECT … FOR UPDATE` row lock, and the transition is **owner-only for drivers** — `UpdateStatusTx` rejects with `ErrDriverMismatch` (→ 403) unless `jobs.driver_id` matches `claims.sub`, so a driver can't complete (and trigger the invoice/payout fan-out for) someone else's job. truck-svc got the same treatment: `{available, in_use, maintenance, retired}` with a transition matrix, row-locked, retired terminal.
14. **Outbox for events.** ✅ `pkg/events/outbox.go` adds a shared `outbox_events` table + per-service `Drainer` goroutine. `Publisher.PublishWithTx` writes the envelope inside the caller's transaction so the data row and the event commit atomically; `Publisher.Publish` (back-compat) opens its own short tx. The drainer polls every 100ms, publishes to JetStream, and falls back to exponential backoff (`LEAST(attempts, 6) * 5s`) on failure. All five publishing services (dispatch, ticket, tracking, invoice, payout) Service layers push tx ownership up via `withTx` + `repo.*Tx` so every event-emitting code path is atomic with its data write. Payout `MarkPaid` also gained `SELECT … FOR UPDATE` to close a latent read-modify-write race. `pkg/migrate` takes a `pg_advisory_lock` for the migration pass so concurrent boots don't race on `CREATE TABLE IF NOT EXISTS`.
15. **Pagination cursors.** ✅ `pkg/cursor` encodes `(time, id)` as an opaque base64-url JSON token. Every paginated `Repo.List` sorts by `(<sort_col>, id) DESC`, fetches `limit+1` to detect "more pages exist," and returns a `Page` struct with `Next`. Handlers accept `?cursor=…&limit=…` and respond with `{ items: [...], next_cursor: "..." }` (`next_cursor` omitted when the stream is fully drained — no schema change for short lists). Wired into `/api/dispatch/jobs`, `/api/tickets/tickets`, `/api/invoices/invoices`, `/api/payouts/payouts`. invoice-svc CSV export pages through the entire stream automatically.
16. **OTel tracing.** ✅ Every `cmd/<svc>/main.go` calls `pkg/tracing.Init` (OTLP gRPC, no-op when `OTEL_EXPORTER_OTLP_ENDPOINT` is empty); HTTP muxes are wrapped in `otelhttp`, and `events.StartConsumeSpan` links consumer spans to the producing request. Spans flow service → otel-collector → tempo → grafana, with trace→logs jumps configured.
17. **api-gateway.** ✅ Single edge at `:8090` running CORS, rate limiting, request hardening, OIDC PKCE handshake, and reverse-proxy to all seven Go services. See §11.
18. **Real OIDC PKCE in SPAs.** ✅ Both admin and customer web drive the gateway-owned PKCE flow via `auth/session.ts` (`useSession`, `loginRedirect`, `logoutRedirect`). Dev-login bearer literals still recognised client-side as a shortcut. Flutter apps already use `flutter_appauth` PKCE.
19. **Real notification providers.** ✅ PR A: `pkg/notify.Provider` interface with `Log` dev impl, `Router` dispatches per-`Channel`, `notification_log` records each (event, channel), but the send happens first, so a redelivery can send twice (FR.md BUG-06). PR B: real providers behind env-gated config — `SMTP` (email; locally points at the Mailpit container in compose, so delivery is real and inspectable at `:8025` without leaving the machine), `Twilio` (SMS) and `FCM` (push, legacy API that no longer delivers, FR.md BUG-08) with **base-URL seams** so tests/local stacks hit `httptest` fakes. Status semantics per the Provider contract: 2xx ok, 4xx terminal (logged + dropped, no redelivery loop), 5xx/network → Nak/retry. Recipients resolve via `HTTPContacts` → dispatch-svc `GET /internal/contacts/{sub}` (static-bearer `INTERNAL_API_TOKEN` guard, constant-time compare, fail-closed; user JWTs read 404), backed by the `contact_info` table that onboarding now populates (email under the Keycloak sub) and a dev-persona seed. A channel with no creds falls back to `Log`; missing contacts degrade delivery, never the consumer. 📋 left: push device-token registration in the mobile apps (until then `PushTokenFor` errors and FCM drops the sub as terminal).
20. **Flutter apps — partial.** ⏳ Driver and customer apps work against the gateway, and the driver app keeps sending location in the background (tried on a simulator and an emulator only, FR.md MOB-01). Offline location and push registration are not built (MOB-02, MOB-05).
21. **Job status in the driver app.** ✅ The app offers one next step at a time; the server enforces the transitions.
22. **Geofencing.** ⏳ Engine shipped: PostGIS `geofence(polygon GEOGRAPHY)` + `driver_zone_state` per `(driver, job)`, `Service.Ping.detectGeofences` diffs containment inside the same outbox-atomic tx and emits `tracking.geofence_entered` / `tracking.geofence_exited` for each transition. Admin HTTP endpoints accept GeoJSON polygons. 📋 left: admin SPA polygon-authoring UI, downstream consumers (auto-status on pickup-zone enter, "driver arrived" customer SMS, ticket arrival timestamps), GPS-noise debounce.
23. **gRPC contracts.** 📋 When a service needs synchronous data from another (e.g. invoice-svc reading job snapshots), add `proto/` + `buf`. Until then, cross-service reads are event projections — see #25.
24. **Schema migrations CLI.** 📋 Migrations run at service boot. For larger schemas, split into a `migrate` subcommand runnable as an init container.
25. **RBAC hardening pass (2026-06).** ✅ The gateway only *authenticates* — authorization is per-service, and an audit found three places that forgot: tracking-svc had **no role guards at all** (any token could read every driver's live position, any job's GPS trail, and author/delete geofences), the dispatch customer/driver registries were unguarded except onboarding (any token could dump the PII roster), and `/jobs/{id}/status` let any driver move any job. All fixed: per-route `roleGuard` everywhere, live map + geofences staff-only, registries staff-only, status transitions owner-only. Cross-service ownership checks run on **event projections**: tracking-svc consumes `jobs.created`/`jobs.assigned` into `tracking_job_access` (history + ping are scoped to the owning driver/customer; foreign and unknown jobs read 404), and payout-svc consumes `jobs.assigned`/`jobs.completed` into `payout_job_drivers` (manual `POST /payouts` rejects a driver who isn't assigned to the named job; duplicate `job_id` is a clean 409). Every guard is locked by an RBAC unit matrix (nil-Service short-circuit pattern) plus full-stack integration tests.
26. **Auth-on is the dev default (2026-06).** ✅ `rebuild.sh` defaults `AUTH_ENABLED=true` and auto-provisions `SESSION_KEY` into `.env` — auth-off (which disables *all* tenant scoping and masked the tracking/registry holes above) is now an explicit opt-out for debugging auth itself.

---

## 11. api-gateway ✅

Edge router on `:8090` — single ingress for the seven Go services.
Lives at `services/api-gateway/`; structure follows the same
config/proxy/security/ratelimit layout as the other services, plus
`oidc` (sign-in), `session` (cookies) and `origin` (the allow-list).

Pipeline (outermost first):

```
tracing.WrapHandler ➜ otelhttp ➜ security.Headers ➜ security.CORS
  ➜ metrics.Middleware("/api") ➜ ratelimit.Middleware
  ➜ security.MaxBytes(25 MB) ➜ auth.Verifier (optional)
  ➜ proxy.Router
```

Route table is hard-coded for now (would move to YAML when more than
seven services exist):

| Gateway prefix         | Upstream                |
|------------------------|-------------------------|
| `/api/dispatch/`       | dispatch-svc :8081      |
| `/api/tickets/`        | ticket-svc :8082        |
| `/api/tracking/`       | tracking-svc :8083      |
| `/api/trucks/`         | truck-svc :8084         |
| `/api/invoices/`       | invoice-svc :8085       |
| `/api/payouts/`        | payout-svc :8086        |
| `/api/notifications/`  | notification-svc :8087  |

Implementation notes:

- **Reverse proxy** built on `httputil.NewSingleHostReverseProxy` per
  upstream, sharing a tuned `http.Transport` (200-conn pool, HTTP/2,
  30 s response-header timeout). Director strips the gateway prefix
  cleanly — verified `/api/dispatch/jobs` → upstream `/jobs` (the
  initial double-slash bug got caught by the smoke test and fixed).
- **Bearer pass-through.** The gateway runs `pkg/auth.Verifier`
  exactly like every upstream — JWKS verification, OIDC discovery
  fail-closed on boot. The original `Authorization` header is **not**
  rewritten on its way to the upstream; the upstreams re-verify
  defensively so a misconfigured gateway can never authorize a
  request an upstream would reject.
- **Rate limit** is a per-remote-IP `golang.org/x/time/rate` token
  bucket. Defaults: 50 RPS sustained, burst 100. Buckets auto-evict
  after 5 minutes of inactivity (background sweeper). When we shard
  the gateway horizontally we'll move the bucket store to Redis.
- **Body cap** wraps `r.Body` in `http.MaxBytesReader` at 25 MB by
  default — tiny headroom above the 20 MB the photo-upload handler
  caps internally. Anything bigger gets a 400 from the upstream JSON
  decoder (the truncation surfaces as "invalid body").
- **Not forwarded.** A path under `/internal/` (calls between services, such as the
  bank webhooks and the contact lookup) and a service's `/metrics` get `404`.
- **Security headers** unconditional: `X-Content-Type-Options=nosniff`,
  `X-Frame-Options=DENY`, `Referrer-Policy=strict-origin-when-cross-origin`,
  `Cross-Origin-Resource-Policy=same-origin`, a conservative
  `Permissions-Policy`. `Strict-Transport-Security`
  (`max-age=31536000; includeSubDomains`) is sent exactly when the
  listener terminates TLS (`TLS_CERT_FILE`/`TLS_KEY_FILE`) — never over
  plain HTTP, where it would poison browsers against `http://localhost`.
- **The gateway authenticates but never authorizes.** It runs the JWT
  verifier and proxies; every role/ownership decision is made in the
  owning service's `roleGuard` + handlers. Don't describe gateway-level
  RBAC in comments or docs — it doesn't exist, and assuming it is how
  tracking-svc shipped with open endpoints.
- **CORS** allow-list from `ALLOWED_ORIGINS` env (comma-separated).
  Empty disables the middleware. Sets `Access-Control-Allow-Origin`,
  `-Credentials`, `-Methods`, `-Headers` only on matching origins;
  preflight (`OPTIONS`) short-circuits with 204.
- **HTTP server timeouts** finally set across the board:
  `ReadHeaderTimeout` 5 s · `ReadTimeout` 60 s · `WriteTimeout` 60 s ·
  `IdleTimeout` 120 s.

Verified end-to-end via the
[gateway-routed stress harness](#) — 20/20 lifecycle runs pass
through `/api/<svc>/`, with auth headers, multipart photos, status
FSM transitions, ticket close, and invoice/payout fan-out all
identical to the direct-port path.

### OIDC PKCE handshake ✅

Cookie-based SPA sign-in lives in `internal/oidc` and
`internal/session`. The four routes:

```
GET  /oauth/login?return_to=…   redirect → Keycloak with PKCE
GET  /oauth/callback            ← Keycloak; exchanges code, sets cookie
POST /oauth/logout              end the Keycloak session, clear cookies, end_session redirect
GET  /oauth/me                  JSON {sub, name, email, roles, expires_at}
GET  /oauth/health              tiny liveness for the SPA
```

All cookies are **HttpOnly + SameSite=Lax**, encrypted with
**AES-256-GCM** keyed off `SESSION_KEY` (`internal/session`):

- `tw_pkce` — 10-minute TTL, holds `{verifier, state, return_to}`
  across the authorize redirect. Cleared on first callback hit.
- `tw_session` — `{access_token, sub, name, email, roles, sid,
  issued_at, expires_at}` (about 2.2 KB with the shipped realm).
- `tw_refresh` — `{refresh_token, sid, expires_at}` (about 1.1 KB).
  Apart from `tw_session` because together they near the 4 KB limit per
  cookie; a cookie over 3900 bytes is an error, not a silent drop.

Both session cookies live as long as the refresh token, so Keycloak's
idle limit (30 minutes) is also theirs.

The proxy chain (between rate limit and auth) runs
`SessionMiddleware`: if the request has no `Authorization` header, it
resolves the session and synthesizes `Authorization: Bearer
<access_token>`. The downstream JWT verifier (and every upstream
service) sees the same shape it already understood. Bearer headers
explicitly set by curl/mobile take precedence. The gateway's cookies
are removed from every forwarded request.

**Renewing** (`internal/oidc/session.go`, also used by `/oauth/me`). A
token is renewed when less than a quarter of its lifetime, at most 60
seconds, is left.

- One renewal runs per refresh token; parallel requests wait for it,
  and its result is kept for 60 seconds for requests that were already
  on their way with the old cookie.
- A request whose token is still valid waits at most 2 seconds, then
  goes on with it.
- `invalid_grant` ends the session: cookies cleared, `401`.
- Any other failure keeps the session. A valid token is used; an
  expired one gets `503` with `Retry-After`. Failures are remembered
  for 3 seconds so Keycloak is not hammered.
- Sign-out ends the Keycloak session with the refresh token and
  remembers the `sid` for 15 minutes, so a request still in flight
  cannot write the cookies back.
- Cookies from before this have no refresh token: they work until the
  access token expires.

Replicas share nothing. Each renews on its own, which needs the realm's
`revokeRefreshToken` to stay `false` (as shipped); with rotation on,
use one replica or sticky routing. The memory of sign-outs is also per
replica: on another one, a copied access token works until it expires,
as any bearer token does.

**Cross-site requests.** Browsers attach the cookie on their own, so
when it is the credential and the method is not `GET`, `HEAD` or
`OPTIONS`, the request must carry an `Origin` (or, without one, a
`Referer`) matching `ALLOWED_ORIGINS` or the gateway's own origin from
`OIDC_REDIRECT_URL`; otherwise it gets `403` before reaching an
upstream. Forwarded headers are not consulted. `POST /oauth/logout`
applies the same rule. `internal/origin` is the one place origins are
parsed and compared, for this check, CORS and return addresses.

**Return addresses.** `return_to` is a path on the gateway with a single
leading slash, or a URL whose origin is in `ALLOWED_ORIGINS`. It is
checked when received and again after the PKCE cookie is read; anything
else becomes `POST_LOGIN_REDIRECT`.

No session store — nothing to migrate on restart. Rotate the key by rolling out a new
`SESSION_KEY` and tolerating one logout cycle.

Verified end-to-end: `/oauth/login` 302s to Keycloak with the right
PKCE params; a hand-minted session cookie (Keycloak password-grant
token in dev) hits `/api/dispatch/jobs` → 100 jobs back; `/oauth/me`
returns the claims.

### SPA wiring ✅

Both `web/admin` and `web/customer` now fetch the gateway origin
directly via `VITE_GATEWAY_URL` (default `http://localhost:8090`)
with `credentials: 'include'`, so the `tw_session` cookie scoped to
:8090 rides along on cross-origin same-site fetches. Each SPA owns a
small `auth/session.ts` that exposes:

- `useSession()` — reads `tokenStore` first (recognising
  `truckwork-dev-{admin,customer}` literals and falling back to a
  JWT decode) before calling `GET /oauth/me`. Module-level cache +
  pub/sub keeps every consumer in sync after `refresh()`.
- `loginRedirect(returnTo?)` — navigates to
  `${gateway}/oauth/login?return_to=…` with the current pathname as
  the default.
- `logoutRedirect(returnTo?)` — clears the local bearer and
  submits a form (POST) to `${gateway}/oauth/logout`, which ends the
  session, clears the HttpOnly cookies and redirects to Keycloak's `end_session_endpoint`.

The gateway mounts `/oauth/*` outside the `/api/*` chain but wraps it
in security headers + CORS + rate limit + metrics so the SPA can do
CORS fetches of `/oauth/me` from a different origin. The Keycloak
realm export lists `http://localhost:{5173,5175,8090}` in
`redirectUris` and `webOrigins` so the sign-in handshake works for
both SPAs against the gateway callback URL.

### Still 📋

- mTLS for east-west (service-to-service) traffic — deferred to a service
  mesh; not hand-rolled. Ingress TLS (below) covers the client-facing hop.

(Ingress TLS termination is now implemented — see §12 Implemented: the
gateway serves HTTPS via `httpx.ListenAndServe` when `TLS_CERT_FILE`/
`TLS_KEY_FILE` are set, TLS 1.2 floor.)

---

## 12. Security baseline (current dev posture)

This describes the local development stack. Open items are in
[FR.md](./FR.md#security).

### Implemented ✅

- **Fail-closed auth (security review #1).** Auth-off serves every route
  unauthenticated *and* disables all tenant scoping (scoping is gated on
  verified claims). Each HTTP service now refuses to boot auth-off unless
  `INSECURE_ALLOW_NO_AUTH=true` is explicitly set (`pkg/auth.CheckMode`),
  so an exposed/misconfigured prod can't silently run open. Dev tooling
  sets the opt-in; the gateway additionally hard-exits on a default
  `SESSION_KEY` when auth is on.
- **No unauthenticated identity provisioning (#2).** `/drivers/onboard`'s
  Keycloak client is wired only when `AUTH_ENABLED=true && KEYCLOAK_ADMIN_URL`
  is set, so real accounts are minted only for a verified admin/dispatcher;
  auth-off onboarding is DB-only (`invite:null`). Prod can use a
  `manage-users`-scoped service account (`KEYCLOAK_SA_CLIENT_ID/SECRET`,
  client_credentials) instead of the master admin.
- **Rate-limit XFF spoofing fixed (#4).** The gateway limiter ignores
  `X-Forwarded-For` unless the peer is in `TRUSTED_PROXY_CIDRS`, and walks
  it right-to-left to skip client-prepended hops; default keys off
  `RemoteAddr`. A direct client can no longer rotate XFF to dodge the limit.
- **Every published host port binds to `127.0.0.1` only** (not `0.0.0.0`).
  Verified with `docker port`: dispatch-svc, ticket-svc, tracking-svc,
  truck-svc, invoice-svc, payout-svc, notification-svc, Postgres, MinIO,
  Keycloak, NATS, Prometheus, Grafana, Loki, Tempo, OTel collector, admin
  + customer SPAs. Nothing on the LAN can reach the stack — only the
  developer's own machine.
- **All seven Go services run as `nonroot`** in `gcr.io/distroless/static`
  containers. invoice-svc, notification-svc, payout-svc, and truck-svc
  were previously `FROM alpine:latest` with no `USER` directive; they
  now match the dispatch/ticket/tracking pattern. Container compromise
  no longer means root.
- **Service images build with Go 1.27.5.** Open dependency findings are in
  FR.md SEC-09.
- **`pkg/auth/jwt.go`** verifies OIDC tokens against Keycloak's JWKS;
  discovery is **fail-closed** when `auth.enabled=true` — boot exits if
  the issuer is unreachable.
- **Driver/customer scoping is server-side**: dispatch-svc rewrites the
  `driver_id` filter to `claims.sub` whenever the JWT only carries the
  `driver` role; same for the customer role on invoice-svc/ticket-svc.
  The mobile + web clients never send the UUID. See
  `pkg/auth/jwt.go:HasRole` and the per-handler `callerOwns()` checks.
- **MinIO bucket is never public.** Ticket photos are served via the
  ticket-svc proxy route `/tickets/{id}/photos/{index}` so every read
  passes the same Keycloak gate as the rest of the API.
- **Postgres `grafana_ro` role** is `SELECT`-only on `public.*` so a
  bad dashboard query can never mutate state.

### Open by design (dev only)

- `auth.enabled: false` is the default in `config.yml`.
- `auth.dev_login.enabled` is `false` by default. When on it accepts fixed,
  public bearer tokens; with auth on that also needs
  `INSECURE_ALLOW_DEV_LOGIN=true`. `rebuild.sh` sets both.
- `sslmode=disable` on the Postgres DSN and no TLS by default. Host ports are
  localhost-only.

---

## 13. Diagram conventions

All diagrams are Mermaid so they render natively on GitHub and in most IDE markdown previews. When adding new diagrams:

- Prefer `flowchart LR` for system topology, `sequenceDiagram` for request flows, `stateDiagram-v2` for lifecycles, `erDiagram` for tables.
- Use the actual identifiers from code as labels (`dispatch-svc`, `jobs.created`) so search across docs/code lines up.
- Keep one canonical place per concept — link to it from other docs instead of duplicating.
