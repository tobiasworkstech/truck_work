# Truck Work

[![CI status](https://github.com/tobiasworkstech/truck_work/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/tobiasworkstech/truck_work/actions/workflows/ci.yml) [![License: Apache-2.0](https://img.shields.io/badge/license-Apache--2.0-blue.svg)](./LICENSE)

Open-source dispatch, ticketing and invoicing for trucking operations.

- [`LLD.md`](./LLD.md) — low-level design: data model, request flows, NATS contracts, sequence diagrams.
- [`FR.md`](./FR.md) — feature and fix backlog.
- [`CHANGELOG.md`](./CHANGELOG.md) — what each version contains.
- [`CONTRIBUTING.md`](./CONTRIBUTING.md), [`SECURITY.md`](./SECURITY.md), [`CODE_OF_CONDUCT.md`](./CODE_OF_CONDUCT.md).

## Contents

- [Features](#features)
- [Screenshots](#screenshots)
- [Tech stack](#tech-stack)
- [Running the apps](#running-the-apps)
  - [Prerequisites](#prerequisites)
  - [Local configuration](#local-configuration)
  - [Backend and web apps (Linux or macOS)](#backend-and-web-apps-linux-or-macos)
  - [Local addresses](#local-addresses)
  - [Driver and customer apps](#driver-and-customer-apps)
  - [Signing in](#signing-in)
  - [Check and stop](#check-and-stop)
  - [Upgrading from an earlier checkout](#upgrading-from-an-earlier-checkout)
- [Architecture](#architecture)
- [Project structure](#project-structure)
- [`rebuild.sh` reference](#rebuildsh-reference)
- [Web and mobile apps](#web-and-mobile-apps)
- [Configuration](#configuration)
- [API reference](#api-reference)
- [Monitoring](#monitoring)
- [Security](#security)
- [Deployment](#deployment)
- [Testing](#testing)
- [Performance](#performance)
- [Troubleshooting](#troubleshooting)
- [Roadmap](#roadmap)
- [FAQ](#faq)
- [Contributing](#contributing)
- [Support the project](#support-the-project)
- [Acknowledgements](#acknowledgements)
- [License](#license)

## Features

**Dispatchers and admins (web)**

- Create jobs, picking pickup and dropoff on a map or pasting a maps link, and offer them to drivers.
- Follow jobs on a board with their status and the status of the invoice and payout.
- See drivers on a live map and measure distances.
- Review tickets with photos and notes, and keep a registry of trucks and their status.
- Order several loads at once, on a repeating schedule if wanted.
- See reported problems, move a job under way to another driver, and pick from suggested drivers.
- See waiting time and the charges it suggests for invoices and payouts.
- See unsafe vehicle inspections, assign trucks, message the driver of a job, and resolve tickets a customer disputes.
- Decide on drivers' trip expenses, record settlement adjustments and download statements.
- Set invoice amounts, download invoices as PDF or CSV, and set and mark driver payouts paid (or pay them through the [simulated bank](#simulated-payments)).
- Onboard drivers and customers with their own sign-in (needs authentication switched on).

**Drivers (Flutter app, iOS and Android)**

- Accept or reject offered jobs and walk through the trip step by step.
- Take pickup and dropoff photos, add notes and see your payouts.
- Report a problem with a photo, also without signal.
- Share your position while a trip is under way, also with the app in the background.
- Check the truck before a trip, message dispatch, send expenses with a receipt photo and read your settlement statement.

**Customers (web portal and Flutter app)**

- See your jobs and invoices and download invoice PDFs. Paying an invoice exists only against a [simulated bank](#simulated-payments); no real money moves.
- Request a haul, follow your orders and see when the truck should arrive.
- In the app, follow the truck on a map and see ticket photos.
- Confirm a completed ticket or dispute it; a disputed invoice is on hold until staff resolve it.

**Operators**

- Sign-in and roles through Keycloak, checked again in every service.
- One Docker Compose file for local development, with metrics, logs, traces and dashboards.
- Email to a local inbox out of the box; SMS through Twilio when configured.

What is planned next is in the [Roadmap](#roadmap). Everything has only been run locally, on simulators and emulators.

## Screenshots

Fictional demo data from a local development stack.

<p align="center">
  <img src="presentation_assets/livemap_demo.gif" width="900" alt="Sped-up recording of the admin live map: three trucks move from their pickup pins towards their dropoff pins">
  <br><em>Admin dashboard: three drivers on the live map (sped up).</em>
</p>

<table>
  <tr>
    <td align="center" valign="top" width="50%">
      <img src="presentation_assets/admin_web.png" width="440" alt="Admin jobs board listing jobs in several states with customer, driver, invoice status and payout status">
      <br><em>Admin web: jobs with invoice and payout status.</em>
    </td>
    <td align="center" valign="top" width="50%">
      <img src="presentation_assets/customer_web.png" width="440" alt="Customer web page listing the customer's jobs with their current status">
      <br><em>Customer web: the job list.</em>
    </td>
  </tr>
</table>

<table>
  <tr>
    <td align="center" valign="top">
      <img src="presentation_assets/driver_ios.png" width="230" alt="Driver app on an iPhone simulator listing an offered job, a job on the way to the dropoff and a completed job">
      <br><em>Driver app (iOS): job list.</em>
    </td>
    <td align="center" valign="top">
      <img src="presentation_assets/driver_android.png" width="225" alt="Driver app on an Android emulator showing a job at the pickup with trip progress steps and a button to take the pickup photo">
      <br><em>Driver app (Android): job detail.</em>
    </td>
    <td align="center" valign="top">
      <img src="presentation_assets/customer_android.png" width="225" alt="Customer app on an Android emulator showing a job on the way to the dropoff with the truck on a map and the trip ticket">
      <br><em>Customer app (Android): live position.</em>
    </td>
  </tr>
</table>

## Tech stack

| Area | Technology | Version | Used for |
|------|------------|---------|----------|
| Backend | Go | 1.27 (images and CI) | seven services and the API gateway |
| Messaging | NATS JetStream | 2.15.4 | events between services, three-node cluster |
| Database | PostgreSQL with PostGIS | 19 with 3.7 | all application data |
| File storage | MinIO ([community image](./FR.md#platform-and-operations) `pgsty/minio`) | RELEASE.2026-08-04 | ticket photos |
| Sign-in | Keycloak | 26.8.4 | OpenID Connect and roles |
| Web | React with Vite, on Node.js | 18.3 and 5.4, Node 26 | admin dashboard and customer portal |
| Mobile | Flutter | 3.41 (tested) | driver and customer apps |
| Maps | MapLibre GL (web), flutter_map (customer app) | 5.24 and 7.0 | maps with OpenFreeMap, Esri and OpenStreetMap tiles |
| Metrics and dashboards | Prometheus, Grafana | 3.17.0 and 13.4.0 | metrics, alert rules, dashboards |
| Logs | Vector, Loki | 0.64.0 and 3.7.11 | log shipping and search |
| Traces | OpenTelemetry Collector, Tempo | 0.167.0 and 3.1.2 | request and event traces |
| Local email | Mailpit | 1.35.1 | catches every outgoing email |
| CI | GitHub Actions | | Go, web and Flutter tests |

Grafana also installs the `grafana-graphviz-panel` plugin and, optionally, the proprietary `grafana-assistant-app`.

## Running the apps

Everything here is for local development. The apps have only been run on simulators and emulators; none has been published to an app store.

### Prerequisites

| For | You need |
|-----|----------|
| Backend and web apps | Docker with Compose v2, `make`, `curl` |
| Running a Go service or Go tests on the host | Go 1.25.6 or newer (`go.work`; images and CI use 1.27) |
| Running web tooling on the host | Node 26 (the version CI and Compose use) |
| Mobile apps | Flutter stable with Dart 3.11.5 or newer (`pubspec.yaml`) |
| iOS simulator | macOS with Xcode |
| Android emulator | Android SDK and an AVD, see [Android setup](#android-setup) |

Keep the clone in a directory named `truck_work`: `rebuild.sh` refers to containers by that project name.

### Local configuration

```bash
cp .env.example .env
```

The defaults are enough for the development stack without sign-in. All settings are listed under [Configuration](#configuration).

### Backend and web apps (Linux or macOS)

```bash
make up        # builds and starts infrastructure, all services, the gateway and both web apps
docker compose ps
```

The first run builds images and installs web packages, so it takes a while.

Services that check tokens wait until Keycloak answers, so one `make up` is enough and no restarts are needed. `config.yml` controls whether the monitoring containers start. To run with sign-in enforced use `AUTH_ENABLED=true make up`; the gateway then needs a `SESSION_KEY` in `.env`, for example the output of `echo "SESSION_KEY=$(openssl rand -hex 32)"`. Auth-on has only been run with Docker on macOS.

On macOS, `./rebuild.sh` is the all-in-one option. It enables auth by default, seeds demo data and also launches the mobile apps (`MOBILE=false ./rebuild.sh` for backend and web only). Before starting it **stops things**: it runs `docker compose down --remove-orphans`, and kills every process whose command line matches `vite`, any `flutter run`, and the Go services. Database and object-store volumes are kept. See the [`rebuild.sh` reference](#rebuildsh-reference).

To run one Go service on the host, stop its container first (for example `docker compose stop dispatch-svc`), then `make run-dispatch`.

### Local addresses

Everything listens on `127.0.0.1` only, over plain HTTP.

| Service                | URL                                | Credentials                              |
|------------------------|------------------------------------|------------------------------------------|
| **Web admin**       | http://localhost:5173              | none while auth is off              |
| **Web customer**    | http://localhost:5175              | none while auth is off              |
| **Driver app**      | Flutter on iOS and Android      | Keycloak sign-in              |
| **api-gateway**     | http://localhost:8090/api/<svc>/   | token or session cookie; 25 MB and 50 requests per second per client |
| dispatch-svc        | http://localhost:8081              | none while auth is off              |
| ticket-svc          | http://localhost:8082              | none while auth is off              |
| tracking-svc        | http://localhost:8083              | none while auth is off              |
| truck-svc           | http://localhost:8084              | none while auth is off              |
| invoice-svc         | http://localhost:8085              | none while auth is off              |
| payout-svc          | http://localhost:8086              | none while auth is off              |
| notification-svc    | http://localhost:8087              | none while auth is off              |
| Keycloak               | http://localhost:8080              | admin / admin                            |
| Mailpit                | http://localhost:8025              | none (captures dev email)                |
| MinIO API              | http://localhost:9000              | minioadmin / minioadmin                  |
| MinIO console          | http://localhost:9001              | minioadmin / minioadmin                  |
| Postgres               | localhost:5432                     | truckwork / truckwork                    |
| NATS client            | localhost:4222                     | —                                        |
| NATS monitoring        | http://localhost:8222              | — (3-node JetStream cluster)             |
| Prometheus             | http://localhost:9090              | enabled with `observability.metrics`     |
| Grafana                | http://localhost:3000              | anonymous viewing; `admin / admin` to edit |
| Loki                   | http://localhost:3100              | enabled with `observability.logs`        |
| OTel collector         | localhost:4317 / localhost:4318    | enabled with `observability.trace`       |
| Tempo                  | http://localhost:3200              | enabled with `observability.trace` (TraceQL `/api/search`) |
| Postgres (Grafana RO)  | localhost:5432                     | grafana_ro / grafana_ro (SELECT-only)    |

### Driver and customer apps

The apps call the gateway on port 8090 and pick the host themselves: `localhost` on the iOS simulator, `10.0.2.2` on the Android emulator.

```bash
# iOS simulator (macOS only)
cd mobile/apps/driver          # or mobile/apps/customer
flutter pub get
flutter run -d "iPhone 17"     # any name from `flutter devices`

# Android emulator
flutter emulators --launch pixel_8
cd mobile/apps/customer        # or mobile/apps/driver
flutter pub get
flutter run -d emulator-5554
```

To point at another gateway, add `--dart-define=GATEWAY_URL=http://<host>:8090`, or `--dart-define=API_HOST=<host>`. Plain HTTP on Android is only allowed to `10.0.2.2`, `localhost` and `127.0.0.1` (`network_security_config.xml`). For a USB-connected phone see [Physical Android phone](#physical-android-phone).

### Signing in

**Local development only.** These accounts and buttons are public knowledge; read [SECURITY.md](./SECURITY.md) before exposing anything.

| User | Password | Role | Use in |
|------|----------|------|--------|
| alice | alice | admin, dispatcher | Admin web |
| bob, joe, peter | same as the user name | driver | Driver app |
| carol | carol | customer | Customer web and app |

Dev login skips Keycloak with fixed, public tokens. It is **off by default**. `./rebuild.sh` switches it on for its own run; with plain Compose start with

```bash
AUTH_ENABLED=true DEV_LOGIN_ENABLED=true INSECURE_ALLOW_DEV_LOGIN=true make up
```

and add `--dart-define=DEV_LOGIN_ENABLED=true` to `flutter run`. See [Dev login](#dev-login).

### Check and stop

```bash
./verify_services.sh   # checks infrastructure and tracking-svc (needs curl and nc)
make down              # stop containers, keep data
docker compose --profile "*" down      # also stop monitoring containers
docker compose --profile "*" down -v   # also DELETE all local data
pkill -f 'flutter_tools.snapshot run'  # stop Flutter runs started by rebuild.sh
```

If something does not work, see [Troubleshooting](#troubleshooting).

### Upgrading from an earlier checkout

#### From 0.1.0 to 0.2.0

Database migrations run by themselves when the services start. They only go forward, so **back up first**. There is no downgrade: to go back, restore the backup and run 0.1.0 (see below). Run the commands in the clone directory.

1. With the old stack still running, back up both databases and the ticket photos:

   ```bash
   docker compose exec -T postgres pg_dump -U truckwork -Fc truckwork > truckwork.dump
   docker compose exec -T postgres pg_dump -U truckwork -Fc keycloak > keycloak.dump
   docker compose cp minio:/data ./minio-backup
   ```

   These files hold personal data. Do not commit them, and move them somewhere safe. If the photo volume is ever lost, put the photos back before `make up` with `docker compose create minio && docker compose cp ./minio-backup/. minio:/data`.

2. Stop, update, rebuild and start. `make up` alone does not rebuild existing images.

   ```bash
   docker compose --profile "*" down   # keeps the data
   git fetch --tags && git checkout v0.2.0
   docker compose build
   make up
   ```

   Start with the same settings as before: if you ran `AUTH_ENABLED=true make up`, do that again. `./rebuild.sh` builds by itself.

3. **Keycloak, for the phone apps.** A realm imported by 0.1.0 keeps its old users, and the apps cannot sign the demo users in until they have the `offline_access` role:

   ```bash
   docker compose exec keycloak /opt/keycloak/bin/kcadm.sh config credentials --server http://localhost:8080 --realm master --user admin --password admin
   for u in alice bob joe peter carol; do
     docker compose exec keycloak /opt/keycloak/bin/kcadm.sh add-roles -r truckwork --uusername "$u" --rolename offline_access
   done
   ```

   Use your own admin password if you changed it. Users created in the app (or in Keycloak's admin console) already have the role through the realm's default role.

4. Rebuild and reinstall both mobile apps from 0.2.0.

Jobs, tickets, photos, invoices and payouts are kept. Jobs from 0.1.0 have an empty timeline, and an offer that was open during the upgrade does not expire.

#### Going back to 0.1.0

This throws away everything written after the backup.

```bash
docker compose --profile "*" down
git checkout v0.1.0
docker compose build
docker compose up -d --wait postgres
docker compose exec -T postgres pg_restore -U truckwork -d postgres --clean --if-exists --create < truckwork.dump
docker compose exec -T postgres pg_restore -U truckwork -d postgres --clean --if-exists --create < keycloak.dump
make up
```

[New settings](#configuration) all have defaults, so an existing `.env` keeps working. Client changes are listed in the [changelog](./CHANGELOG.md).

#### From a checkout that still used PostgreSQL 16

PostgreSQL moved from 16 to 19 and now uses a new volume, `postgres19-data`. The new database starts empty. The old `postgres-data` volume is left alone. To carry data over, dump it with the old image and restore it into the new one; this has not been run as part of the release, so try it on a copy first:

```bash
docker compose down
docker run --rm -d --name tw-pg16 -v truck_work_postgres-data:/var/lib/postgresql/data postgis/postgis:16-3.4-alpine
sleep 15
docker exec tw-pg16 pg_dump -U truckwork -Fc truckwork > truckwork-pg16.dump
docker stop tw-pg16

docker compose up -d postgres
sleep 15
docker compose exec -T postgres pg_restore -U truckwork -d truckwork --clean --if-exists < truckwork-pg16.dump
make up
```

Users that you added in Keycloak are in the separate `keycloak` database; dump and restore it the same way if you need them.

## Architecture

Requests go from the web and mobile apps through the API gateway to the services. Services talk to each other mainly through events: when a job completes, invoice-svc and payout-svc each draft a $0 record, and an admin sets the amounts. Publishing an invoice amount sends the customer a notification. Design details are in [LLD.md](./LLD.md).

```mermaid
flowchart TB
  subgraph clients["Clients"]
    web["Admin and customer web"]
    mob["Driver and customer apps"]
  end
  gw["api-gateway"]
  subgraph svc["Go services"]
    dispatch["dispatch"]
    ticket["ticket"]
    tracking["tracking"]
    truck["truck"]
    invoice["invoice"]
    payout["payout"]
    notif["notification"]
  end
  subgraph data["Data and messaging"]
    pg[("PostgreSQL + PostGIS")]
    nats[["NATS JetStream"]]
    minio[("MinIO")]
    kc["Keycloak"]
  end
  ext["Email, SMS, push providers"]
  subgraph mon["Monitoring"]
    prom["Prometheus"]
    loki["Vector and Loki<br/>(logs)"]
    tempo["OTel and Tempo<br/>(traces)"]
    graf["Grafana"]
  end

  web --> gw
  mob --> gw
  web -- sign in --> kc
  mob -- sign in --> kc
  gw --> svc
  svc --> pg
  svc -- token keys --> kc
  dispatch -- new accounts --> kc
  dispatch -- invites --> ext
  notif -- contacts --> dispatch
  notif --> ext
  ticket -- photos --> minio
  invoice -- photos --> minio
  ticket -- route estimate --> tracking
  svc <==> nats

  prom -. scrapes .-> svc
  svc -. logs .-> loki
  svc -. traces .-> tempo
  graf -.-> prom
  graf -.-> loki
  graf -.-> tempo
  graf -.-> pg
```

Events, by publisher and consumer:

```mermaid
flowchart LR
  dispatch["dispatch"] ==>|"jobs.created, assigned,<br/>status_changed, completed"| nats[["NATS JetStream"]]
  ticket["ticket"] ==>|"tickets.created, completed"| nats
  tracking["tracking"] ==>|"tracking.pinged, geofence_*"| nats
  invoice["invoice"] ==>|"invoices.created"| nats
  payout["payout"] ==>|"payouts.paid"| nats
  nats ==>|"jobs.assigned"| ticket2["ticket"]
  nats ==>|"jobs.created, assigned"| tracking2["tracking"]
  nats ==>|"jobs.completed"| invoice2["invoice"]
  nats ==>|"jobs.assigned, completed"| payout2["payout"]
  nats ==>|"jobs.created,<br/>invoices.created, payouts.paid"| notif["notification"]
```

Line styles: solid lines are requests and data access, thick lines are events, dotted lines are monitoring.

## Project structure

```
.
├── README.md, CONTRIBUTING.md     start here
├── LLD.md, FR.md                  design notes, backlog
├── docker-compose.yml             the local stack
├── config.yml, .env.example       shared settings, example environment
├── Makefile, rebuild.sh           tasks; macOS all-in-one script
├── go.work                        Go workspace
├── pkg/                           shared Go code
│   ├── audit/                     audit log written with the change
│   ├── auth/                      token checks, roles, start-up guards
│   ├── config/                    config.yml loader
│   ├── cursor/, httpx/            pagination, HTTP server defaults
│   ├── events/                    event types, outbox, publisher
│   ├── keycloak/                  Keycloak admin client
│   ├── log/, metrics/, tracing/   logs, metrics, traces
│   └── migrate/, natsx/, pg/, objstore/   migrations and connections
├── services/
│   ├── api-gateway/               single entry point, web sign-in
│   ├── dispatch-svc/              jobs, customers, drivers
│   ├── ticket-svc/                tickets and photos
│   ├── tracking-svc/              GPS pings, live map, geofences
│   ├── truck-svc/                 truck registry
│   ├── invoice-svc/               invoices, PDF, CSV
│   ├── payout-svc/                driver payouts
│   └── notification-svc/          email, SMS, push
├── web/
│   ├── admin/                     dispatcher dashboard
│   └── customer/                  customer portal
├── mobile/
│   ├── apps/                      driver and customer Flutter apps
│   └── packages/                  shared Dart package
├── deploy/                        Keycloak, Postgres, Prometheus, Grafana, Loki, Tempo, Vector, OTel
├── scripts/                       Compose wrapper, load helpers
├── tests/                         k6 load test
├── presentation.html              slide overview; open in a browser
├── presentation_assets/           images for the README and slides
└── .github/                       CI and issue templates
```

A service is laid out as `cmd/<svc>/main.go` (wiring), `internal/config`, `internal/<aggregate>` (repository, service, HTTP handler and, where needed, event consumer) and `internal/store/migrations`. For a typical change start at the handler's `Register` function, follow it into the service and repository, and add tests next to them.

### Adding a new service

1. Create `services/<name>-svc/cmd/<name>-svc` and `services/<name>-svc/go.mod` (module `github.com/tobiasworkstech/truck_work/services/<name>-svc`).
2. Add it to `go.work`, the `Makefile` and `docker-compose.yml`.
3. Copy the layout of dispatch-svc and use the shared packages in `pkg/`.
4. Add a scrape target in `deploy/prometheus/prometheus.yml`.

The rules every service follows are in [CONTRIBUTING.md](./CONTRIBUTING.md#project-rules).

## `rebuild.sh` reference

For a first start see [Running the apps](#running-the-apps). The script is for macOS and local development only: it turns on sign-in and dev login.

### What the script does

`rebuild.sh` restarts the whole stack, with the Keycloak realm, five seed users, three trucks and a customer row in Postgres. Data volumes are kept. Before starting it runs `docker compose down --remove-orphans` and stops every process whose command line matches `vite`, any `flutter run` and the Go services.

```bash
# Auth and dev login on (default)
./rebuild.sh

# Auth on, no dev login
DEV_LOGIN_ENABLED=false ./rebuild.sh

# Auth-off: every route is unauthenticated, only for debugging auth itself
AUTH_ENABLED=false ./rebuild.sh
```

The script runs in three ordered phases so the same canonical UUIDs are used everywhere — JWT `sub` claims, DB rows, and the dev simulators all line up automatically:

1. Bring up infra core (Postgres, NATS 3-node cluster, Keycloak, MinIO). The `truckwork` realm is **auto-imported** from `deploy/keycloak/realm-export.json` via `--import-realm`, including the fixed `id` fields below — no manual `kcadm.sh` setup, no UUID lookups.
2. Probe the truckwork realm's `.well-known/openid-configuration` to confirm Keycloak is ready (the master realm refuses plain-HTTP discovery so we deliberately do not poll it).
3. Build & start every Go service, then **wait for the `customers`/`drivers`/`trucks` tables to exist** (services run migrations asynchronously after `compose up` returns) before running an idempotent SQL seed (`INSERT … ON CONFLICT DO UPDATE`) for one customer, three drivers and three trucks.

#### Seed cast — canonical UUIDs (fixed in realm-export.json **and** DB seed)

| User | Password | Role | UUID | Mobile device |
|------|----------|------|------|---------------|
| **alice** | `alice` | admin + dispatcher | `44444444-4444-4444-4444-444444444444` | — (uses web admin at :5173) |
| **bob**   | `bob`   | driver             | `22222222-2222-2222-2222-222222222222` | Flutter driver app on iPhone 17 simulator |
| **joe**   | `joe`   | driver             | `55555555-5555-5555-5555-555555555555` | Flutter driver app on iPhone 17 Pro simulator |
| **peter** | `peter` | driver             | `77777777-7777-7777-7777-777777777777` | Flutter driver app on pixel_7 Android emulator |
| **carol** | `carol` | customer           | `11111111-1111-1111-1111-111111111111` | Flutter customer app on pixel_8 Android emulator |

| Truck | UUID | Driver |
|-------|------|--------|
| **truck1** · Volvo VNL 860 @ North Yard         | `33333333-3333-3333-3333-333333333333` | bob   |
| **truck2** · Peterbilt 579 @ South Yard         | `66666666-6666-6666-6666-666666666666` | joe   |
| **truck3** · Kenworth T680 @ Central Yard       | `88888888-8888-8888-8888-888888888888` | peter |

These IDs are shared between `deploy/keycloak/realm-export.json` and the seed block in `rebuild.sh`; do not change one without the other. Running with `AUTH_ENABLED=false` uses the same UUIDs (no `sub` to compare against, but JWT-`sub`-based driver scoping in dispatch-svc still references them when auth is later enabled).

#### Mobile apps — launched by default (`MOBILE=true`)

`rebuild.sh` boots two iPhone simulators + two Android emulators and launches one driver/customer app per device:

- **Bob's driver app → iPhone 17 simulator**
- **Joe's driver app → iPhone 17 Pro simulator**
- **Peter's driver app → pixel_7 Android emulator** (auto-created from the installed system image if missing — see `android_ensure_avd` in `rebuild.sh`)
- **Carol's customer app → pixel_8 Android emulator**
- alice has no mobile app — she uses the web admin at <http://localhost:5173>.

Every booted AVD is auto-switched to **3-button navigation** so the on-screen back/home/recents triangle/circle/square work reliably (the Qt-rendered emulator side toolbar drops clicks when the process is launched detached via nohup on macOS).

Set `MOBILE=false` to skip the simulator/emulator phase entirely.

```bash
# backend + auth + mobile (default)
./rebuild.sh

# backend only
MOBILE=false ./rebuild.sh

# pick a different simulator / AVD if the defaults don't exist
IOS_SIMULATORS="iPhone 16,iPhone 16 Pro" ANDROID_AVD=pixel_7 ./rebuild.sh

# single iPhone (legacy behavior)
IOS_SIMULATORS="iPhone 17" ./rebuild.sh
```

What it does, after the seed phase finishes:

1. Auto-detects the Android SDK at `/opt/homebrew/share/android-commandlinetools` and exports `JAVA_HOME` / `ANDROID_HOME` / `PATH` for the duration of the script — your shell rc doesn't need to be configured.
2. **iOS**: parses `IOS_SIMULATORS` (default `"iPhone 17,iPhone 17 Pro"`), resolves each name to a UDID via `xcrun simctl list devices`, boots each, opens `Simulator.app`, waits for each to report `Booted`. The name match anchors on `name " ("` so `"iPhone 17"` does not greedily hit `"iPhone 17 Pro"`.
3. **Android**: confirms `ANDROID_AVD` (default `pixel_8`) exists via `emulator -list-avds`, boots it with `nohup emulator -avd … -no-snapshot-save -no-boot-anim`, then `adb wait-for-device` + polls `sys.boot_completed`.
4. Kills any leftover `flutter run` instances from a prior session, then `nohup`-launches one driver instance per booted iPhone plus the customer:
   - `mobile/apps/driver`   on iPhone #1               → log `/tmp/driver_ios_1.log`,      pid `/tmp/driver_ios_1.pid`
   - `mobile/apps/driver`   on iPhone #2               → log `/tmp/driver_ios_2.log`,      pid `/tmp/driver_ios_2.pid`
   - `mobile/apps/customer` on the Android emulator    → log `/tmp/customer_android.log`,  pid `/tmp/customer_android.pid`
   - With only one iPhone, the driver paths revert to `/tmp/driver_ios.{log,pid}` (no numeric suffix).
   - The second iPhone launch waits ~25 s after the first so they don't race on `.dart_tool/build/build.lock`.

Each `flutter run` is its own process — hot reload (`r` / `R`) works per terminal if you `tail -f` the log and re-attach via `flutter attach`. To stop everything in one go: `pkill -f 'flutter_tools.snapshot run'`.

If either toolchain is missing the script prints a `⚠` line and skips that platform — it never hard-fails, so e.g. running `MOBILE=true` on a machine with no Android SDK still launches the iOS app.

| Env var | Default | Purpose |
|---------|---------|---------|
| `DEV_LOGIN_ENABLED` | `true` | Dev-login tokens and buttons |
| `MOBILE` | `true` | Set to `false` to skip the mobile launch phase |
| `IOS_SIMULATORS` | `iPhone 17,iPhone 17 Pro` | Comma-separated list. One driver app instance per device — Bob signs in on the first, Joe on the second. |
| `IOS_SIMULATOR` | _(unset)_ | Legacy alias for `IOS_SIMULATORS` (still honored if set). |
| `ANDROID_CUSTOMER_AVD` | `pixel_8` | Hosts the customer app (`ANDROID_AVD` is a legacy alias). See [Android setup](#android-setup) below for the one-time AVD creation. |
| `ANDROID_DRIVER_AVDS` | `pixel_7` | Comma-separated; one driver app per AVD. |
| `ANDROID_SERIAL_TIMEOUT` | `300` | Seconds to wait for an emulator to register. |

### Dev login

With `DEV_LOGIN_ENABLED=true` (or `auth.dev_login.enabled` in `config.yml`) the services accept fixed bearer tokens in place of Keycloak tokens. With auth on they refuse to start unless `INSECURE_ALLOW_DEV_LOGIN=true` is set as well. The tokens are public: never enable this where others can reach the stack.

| Token | Signs in as | Button |
|-------|-------------|--------|
| `truckwork-dev-admin` | admin and dispatcher | admin web: **Dev token** |
| `truckwork-dev-driver`, `truckwork-dev-driver-bob` | Bob | driver app: **Continue as Bob** |
| `truckwork-dev-driver-joe` | Joe | driver app: **Continue as Joe** |
| `truckwork-dev-driver-peter` | Peter | driver app: **Continue as Peter** |
| `truckwork-dev-customer` | Carol | customer web and app: **Continue as Carol** |

The web apps show their buttons when `DEV_LOGIN_ENABLED` is true; the mobile apps when built with `--dart-define=DEV_LOGIN_ENABLED=true` (which `rebuild.sh` passes).

## Web and mobile apps

### Web admin and customer portal

The admin app (`web/admin`) has a dashboard with a live map, jobs, tickets, trucks, invoices, payouts, customers and drivers. The customer portal (`web/customer`) lists the customer's jobs and invoices. Compose serves both with the Vite development server. Both call the API gateway directly (`VITE_GATEWAY_URL`, default `http://localhost:8090`) with `credentials: 'include'`; signing in goes through the gateway, which keeps the session in an encrypted HttpOnly cookie.

Booking requests are handled in the admin app at `/bookings`, and `/board` is the dispatch board. In the customer portal, `/request` asks for a haul and `/requests` follows or withdraws requests.

The admin app lists orders and repeating schedules at `/orders` and open problem reports at `/problems`; the job page holds problems, waiting time and reassignment. The customer portal shows order progress at `/orders`, and an arrival time on a job while the truck is driving.

### Flutter apps

Native iOS and Android driver and customer apps live under `mobile/`, a Melos workspace.

The apps are in `mobile/apps/{driver,customer}` and the shared package in `mobile/packages/core` (see [Project structure](#project-structure)).

Both apps share `truck_work_core` for auth wiring and theme. The driver app uses `flutter_riverpod` for state and `go_router` for routes (`/login`, `/jobs`, `/jobs/:id`, `/jobs/:id/ticket`).

The driver flow is **milestone-based** (no freeform status dropdown). `trip_controller.dart` walks the FSM with one button per step:

```
Start driving to pickup   → server: en_route
   ↓
Arrived at pickup         → server: on_site
   ↓
Capture pickup photo      → POST /tickets/{id}/photo
   ↓
Start driving to dropoff  → server: en_route_dropoff   ← new explicit second leg
   ↓
Arrived at dropoff        → client-only marker
   ↓
Capture dropoff photo     → POST /tickets/{id}/photo
   ↓
Complete trip             → ticket /complete + job → completed
```

Photo gate: closing the ticket requires ≥2 photos. Drivers can also **PATCH** their notes mid-trip via the new `PATCH /tickets/{id}` endpoint (a "Save notes" button on the ticket capture screen) so anything they type survives navigation and a final `/complete` with empty notes.

**Offline trips.** Status changes, notes, photos and ticket completion are saved on the device and sent in order once there is signal, including after an app restart. Each driver's queue is separate and is only sent with their own sign-in. If the server refuses an action, that job's queue stops and the driver can retry or discard it. Location pings are not queued.

Drivers can go on or off duty, see how long an offer has left, give a reason when rejecting, and report a problem with a photo. Customers can request a haul, follow or withdraw requests, follow their orders, and see a job timeline and arrival time.

A problem report is sent through the same offline queue, but does not wait for, or hold up, the job's other actions. When a job is moved to another driver, the first driver's unsent actions for it are refused and can be discarded.

### Run the driver app as Bob

The app's `main.dart` ships with defaults that match the local stack:

| Define | Default |
|--------|---------|
| `OIDC_ISSUER` | `http://localhost:8080/realms/truckwork` |
| `OIDC_CLIENT_ID` | `truckwork-api` |
| `OIDC_REDIRECT_URI` | `com.tobiasworkstech.truckworkdriver:/oauth2redirect` |

So once the local stack is up, launching the iOS sim is one command:

```bash
cd mobile/apps/driver
flutter pub get                              # one-time
flutter run -d "iPhone 17"                   # or any other simulator from `flutter devices`
```

In the sim: tap **Sign in with Keycloak**. Safari opens the realm login, sign in as **bob / bob**, the redirect lands back in the app via the `com.tobiasworkstech.truckworkdriver` URL scheme, and the jobs list loads scoped to Bob's `sub` claim.

To run the app against a non-default issuer (e.g. a staging Keycloak), pass `--dart-define`:

```bash
flutter run -d "iPhone 17" \
  --dart-define=OIDC_ISSUER=https://kc.example.com/realms/truckwork \
  --dart-define=OIDC_CLIENT_ID=truckwork-api
```

### Android setup

The repo is configured for both platforms (`AndroidManifest.xml`, network-security-config, mipmap launcher icons, geolocator/camera/media permissions all already in place — see `mobile/apps/{driver,customer}/android/`). What's not in the repo is the local Android toolchain, which is a one-time setup.

#### One-time install

```bash
# JDK + Android cmdline-tools + adb (no sudo needed for the formula path)
brew install openjdk@21
brew install --cask android-commandlinetools android-platform-tools

# Tell Flutter where to find them
export JAVA_HOME=/opt/homebrew/opt/openjdk@21
export ANDROID_HOME=/opt/homebrew/share/android-commandlinetools
export ANDROID_SDK_ROOT=$ANDROID_HOME
export PATH="$JAVA_HOME/bin:$ANDROID_HOME/platform-tools:$ANDROID_HOME/emulator:$ANDROID_HOME/cmdline-tools/latest/bin:$PATH"
flutter config --android-sdk "$ANDROID_HOME" --jdk-dir "$JAVA_HOME"

# Accept SDK licenses
yes | sdkmanager --licenses

# Install the components Flutter needs (platform 36 is what current Flutter
# stable wants; the rest are pulled in by the first Gradle build automatically
# but installing them up front avoids the first-run delay).
sdkmanager \
  "platform-tools" \
  "platforms;android-34" "platforms;android-36" \
  "build-tools;34.0.0" \
  "emulator" \
  "system-images;android-34;google_apis_playstore;arm64-v8a"

# Create the AVD that rebuild.sh boots by default
avdmanager create avd -n pixel_8 -k "system-images;android-34;google_apis_playstore;arm64-v8a" -d pixel_8
```

Persist the env vars in `~/.zshrc` so future shells don't need the preamble:

```bash
cat >> ~/.zshrc <<'EOF'
export JAVA_HOME=/opt/homebrew/opt/openjdk@21
export ANDROID_HOME=/opt/homebrew/share/android-commandlinetools
export ANDROID_SDK_ROOT=$ANDROID_HOME
export PATH="$JAVA_HOME/bin:$ANDROID_HOME/platform-tools:$ANDROID_HOME/emulator:$ANDROID_HOME/cmdline-tools/latest/bin:$PATH"
EOF
```

`flutter doctor` should now show `[✓] Android toolchain` and `[✓] Connected device`.

#### Per-session

```bash
# Boot the emulator (or let MOBILE=true ./rebuild.sh do it for you):
emulator -avd pixel_8 -no-snapshot-save -no-boot-anim &
adb wait-for-device
adb shell getprop sys.boot_completed   # poll until "1"

# Then run either app on it
cd mobile/apps/driver && flutter run -d emulator-5554
cd mobile/apps/customer && flutter run -d emulator-5554
```

`ApiEnv` already swaps `localhost → 10.0.2.2` on Android, the cleartext network-security-config whitelists `10.0.2.2` / `localhost` / `127.0.0.1`, and `appAuthRedirectScheme` is set on both apps' `build.gradle.kts` to match the iOS URL scheme.

Dev login needs nothing more. Signing in with Keycloak on the emulator also needs `adb reverse tcp:8080 tcp:8080`: the Compose Keycloak names itself `http://localhost:8080`, so its sign-in page is opened at that address inside the emulator.

#### Physical Android phone

```bash
# Enable Developer options + USB debugging on the phone, plug in USB
adb devices

# Forward the host services through USB so you can keep API_HOST=localhost:
adb reverse tcp:8090 tcp:8090   # API gateway
adb reverse tcp:8080 tcp:8080   # Keycloak, for sign-in

flutter run -d <serial> --dart-define=API_HOST=localhost
```

`adb reverse` is preferred over LAN IPs — no firewall changes, no extra entries in the network-security-config.

### Running iOS + Android side-by-side

The simplest path is `MOBILE=true ./rebuild.sh` (see [the rebuild section](#mobile-apps--launched-by-default-mobiletrue) above). For manual control, two terminals per platform:

```bash
# Terminal 1 — driver on iOS
cd mobile/apps/driver && flutter run -d "iPhone 17"

# Terminal 2 — driver on Android
cd mobile/apps/driver && flutter run -d emulator-5554

# Terminal 3 + 4 — same with customer
```

Each `flutter run` keeps its own hot-reload session, so `r` in one terminal only reloads that target.

## Configuration

Settings come from these places; a later one wins:

1. defaults built into each service;
2. [`config.yml`](./config.yml) (authentication and which monitoring containers start);
3. environment variables of the service process.

With Compose, the environment of each container is written in `docker-compose.yml`. Where it says `${NAME:-default}`, Compose takes `NAME` from your shell, or else from `.env`. Two exceptions: `make up` and `rebuild.sh` set `AUTH_ENABLED` and `DEV_LOGIN_ENABLED` themselves from the shell or their own default (`config.yml` for `make up`), so **those two are ignored in `.env`**. Variables that Compose does not mention need an edit of `docker-compose.yml`, or apply only when a service runs on the host.

In the tables, **change** marks values that must be changed before anyone else can reach the stack, and **secret** marks values that must never be committed. Defaults of secrets are not repeated here; they are development values in `.env.example` and `docker-compose.yml`.

### Sign-in and sessions

| Name | Default | Used by | Meaning |
|------|---------|---------|---------|
| `AUTH_ENABLED` | `false` | all services | require and check tokens. **change** to `true` |
| `INSECURE_ALLOW_NO_AUTH` | `true` in Compose | all services | allows running with auth off. **change**: unset |
| `DEV_LOGIN_ENABLED` | `false` | all services, web apps | accept the [dev-login](#dev-login) tokens |
| `INSECURE_ALLOW_DEV_LOGIN` | `false` | all services | second switch needed for dev login with auth on |
| `OIDC_ISSUER`, `OIDC_CLIENT_ID` | local realm, `truckwork-api` | all services | Keycloak realm and client. Fixed in Compose |
| `OIDC_CLIENT_SECRET` | empty | gateway | **secret**, only for a confidential client. Not passed by Compose |
| `OIDC_REDIRECT_URL` | `http://localhost:8090/oauth/callback` | gateway | sign-in callback. Not passed by Compose |
| `POST_LOGIN_REDIRECT` | `http://localhost:5175` | gateway | where to go after sign-in. Not passed by Compose |
| `SESSION_KEY` | development key | gateway | **secret, change**: encrypts the session cookies; the same on every gateway replica |
| `KEYCLOAK_ADMIN_URL`, `KEYCLOAK_REALM` | set in Compose, `truckwork` | dispatch | onboarding of new users |
| `KEYCLOAK_ADMIN`, `KEYCLOAK_ADMIN_PASSWORD` | development values | Keycloak, dispatch | **secret, change** |
| `KEYCLOAK_SA_CLIENT_ID`, `KEYCLOAK_SA_CLIENT_SECRET` | empty | dispatch | **secret**: service account instead of the admin. Not passed by Compose |
| `KEYCLOAK_DB` | `keycloak` | Keycloak | database name |
| `LOGIN_URL` | gateway sign-in URL | dispatch | link in the invite email. Fixed in Compose |

**Web sessions.** The gateway keeps the access token and the refresh token in two encrypted HttpOnly cookies and renews the access token shortly before it expires, so a user stays signed in while the app is in use, up to the realm's limits: 30 minutes idle and 10 hours in all. A visible page that polls counts as use; a hidden tab does not poll. When the session ends, the web app asks the user to sign in again. If Keycloak cannot be reached, a still valid token keeps working and an expired one gets `503`, without signing anyone out. The realm keeps used refresh tokens valid (`revokeRefreshToken: false`); with rotation turned on, run a single gateway or pin each browser to one.

### Gateway and HTTP

| Name | Default | Used by | Meaning |
|------|---------|---------|---------|
| `HTTP_ADDR` | `:8081` to `:8087`, `:8090` | each service | listen address |
| `ALLOWED_ORIGINS` | the two web apps | gateway | browser origins accepted |
| `TLS_CERT_FILE`, `TLS_KEY_FILE` | empty | gateway | serve HTTPS |
| `TRUSTED_PROXY_CIDRS` | empty | gateway | proxies whose `X-Forwarded-For` is used. Not passed by Compose |
| `RATE_LIMIT_RPS`, `RATE_LIMIT_BURST` | `50`, `100` | gateway | per client. Not passed by Compose |
| `MAX_REQUEST_BYTES` | 25 MB | gateway | body limit. Not passed by Compose |
| `READ_HEADER_TIMEOUT`, `READ_TIMEOUT`, `WRITE_TIMEOUT`, `IDLE_TIMEOUT` | 5s, 60s, 60s, 120s | gateway | server timeouts. Not passed by Compose |
| `DISPATCH_URL`, `TICKET_URL`, `TRACKING_URL`, `TRUCK_URL`, `INVOICE_URL`, `PAYOUT_URL`, `NOTIFICATION_URL` | Compose service names | gateway, Vite, ticket (`TRACKING_URL`) | where to find the services |
| `PAYMENT_PROVIDER` | `none` | invoice, payout | `none` or `sim` (the SIMULATED bank). See [Simulated payments](#simulated-payments) |
| `INSECURE_ALLOW_SIM_BANK` | `false` | invoice, payout | `sim` refuses to start without `true` |
| `BANK_URL`, `BANK_API_KEY`, `BANK_WEBHOOK_SECRET` | `http://127.0.0.1:8099`, empty, empty | invoice, payout | the simulated bank; key and secret are required with `sim` |
| `PAYMENT_POLL_INTERVAL` | `30s` | invoice, payout | how often unanswered payments are checked |
| `STAFF_EMAIL` | `billing@truckwork.local` | notification | where a returned payment is reported |
| `OFFER_TTL` | `15m` | dispatch | how long a job offer stands (Go duration); `0` turns expiry off |
| `DETENTION_FREE_MINUTES` | `30` | dispatch | waiting time on site that is not charged |
| `DETENTION_RATE_CENTS_PER_HOUR`, `DETENTION_DRIVER_RATE_CENTS_PER_HOUR` | `0`, `0` | dispatch | suggested waiting charge and driver pay; they never change an amount. A negative or unreadable value stops the service |
| `ORDER_SCHEDULE_INTERVAL` | `1m` | dispatch | how often repeating orders are checked |
| `INTERNAL_API_TOKEN` | development value | dispatch, notification | **secret, change**: contact lookup between services |
| `CONTACTS_URL` | dispatch-svc | notification | where to look up contacts. Fixed in Compose |

### Database, messaging and file storage

| Name | Default | Used by | Meaning |
|------|---------|---------|---------|
| `POSTGRES_USER`, `POSTGRES_PASSWORD`, `POSTGRES_DB` | development values | Postgres, Compose DSN | **secret, change** the password |
| `POSTGRES_DSN` | built from the above | all services | connection string (**secret**) |
| `NATS_URL` | the cluster | all services | NATS servers |
| `MINIO_ROOT_USER`, `MINIO_ROOT_PASSWORD` | development values | MinIO, ticket, invoice, dispatch | **secret, change** |
| `MINIO_ENDPOINT`, `MINIO_ACCESS_KEY`, `MINIO_SECRET_KEY`, `MINIO_BUCKET`, `MINIO_USE_SSL`, `MINIO_REGION` | local MinIO, bucket `tickets` | ticket, invoice, dispatch (incident photos) | object store connection |

### Notifications

| Name | Default | Used by | Meaning |
|------|---------|---------|---------|
| `SMTP_ADDR`, `SMTP_FROM` | Mailpit, `no-reply@truckwork.local` | dispatch, notification | email. No SMTP authentication or TLS settings exist |
| `TWILIO_ACCOUNT_SID`, `TWILIO_AUTH_TOKEN`, `TWILIO_FROM`, `TWILIO_BASE_URL` | empty (messages are logged) | notification | SMS. The token is **secret** |
| `FCM_SERVER_KEY`, `FCM_BASE_URL` | empty | notification | push; see [FR.md](./FR.md#bugs-and-correctness): it does not deliver yet. **secret** |

### Maps, monitoring and tools

| Name | Default | Used by | Meaning |
|------|---------|---------|---------|
| `OSRM_BASE_URL` | ticket: public OSRM demo server; tracking: empty | ticket, tracking | route distance and duration; arrival times. Without it tracking estimates from straight-line distance. Setting it sends live positions to that server |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | the collector | all services | traces; empty turns them off |
| `OTEL_SERVICE_NAME`, `OTEL_TRACES_SAMPLER_ARG` | service name, all | all services | trace naming and sampling. Not passed by Compose |
| `LOG_LEVEL` | `info` | all services | `debug`, `info`, `warn`, `error` |
| `GRAFANA_ADMIN_USER`, `GRAFANA_ADMIN_PASSWORD` | development values | Grafana | **secret, change** |
| `CONFIG_FILE` | `config.yml`, searched upwards | services, `make up` | another settings file |

### Web, mobile and test settings

| Name | Default | Used by | Meaning |
|------|---------|---------|---------|
| `VITE_GATEWAY_URL` | `http://localhost:8090` | web apps | gateway address seen by the browser |
| `VITE_DEV_LOGIN_ENABLED` | from `DEV_LOGIN_ENABLED` | web apps | show dev-login buttons |
| `--dart-define=GATEWAY_URL`, `API_HOST`, `API_SCHEME` | local gateway | mobile apps | server address |
| `--dart-define=OIDC_ISSUER`, `OIDC_CLIENT_ID`, `OIDC_REDIRECT_URI` | local realm | mobile apps | sign-in |
| `--dart-define=DEV_LOGIN_ENABLED` | `false` | mobile apps | show dev-login buttons |
| `TEST_DATABASE_DSN` | local `truckwork_test` | integration tests | throwaway database; see [Testing](#testing) |

The k6 script has its own variables in [tests/k6/README.md](./tests/k6/README.md), and `rebuild.sh` in its [reference](#rebuildsh-reference).

### Enabling auth

Start with `AUTH_ENABLED=true make up` (or set `auth.enabled: true` in `config.yml`), with a `SESSION_KEY` in `.env`. The services read the realm's signing keys at start; if Keycloak does not answer for about 75 seconds they exit and Compose starts them again.

### Keycloak setup

Auth is off by default, so you can run the stack without touching Keycloak.

#### Auto-import (no manual bootstrap needed)

The `truckwork` realm is **automatically imported** from `deploy/keycloak/realm-export.json` on the first Keycloak container start (`--import-realm` flag). The export includes:

- `truckwork` realm (`sslRequired=none` for dev HTTP)
- `truckwork-api` public client with redirect URIs for both web apps, the gateway and both Flutter URL schemes
- Audience mapper (`aud=truckwork-api`) required by `pkg/auth.NewVerifier`
- Roles: `admin`, `dispatcher`, `driver`, `customer`
- Seed users: see [Signing in](#signing-in)

> The Docker stack is preconfigured: `KC_HOSTNAME=http://localhost:8080` on Keycloak pins token `iss` to `http://localhost:8080/realms/truckwork`, and Go services have `extra_hosts: ["localhost:host-gateway"]` so their in-container OIDC discovery resolves to the same host. If you change either, the verifier will reject tokens with an issuer mismatch.

#### Getting a token for manual testing

```bash
# Password grant (dev only — direct access grants are enabled for the client)
for u in alice bob carol; do
  echo "$u: $(curl -s -X POST http://localhost:8080/realms/truckwork/protocol/openid-connect/token \
    -d grant_type=password -d client_id=truckwork-api \
    -d username=$u -d password=$u | jq -r .access_token | cut -c1-40)..."
done
```

Send it as `Authorization: Bearer <token>`. Tokens expire after a few minutes; run the command again to get a new one.

#### Adding a new user manually

> Why `kcadm.sh` instead of `curl`? Keycloak's master realm enforces "HTTPS required" for non-loopback clients. `kcadm.sh` runs inside the container and bypasses that check.

```bash
KC=truck_work-keycloak-1
EXEC="docker exec $KC /opt/keycloak/bin/kcadm.sh"
$EXEC config credentials --server http://localhost:8080 --realm master --user admin --password admin

# Keycloak requires firstName/lastName/emailVerified/requiredActions=[] or password-grant rejects with
# "invalid_grant: Account is not fully set up"
$EXEC create users -r truckwork \
  -s username=dave -s enabled=true -s emailVerified=true \
  -s firstName=Dave -s lastName=Driver -s 'requiredActions=[]'
$EXEC set-password -r truckwork --username dave --new-password dave
$EXEC add-roles -r truckwork --uusername dave --rolename driver
$EXEC get users -r truckwork -q username=dave --fields id   # → use as driver_id in DB seed
```

#### Add the Flutter mobile redirects to the existing client

The `mobile/apps/{driver,customer}` apps use OIDC PKCE via `flutter_appauth` and **share the existing `truckwork-api` public client** with the web apps. The imported realm already has their custom-scheme redirect URIs; run this only for a client that lacks them. It replaces the whole list:

```bash
KC=truck_work-keycloak-1
EXEC="docker exec $KC /opt/keycloak/bin/kcadm.sh"

$EXEC config credentials --server http://localhost:8080 \
  --realm master --user admin --password admin

CLIENT_UUID=$($EXEC get clients -r truckwork -q clientId=truckwork-api \
  --fields id --format csv --noquotes | tail -n1 | tr -d '"')

$EXEC update clients/$CLIENT_UUID -r truckwork -s 'redirectUris=[
  "http://localhost:5173/*",
  "http://localhost:3000/*",
  "http://localhost:5175/*",
  "http://localhost:8090/*",
  "http://localhost/*",
  "com.tobiasworkstech.truckworkdriver:/oauth2redirect",
  "com.tobiasworkstech.truckworkcustomer:/oauth2redirect"
]'
```

Override the issuer/clientId/redirect at build time if you ship to a non-localhost Keycloak — or if you decide to split per-app clients later for separate audit/token-lifetime policies:

```bash
flutter run \
  --dart-define=OIDC_ISSUER=https://keycloak.example.com/realms/truckwork \
  --dart-define=OIDC_CLIENT_ID=truckwork-api \
  --dart-define=OIDC_REDIRECT_URI=com.tobiasworkstech.truckworkdriver:/oauth2redirect
```

The custom URL scheme half (`com.tobiasworkstech.truckwork{driver,customer}`) must match `manifestPlaceholders["appAuthRedirectScheme"]` in each app's `android/app/build.gradle.kts` and the `CFBundleURLSchemes` entry in `ios/Runner/Info.plist` — change it in all three places if you rename.

## API reference

The gateway is at `http://localhost:8090`. It forwards `/api/<prefix>/<path>` to a service as `/<path>`:

| Prefix | Service | Direct port |
|--------|---------|-------------|
| `/api/dispatch/` | dispatch-svc | 8081 |
| `/api/tickets/` | ticket-svc | 8082 |
| `/api/tracking/` | tracking-svc | 8083 |
| `/api/trucks/` | truck-svc | 8084 |
| `/api/invoices/` | invoice-svc | 8085 |
| `/api/payouts/` | payout-svc | 8086 |
| `/api/notifications/` | notification-svc (health and metrics only) | 8087 |

So listing jobs is `GET /api/dispatch/jobs`, and listing tickets is `GET /api/tickets/tickets`.

- **Authentication:** `Authorization: Bearer <token>`, or the `tw_session` cookie set by web sign-in. A header wins over the cookie.
- **Errors:** an HTTP status with a short plain-text message, not JSON.
- **Lists:** the job, ticket, invoice and payout lists return 100 records and a `next_cursor`; pass `cursor` and `limit` (at most 500) for more. Customer and driver lists return everything unless `limit` is given.
- **Limits at the gateway:** 50 requests per second per client with a burst of 100 (`429` beyond that) and 25 MB per request.
- Every service and the gateway also answer `GET /healthz` and `GET /metrics` without a token.

In the tables, "own" means the server only returns or changes the caller's records; someone else's record reads as `404` unless noted.

### Sign-in (gateway)

| Method | Path | Purpose |
|--------|------|---------|
| GET | `/oauth/login?return_to=` | start sign-in (PKCE). `return_to` must be a path on the gateway or an address whose origin is in `ALLOWED_ORIGINS`; anything else goes to `POST_LOGIN_REDIRECT` |
| GET | `/oauth/callback` | finish sign-in and set the cookie |
| POST | `/oauth/logout?return_to=` | end the Keycloak session, clear the cookies and continue to the Keycloak sign-out page. Needs an allowed origin; `return_to` is checked as for sign-in |
| GET | `/oauth/me` | who is signed in |
| GET | `/oauth/health` | liveness |

### Dispatch

| Method | Path (under `/api/dispatch`) | Who | Purpose |
|--------|------------------------------|-----|---------|
| GET | `/jobs` | dispatcher, admin; driver and customer (own) | list, filter by `status`, `driver_id`, `customer_id`; each job carries `customer_name` and `driver_name` |
| POST | `/jobs` | dispatcher, admin | create |
| GET | `/jobs/{id}` | dispatcher, admin; driver and customer (own) | one job, with `customer_name` and `driver_name` (names only) |
| POST | `/jobs/{id}/assign` | dispatcher, admin | offer to a driver; `warnings` (`off_duty`, `busy`) never block it. An unknown driver is `400` |
| POST | `/jobs/{id}/accept` | driver (own offer, else `403`), dispatcher, admin | accept; `409` once the offer has expired |
| POST | `/jobs/{id}/reject` | driver (own offer, else `403`), dispatcher, admin | reject, optionally with `reason` and `note` |
| POST | `/jobs/{id}/status` | driver (own, else `403`), dispatcher, admin | move to another status; repeating the current one changes nothing. A cancellation takes `reason` and `note` |
| GET | `/jobs/{id}/timeline` | as `GET /jobs/{id}` | every status change with time and actor; customers and drivers see less |
| POST | `/booking-requests` | customer, dispatcher, admin | ask for a haul; at most 20 pending per customer (`429`) |
| GET | `/booking-requests`, `/booking-requests/{id}` | dispatcher, admin; customer (own) | list (`status`, `cursor`, `limit`) and read |
| POST | `/booking-requests/{id}/approve` | dispatcher, admin | create the job, optionally at another `scheduled_at` and with `pickup_lat`/`pickup_lng`, `dropoff_lat`/`dropoff_lng` pins |
| POST | `/booking-requests/{id}/decline` | dispatcher, admin | decline with a `reason` |
| POST | `/booking-requests/{id}/withdraw` | customer (own) | take a pending request back |
| GET | `/jobs/{id}/messages` | driver (own job), dispatcher, admin | messages about a job, newest first (`cursor`, `limit`); customers get `404` |
| POST | `/jobs/{id}/messages` | driver (own job), dispatcher, admin | send `text` (1 to 1000 characters); optional `Idempotency-Key`; `429` over the per-job limits |
| POST | `/jobs/{id}/messages/read` | driver (own job), dispatcher, admin | mark them read; `GET /jobs` then carries `unread_messages` |
| POST | `/jobs/{id}/reassign` | dispatcher, admin | move a job under way (`accepted` to `en_route_dropoff`) to `driver_id`, with a `reason`; it becomes an offer again and the previous driver loses access. `409` otherwise or for the same driver |
| GET | `/jobs/{id}/detention` | dispatcher, admin | waiting time on site and suggested charges. The customer figures cover every driver who waited; `driver_billable_minutes` and `driver_cents` only the current driver |
| GET | `/jobs/{id}/suggested-drivers` | dispatcher, admin | drivers ordered by duty, workload and distance to the pickup |
| POST | `/jobs/{id}/incidents` | driver (own job), dispatcher, admin | report a problem: `kind`, `note`, multipart `photo`; optional `Idempotency-Key` |
| GET | `/jobs/{id}/incidents`, `/incidents/{id}/photo` | driver (own job), dispatcher, admin | problems of a job, photo bytes |
| GET | `/incidents` | dispatcher, admin | all problems (`status`, `cursor`, `limit`) |
| POST | `/incidents/{id}/resolve` | dispatcher, admin | close, with an optional `note` |
| POST | `/orders` | dispatcher, admin | several loads of one haul (`loads_ordered`, 1 to 200), one job each |
| GET | `/orders`, `/orders/{id}` | dispatcher, admin; customer (own) | orders with load counts (`status`, `cursor`, `limit`) |
| POST | `/orders/{id}/cancel` | dispatcher, admin | cancel the loads not yet under way |
| GET, POST | `/order-schedules` | dispatcher, admin | repeat an order on given weekdays at a local time |
| POST | `/order-schedules/{id}/pause`, `/resume` | dispatcher, admin | stop or restart a schedule |
| GET, POST | `/customers` | dispatcher, admin | list, create a record |
| POST | `/customers/onboard` | dispatcher, admin | create a sign-in and a record |
| GET | `/customers/{id}` | dispatcher, admin | one customer |
| GET, POST | `/drivers` | dispatcher, admin | list, create a record |
| POST | `/drivers/onboard` | dispatcher, admin | create a sign-in and a record |
| GET | `/drivers/{id}` | dispatcher, admin | one driver |
| PUT | `/drivers/{id}/duty` | dispatcher, admin | set `on_duty` |
| GET | `/drivers/me` | driver | own record, with `on_duty` and `active_jobs` |
| PUT | `/drivers/me/duty` | driver | go on or off duty |
| GET | `/internal/contacts/{sub}` | notification-svc only (shared token) | email and phone of a user. Not for clients |

A driver given a reassigned job sees only the messages sent from then on. Messages are deleted `MESSAGE_RETENTION_DAYS` (default 90) after the job ends; their text is never logged or published.

An order becomes `completed` when no load is left to do and at least one was delivered, and `cancelled` when every load was cancelled.

Incident kinds: `delay`, `breakdown`, `site_closed`, `load_refused`, `other` (needs a note). A scheduled order is created 24 hours ahead.

Reject reasons: `too_far`, `schedule_conflict`, `vehicle_issue`, `hours`, `other`. Cancel reasons: `customer_request`, `weather`, `site_closed`, `no_driver`, `duplicate`, `other`. An unanswered offer returns the job to `pending` after `OFFER_TTL` (default 15 minutes).

Fields:

- **Create a job:** `customer_id`, `pickup`, `dropoff`, `scheduled_at` (required), `pickup_lat`, `pickup_lng`, `dropoff_lat`, `dropoff_lng`.
- **Assign:** `driver_id`. **Change status:** `status`.
- **Onboard:** `name`, `email` (required), `phone`. The answer holds the record and an `invite` with a temporary password; with auth off `invite` is `null`.

Job status order: `pending` → `offered` → `accepted` → `en_route` → `on_site` → `en_route_dropoff` → `completed`. A rejected offer becomes `rejected` and can be assigned again, `on_site` may go straight to `completed`, and staff may set `cancelled` on an unfinished job. Drivers can set only `en_route`, `on_site`, `en_route_dropoff` and `completed`.

### Tickets

A ticket is created when a driver accepts a job.

| Method | Path (under `/api/tickets`) | Who | Purpose |
|--------|-----------------------------|-----|---------|
| GET | `/tickets` | dispatcher, admin; driver and customer (own) | list, filter by `job_id`, `review_status` |
| GET | `/tickets/{id}` | dispatcher, admin; driver and customer (own) | one ticket with `photo_urls`, paths on the gateway such as `/api/tickets/tickets/{id}/photos/0` |
| POST | `/tickets/{id}/photo` | driver (own), dispatcher, admin | upload: multipart field `photo`, JPEG, PNG, WebP, GIF or HEIC; with an `Idempotency-Key` (UUID) a repeat adds nothing |
| GET | `/tickets/{id}/photos/{index}` | dispatcher, admin; driver and customer (own) | photo bytes |
| PATCH | `/tickets/{id}` | driver (own), dispatcher, admin | save `notes` |
| POST | `/tickets/{id}/complete` | driver (own), dispatcher, admin | close with `notes`; needs two photos; `409` if already closed |
| POST | `/tickets/{id}/confirm` | customer (own) | accept a completed ticket |
| POST | `/tickets/{id}/dispute` | customer (own) | dispute it with a `reason`; holds the invoice |
| POST | `/tickets/{id}/resolve` | dispatcher, admin | close a dispute with a `note` and an `outcome`: `upheld` (the customer is right), `adjusted` (something was changed) or `declined` (nothing changes) |

While a dispute is open the invoice has `on_hold: true` and cannot be edited or paid; a payment already under way is not stopped. Every outcome releases the hold. The hold follows the dispute by the time an event takes to arrive, normally under a second.

### Tracking

| Method | Path (under `/api/tracking`) | Who | Purpose |
|--------|------------------------------|-----|---------|
| POST | `/tracking/ping` | driver (own job), dispatcher, admin | send a position |
| GET | `/tracking/live` | dispatcher, admin | latest position of each driver |
| GET | `/tracking/history/{jobId}` | dispatcher, admin; driver and customer (own job) | positions of one job |
| GET | `/tracking/eta/{jobId}` | dispatcher, admin; driver and customer (own job) | arrival time while the driver is heading to the pickup or dropoff, otherwise `404` |
| GET, POST | `/tracking/geofences` | dispatcher, admin | list, create a zone from GeoJSON |
| DELETE | `/tracking/geofences/{id}` | dispatcher, admin | delete a zone |

**Ping:** `job_id`, `latitude`, `longitude` (required), `accuracy`, `heading`, `speed`, `pinged_at`. With auth on the driver is taken from the token; with auth off send `driver_id`.

### Trucks

| Method | Path (under `/api/trucks`) | Who | Purpose |
|--------|----------------------------|-----|---------|
| GET | `/trucks` | admin, dispatcher | list |
| POST | `/trucks` | admin | create: `name`, `type`, `status`, optional `location`, `driver_id` |
| GET | `/trucks/{id}` | admin, dispatcher | one truck |
| POST | `/trucks/{id}/status` | admin, dispatcher | `available`, `in_use`, `maintenance` or `retired` (final) |
| PUT | `/trucks/{id}/driver` | admin, dispatcher | `{"driver_id": "<uuid>"}` or `null`; `409` for a retired truck |
| GET | `/trucks/mine` | driver | the trucks assigned to you |
| POST | `/trucks/{id}/inspections` | driver (own truck), dispatcher, admin | a pre-trip or post-trip checklist; an unsafe one puts the truck in `maintenance` and emails staff; optional `Idempotency-Key` |
| GET | `/trucks/{id}/inspections` | driver (own truck and reports), dispatcher, admin | newest first |

The inspection is a simple checklist. It is **not** a legal compliance record such as an FMCSA driver vehicle inspection report.

### Invoices

| Method | Path (under `/api/invoices`) | Who | Purpose |
|--------|------------------------------|-----|---------|
| GET | `/invoices` | admin, dispatcher; customer (own, no drafts) | list, filter by `status` |
| POST | `/invoices` | admin, dispatcher | create |
| GET | `/invoices/{id}` | admin, dispatcher; customer (own, no drafts) | one invoice |
| PUT | `/invoices/{id}` | admin, dispatcher | set `amount`; publishes a draft and notifies the customer once |
| GET | `/invoices/{id}/pdf` | admin, dispatcher; customer (own, no drafts) | PDF |
| GET | `/invoices/export/csv` | admin, dispatcher | CSV of all invoices, filter by `status` |
| POST | `/invoices/{id}/pay` | customer (own), admin, dispatcher | [simulated payment](#simulated-payments) of the invoice's amount; `503` without a provider |
| GET | `/invoices/{id}/payments` | admin, dispatcher | every attempt, newest first |
| POST | `/invoices/{id}/reopen` | admin, dispatcher | `payment_returned` back to `pending` |

An amount must be above 0, at most 9999999999.99, with up to two decimals.

### Payouts

| Method | Path (under `/api/payouts`) | Who | Purpose |
|--------|-----------------------------|-----|---------|
| GET | `/payouts` | admin, dispatcher; driver (own) | list |
| POST | `/payouts` | admin, dispatcher | create: `driver_id`, optional `job_id`, `amount` |
| GET | `/payouts/{id}` | admin, dispatcher; driver (own) | one payout |
| PUT | `/payouts/{id}` | admin, dispatcher | set `amount` |
| POST | `/payouts/{id}/pay` | admin, dispatcher | without a provider: mark paid and notify the driver; with `sim`: start a transfer (`202`, `processing`), `409` until the payout's job is completed |
| GET | `/payouts/{id}/payments` | admin, dispatcher | every attempt, newest first |
| POST | `/payouts/{id}/reopen` | admin, dispatcher | `payment_returned` back to `pending` |
| POST | `/expenses` | driver (own job) | multipart: `job_id`, `kind` (`fuel`, `toll`, `scale`, `other`), `amount_cents`, `note`, `receipt` photo; optional `Idempotency-Key` |
| GET | `/expenses` | admin, dispatcher; driver (own) | list (`status`, `job_id`, `driver_id`, `cursor`, `limit`) |
| GET | `/expenses/{id}/receipt` | admin, dispatcher; driver (own) | receipt photo |
| POST | `/expenses/{id}/approve`, `/reject` | admin, dispatcher | decide; rejecting needs a `note`; `409 payout already sent` |
| GET | `/settlements`, `/settlements/pdf` | admin, dispatcher (`driver_id`); driver (own) | paid payouts and adjustments from `from` to `to`, at most 92 days |
| POST | `/settlement-adjustments` | admin, dispatcher | `driver_id`, `amount_cents` (may be negative), `reason`, `date` |

Statement days are counted in `SETTLEMENT_TIMEZONE` (default `UTC`), an IANA name such as `America/Chicago`.

A payout's `total_cents` is its amount plus the approved expenses on it, and that total is what is paid. An approved expense goes on the job's payout; if the driver no longer has the job, or it was cancelled, it goes on a payout of its own (`kind: "expenses"`). **Adjustments only appear on statements. Nothing pays or deducts them.**

### Simulated payments

**Nothing here moves real money.** The only payment provider is `tools/bank-sim`, a made-up bank with no card or account numbers. It is off by default (`PAYMENT_PROVIDER=none`): invoices cannot be paid and `POST /payouts/{id}/pay` just marks the payout paid.

```bash
make sim-up PAYMENTS=sim   # the sim stack with payments on; bank on 127.0.0.1:18099
make sim-down
```

The sim stack seeds the company account with $1,000 and the dev customer with $100,000. Other accounts are opened empty on first use, and the bank has no deposits. `make sim` sees from the API whether payments are on; `make sim PAYMENTS=sim` also fails if they are not. On this stack the bank delivers some webhooks twice or late.

- Invoice and payout JSON carry `payable` and, after an attempt, `payment` (`state`: `processing`, `settled`, `failed` or `returned`; `failure_code`; `simulated`). Drivers never see a failure code; a failed or returned payout reads as not yet paid.
- With `sim`, a payout for a job can be paid only once the job is completed, so that money never goes to a driver the job could still be moved away from. Until then `payable` is false and staff see `awaiting_completion`.
- A record is `processing` until the bank settles, then `paid`. A failure puts it back; a late return makes it `payment_returned`. The amount cannot be edited while `processing`, `paid` or `payment_returned`.
- A pay request may carry `{"expected_amount_cents": 1234}`, the amount the payer confirmed. If the record now holds another amount the answer is `409 {"error":"amount_changed"}` and nothing starts. The body never sets the amount. This also applies to payouts without a provider.
- A repeated request returns the payment already under way; an `Idempotency-Key` header makes a repeat of a failed attempt return it instead of starting another.
- The bank reports to `POST /internal/bank/webhook` on each service, signed with `BANK_WEBHOOK_SECRET`. The gateway answers `404` for every `/internal/` path. A poller catches up with missed webhooks and an unreachable bank.

### Example calls

With the stack from `AUTH_ENABLED=false make up` no token is needed. With auth on, add `-H "Authorization: Bearer $TOKEN"` ([how to get one](#getting-a-token-for-manual-testing)). `jq` is used to read ids.

```bash
API=http://localhost:8090/api
DRIVER=22222222-2222-2222-2222-222222222222    # Bob, from the seed data
CUSTOMER=11111111-1111-1111-1111-111111111111  # Carol

JOB=$(curl -s -X POST $API/dispatch/jobs -H 'Content-Type: application/json' \
  -d "{\"customer_id\":\"$CUSTOMER\",\"pickup\":\"123 Main St\",\"dropoff\":\"456 Depot Rd\",\"scheduled_at\":\"2027-01-15T09:00:00Z\"}" | jq -r .id)

curl -s -X POST $API/dispatch/jobs/$JOB/assign -H 'Content-Type: application/json' -d "{\"driver_id\":\"$DRIVER\"}"
curl -s -X POST $API/dispatch/jobs/$JOB/accept
curl -s -X POST $API/dispatch/jobs/$JOB/status -H 'Content-Type: application/json' -d '{"status":"en_route"}'

sleep 3
TICKET=$(curl -s "$API/tickets/tickets?driver_id=$DRIVER" | jq -r ".tickets[] | select(.job_id==\"$JOB\") | .id")
curl -s -X POST -F photo=@pickup.jpg  $API/tickets/tickets/$TICKET/photo
curl -s -X POST -F photo=@dropoff.jpg $API/tickets/tickets/$TICKET/photo
curl -s -X POST $API/tickets/tickets/$TICKET/complete -H 'Content-Type: application/json' -d '{"notes":"Delivered"}'

curl -s -X POST $API/dispatch/jobs/$JOB/status -H 'Content-Type: application/json' -d '{"status":"on_site"}'
curl -s -X POST $API/dispatch/jobs/$JOB/status -H 'Content-Type: application/json' -d '{"status":"completed"}'

sleep 3
INVOICE=$(curl -s $API/invoices/invoices | jq -r ".items[] | select(.job_id==\"$JOB\") | .id")
curl -s -X PUT $API/invoices/invoices/$INVOICE -H 'Content-Type: application/json' -d '{"amount":850}'
```

The gateway checks the token and passes it on; each service checks it again and applies the role and ownership rules.

## Monitoring

`config.yml` decides which monitoring containers `make up` starts (`observability.logs`, `metrics`, `trace`, `grafana`; all on by default). Services write metrics, logs and traces either way. In the local stack Grafana uses about 260 MB, Tempo 230 MB, Loki 130 MB, and Vector, the collector and Prometheus about 50 to 65 MB each.

Prometheus scrapes `/metrics` of the seven services (not the gateway). Vector ships container logs to Loki. Services send traces to the collector, which stores them in Tempo. Grafana reads all three and, through a read-only role, Postgres. Metrics are `truckwork_http_requests_total`, `truckwork_http_request_duration_ms` and `truckwork_nats_published_total`, each with a `service` label. Business metrics are refreshed every 30 seconds: `truckwork_jobs{status}`, `truckwork_jobs_late`, `truckwork_incidents_open`, `truckwork_completed_jobs_without_invoice` and `_without_payout`, `truckwork_offer_accept_seconds`, `truckwork_payments{kind,state}` and `truckwork_payments_oldest_processing_seconds{kind}`. They come from the shared database, so take the `max` over replicas. The gateway does not serve a service's `/metrics`. A `trace_id` in a log line links to the trace.

| Dashboard | Shows |
|-----------|-------|
| Unified Overview (home) | business counts, HTTP, logs and traces together |
| Business Overview | jobs, tickets, invoices, payouts, notifications |
| Customer Dashboard | one customer's jobs, invoices and notifications |
| Driver Dashboard | one driver's jobs, pay and positions |
| Operations | late jobs, open incidents, unbilled jobs, offer times, payments |
| HTTP Overview | requests, errors and latency per service |
| NATS Events | published events and publish errors |
| Traces | recent traces |

Error panels stay empty while there are no errors.

| Alert | Fires when |
|-------|------------|
| `ServiceDown` | a service cannot be scraped for a minute |
| `HighHTTPErrorRate` | more than 5% of a route's requests fail with 5xx |
| `SlowHTTPRequests` | 95th percentile latency above 2 s |
| `NATSPublishErrors` | publishing an event fails |
| `LateJobs` | a job is past pickup and not picked up, for 15 minutes |
| `OpenIncidents` | a reported problem is unresolved for 30 minutes |
| `CompletedJobsWithoutInvoice`, `CompletedJobsWithoutPayout` | a completed job lacks one, for 15 minutes |
| `PaymentsStuckProcessing` | a payment has been `processing` for over 15 minutes |

There is no Alertmanager, so **alerts notify nobody**; they are visible in Prometheus ([FR.md](./FR.md#platform-and-operations)).

To add a dashboard, put its JSON in `deploy/grafana/provisioning/dashboards/`. Add a scrape target in `deploy/prometheus/prometheus.yml` and an alert rule in `deploy/prometheus/rules.yml`, then restart the container.

**Access:** anyone who can reach Grafana can view dashboards without signing in, and its Postgres role can read every table, including contact details. It is meant for local use only; see [Deployment](#deployment). The `grafana-assistant-app` plugin is an optional proprietary add-on that needs a signed-in user; dashboards work without it.

The read-only role is created by `deploy/postgres/init.sql` on a new database. For an existing one:

```bash
docker compose exec postgres psql -U truckwork -d truckwork -f /docker-entrypoint-initdb.d/init.sql
```

## Security

Report vulnerabilities privately, as described in [SECURITY.md](./SECURITY.md).

What the code does:

- Web sign-in uses OpenID Connect with PKCE; the gateway keeps the tokens in encrypted, HttpOnly cookies, renews them, and removes those cookies before forwarding a request.
- Every service verifies the token and checks the role itself; the gateway does not authorize.
- Drivers and customers are limited to their own records on the server.
- Services refuse to start with auth off, or with dev login on, unless an explicit insecure switch is set. With auth on, the gateway refuses the development session key.
- Requests that rely on the session cookie and may change data, and sign-out, must come from an origin in `ALLOWED_ORIGINS` or the gateway's own (taken from `OIDC_REDIRECT_URL`); others get `403`.
- The gateway limits request rate and size and sets security headers; it serves HTTPS when given a certificate.
- Ticket photos are in a private bucket and are streamed only to callers who may see the ticket.
- Changes to jobs, tickets, invoices and payouts are written to an audit log in the same transaction.
- Service containers run as a non-root user, and Compose publishes ports on `127.0.0.1` only.

| Role | Can |
|------|-----|
| admin | everything, including creating trucks |
| dispatcher | run operations: jobs, customers, drivers, tickets, tracking, invoices, payouts |
| driver | own offers and jobs, tickets, photos, positions and payouts |
| customer | own jobs, tickets, positions and published invoices |

What it does not do yet: the stack is a development setup with published default passwords, and it has not had an independent security audit. Before real use read [Deployment](#deployment) and the Security section of [FR.md](./FR.md#security).

## Deployment

There is **no production deployment** in this repository: no production Compose file, no published images, no Kubernetes manifests and no backup or alert setup. Truck Work is still a development stack.

### Running it on a server

For a test server on one Linux host, at least:

1. Put new values in `.env` for `POSTGRES_PASSWORD`, `KEYCLOAK_ADMIN_PASSWORD`, `MINIO_ROOT_PASSWORD`, `GRAFANA_ADMIN_PASSWORD`, `INTERNAL_API_TOKEN` and `SESSION_KEY`, and set `AUTH_ENABLED=true` in the shell and `INSECURE_ALLOW_NO_AUTH=false`. Leave dev login off. The Postgres password only applies to a new data volume.
2. Change or remove the demo users and the `grafana_ro` password (`deploy/keycloak/realm-export.json`, `deploy/postgres/init.sql`).
3. Serve HTTPS: set `TLS_CERT_FILE` and `TLS_KEY_FILE` (paths inside the container, under `/tls`, mounted from `deploy/tls`), or put a reverse proxy in front of the gateway. `make tls-dev-cert` writes a self-signed certificate for testing only.
4. Publish only the gateway, the web apps and Keycloak. Keep every other port private.

Steps 1 to 3 were tried on one machine with a self-signed certificate: sign-in worked over HTTPS, the dev token and anonymous calls were refused. A separate server has not been tried.

**Known blockers.** Web sign-in does not work from another machine yet: the issuer, sign-in callback and redirect addresses are fixed to `localhost` in `docker-compose.yml` and the realm file. Set `ALLOWED_ORIGINS` to the addresses of your web apps; the gateway accepts sign-in return addresses and cookie-authenticated writes only from those ([FR.md](./FR.md#platform-and-operations) OPS-14). The web containers run Vite's development server; for static files run `npm ci && npm run build` in `web/admin` and `web/customer` with `VITE_GATEWAY_URL` set and serve `dist/` with any web server. The mobile apps take the server address at build time (`--dart-define=GATEWAY_URL=... --dart-define=OIDC_ISSUER=...`) and have no store signing.

### Data

Data lives in the `postgres19-data` and `minio-data` volumes. Migrations run when services start and only go forward, so take a backup before upgrading, for example:

```bash
docker compose exec -T postgres pg_dump -U truckwork -Fc truckwork > truckwork.dump
```

A new major PostgreSQL version cannot read the old data directory; see [Upgrading](#upgrading-from-an-earlier-checkout).

### Before real use

- New secrets everywhere, dev login off, auth on.
- A hardened Keycloak realm in production mode with its own database.
- HTTPS with a real certificate and no published internal ports.
- Backups of Postgres and MinIO, with a restore that has been tried.
- Alerts that reach a person.
- A privacy rule for location history and the notification log, which are kept forever today. Job messages are deleted `MESSAGE_RETENTION_DAYS` (default 90) after the job ends.
- Your own map tile, geocoding and routing services, or terms that allow your use.
- A review of [SECURITY.md](./SECURITY.md) and the open items in [FR.md](./FR.md).

## Testing

| What | Command | Needs | In CI |
|------|---------|-------|:-----:|
| Go vet and unit tests | `make vet test-go` | Go | yes |
| Go integration tests | `make test-go-integration` | a running `make up`, or a throwaway database | yes |
| Web type check and unit tests | `npm ci && npm run typecheck && npm test` in `web/admin` and `web/customer` | Node 26 | yes |
| Flutter tests | `flutter pub get && flutter test` in `mobile/packages/core`, `mobile/apps/customer` and `mobile/apps/driver` | Flutter | yes |
| Flutter analysis | `flutter analyze` in each app and the package | Flutter | no |
| Load test | `make k6-dispatch-ticket` ([details](./tests/k6/README.md)) | k6 and a running stack | no |
| Smoke check | `./verify_services.sh` | a running stack | no |
| End-to-end role simulation | `make sim-up sim sim-down` ([details](./tools/sim/README.md)) | Docker and Go | no |

Without Docker: `make vet test-go`.

The role simulator plays three customers, a dispatcher, three drivers and billing against its own throwaway stack and audits the result. `make sim SCENARIO=fullday` uses every feature and fails if one was never exercised. All money is SIMULATED. It runs beside the development stack and is for local use only. When testing by hand on that stack, note that an unanswered offer expires after 20 seconds there; start it with `SIM_OFFER_TTL=15m make sim-up` to keep offers open.

`TEST_DATABASE_DSN` must point at a database you can throw away: the tests leave data behind, and running services would publish the events they create. The default is `truckwork_test`, never the development database.

The load test creates records on every run. With auth on it needs a token in `TOKEN`; the dev tokens work only when dev login is on.

CI runs the role simulator's `steady` scenario with payments off and on. Not covered in CI: the other scenarios and fault injection, most web screens, the driver app, and several services have no integration tests ([FR.md](./FR.md#tests-and-ci)).

## Performance

Measured on 2026-12-21 with version 0.1.0 on one Apple Silicon laptop, Docker limited to 8 GB of memory, with the development Compose stack, sign-in on and all monitoring containers running. Other unrelated containers were running on the same machine but were not under test. The load generator ran on the same machine.

Load: `tests/k6/dispatch-ticket-load.js` with 10 virtual users and 100 jobs, plus 10 jobs that send positions for 60 s (`VUS=10 JOBS=100 DRIVING_DURATION_SECONDS=4 TRACKING_DURATION=60s`), calling the services directly. Three runs; the table shows the middle one by request latency.

| Measure | Result |
|---------|--------|
| Requests | 2419 in about 66 s (37 per second) |
| Request latency, p95 and p99 | 7.6 ms and 16 ms (three runs: p95 6.4 to 8.5 ms, p99 13 to 46 ms) |
| Failed requests | 0% in all three runs |
| Jobs completed | 110 of 110, with tickets, photos, invoices and payouts for the 100 ticket jobs |
| Ticket appears after a job is accepted | median 0.5 s, p95 2.1 s (includes a call to the public OSRM routing server) |
| Invoice and payout appear after a job completes | median 0.06 s, p95 0.1 s |
| Memory of all containers, idle and peak under load | about 2.1 GB and 2.5 GB |
| Largest containers under load | Keycloak 590 MB, PostgreSQL up to 570 MB, Grafana 320 MB; each Go service under 40 MB |
| Job list (100 jobs) through the gateway, 40 requests per second for 30 s | p95 4.9 ms, p99 6.7 ms, 0% failed |

The request rate is set by the pauses in the test script, so it is not the limit of the system. The gateway run stays under its limit of 50 requests per second per client. No serious problem showed at this load. This is one machine and a development build: it is not a benchmark or a capacity promise.

To repeat it, see [Testing](#testing) and [tests/k6/README.md](./tests/k6/README.md). The test creates records on every run, so use a throwaway database.

Known limits: the live position query reads the whole history ([FR.md](./FR.md#bugs-and-correctness) BUG-13), and event publishing is not safe with more than one instance of a service (BUG-10).

## Troubleshooting

| Problem | Cause and fix |
|---------|---------------|
| **Start** | |
| "port is already allocated" | another program uses the port; stop it or change the mapping in `docker-compose.yml`. |
| Services start late on the first run | they wait for Keycloak, and the web containers install packages. Check with `docker compose ps` and `docker compose logs -f <name>`. |
| A service exits saying auth is disabled | auth off needs `INSECURE_ALLOW_NO_AUTH=true`; `make up` and `make run-*` set it. |
| A service exits saying dev login is enabled | with auth on, also set `INSECURE_ALLOW_DEV_LOGIN=true`, or turn dev login off. |
| `api-gateway` keeps restarting with auth on | `SESSION_KEY` is missing or empty in `.env`. |
| Postgres complains about the data directory | a volume from another major version; see [Upgrading](#upgrading-from-an-earlier-checkout). |
| Containers are killed or very slow | Docker has too little memory; give it 8 GB or switch monitoring off in `config.yml`. |
| `rebuild.sh` hangs at "Waiting for service migrations" | the clone directory is not named `truck_work`. |
| **Sign-in** | |
| No dev-login buttons | they are off by default; see [Dev login](#dev-login). |
| `403 cross-site request refused` in a web app | its address is not in `ALLOWED_ORIGINS`; scheme, host and port must match exactly. |
| `503 sign-in service unavailable` in a web app | the gateway cannot reach Keycloak to renew the session; it recovers on its own. |
| Asked to sign in again | the session was idle for 30 minutes, reached 10 hours, or was ended in Keycloak. |
| `401` from curl | auth is on: send a token. `403` means the role does not allow it. |
| `429` | more than 50 requests per second from one client. |
| **Web and maps** | |
| Grey or empty map | the public tile servers could not be reached. |
| No trucks on the live map | a driver must have sent a position: run a trip in the driver app, or `./simulate_tracking.sh` with auth off. |
| Times look a few hours off | the database stores UTC; the apps show local time. |
| **Mobile** | |
| Android cannot reach the server | the emulator uses `10.0.2.2`; a USB phone needs `adb reverse` ([Android setup](#android-setup)). |
| `rebuild.sh` skips an Android app with "no adb serial" | the emulator booted slowly; retry with `ANDROID_SERIAL_TIMEOUT=600 ./rebuild.sh`. |
| A second `flutter run` seems stuck | both wait for the same build lock; let the first finish. |
| iOS build fails in CocoaPods | run `flutter clean && flutter pub get`, then `pod install` in `ios/`. |
| **Messages and monitoring** | |
| No email arrives | local email goes to Mailpit at http://localhost:8025. |
| Empty Grafana panels | no data yet in the chosen time range, or the matching container is off in `config.yml`. |

For a bug report, collect `docker compose ps` and `docker compose logs --tail 200 <name>`, and remove tokens and personal data first.

## Roadmap

Priorities can change, and none of this has a date.

**Next**

- Queue location while offline (MOB-02), and prove background location on physical phones (MOB-01).
- Production web build, deployment definition and backups (OPS-01, OPS-02, OPS-03).
- Security hardening for real deployments (see [FR.md](./FR.md#security)).

**Later**

- Automatic pricing from rate cards (FEAT-01).
- Assign trucks to jobs, edit and reschedule jobs, calendar (FEAT-05, FEAT-06).
- Signature as proof of delivery, weigh tickets and tonnage (FEAT-08, FEAT-09).
- Push notifications on phones (BUG-08, MOB-05).
- Draw geofence zones in the admin app and act on them (FEAT-11).

**Ideas**

- OpenAPI description, API keys and webhooks (FEAT-16).
- Operational reports (FEAT-15).
- Translations, currencies and units (WEB-05).

The full list is in [FR.md](./FR.md). See [Contributing](#contributing).

## FAQ

**Is it ready for production?** No. It is a working development stack; see [Deployment](#deployment).

**Can I use it commercially?** The code is under [Apache-2.0](./LICENSE). The services and tools it runs have their own licenses and terms; check them for your use.

**Do I need a Mac?** No for the backend and web apps. You need one for the iOS apps and for `rebuild.sh`.

**Can I run only part of it?** Yes: start single services with `docker compose up -d <name>`, or turn monitoring off in `config.yml`.

**How are invoice and payout amounts set?** A completed job makes $0 drafts and an admin types the amounts. Customers see an invoice once it has an amount. Automatic pricing is not built (FEAT-01).

**Does it send real email, SMS and push?** Email goes to a local test inbox unless you set `SMTP_ADDR`. SMS needs a Twilio account. Push does not work yet.

**Which map services does it use, and may I?** OpenStreetMap data with tiles from OpenFreeMap and Esri (admin web) and from the OpenStreetMap tile servers (customer app), plus public Nominatim and OSRM servers. These free services have usage limits and terms. The OpenStreetMap tile servers are for light use only, and the Esri terms have not been checked for you, so choose your own providers before real use (see [FR.md](./FR.md#open-source-release) OSS-03).

**Why are there no dev-login buttons?** They are off by default; see [Dev login](#dev-login).

**How do I start over?** `docker compose --profile "*" down -v` deletes all local data of this project, including the database and photos. The old PostgreSQL 16 volume is not touched; remove it with `docker volume rm truck_work_postgres-data` only if you no longer need it.

**How do I report a bug or a security problem?** Bugs as GitHub issues; security problems privately ([SECURITY.md](./SECURITY.md)).

## Contributing

Contributions are welcome. Start with the [good first issues](./FR.md#good-first-issues), and open an issue before a larger change. Fork, create a branch from `main`, add tests with your change, run `make vet test` and `make web-typecheck` (see [Testing](#testing)) and open a pull request. The full rules are in [CONTRIBUTING.md](./CONTRIBUTING.md). Please follow the [Code of Conduct](./CODE_OF_CONDUCT.md) and report security problems as described in [SECURITY.md](./SECURITY.md). Contributions are accepted under Apache-2.0.

## Support the project

Truck Work is free and open source. If it is useful to you, you can support its development through [GitHub Sponsors](https://github.com/sponsors/tobiasworkstech). Sponsoring is optional and does not include support or priority for requests. Bug reports, ideas and pull requests help just as much; see [Contributing](#contributing).

## Acknowledgements

Thank you to the projects this is built on: [Go](https://go.dev), [NATS](https://nats.io), [PostgreSQL](https://www.postgresql.org), [PostGIS](https://postgis.net), [MinIO](https://github.com/pgsty/minio), [Keycloak](https://www.keycloak.org), [React](https://react.dev), [Vite](https://vite.dev), [Node.js](https://nodejs.org), [Flutter](https://flutter.dev), [MapLibre](https://maplibre.org), [flutter_map](https://github.com/fleaflet/flutter_map), [Prometheus](https://prometheus.io), [Grafana](https://grafana.com/oss/grafana/), [Loki](https://grafana.com/oss/loki/), [Tempo](https://grafana.com/oss/tempo/), [Vector](https://vector.dev), [OpenTelemetry](https://opentelemetry.io) and [Mailpit](https://mailpit.axllent.org).

Map data © [OpenStreetMap contributors](https://www.openstreetmap.org/copyright), available under the Open Database License. Tiles: [OpenFreeMap](https://openfreemap.org) © [OpenMapTiles](https://openmaptiles.org); Esri; the [OpenStreetMap tile servers](https://operations.osmfoundation.org/policies/tiles/). Address search by [Nominatim](https://nominatim.org) and routing by [OSRM](https://project-osrm.org).

The Code of Conduct is adapted from the [Contributor Covenant](https://www.contributor-covenant.org).

This is an independent project. It is not affiliated with or endorsed by any of the projects or companies named here; their names and trademarks belong to their owners.

## License

Licensed under the [Apache License 2.0](./LICENSE). See [NOTICE](./NOTICE) for attribution.
