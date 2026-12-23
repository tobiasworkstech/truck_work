# Changelog

The format follows [Keep a Changelog 1.1.0](https://keepachangelog.com/en/1.1.0/), and the project intends to follow [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.2.0] - 2026-12-23

Booking, orders, a dispatch board, a fuller driver app and a simulated company to test it with. **All payments are simulated: no real money or bank is involved.** It has only been run locally, on simulators and emulators. Upgrading from 0.1.0 needs the steps in the [README](./README.md#upgrading-from-an-earlier-checkout).

### Security

- The gateway answers `404` for every `/internal/` path. In 0.1.0 it forwarded `/api/dispatch/internal/contacts`, a contact lookup protected only by `INTERNAL_API_TOKEN`, whose default value is public; with authentication off (the default) that token read contact details through the gateway. See [SECURITY.md](./SECURITY.md#if-you-run-010).
- The gateway no longer serves the services' `/metrics`.
- Ticket photo links no longer point at the internal ticket service or follow `X-Forwarded-Host`.

### Added

#### Booking and dispatch

- Booking requests: a customer asks for a haul; staff approve it into a job, placing map pins if wanted, or decline it with a reason.
- Orders of several loads, with repeating schedules.
- Dispatch board, suggested drivers for a job, and arrival time for a job under way (`GET /tracking/eta/{jobId}`).
- Driver availability: on and off duty, active job count, and warnings when offering a job to an off-duty or busy driver.
- Offers publish `jobs.offered`, the driver is told by SMS, and an unanswered offer expires after `OFFER_TTL` (default 15 minutes).
- Reasons and notes for rejecting and cancelling a job, and a job timeline with every status change, its time and actor (`GET /jobs/{id}/timeline`).
- Problem reports with photos on a job, and staff resolution.
- Reassigning a job under way to another driver; access, ticket and payout follow.
- Messages about a job between the driver and dispatch, with unread counts and a retention limit (`MESSAGE_RETENTION_DAYS`).
- Waiting time on site, with suggested charges on invoices and payouts (staff only; amounts are never changed).

#### Trucks, tickets and money

- Vehicle inspections: a driver checks the assigned truck; an unsafe one puts it in maintenance and emails staff. A simple checklist, not a legal compliance record. Staff can change a truck's driver.
- Customers confirm or dispute a completed ticket; a dispute holds the invoice until staff resolve it (`upheld`, `adjusted` or `declined`). Events `tickets.disputed` and `tickets.dispute_resolved`. `GET /tickets` filters by `job_id` and `review_status`.
- Trip expenses with receipt photos; approved expenses are paid with the payout. Payouts carry `kind`, `expenses_cents` and `total_cents`.
- Driver settlement statements (JSON and PDF) with recorded adjustments (`SETTLEMENT_TIMEZONE`).
- Simulated payments (no real money, off by default): with `PAYMENT_PROVIDER=sim`, customers pay invoices and staff pay payouts through the simulated bank in `tools/bank-sim`, with failures, late returns, attempt history, a receipt and a staff notice. New statuses `processing` and `payment_returned`; events `invoices.paid` and `payments.returned`. A payout for a job can be paid only after the job is completed (`409` before; staff see `awaiting_completion`).
- Pay requests accept `expected_amount_cents` and answer `409 amount_changed` when the record holds another amount.
- `GET /invoices` and the CSV export filter by `status`.

#### Web and mobile apps

- Admin web: booking request inbox, dispatch board, orders and schedules, problem reports, reassigning, job timeline, messages, waiting time, disputes, inspections, expenses, settlements, offer countdown and driver duty.
- Customer web and app: request a haul, follow orders and arrival time, job timeline, confirm or dispute a ticket, pay an invoice.
- Driver app: duty switch, offer countdown and reject reasons, problem reports with a photo, vehicle check, messages, expenses with a receipt, settlement statement and payout totals.
- Driver app: location keeps being sent in the background during a trip (a notification on Android, the location indicator on iOS).
- Driver app: trip steps, notes, photos, ticket completion, problem reports, inspections, messages and expenses are kept without signal and sent later, also after an app restart. Uploads accept an `Idempotency-Key`, so a repeat adds nothing.

#### Operations and testing

- Business metrics, alert rules and an Operations dashboard. Alerts are not delivered anywhere.
- Role simulator (`tools/sim`): rule-based customers, a dispatcher, drivers, billing and an auditor that work through the API gateway against their own throwaway stack (`make sim-up`, `sim`, `sim-down`), with the `steady`, `busy`, `trouble` and `fullday` scenarios, a live feed (`-feed`), trip record and replay, and fault injection (`-faults`). CI runs `steady` with payments off and on. No AI model is used.

### Changed

- The demo users have the `offline_access` role. A realm imported by 0.1.0 needs it added (see the README).
- `photo_urls` on a ticket are now paths on the gateway (`/api/tickets/tickets/{id}/photos/{index}`) instead of absolute addresses. Clients must add the gateway origin.
- `POST /tracking/ping` answers `400` when latitude or longitude is missing or out of range.
- tracking-svc reads `OSRM_BASE_URL` for arrival times. Setting it sends live positions to that server.
- The Android apps no longer declare `READ_EXTERNAL_STORAGE` or `READ_MEDIA_IMAGES`.

### Fixed

- Web and mobile users are no longer signed out when the access token expires: the gateway and the apps renew it, up to the Keycloak idle and total limits, and sign-out ends the Keycloak session. A session that has ended shows a sign-in prompt.
- Keycloak sign-in in the mobile apps: the demo users were refused offline access; on Android the app crashed with a plain HTTP issuer and lost the redirect.
- Repeating a job's current status no longer publishes it again, so a job is completed, and billed, once.
- A staff status change to `accepted` now creates the ticket.
- Completing a completed ticket returns `409` and publishes nothing.
- A rejected job can be cancelled.
- Offering a job to an unknown driver returns `400`.
- A ping without a position is no longer stored as 0,0.
- ticket-svc no longer crashes on an empty database before dispatch-svc has created its tables.
- Admin web shows a driver heading to the dropoff as busy; ticket photos load from relative URLs; open jobs are no longer labelled as completed.
- Customer web: a rejected job keeps refreshing, and on a phone the menu wraps.
- Mobile apps load relative ticket photo URLs and send the sign-in token for photos only to the gateway; the driver job screen no longer goes blank when a refresh fails offline; lists and screens first opened without signal load once it returns; the customer job header follows status changes.

## [0.1.0] - 2026-12-21

### Added

- Services: seven Go services (dispatch, ticket, tracking, truck, invoice, payout, notification) behind an API gateway with per-client rate limiting, CORS and request size limits. Writes that rely on the session cookie, and sign-out, are accepted only from an allowed origin; return addresses must use an allowed origin.
- Dispatch and tickets: customers, drivers, a job lifecycle with offer, accept and reject, customer and driver names on each job for those who may read it, and tickets created on acceptance with photos, notes and route distance.
- Trucks: a truck registry with status changes.
- Authentication: Keycloak sign-in (OIDC with PKCE), `admin`, `dispatcher`, `driver` and `customer` roles with checks in each service, operator-driven driver and customer onboarding, and opt-in dev-login tokens for local work (off by default).
- Events: NATS JetStream with a transactional outbox.
- Invoices and payouts: drafts created when a job completes, invoice PDF and CSV export, setting invoice and payout amounts, and marking payouts paid. Customers see an invoice once it has an amount.
- Notifications: SMS and email on job, invoice and payout events, with SMTP and Twilio providers (partial: the push provider does not deliver yet).
- Tracking: GPS pings, job history, a live map, and geofence zones with enter and exit events (partial: no screen for drawing zones).
- Web apps: an admin dashboard and a customer portal.
- Mobile apps: Flutter driver and customer apps, run on simulators and emulators only. The customer map uses OpenStreetMap tiles and shows the OpenStreetMap credit.
- Observability: Prometheus metrics and alert rules, Grafana dashboards, Loki logs through Vector, and OpenTelemetry traces in Tempo.
- Tests and CI: Go unit and integration tests, web type checks and unit tests, and Flutter tests for the shared package and the customer app.
- Project: README, design notes, contribution, security and conduct documents, and the Apache License 2.0.
- Tool versions: Go 1.27, Node.js 26, PostgreSQL 19 with PostGIS 3.7, NATS 2.15.4, Keycloak 26.8.4, MinIO (`pgsty/minio` RELEASE.2026-08-04), Mailpit 1.35.1, Prometheus 3.17.0, Grafana 13.4.0, Loki 3.7.11, Tempo 3.1.2, Vector 0.64.0, OpenTelemetry Collector 0.167.0.

### Known limitations

- Invoices and payouts are drafted at $0 and an admin types the amounts; there is no automatic pricing.
- Push notifications do not reach devices: the apps register no device tokens and the provider uses a retired API.
- The driver app sends location only while the app is in the foreground and does not queue pings when offline.
- Web and mobile sessions do not refresh, so users are signed out when the access token expires.
- There is no production deployment setup: no production web build, and no release signing for the mobile apps.

See [FR.md](./FR.md) for the backlog.

[Unreleased]: https://github.com/tobiasworkstech/truck_work/compare/v0.2.0...HEAD
[0.2.0]: https://github.com/tobiasworkstech/truck_work/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/tobiasworkstech/truck_work/releases/tag/v0.1.0
