# Changelog

The format follows [Keep a Changelog 1.1.0](https://keepachangelog.com/en/1.1.0/), and the project intends to follow [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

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
