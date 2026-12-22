# k6 API Load Test

This suite validates a close-to-real dispatch, truck, tracking, and ticket flow under load:

- creates 10 customers
- creates 10 drivers
- creates one truck per driver and stores the driver-truck allocation on the truck
- smoke-tests the operator onboarding endpoints (`POST /drivers/onboard`, `POST /customers/onboard`) once in setup, asserting the `{record, invite}` envelope
- creates, offers, accepts, moves, and completes 100 jobs across those drivers
- verifies `ticket-svc` creates tickets after accepted jobs publish `jobs.assigned`
- uploads **two** binary PNG proof photos (pickup + dropoff — `ticket-svc` gates close on ≥2), writes closeout details, and closes each ticket
- **verifies the auto-drafted invoice + payout** that the `jobs.completed` consumers produce for each completed job (the client polls for them; it does not create them — that would race the consumer's `UNIQUE(job_id)`)
- keeps background GPS tracking jobs pinging for 5 minutes (configurable)

## Prerequisites

Start the local infrastructure and backend services first:

```bash
make up
make run-dispatch
make run-ticket
make run-tracking
make run-truck
make run-invoice
make run-payout
```

Or start everything with `make up`.

The default dev config has auth disabled. Services now **fail closed** — they refuse to boot auth-off unless `INSECURE_ALLOW_NO_AUTH=true` is set; `make up` / `make run-*` set it for you. If auth is enabled, pass a bearer token with `TOKEN`; the dev-login token works only when dev login is switched on.

## Run

```bash
k6 run tests/k6/dispatch-ticket-load.js
```

Or through Make:

```bash
make k6-dispatch-ticket
```

The default run uses 10 VUs, 100 shared end-to-end iterations, and a 5 minute background tracking scenario:

```bash
VUS=10 JOBS=100 DRIVERS=10 CUSTOMERS=10 k6 run tests/k6/dispatch-ticket-load.js
```

With auth enabled:

```bash
TOKEN="$ACCESS_TOKEN" k6 run tests/k6/dispatch-ticket-load.js
```

The token must be able to create customers, drivers, jobs, and trucks; assign and update jobs; upload ticket photos; complete tickets; and send tracking pings.

## Configuration

| Variable | Default | Description |
| --- | --- | --- |
| `DISPATCH_BASE_URL` | `http://localhost:8081` | dispatch-svc URL |
| `TICKET_BASE_URL` | `http://localhost:8082` | ticket-svc URL |
| `TRACKING_BASE_URL` | `http://localhost:8083` | tracking-svc URL |
| `TRUCK_BASE_URL` | `http://localhost:8084` | truck-svc URL |
| `INVOICE_BASE_URL` | `http://localhost:8085` | invoice-svc URL |
| `PAYOUT_BASE_URL` | `http://localhost:8086` | payout-svc URL |
| `TOKEN` | empty | optional bearer token |
| `BASE_LAT` | `41.8781` | base latitude for routes (default: Chicago, IL) |
| `BASE_LNG` | `-87.6298` | base longitude for routes (default: Chicago, IL) |
| `CUSTOMERS` | `10` | customers to seed in setup |
| `DRIVERS` | `10` | drivers to seed in setup |
| `JOBS` | `100` | end-to-end jobs to create, offer, accept, move through `en_route`, `on_site`, and `completed`, then close by ticket and create invoice/payout |
| `VUS` | `10` | concurrent virtual users for the ticket lifecycle scenario |
| `TRACKING_VUS` | min(`DRIVERS`, `10`) | concurrent virtual users for background tracking |
| `TRACKING_DURATION` | `5m` | how long background tracking keeps running |
| `TRACKING_PING_INTERVAL_SECONDS` | `5` | sleep between each background GPS ping per tracking VU |
| `VALIDATE_TICKETS` | `true` | poll ticket-svc until the assigned job has a ticket |
| `SEND_TRACKING` | `true` | seed active tracking jobs and send lifecycle/background tracking pings |
| `CREATE_TRUCKS` | `true` | create one truck per driver and set it to `in_use` |
| `UPLOAD_TICKET_PHOTO` | `true` | upload two binary PNG proof photos (pickup + dropoff) to each validated ticket |
| `CLOSE_TICKETS` | `true` | complete each validated ticket with detailed closeout notes |
| `ONBOARD_SMOKE` | `true` | smoke-test `/drivers/onboard` + `/customers/onboard` once in setup |
| `DRIVING_DURATION_SECONDS` | `120` | simulated drive time per job (4 pings spread across it) |
| `TICKET_TIMEOUT_MS` | `15000` | max wait for ticket consumer propagation |
| `TICKET_POLL_INTERVAL_SECONDS` | `0.5` | ticket polling interval |
| `DRAFT_TIMEOUT_MS` | `10000` | max wait for the auto-drafted invoice/payout to appear |
| `DRAFT_POLL_SECONDS` | `0.5` | invoice/payout poll interval |
| `MAX_DURATION` | `30m` | max duration for the ticket lifecycle scenario |
| `RUN_ID` | current timestamp | suffix for generated names |

A quick 10-job smoke run (matches `make stress N=10`):

```bash
JOBS=10 VUS=5 CUSTOMERS=3 DRIVERS=3 DRIVING_DURATION_SECONDS=4 \
  TRACKING_DURATION=20s TRACKING_VUS=2 MAX_DURATION=3m \
  k6 run tests/k6/dispatch-ticket-load.js
```

## Notes

`ticket-svc` creates tickets asynchronously from NATS JetStream `jobs.assigned` events published after a job offer is accepted. If the test fails on `ticket_created_success`, check that `ticket-svc` and NATS are running and that the durable consumer is healthy.

The test intentionally creates new records on each run. Use a fresh local database or reset Postgres when you want an isolated dataset.
