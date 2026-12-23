# Role-agent simulator

Runs a working day against the real services: three customers, a dispatcher, three drivers and a billing clerk, each acting only through the API gateway with its own token. An auditor then checks the result through the same API. Standard library only, rule based; nothing calls a language model.

```bash
make sim-up                                # build and start the throwaway stack
make sim JOBS=20 SEED=3 SCENARIO=trouble   # JOBS, SEED, SCENARIO, SPEED, SIM_FLAGS
make sim SCENARIO=fullday                  # every behaviour, or the run fails
make sim-down                              # remove it and its data
```

With payments: `make sim-up PAYMENTS=sim`. The simulator sees from the API whether invoices are payable; `-payments none|sim` also makes the run fail when the stack is not in that mode. All money is SIMULATED.

The sim stack lets an unanswered offer expire after 20 seconds, so that one can run out while a run waits. That matters when you test by hand on the same stack: `SIM_OFFER_TTL=15m make sim-up` keeps offers open, and `fullday` then fails on `offer_expired`. The stack also sets `KEYCLOAK_ADMIN_URL`, which the extra customers need.

Local use only. The stack in `docker-compose.sim.yml` (project `truck_work_sim`) accepts the public dev-login tokens. It publishes the gateway on `127.0.0.1:18090`, Keycloak on `127.0.0.1:18081`, Mailpit on `127.0.0.1:18025` and the SIMULATED bank on `127.0.0.1:18099` (used only with `make sim-up PAYMENTS=sim`; `make sim` works with either), runs beside the dev stack, and does not read `.env`. Images are tagged `truckwork-sim/*` and stay after `make sim-down`. Keycloak makes it use about 1.5 GB of memory.

## Web apps against this stack

The gateway allows the origins `http://localhost:15173` (admin) and `http://localhost:15175` (customer):

```bash
cd web/admin    && VITE_GATEWAY_URL=http://localhost:18090 npm run dev -- --port 15173 --strictPort
cd web/customer && VITE_GATEWAY_URL=http://localhost:18090 npm run dev -- --port 15175 --strictPort
```

Keycloak is published on `127.0.0.1:18081` but issues tokens as `http://keycloak:8080`. To sign in with the realm's demo users, start the browser with that name mapped, for Chromium `--host-resolver-rules="MAP keycloak:8080 127.0.0.1:18081" --unsafely-treat-insecure-origin-as-secure=http://keycloak:8080`.

## Roles

| Agent | Knows | Does |
|-------|-------|------|
| `customer` (Carol, dana, eli) | own requests, jobs, orders, ticket, invoices | asks for hauls by booking request or "phone call" (also several loads), withdraws some, follows the job, confirms or disputes the ticket, pays |
| `dispatcher` | all jobs, drivers, live map | creates jobs and orders, approves or declines requests, sets up a paused weekly order, offers using the suggested drivers, lets an offer run out, reassigns, cancels, resolves incidents, reads and answers messages, returns repaired trucks |
| `driver/bob`, `joe`, `peter` | own jobs, tickets, truck, expenses, statement | accept or reject with a reason, vehicle check, drive with positions, report problems, message dispatch, claim expenses with a receipt, photos and ticket, go off duty for a break |
| `billing` | completed jobs, invoices, payouts, expenses, company balance | prices, adds waiting charges, approves or rejects expenses, resolves disputes, pays drivers when the company account covers the total, reopens returned payouts, records a statement adjustment |
| auditor | everything, read through the API and the bank | checks the outcome |

There is no billing token: billing and the auditor use the admin dev token, as does the dispatcher.

Dana and Eli are not dev identities. The run onboards them through the staff API and signs each in to the sim stack's Keycloak (`-keycloak`) with the temporary password, choosing a password of its own. Passwords and tokens stay in memory: they are never logged, shown in the feed or written to the report. With auth off, without Keycloak, or when onboarding makes no login, the run continues with Carol alone and the report says why. Every run leaves two such customers (`sim-<run>-…@sim.invalid`) in that stack.

Besides the API, a "phone call" and a "radio" pass between agents. The radio says how many times a job has been offered (so a driver's answer depends on the job and not on goroutine timing), which offer to leave unanswered, and when an unsafe truck waits for staff.

The bank is used in three places only: billing reads the company balance, two test controls force an unfunded and a returned payment, and the auditor reads the ledger.

## Scenarios

| | `steady` | `busy` | `trouble` |
|---|---|---|---|
| Time between calls (simulated) | 2 min | 15 s | 45 s |
| Offer rejected | 5% | 10% | 30% |
| No answer before the timeout | 2% | 5% | 20% |
| Signal lost during a trip | 5% | 10% | 40% |
| Complete button tapped twice | 5% | 10% | 50% |
| Job cancelled | 5% | 10% | 25% |
| How often the newer behaviours happen | 10% | 15% | 25% |

A driver without signal keeps the positions and sends them in order when it returns.

`fullday` (30 jobs by default) gives the first 18 jobs set parts (`fulldayScript` in `policy.go`), so every behaviour happens whatever the seed, and its audit fails if one did not. With fewer than 30 jobs, or when the stack cannot do one of them, it fails and names it. The extra customers are the exception: without them the run notes it and goes on.

## Flags

| Flag | Default | Meaning |
|------|---------|---------|
| `-gateway` | `http://localhost:18090` | api-gateway base URL |
| `-jobs` | 10 (`fullday` 30) | jobs the customers ask for |
| `-seed` | 1 | seed for every decision |
| `-scenario` | `steady` | `steady`, `busy`, `trouble` or `fullday` |
| `-payments` | `auto` | `auto`, `none` or `sim`; the last two are checked |
| `-bank`, `-bank-key` | `http://127.0.0.1:18099`, the sim key | the SIMULATED bank (loopback only) |
| `-keycloak` | `http://127.0.0.1:18081` | for the extra customers (loopback only); empty for Carol alone |
| `-feed` | | serve a live page of what the agents do, e.g. `127.0.0.1:18100` |
| `-record`, `-replay` | | save the trips to a file, or drive them again |
| `-faults` | | services to interrupt once each (below) |
| `-fault-down` | 8s | how long each stays down |
| `-faults-project` | `truck_work_sim` | anything else is refused |
| `-speed` | 60 | simulated seconds per real second |
| `-timeout` | 10m | real time limit |
| `-report` | | write a JSON report to this path |
| `-allow-remote` | off | allow a gateway that is not loopback |
| `-v` | off | also log pings, follow-ups and retries |

Exit codes: `0` passed, `1` an audit check failed or the run timed out or was interrupted, `2` setup error. `make` reports any failure as its own error, so run `bin/sim` directly when the code matters.

## Audit

Checked after the run, repeating until consumers catch up:

- One job per request; no job left non-terminal; one ticket per accepted job; one invoice and one paid job payout, to the driver who completed, with the billed amounts; none for cancelled jobs; positions for every trip.
- Booking requests, reject and cancel reasons, expired offers, order progress, incidents, vehicle checks and suggested waiting charges match what the agents did.
- Approved expenses are on exactly one paid payout and totals are amount plus expenses; disputed invoices are never payable; settlement statements equal the paid payouts.
- Access: a driver cannot read another driver's job, nor keep access after a reassignment; messages reach only the job's driver and staff; customers never see incidents, messages, expenses or suggested charges; role refusals; every status change once; a second ticket close refused; photo links load.
- With payments: the ledger sums to zero; the company balance equals opening plus paid invoices minus paid payouts and fees; each paid record has exactly one settled transfer of its amount and no transfer lacks a record; nothing is paid twice.

Every check has a test that plants the fault and sees it fail (`audit_test.go`). A check with nothing to look at, and the access checks with auth off, are reported as `SKIP`, never `PASS`.

The summary also lists what was exercised, the payment mode observed, and notes about what could not be done.

## Live feed, replay and faults

`-feed 127.0.0.1:18100` serves a read-only page and an event stream (`/events`) of the log lines while the run lasts. It listens on loopback only and refuses other `Host` names.

`-record trips.json` saves the positions of every leg with their simulated timing. `-replay trips.json` drives them again for legs that end where the job goes (same seed gives the same places); other legs are computed. The positions are made-up demo data.

`-faults nats,payout-svc,bank-sim` interrupts those services, one after the other, while the agents work, and always brings them back. It runs `docker compose -p truck_work_sim` with the `docker-compose.sim.yml` found at or above the working directory, and refuses any other project, `-allow-remote` and a remote `DOCKER_HOST`. NATS is paused rather than stopped because its streams are in memory. `postgres` and `keycloak` are not offered. Some errors in the log are expected while a service is down.

## Running against another stack

The simulator adds trucks, customers, orders and expense claims, forces bank outcomes and changes drivers' duty, so use it on the sim stack. It needs sign-in with dev login, or auth off, and the dev identities: customer `11111111-…`, drivers `22222222-…`, `55555555-…` and `77777777-…` (the `seed` service in `docker-compose.sim.yml` has the SQL). It only acts on jobs whose pickup starts with `sim-<run id>`, so other data is left alone. It does write jobs, amounts and paid payouts that are not removed afterwards, and notification-svc sends messages about them.

```bash
cd tools/sim && go run . -gateway http://localhost:8090
```

## Limits

- The same seed gives the same decisions. Timings and interleaving are not reproducible, so which driver gets a job can differ, and a decision is only made if the run gets that far (for example, a cancellation that lands before an offer).
- At high `-speed` the shortest wait (100 ms) distorts the timing.
- The route estimate is off in the simulator stack: `OSRM_BASE_URL` points at a closed local port so that nothing leaves the machine.
- Not exercised: the web and mobile apps, driver onboarding, geofences, ETA, CSV export, contacts. The statement PDF is fetched, not read. Notifications are sent but not checked.
- Duplicate and reordered bank webhooks come from the bank's own settings in `docker-compose.sim.yml`, not from the simulator.
- The tests run against an in-memory gateway, bank and Keycloak. Only a run against the sim stack proves the real ones.

## Adding a role or a policy

Each role decides through an interface in `policy.go` (`CustomerPolicy`, `DispatcherPolicy`, `DriverPolicy`, `BillingPolicy`). These are the seam for agents that would ask a language model: none is implemented, and there is no key handling. Every method takes its random generator, derived from the seed and the job, so an implementation must draw only from it to stay reproducible. To swap the rules for something else, such as a language model, implement the interface and set it in `Policies` in `New`.

To add a role: write its agent in a new file with an `API` holding its token, keep what it knows to what that token can read, add its decisions as an interface in `policy.go`, start it in `Sim.work`, and add to the auditor whatever it must leave behind. Tests run against the in-memory platform in `fake_test.go` and `fake_features_test.go`:

```bash
cd tools/sim && go test -race ./...
```
