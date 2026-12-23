# Truck Work: feature and fix backlog

What is left to do before and after the first public release. For maintainers and contributors.

Date: 2026-12-23

- **ID**: area and number. Use it in issues and pull requests.
- **Priority**: P0 before publishing the repository; P1 before production use; P2 next; P3 later.
- **Effort**: S, M or L, relative size only.
- Items marked **Unconfirmed** were inferred and not verified in code or at run time.

## Summary

As of 2026-12-23. "Done" and "partly" come from the Status line of an item, which says what was proven and how; an item without one is open.

| Area | Done | Partly | Open |
|------|------|--------|------|
| Open source release (OSS) | 1 | 1 | 7 |
| Bugs and correctness (BUG) | 11 | 0 | 14 |
| Security (SEC) | 3 | 2 | 10 |
| Features (FEAT) | 15 | 2 | 16 |
| Mobile (MOB) | 1 | 1 | 4 |
| Web (WEB) | 1 | 0 | 4 |
| Platform and operations (OPS) | 1 | 0 | 16 |
| Tests and CI (TEST) | 0 | 1 | 4 |
| Simulation (SIM) | 3 | 4 | 1 |
| Docs (DOC) | 1 | 0 | 2 |
| **All 126** | **37** | **11** | **78** |

## Start here

The repository is public and private vulnerability reporting is on. Left from publishing: the social preview image (OSS-11).

Next, in this order:

- BUG-01: a single bad request from staff can trigger a panic.
- SEC-09: known fixes exist.
- OPS-14: nothing can sign in from another machine.
- BUG-10: needed before running more than one copy of a service.
- BUG-06: customers would get duplicate messages.
- MOB-01: live tracking is the point of the driver app.

## Open source release

| ID | Item | Priority | Effort |
|----|------|----------|--------|
| OSS-02 | Enable private vulnerability reporting on the repository | P0 | S |
| OSS-11 | Finish the repository settings | P0 | S |
| OSS-03 | Choose map tile providers for real use | P1 | S |
| OSS-05 | Respect public geocoding and routing service limits | P1 | M |
| OSS-06 | Ship third-party notices with any distributed binary or app | P1 | S |
| OSS-07 | Document licenses of the infrastructure images | P2 | S |
| OSS-08 | Make the proprietary Grafana assistant plugin opt-in | P2 | S |
| OSS-09 | Confirm the license of one web dependency | P2 | S |
| OSS-10 | Add a security contact link to the issue chooser | P3 | S |

Done: `LICENSE` (Apache-2.0), `NOTICE`, license line in the README, license fields in the web packages, license file in the shared mobile package, `CONTRIBUTING.md`, `SECURITY.md`, `CODE_OF_CONDUCT.md`, issue and pull request templates, `CHANGELOG.md`, map credit in the customer app, demo screenshots.

### License compatibility

An engineering check, not legal advice.

| Area | Finding | Result |
|------|---------|--------|
| Go modules compiled into services (57) | Apache-2.0, MIT, BSD | Compatible with notice obligations (OSS-06) |
| Web runtime packages | MIT, ISC, BSD, MIT or Apache-2.0; one with no license field | Compatible; confirm one (OSS-09) |
| Web build tools | Same, plus CC-BY-4.0 data (`caniuse-lite`) | Not shipped |
| Dart packages | BSD, MIT, Apache-2.0 | Compatible with notice obligations |
| Flutter SDK, Android Gradle and iOS pod dependencies | AppAuth iOS is Apache-2.0; the rest not checked | Unknown until checked |
| Infrastructure images | Grafana, Loki, Tempo, MinIO server: AGPL-3.0; Vector: MPL-2.0; PostGIS: GPL; others permissive (from upstream statements, not image contents) | Separate services, referenced only (OSS-07) |
| MinIO Go client | Apache-2.0 | Compatible |
| Grafana assistant plugin | Not open source | Needs action (OSS-08) |
| Sample photos | Plain color images | Compatible |
| Logos and icons | Original work by the project maintainer, covered by the project license | Compatible |
| Map tiles and geocoding | Attribution and usage terms | Credit shown; terms need action (OSS-03, OSS-05) |

No GPL, AGPL, LGPL, SSPL, BUSL or non-commercial license was found in Go, web or Dart code that is linked or shipped.

### Details

**OSS-02 Enable private vulnerability reporting on the repository**

- Problem: `SECURITY.md:7` names GitHub private reporting as the preferred channel; it is off until enabled in repository settings.
- Proposed change: Turn it on when the repository is created.
- Done when: The Security tab shows "Report a vulnerability".
- Status: done: GitHub reports private vulnerability reporting as enabled (checked 2026-12-23).

**OSS-03 Choose map tile providers for real use**

- Problem: The admin satellite layer loads Esri imagery directly (`web/admin/src/components/Map/LiveMap.tsx:67`), whose terms have not been checked for this use. The customer app loads the OpenStreetMap tile servers (`mobile/apps/customer/lib/screens/job_detail_screen.dart:143`), which are for light use only.
- Proposed change: Make the tile address and credit configurable, and pick providers whose terms allow the intended use.
- Done when: A deployment can set its own provider without changing code.

**OSS-05 Respect public geocoding and routing service limits**

- Problem: Address search calls the public Nominatim server from the browser (`web/admin/src/components/Map/LocationPicker.tsx:35`), and routing defaults to the public OSRM demo server (`docker-compose.yml:270`). Both have usage policies that rule out production load; Nominatim also forbids autocomplete-style use.
- Proposed change: Make both URLs configurable, search on submit, and tell deployers to use their own or a commercial service.
- Done when: Production use needs no public demo server, and search does not fire while typing.

**OSS-06 Ship third-party notices with any distributed binary or app**

- Problem: Dependencies are under Apache-2.0, MIT, BSD and ISC terms that require their notices to travel with distributed builds. Nothing generates them.
- Proposed change: Generate a third-party notices file in release builds; add a licenses page in the apps.
- Done when: Each released artifact includes the notices.

**OSS-11 Finish the repository settings**

- Problem: These can only be done once the repository exists on GitHub.
- Proposed change: Upload `presentation_assets/social_preview.png` under Settings, General, Social preview; set the description and topics; confirm that the first CI run is green (the README badge shows no status until the workflow has run).
- Done when: The preview shows when the repository link is shared and the badge is green.
- Status: partly done. Description and topics are set and CI is green on `main`; the social preview image is not uploaded (checked 2026-12-23).

- **OSS-07**: Grafana, Loki, Tempo and the MinIO server are AGPL-3.0. They run as separate services and are only referenced by Compose, not linked or redistributed. Say so in the README.
- **OSS-08**: `docker-compose.yml:210` installs `grafana-assistant-app`, which is not open source, at start. Leave it out by default.
- **OSS-09**: `@mapbox/jsonlint-lines-primitives` declares no license field.
- **OSS-10**: Once the repository URL exists, add a `contact_links` entry to `.github/ISSUE_TEMPLATE/config.yml`.

## Bugs and correctness

| ID | Item | Priority | Effort |
|----|------|----------|--------|
| BUG-01 | Creating an invoice without `customer_id` panics | P1 | S |
| BUG-03 | Completing a completed job publishes completion again | P1 | S |
| BUG-04 | Staff status change to `accepted` creates no ticket | P1 | S |
| BUG-05 | A completed ticket can be completed again | P1 | S |
| BUG-06 | Redelivered events send notifications twice | P1 | M |
| BUG-08 | Push provider uses a retired API | P1 | M |
| BUG-09 | Rate-limit responses drop messages | P2 | S |
| BUG-10 | Outbox drainer is not safe with more than one replica | P1 | M |
| BUG-11 | Failing events are redelivered without delay or limit | P1 | M |
| BUG-12 | Marking a $0 payout paid returns 500 | P2 | S |
| BUG-13 | Live map query reads all history and shows stale drivers | P1 | M |
| BUG-15 | Scripts assume the clone directory is `truck_work` | P2 | S |
| BUG-17 | Web and mobile users are signed out when the access token expires | P1 | M |
| BUG-18 | Admin job page can miss the ticket for older jobs | P2 | S |
| BUG-19 | Status chosen when creating an invoice is ignored | P2 | S |
| BUG-20 | Two services use the same migration file names | P2 | S |
| BUG-21 | Ticket route estimate cannot read live location with auth on | P2 | S |
| BUG-22 | Assigning a job publishes no event | P2 | S |
| BUG-23 | ticket-svc migration reads a dispatch-svc table | P2 | S |
| BUG-24 | `make up` ignores `AUTH_ENABLED` and `DEV_LOGIN_ENABLED` from `.env` | P3 | S |
| BUG-28 | Dev admin token has a different user ID from the seeded admin | P3 | S |
| BUG-29 | A rejected job cannot be cancelled | P2 | S |
| BUG-30 | Ticket photo URLs point at an internal address behind the gateway | P2 | S |
| BUG-31 | Admin Drivers page shows drivers heading to a dropoff as available | P3 | S |
| BUG-32 | Settlement PDF shows the driver's ID, not the name | P3 | S |

### Details

**BUG-01 Creating an invoice without `customer_id` panics**

- Problem: `services/invoice-svc/internal/invoice/invoice.go:262` dereferences `in.CustomerID` without a nil check.
- Proposed change: Validate required fields and return 400.
- Done when: A request without `customer_id` returns 400, with a test.

**BUG-03 Completing a completed job publishes completion again**

- Problem: `services/dispatch-svc/internal/jobs/jobs.go:529-531` allows any same-state transition, and `jobs.go:489-507` then publishes `jobs.completed` again.
- Proposed change: Treat a same-state request as a no-op.
- Done when: Repeating the request adds no outbox row.
- Status: done, proven on the simulation stack: a repeated completion returns 200 and adds no outbox row.

**BUG-04 Staff status change to `accepted` creates no ticket**

- Problem: `services/dispatch-svc/internal/jobs/jobs.go:486-488` publishes only a status change; `jobs.assigned`, which creates the ticket, is published only by `Accept` (`jobs.go:437`).
- Proposed change: Route that transition through `Accept`, or reject it.
- Done when: Every accepted job has a ticket.
- Status: done, proven on the simulation stack: a staff change to `accepted` through the API creates one ticket.

**BUG-05 A completed ticket can be completed again**

- Problem: `services/ticket-svc/internal/tickets/http.go:313-363` has no status check, and `tickets.go:281-286` overwrites `completed_at` and republishes.
- Proposed change: Update only when not completed; return 409 otherwise.
- Done when: A second call returns 409 and emits nothing.
- Status: done, proven on the simulation stack: the simulation audit finds that a completed ticket cannot be completed again.

**BUG-06 Redelivered events send notifications twice**

- Problem: `services/notification-svc/internal/notification/processor.go:109` sends before `processor.go:118` records, so the unique index cannot stop a second send.
- Proposed change: Claim the (event, channel) row before sending and record the outcome.
- Done when: Redelivering an event sends once.

**BUG-08 Push provider uses a retired API**

- Problem: `pkg/notify/fcm.go:48` posts to the legacy `/fcm/send` endpoint with a server key, which Google has shut down.
- Proposed change: Use the FCM HTTP v1 API with service account credentials.
- Done when: A test device receives a message (needs MOB-05).

**BUG-09 Rate-limit responses drop messages**

- Problem: `pkg/notify/fcm.go:65` and `pkg/notify/twilio.go:65` treat every 4xx, including 429, as permanent.
- Proposed change: Retry 408 and 429.
- Done when: Unit tests cover both as retryable.

**BUG-10 Outbox drainer is not safe with more than one replica**

- Problem: `pkg/events/outbox.go:94-104` selects pending rows without locking or claiming them, and `outbox.go:210` publishes without a message ID.
- Proposed change: Claim rows with `FOR UPDATE SKIP LOCKED` and set the NATS message ID.
- Done when: Two drainers on one database publish each event once.

**BUG-11 Failing events are redelivered without delay or limit**

- Problem: Consumers call `Nak` with no delay and set no maximum delivery count, for example `services/notification-svc/internal/notification/processor.go:62`. Failing outbox rows are also retried forever (`pkg/events/outbox.go:94-104`).
- Proposed change: Add backoff, a delivery limit and a dead-letter stream with an alert.
- Done when: A poison message ends in the dead-letter stream.

**BUG-12 Marking a $0 payout paid returns 500**

- Problem: `services/payout-svc/internal/payout/payout.go:408` returns a plain error that the handler treats as internal.
- Proposed change: Use a typed error mapped to 400 or 409.
- Done when: The request returns a 4xx.
- Status: done: paying a payout with nothing to pay returns `409 payout has nothing to pay`; covered by a payout integration test.

**BUG-13 Live map query reads all history and shows stale drivers**

- Problem: `services/tracking-svc/internal/tracking/Repo.go:139-141` runs `DISTINCT ON (driver_id)` over the whole table with no time window.
- Proposed change: Keep a latest-position table or filter by recent time.
- Done when: Drivers without a recent ping are not shown, and the query does not grow with history.

**BUG-15 Scripts assume the clone directory is `truck_work`**

- Problem: `rebuild.sh:133` and `rebuild.sh:141` address a container by project-derived name.
- Proposed change: Use `docker compose exec`, or set `name:` in the Compose file.
- Done when: The script works from any directory name.

**BUG-17 Web and mobile users are signed out when the access token expires**

- Problem: The web session cookie lives as long as the access token (`services/api-gateway/internal/session/session.go:129-140`), the realm sets 300 seconds (`deploy/keycloak/realm-export.json:8`), and `refresh` in `mobile/packages/core/lib/src/auth/keycloak_auth.dart:48` is not called.
- Proposed change: Store and use refresh tokens in the gateway and the apps.
- Done when: A session outlasts several token lifetimes.
- Status: done. Web proven on the simulation stack with real sign-in and a 60 second access token: both web apps stayed signed in past four lifetimes under parallel polling; idle expiry, an administrator logout and sign-out ended the session. Mobile proven with the same lifetime: the driver app on an iOS simulator (real tokens, the sign-in page filled by the test) and the customer app on an Android emulator (through the sign-in page) stayed signed in past many lifetimes. Not tried on physical phones.

**BUG-18 Admin job page can miss the ticket for older jobs**

- Problem: `web/admin/src/api/tickets.ts:48` searches only the first page of tickets.
- Proposed change: Filter by job ID on the server.
- Done when: The ticket is found regardless of age.
- Status: done: the admin job page asks for the ticket by job ID (`GET /tickets?job_id=`). The server filter is tested; the page has not been tried against a long ticket list.

**BUG-19 Status chosen when creating an invoice is ignored**

- Problem: The form offers paid and overdue (`web/admin/src/pages/Invoices.tsx:101-102`); the service always stores `pending` (`services/invoice-svc/internal/invoice/invoice.go:189`).
- Proposed change: Remove the choice or honor valid values.
- Done when: What is chosen is what is stored.

**BUG-20 Two services use the same migration file names**

- Problem: `services/payout-svc/internal/store/migrations/0004_outbox.sql:1` and `0005_audit_log.sql` have the same names as files in ticket-svc, and the shared table is keyed by name, so one of each pair is skipped. Harmless today because they are identical.
- Proposed change: Add a CI check for unique names; give new migrations a service prefix.
- Done when: CI fails on a duplicate name.

**BUG-21 Ticket route estimate cannot read live location with auth on**

- Problem: `services/ticket-svc/internal/tickets/routing.go:69` calls a staff-only tracking route with no credentials and silently falls back.
- Proposed change: Add service-to-service authentication.
- Done when: The estimate uses the live position with auth on.

**BUG-22 Assigning a job publishes no event**

- Problem: `Assign` (`services/dispatch-svc/internal/jobs/jobs.go:404`) emits nothing, so nothing can tell the driver about an offer. The admin text at `web/admin/src/pages/JobDetail.tsx:287` says it publishes `jobs.assigned`.
- Proposed change: Publish an offered event and correct the text.
- Done when: An offer produces one event.
- Status: done, proven on the simulation stack: an offer produces one `jobs.offered` event.

**BUG-23 ticket-svc migration reads a dispatch-svc table**

- Problem: `services/ticket-svc/internal/store/migrations/0003_ticket_customer.sql:1` onward backfills from `jobs`, so on an empty database it depends on start order. Unconfirmed: the restart policy may hide it.
- Proposed change: Move the backfill out of the schema migration.
- Done when: ticket-svc starts first on an empty database without errors.
- Status: done: ticket-svc waits for the `jobs` table before that migration (`services/ticket-svc/internal/store/migrate.go`).

**BUG-24 `make up` ignores `AUTH_ENABLED` from `.env`**

- Problem: `scripts/compose-up.sh:98` exports a value from `config.yml`, which overrides `.env`.
- Proposed change: Read `.env` first.
- Done when: The value in `.env` takes effect.

**BUG-28 Dev admin token has a different user ID from the seeded admin**

- Problem: `pkg/auth/jwt.go:109` uses a placeholder ID, so audit entries do not match the seeded admin.
- Proposed change: Use the seeded ID, and keep the mobile dev login in step.
- Done when: Audit entries from the dev admin token carry the seeded admin's ID.

**BUG-29 A rejected job cannot be cancelled**

- Problem: `validTransition` (`services/dispatch-svc/internal/jobs/jobs.go:528-554`) has no case for `rejected`, so staff get 409. Confirmed on the simulation stack.
- Proposed change: Allow `rejected` to `cancelled`.
- Done when: Staff can cancel a rejected job, with the transition in the test matrix.
- Status: done, proven on the simulation stack: the simulation cancels a rejected job.

**BUG-30 Ticket photo URLs point at an internal address behind the gateway**

- Problem: The gateway sets the upstream host (`services/api-gateway/internal/proxy/proxy.go:77`) and ticket-svc builds `photo_urls` from it (`services/ticket-svc/internal/tickets/http.go:210-217`), so a ticket read through the gateway links to ticket-svc directly. SEC-12 covers only the trusted header.
- Proposed change: Return relative URLs, or build them from a configured public address.
- Done when: Photo URLs from a ticket read through the gateway load.
- Status: done, proven on the simulation stack: photo links are gateway paths and load in the admin and both mobile apps.

**BUG-31 Admin Drivers page shows drivers heading to a dropoff as available**

- Problem: The busy statuses omit `en_route_dropoff` (`web/admin/src/pages/Drivers.tsx:12`).
- Proposed change: Add it.
- Done when: A driver on the way to a dropoff shows as busy.
- Status: done, proven on the simulation stack: the admin app shows a driver heading to the dropoff as busy.

**BUG-32 Settlement PDF shows the driver's ID, not the name**

- Problem: `services/payout-svc/internal/payout/pdf.go` prints the driver's ID. payout-svc stores no names and has no client for the service that does.
- Proposed change: Send the name to payout-svc with its job events, or add an internal lookup in dispatch-svc.
- Done when: The statement names the driver.

## Security

| ID | Item | Priority | Effort |
|----|------|----------|--------|
| SEC-04 | Sign-out does not end the provider session on its own | P2 | S |
| SEC-05 | Grafana anonymous access over a role that can read all tables | P1 | S |
| SEC-06 | Services start with well-known secrets | P1 | S |
| SEC-07 | Realm import is not hardened | P1 | S |
| SEC-08 | Demo people and vehicles are created by migrations | P1 | M |
| SEC-09 | Go dependencies with known vulnerabilities | P1 | S |
| SEC-10 | Web dependencies with known vulnerabilities | P1 | S |
| SEC-11 | Service metrics are reachable through the gateway | P2 | S |
| SEC-12 | Photo URLs are built from a client-supplied header | P2 | S |
| SEC-13 | Internal error text is returned to clients | P2 | S |
| SEC-14 | Location pings are not validated or limited per driver | P2 | S |
| SEC-15 | Location and message data is kept forever | P1 | M |
| SEC-16 | Uploaded photos keep metadata and have no count limit | P2 | S |
| SEC-17 | Weak session keys are accepted | P2 | S |
| SEC-18 | Log shipper mounts the Docker socket | P3 | M |

### Details

**SEC-04 Sign-out does not end the provider session on its own**

- Problem: The gateway sends no ID token hint to the provider logout (`services/api-gateway/internal/oidc/oidc.go`, `logout`), so the provider asks the user to confirm, and its session stays open until they do.
- Proposed change: Keep the ID token, or a way to end the session server-side, and send the hint.
- Done when: One click signs the user out of both.
- Status: done: sign-out ends the Keycloak session with the refresh token, before the browser is sent on. Proven on the simulation stack.

**SEC-05 Grafana anonymous access over a role that can read all tables**

- Problem: `deploy/postgres/init.sql:24` grants read on every table, including contact details, and `docker-compose.yml:200-201` enables anonymous viewing. The path from one to the other is Unconfirmed.
- Proposed change: Turn anonymous access off by default and grant only the tables dashboards need.
- Done when: The role cannot read contact data.

**SEC-06 Services start with well-known secrets**

- Problem: Credentials and the internal token have public defaults (`docker-compose.yml:240`).
- Proposed change: Refuse default values when auth is on.
- Done when: A production-mode start with a default secret fails.

**SEC-07 Realm import is not hardened**

- Problem: `deploy/keycloak/realm-export.json:29` does not require TLS, `:38` has brute-force protection off, and it contains demo users.
- Proposed change: Provide a separate production realm without demo users.
- Done when: Production setup imports the hardened realm.

**SEC-08 Demo people and vehicles are created by migrations**

- Problem: Seed rows are part of schema migrations, so they reach every installation (`services/dispatch-svc/internal/store/migrations/0009_contact_info.sql:16`, `services/truck-svc/internal/store/migrations/0002_seed_trucks.sql:1`).
- Proposed change: Move seeding to a development-only step.
- Done when: A new production database has no demo rows.

**SEC-09 Go dependencies with known vulnerabilities**

- Problem: `govulncheck` reports issues in `golang.org/x/net`, `golang.org/x/text`, `go.opentelemetry.io/otel` and `github.com/go-jose/go-jose/v4` (`pkg/go.mod:1` and each service module).
- Proposed change: Update the modules and add the check to CI.
- Done when: `govulncheck ./...` is clean in every module.

**SEC-10 Web dependencies with known vulnerabilities**

- Problem: `npm audit` reports 17 findings for admin and 16 for customer (`web/admin/package.json:1`), some rated critical. Those inspected are in build and test tooling; not all were inspected.
- Proposed change: Update, including the test runner.
- Done when: No high or critical findings.

**SEC-11 Service metrics are reachable through the gateway**

- Problem: Whole path prefixes are proxied (`services/api-gateway/cmd/api-gateway/main.go:140`), including each service's `/metrics`.
- Proposed change: Block operational paths at the gateway.
- Done when: Those paths return 404.
- Status: done: the gateway answers `404` for each service's `/metrics` and every `/internal/` path; covered by a gateway test. The gateway's own `/metrics` is still served.

**SEC-12 Photo URLs are built from a client-supplied header**

- Problem: `services/ticket-svc/internal/tickets/http.go:210-211` trusts `X-Forwarded-Host`.
- Proposed change: Return relative URLs.
- Done when: The header has no effect.
- Status: done, proven on the simulation stack: `X-Forwarded-Host` has no effect on photo URLs.

**SEC-13 Internal error text is returned to clients**

- Problem: `services/payout-svc/internal/payout/http.go:241` and `services/tracking-svc/internal/tracking/Handler.go:267` send `err.Error()`.
- Proposed change: Log the detail and return a generic message.
- Done when: Database errors never appear in responses.

**SEC-14 Location pings are not validated or limited per driver**

- Problem: `services/tracking-svc/internal/tracking/Handler.go:81` accepts any coordinates and timestamps.
- Proposed change: Check ranges, timestamp age, job state and rate.
- Done when: Out-of-range input returns 400.
- Status: partly done: a missing or out-of-range position returns `400`. Timestamp age, job state and rate per driver are not checked.

**SEC-15 Location and message data is kept forever**

- Problem: Location history (`services/tracking-svc/internal/tracking/Repo.go:72`) and the notification log with recipients have no deletion or retention period.
- Proposed change: Add configurable retention and document what is collected.
- Done when: Old rows are removed on schedule.
- Status: partly done: job messages are deleted `MESSAGE_RETENTION_DAYS` (90) after the job ends. Location history and the notification log are still kept.

**SEC-16 Uploaded photos keep metadata and have no count limit**

- Problem: `services/ticket-svc/internal/tickets/http.go:227` stores the file as received.
- Proposed change: Strip metadata and cap photos per ticket.
- Done when: Stored files have no EXIF location.

**SEC-17 Weak session keys are accepted**

- Problem: `services/api-gateway/internal/session/session.go:74` hashes any short value into a key.
- Proposed change: Require at least 32 random bytes when auth is on.
- Done when: A short key stops startup.

**SEC-18 Log shipper mounts the Docker socket**

- Problem: `docker-compose.yml:157` gives the container access to the Docker API.
- Proposed change: Use a socket proxy or a file-based source in production.
- Done when: The production setup mounts no socket.

## Features

| ID | Item | Priority | Effort |
|----|------|----------|--------|
| FEAT-01 | Rate cards and automatic pricing | P2 | L |
| FEAT-02 | Invoice line items and tax | P2 | M |
| FEAT-03 | Payment recording | P3 | M |
| FEAT-04 | Accounting export | P3 | M |
| FEAT-05 | Assign a truck to a job | P2 | M |
| FEAT-06 | Edit and reschedule jobs, with a calendar view | P2 | M |
| FEAT-07 | Edit and deactivate customers, drivers and trucks | P2 | M |
| FEAT-08 | Signature as proof of delivery | P2 | M |
| FEAT-09 | Weigh tickets and tonnage | P2 | M |
| FEAT-10 | Multiple companies in one installation | P2 | L |
| FEAT-11 | Geofence editor and actions | P2 | M |
| FEAT-12 | Notify drivers of offers | P2 | S |
| FEAT-13 | Maintenance and document expiry | P3 | M |
| FEAT-14 | Hours of service | P3 | L |
| FEAT-15 | Operational reports | P3 | M |
| FEAT-16 | OpenAPI description, API keys and webhooks | P3 | L |
| FEAT-17 | Customer self-signup | P3 | M |
| FEAT-18 | Customer booking requests | P2 | M |
| FEAT-19 | Arrival estimate for the customer | P2 | M |
| FEAT-20 | Job timeline | P2 | S |
| FEAT-21 | Waiting time (detention) | P2 | M |
| FEAT-22 | Reasons for reject and cancel | P2 | S |
| FEAT-23 | Multi-load orders and repeating jobs | P2 | L |
| FEAT-24 | Offer expiry and re-offer | P2 | M |
| FEAT-25 | Driver availability | P2 | S |
| FEAT-26 | Suggested driver | P3 | M |
| FEAT-27 | Report a problem from the road | P2 | M |
| FEAT-28 | Vehicle inspection before and after a shift | P3 | M |
| FEAT-29 | Messages on a job | P3 | M |
| FEAT-30 | Customer confirms or disputes a ticket | P3 | M |
| FEAT-31 | Trip expenses | P3 | M |
| FEAT-32 | Driver settlement statement | P3 | M |
| FEAT-33 | Pay invoices and payouts through a payment provider | P2 | L |

Suggested order: FEAT-20, BUG-22, FEAT-22, FEAT-18, FEAT-24, FEAT-25, then pricing (FEAT-01, FEAT-02, FEAT-21).

- **FEAT-01**: Price invoices and payouts from customer and driver rates (flat, per load, mile, hour or ton). Today both are drafted at $0 and typed in by an admin.
- **FEAT-02**: Several charges per invoice, with tax and integer or decimal money in Go instead of floating point.
- **FEAT-03**: Record payments, mark invoices paid and show overdue ones.
- **FEAT-04**: Export payouts and invoices in formats accounting tools accept; only invoice CSV exists.
- **FEAT-05**: Jobs have no truck; link them and check availability.
- **FEAT-06**: There is no job update endpoint.
- **FEAT-07**: These records can be created but largely not edited.
- **FEAT-08**: Capture the receiver name and signature on the ticket.
- **FEAT-09**: Record weights and material, and use them in pricing.
- **FEAT-10**: No record carries a company ID. Decide first; see below.
- **FEAT-11**: Draw zones in the admin app, debounce GPS noise, and act on enter and exit events (move the job to on site, tell the customer the driver arrived, stamp the arrival time on the ticket).
- **FEAT-12**: Send a push or SMS when a job is offered (after BUG-22). Sending SMS at volume in the US also needs carrier registration. Status: partly done, the SMS is produced and logged on the simulation stack; delivery through a real provider is not proven and push is not sent.
- **FEAT-13**: Track service dates, licenses and insurance with reminders.
- **FEAT-14**: Record driving and rest time.
- **FEAT-15**: Loads, revenue and driver activity by period.
- **FEAT-16**: Let other systems integrate without reading the source.
- **FEAT-17**: Accounts are created only by an operator. Self-signup needs registration in the realm, the `customer` role by default, and creating the customer record on first sign-in.

**FEAT-18 Customer booking requests**

- Problem: `POST /jobs` is staff only (`services/dispatch-svc/internal/jobs/http.go:34`), so a customer cannot ask for a load in the apps.
- Proposed change: The customer submits a request (pickup, dropoff, material, time); the dispatcher approves it into a job or declines with a reason. Take the customer from the token, not the request body as job creation does (`http.go:59-61`).
- Done when: A customer can submit and follow a request, and cannot create one for another customer.
- Status: done, proven on the simulation stack: requested, followed, withdrawn, approved and declined in the web and mobile apps.

**FEAT-20 Job timeline**

- Problem: Jobs keep only `created_at` and `updated_at` (`services/dispatch-svc/internal/jobs/jobs.go:65-66`), with no per-status times; audit entries are written only for create, assign and complete.
- Proposed change: Store each transition with time and actor, in the same transaction as the status change; show it in the admin and customer apps. Foundation for FEAT-15, FEAT-21 and OPS-18.
- Done when: Every status change of a job is listed with its time and actor.
- Status: done, proven on the simulation stack: shown in the admin and customer web apps and the customer mobile app.

**FEAT-22 Reasons for reject and cancel**

- Problem: Reject reads no body (`services/dispatch-svc/internal/jobs/http.go:220-224`), and cancel is only a status value (`http.go:266-268`).
- Proposed change: Accept a reason for both, store it and show it to the dispatcher.
- Done when: A rejected or cancelled job shows why.
- Status: done, proven on the simulation stack: reasons given in the driver and admin apps show to the dispatcher; the customer sees the cancel reason only.

**FEAT-24 Offer expiry and re-offer**

- Problem: An unanswered offer stays `offered` until someone acts; nothing expires it (`services/dispatch-svc/internal/jobs/jobs.go:248-276`).
- Proposed change: Expire offers after a configurable time, then return the job to the dispatcher's queue or offer it to the next driver. After BUG-22.
- Done when: An unanswered offer expires and the dispatcher sees it.
- Status: done, proven on the simulation stack: an offer expires, a late accept is refused and the job returns to the dispatcher. There is no automatic offer to the next driver.

**FEAT-25 Driver availability**

- Problem: `drivers.status` is set to `available` at creation (`services/dispatch-svc/internal/drivers/drivers.go:51`) and nothing updates it. The admin Drivers page derives "busy" from job statuses (see BUG-31).
- Proposed change: Drivers go on and off duty in the app; warn when offering a job to an off-duty or busy driver. Legal hours are FEAT-14.
- Done when: The dispatcher sees who is on duty and busy, including drivers heading to a dropoff.
- Status: done, proven on the simulation stack: drivers go on and off duty in the app and the admin warns about off-duty and busy drivers.

- **FEAT-19**: There is no arrival estimate, only a route estimate on the ticket (`services/ticket-svc/internal/tickets/routing.go:18`). Compute one from the live position and routing; needs BUG-21, and OSS-05 for the routing provider. Status: done, proven on the simulation stack: the arrival time and the "last position" line show in the customer web and mobile apps. The estimate used was the straight-line one; routing through OSRM and use on Android are not proven.
- **FEAT-21**: Measure time on site beyond a free allowance and propose a charge for the invoice and payout. Needs FEAT-20; pricing through FEAT-01 and FEAT-02. Status: done for the measuring and suggesting part, proven on the simulation stack with a non-zero rate and backdated arrival times: staff see the waiting time and the suggested charge on the job, invoice and payout, fill the amount and save it; customers never receive it. The payout suggestion counts only the waiting of the driver who completed the job. Pricing is still FEAT-01 and FEAT-02.
- **FEAT-23**: Today each load is a separate job. One order covers N loads of the same pickup, dropoff and material, shared among drivers, with loads done against loads ordered, and can repeat on a schedule. Status: done, proven on the simulation stack: orders created and cancelled in the admin app, progress shown in the admin and customer web and mobile apps, and a repeating schedule that created its order, paused and resumed. Daylight-saving behaviour is covered by tests only.
- **FEAT-26**: Rank drivers by distance to pickup, availability and current workload; the dispatcher decides. After FEAT-25 and BUG-13. Status: done, proven on the simulation stack for showing the list in the admin assign picker with off-duty drivers last; ordering by distance and workload is covered by tests only.
- **FEAT-27**: Drivers report a delay, breakdown, closed site or refused load with a note and photo. Flag the job, alert the dispatcher and allow reassignment mid-trip; today only `pending`, `assigned`, `offered` and `rejected` jobs can be reassigned (`services/dispatch-svc/internal/jobs/jobs.go:258-259`). Status: done, proven on the simulation stack: reported from the driver app with a photo while offline, shown and resolved in the admin app, and a job under way moved to another driver while the first one had unsent actions (iOS simulator, dev sign-in; the camera itself, a physical device and Android are not tried). Flagged jobs are shown by a count in the admin menu; no message is sent to the dispatcher.
- **FEAT-28**: A checklist with defects; an unsafe defect moves the truck to `maintenance`. Relates to FEAT-05 and FEAT-13.
  - Status: done. Proven on the simulation stack: an unsafe result and return to service through the web apps, and a check with a failed item made offline and then sent once from the driver app on an iOS simulator. An unsafe result was not entered on a phone.
- **FEAT-29**: Dispatcher and driver messages kept with the job; retention follows SEC-15.
  - Status: done. Proven on the simulation stack between the admin web app and the driver app on an iOS simulator, including a message written offline and sent once.
- **FEAT-30**: The customer confirms or disputes a ticket; a dispute holds the invoice until staff resolve it.
  - Status: done. Proven on the simulation stack: all three outcomes through the web apps; confirm, dispute, held invoice and the staff answer in the customer app on an Android emulator.
- **FEAT-31**: Fuel, tolls and scale fees with a receipt photo; approved ones are added to the payout.
  - Status: done. Proven on the simulation stack: a receipt sent once after being offline in the driver app on an iOS simulator, approved, and paid with the payout.
- **FEAT-32**: Payouts grouped by pay period, with adjustments, as one PDF. Export to accounting tools is FEAT-04.
  - Status: done. Proven on the simulation stack: statement and PDF with an adjustment in the admin web app, totals and the opened PDF in the driver app on an iOS simulator. Accounting export is FEAT-04.

**FEAT-33 Pay invoices and payouts through a payment provider**

- Problem: Marking a payout paid only changes its status and publishes an event (`services/payout-svc/internal/payout/payout.go:394-447`), invoice routes give customers no way to pay (`services/invoice-svc/internal/invoice/http.go:37-42`), and no route marks an invoice paid. FEAT-03 records payments made elsewhere; this one moves the money.
- Proposed change: A payment provider interface, off by default, with the simulated bank (SIM-08) as the first provider. A real provider is out of scope.
- Done when: A customer pays an invoice and staff pay a payout through the provider, each becomes paid only once the transfer settles, and a repeated request or webhook pays once.
- Status: done with the SIMULATED bank only, proven on the simulation stack through both web apps: a customer pays, staff pay a driver for a completed job, failed and returned payments can be retried, repeated clicks move money once and the ledger balances. In the mobile apps: a customer paid on an Android emulator, including a refused payment tried again and a changed amount, and a driver saw payout totals on an iOS simulator. There is no real provider.

## Mobile

| ID | Item | Priority | Effort |
|----|------|----------|--------|
| MOB-01 | Location stops in the background and when leaving the job screen | P1 | M |
| MOB-02 | Failed location pings are lost | P1 | M |
| MOB-03 | Android release builds use debug signing | P1 | S |
| MOB-05 | Register device tokens for push | P2 | M |
| MOB-06 | Keep trip progress across restarts | P3 | S |
| MOB-07 | Queue trip actions made offline | P2 | M |

### Details

**MOB-01 Location stops in the background and when leaving the job screen**

- Problem: Settings have no background mode (`mobile/packages/core/lib/src/services/location_tracker.dart:46-49`), and `mobile/apps/driver/lib/screens/job_detail_screen.dart:303-307` stops tracking when the screen is removed.
- Proposed change: Run tracking for the life of the active job, with platform background support.
- Done when: Pings continue with the screen closed and the phone locked.
- Status: built; partly proven. On the simulation stack pings continued with the driver app in the background on an iOS simulator and on an Android emulator, with the indicator or notification shown, and stopped on Android when the job was cancelled. Still to prove: a locked screen, leaving the job screen, and physical phones. A truck that has not moved 10 m sends nothing until the app asks for a fix after 2 minutes, by design (`distanceFilter` and `parkedAfter` in `location_tracker.dart`); that fallback has not been tried on a simulator or phone.

**MOB-02 Failed location pings are lost**

- Problem: `mobile/packages/core/lib/src/services/location_tracker.dart:107` catches the error and keeps no queue.
- Proposed change: Queue on the device and send when connected.
- Done when: Pings made offline arrive later, in order.

**MOB-03 Android release builds use debug signing**

- Problem: `mobile/apps/driver/android/app/build.gradle.kts:40` and the customer equivalent.
- Proposed change: Read a release keystore from local configuration.
- Done when: A release build is signed with a non-debug key.

- **MOB-05**: Neither app registers for push. Needs a notification plugin, permission request, a place to store device tokens and an authenticated route to register them.
- **MOB-06**: Client-only trip steps are held in memory.

**MOB-07 Queue trip actions made offline**

- Problem: A trip action sent without a connection has to be kept and replayed without being applied twice. MOB-02 covers only location pings.
- Proposed change: Queue actions on the device and replay them in order, with idempotency keys on the server. Related: BUG-03, BUG-05.
- Done when: A trip worked offline reaches the server once after reconnecting.
- Status: done for the trip flow: a trip worked with the gateway unreachable reached the server once after reconnecting (iOS simulator, dev sign-in; not tried on a physical device or Android). Photo uploads take an `Idempotency-Key`. There is no offline read cache, so a screen first opened without signal shows an error until the connection returns.

## Web

| ID | Item | Priority | Effort |
|----|------|----------|--------|
| WEB-02 | Remove the built-in demo identity from the customer app | P2 | S |
| WEB-04 | Accessibility pass | P3 | M |
| WEB-05 | Translations, currency and units | P3 | M |
| WEB-07 | Live map labels overlap | P3 | M |
| WEB-08 | Dispatch board | P2 | M |

- **WEB-02**: `web/customer/src/auth/token.ts` returns a "Dev Customer" identity in all builds.
- **WEB-04**: Many form labels are not tied to their controls.
- **WEB-05**: Text is English only and the currency sign is fixed.
- **WEB-07**: Driver, pickup and dropoff labels cover each other when points are close. Show details on hover or selection, or avoid collisions.
- **WEB-08**: The admin app has a job list and a summary dashboard, but no dispatch board (`web/admin/src/pages/JobsList.tsx`, `Dashboard.tsx`). One screen with unassigned, offered, active and late jobs by driver, assignment by drag, and a keyboard alternative. Status: done, proven on the simulation stack: offering by drag and by the driver list. Late-job marking is unit tested only.

## Platform and operations

| ID | Item | Priority | Effort |
|----|------|----------|--------|
| OPS-01 | Production build for the web apps | P1 | M |
| OPS-02 | Production deployment definition | P1 | L |
| OPS-03 | Backups and restore | P1 | M |
| OPS-04 | Deliver alerts | P1 | S |
| OPS-05 | Readiness checks | P2 | S |
| OPS-07 | Clean up sent outbox rows | P2 | S |
| OPS-08 | Replicate JetStream streams | P2 | S |
| OPS-09 | Authenticated, encrypted SMTP | P2 | S |
| OPS-10 | Verify auth-on on Linux | P2 | S |
| OPS-11 | Wait for consumers and drainer on shutdown | P3 | S |
| OPS-12 | Choose a maintained object store image | P2 | S |
| OPS-13 | `rebuild.sh` stops unrelated processes | P3 | S |
| OPS-14 | Public addresses are fixed to localhost | P1 | M |
| OPS-15 | Pass the remaining service settings through Compose | P2 | S |
| OPS-16 | Rate limit on the services themselves | P3 | S |
| OPS-17 | Let the tracking simulator send a token | P3 | S |
| OPS-18 | Business metrics and alerts | P2 | S |

### Details

**OPS-01 Production build for the web apps**

- Problem: Compose runs both apps with the Vite development server (`docker-compose.yml:434`); there is no production image.
- Proposed change: Add a multi-stage build served as static files.
- Done when: An image serves the built apps.

**OPS-02 Production deployment definition**

- Problem: The only definition is the development Compose file, with Keycloak in development mode (`docker-compose.yml:85`).
- Proposed change: Provide a hardened Compose file or Helm chart with TLS and secrets.
- Done when: A documented install works on a clean Linux host.

**OPS-03 Backups and restore**

- Problem: Postgres and object data live in local volumes (`docker-compose.yml:488`) with no backup job.
- Proposed change: Add backup scripts and test a restore.
- Done when: A restore from backup is documented and verified.

**OPS-04 Deliver alerts**

- Problem: `deploy/prometheus/rules.yml:5` defines alerts but no Alertmanager is configured, and the down alert does not match the gateway.
- Proposed change: Add Alertmanager and cover the gateway.
- Done when: Stopping the gateway sends a notification.

**OPS-14 Public addresses are fixed to localhost**

- Problem: `docker-compose.yml` fixes the token issuer, the invite link and Keycloak's public address to `localhost`, the gateway's sign-in callback and return address are not passed through, and the realm file allows only local redirect addresses.
- Proposed change: Take the public addresses from the environment.
- Done when: Web sign-in works from another machine over HTTPS.

- **OPS-05**: `/healthz` does not check the database or NATS.
- **OPS-07**: Published rows are never deleted.
- **OPS-08**: Streams are created with one replica although Compose runs a three-node cluster.
- **OPS-09**: Senders are built without credentials.
- **OPS-10**: Unconfirmed: the `localhost:host-gateway` mapping may not reach loopback-only ports on native Linux Docker.
- **OPS-11**: Shutdown waits only for the HTTP server.
- **OPS-12**: The upstream MinIO images can no longer be pulled, so Compose uses the community build `pgsty/minio`. Decide whether to keep it or move to another S3-compatible store.
- **OPS-13**: It stops every process whose command line matches `vite`, any `flutter run` and Go service names.
- **OPS-15**: `TRUSTED_PROXY_CIDRS`, rate limits, timeouts and the Keycloak service account are read by the services but not passed by Compose.
- **OPS-16**: Only the gateway limits requests; needed before a service port is exposed.
- **OPS-17**: `simulate_tracking.sh` stops with a message when auth is on. The role agents (SIM-01) cover the signed-in case.
- **OPS-18**: Apart from runtime metrics, only HTTP and publish metrics exist (`pkg/metrics/metrics.go:25-48`). Add offer-to-accept time, jobs per status, late jobs, and completed jobs with no invoice or payout, with alerts. No customer or driver IDs as labels.
  - Status: done. The Operations dashboard was loaded in a throwaway Grafana with Prometheus against the simulation stack and one alert (ServiceDown) was made to fire. The business alert rules pass `promtool` but none was made to fire.

## Tests and CI

| ID | Item | Priority | Effort |
|----|------|----------|--------|
| TEST-01 | Lint, vulnerability and secret scans in CI | P1 | S |
| TEST-02 | Build images, web bundles and apps in CI | P2 | M |
| TEST-03 | Integration tests for the other services | P2 | M |
| TEST-04 | End-to-end event flow test | P3 | M |
| TEST-05 | Check in CI that the API reference matches the routes | P3 | S |

### Details

**TEST-01 Lint, vulnerability and secret scans in CI**

- Problem: `.github/workflows/ci.yml:24` runs vet and tests only.
- Proposed change: Add a Go linter, `govulncheck`, `npm audit` and a secret scanner.
- Done when: A pull request with a known-vulnerable module fails.

- **TEST-02**: None of these are built today.
- **TEST-03**: The make target covers dispatch, ticket, payout, invoice and tracking; truck-svc has an integration test that the target does not run. The notification processor holds a concrete store, so its send and retry paths are hard to unit test.
- **TEST-04**: Assert job completion produces ticket, invoice and payout, and measure how long consumers take. See SIM-01 and SIM-02.
  - Status: partly done. The auditor (`tools/sim`) checks that every completed job has one ticket, invoice and payout, and passes against the simulation stack. How long consumers take is not measured. The CI job that would run it has not run yet (SIM-02).
- **TEST-05**: The README lists routes by hand, and there is no OpenAPI description (FEAT-16).

## Simulation

Agents play each role against the real API, so workflows can be tried and checked without people or phones.

| ID | Item | Priority | Effort |
|----|------|----------|--------|
| SIM-01 | Role agents: dispatcher, drivers, customer, billing and an auditor | P2 | M |
| SIM-02 | Run the simulator in CI | P2 | S |
| SIM-03 | More personas | P2 | M |
| SIM-04 | Fault injection | P2 | M |
| SIM-05 | Language-model agents | P3 | L |
| SIM-06 | Watch a run live | P3 | S |
| SIM-07 | Replay a recorded trip | P3 | M |
| SIM-08 | Simulated bank | P2 | M |

### Details

**SIM-01 Role agents**

- Problem: Trying a whole workflow takes several people or devices.
- Proposed change: Rule-based, seeded agents that act only through the gateway with their own role's token; an auditor checks the outcomes.
- Done when: A run takes jobs from creation to billing and the auditor reports the result.
- Status: done, in `tools/sim` (`make sim-up`, `make sim`, `make sim-down`). The steady, busy, trouble and fullday runs pass the audit on the simulation stack with payments off and on; auth-off mode is only unit tested.

- **SIM-02**: A short seeded run on an isolated stack, with the report uploaded. Covers TEST-04 once green.
  - Status: added, not yet run in CI. The `sim` job in `ci.yml` runs `steady` with payments off and on and uploads the report; the job itself has not run on GitHub.
- **SIM-03**: More drivers and several customers. With auth on, dev login has only three drivers and one customer (`pkg/auth/jwt.go:105-137`), so use real Keycloak sign-ins created by onboarding rather than adding fixed tokens. Add a yard or fleet manager once FEAT-05 exists.
  - Status: done, apart from the yard or fleet manager. Two more customers are onboarded through the staff API and sign in to the simulation stack's Keycloak; there are still three drivers.
- **SIM-04**: Restart a service, stop NATS, delay consumers and duplicate deliveries during a run; the auditor must still find one ticket, invoice and payout per job. Verifies BUG-06, BUG-10 and BUG-11.
  - Status: mostly done (`-faults`). Runs with each service and the simulated bank restarted, one at a time, and one with NATS paused, passed the audit. The stack's settings have the bank duplicate and reorder some webhooks. Duplicate NATS deliveries are not injected, and consumers are delayed only by restarting them.
- **SIM-05**: Optional. A model picks the next action from the role's allowed list, to try unscripted behavior and message text (FEAT-29). Off by default and never in CI; needs an API key and a spend limit; synthetic data only; actions pass the same rules, and decisions are recorded so a run can be replayed.
  - Status: not built.
- **SIM-06**: A pace that suits the live map and a feed of who did what, for demos and training.
  - Status: done (`-feed`, `-speed`). The page was viewed during a run.
- **SIM-07**: Drive an anonymized GPS trace in place of straight-line movement.
  - Status: partly done. `-record` saves a run's trips and `-replay` drives them again, shown on the simulation stack with altered positions. The positions are made-up demo data; no real or anonymized GPS trace has been driven, and a leg is used only if it ends at that job's destination.
- **SIM-08**: Company, customer and driver accounts, a double-entry ledger, transfers that settle later or fail, and signed webhooks. No real money or real bank data. With FEAT-33, the auditor (SIM-01) can also check the ledger against invoices and payouts. The bank is in `tools/bank-sim` and tested on its own; connecting it is FEAT-33. Status: done, connected through FEAT-33 and exercised by the simulation.

## Docs

| ID | Item | Priority | Effort |
|----|------|----------|--------|
| DOC-01 | Production hardening guide | P1 | M |
| DOC-02 | Bring the design notes up to date | P2 | S |
| DOC-03 | Fix contradictory comments on the internal contacts route | P3 | S |

### Details

**DOC-01 Production hardening guide**

- Problem: `SECURITY.md:35` lists settings to change but there is no procedure.
- Proposed change: Write an install and hardening guide with OPS-02.
- Done when: A new operator can follow it end to end.

- **DOC-02**: `LLD.md` section 10 described push and notification de-duplication as working. Status: done, it now says that redelivery can send twice (BUG-06) and that push does not deliver (BUG-08).
- **DOC-03**: One comment says the gateway routes it and another says it never does.

## Good first issues

- BUG-01
- BUG-19
- BUG-28
- OPS-17
- SEC-13
- DOC-03

## Decisions needed

- **License**: decided, Apache-2.0.
- **CLA or DCO**: none is required today.
- **Single or multiple companies** per installation (FEAT-10). Deciding late means changing every table.
- **One database or one per service.** Today services share a database and read each other's tables (`services/invoice-svc/internal/invoice/enrich.go:103`). Either accept that and document it, or replace those reads with events.
- **Money**: integer minor units or a decimal type, and which currencies (FEAT-02).
- **Map, geocoding and routing providers** (OSS-03, OSS-05).
- **Supported deployment**: Compose, Kubernetes, or both (OPS-02).
- **Location retention period** (SEC-15).
- **Free waiting time and rate** (FEAT-21).
- **Booking approval**: always by a dispatcher, or can some requests be accepted automatically (FEAT-18).
- **Offer timeout**, and what happens next (FEAT-24).
- **Payment provider**: which real one, if any, and who carries fees and returned payments (FEAT-33).

## Not planned / already done

- The web driver app was removed; drivers use the Flutter app.
- Already in place, so do not rebuild: per-service role and ownership checks, transactional outbox, migration locking, row locks on status changes, upload content sniffing and request size limits, gateway rate limiting, pagination cursors on jobs, tickets, invoices and payouts, tracing with `trace_id` in log lines, dashboards and alert rules, operator-driven onboarding with invite email, SMS and email providers, a step-by-step trip flow in the driver app.
- Done before the first release: cookie-authenticated writes and logout require an allowed origin; login and logout return addresses are checked against `ALLOWED_ORIGINS`, so configured production origins work; drivers and customers see the names on their own jobs; "Jobs in flight" counts trips to the dropoff and status names show without underscores; the mobile apps show dev-login buttons only when built with `DEV_LOGIN_ENABLED=true`; dev login is off by default and needs a second switch with auth on; sign-in works on a first start; invoice amounts can be set and $0 drafts are neither sent nor shown to customers; `rebuild.sh` generates a session key when `.env` has an empty one; image versions are pinned.
- Not needed for anything above: gRPC between services; Redis-backed rate limits (only if the gateway is scaled out); moving the gateway route table to a file; a service map in traces.
