# bank-sim: a SIMULATED bank

`bank-sim` (SIM-08) lets Truck Work exercise paying and being paid without any
real bank. **Everything here is simulated**: no real money, network, card or
account numbers, or institutions. Amounts are integer US cents. Standard library
only; local testing use only.

## Run

```bash
cd tools/bank-sim
BANK_API_KEY=local-key BANK_WEBHOOK_SECRET=local-secret go run .
# page: http://127.0.0.1:8099/  (user: anything, password: the API key)
go test -race ./...
```

invoice-svc and payout-svc use it with `PAYMENT_PROVIDER=sim`; `make sim-up PAYMENTS=sim` runs it on `127.0.0.1:18099` with throwaway credentials and a volume (see the root README, "Simulated payments").

## Configuration

| Variable | Default | Meaning |
|---|---|---|
| `BANK_API_KEY` | required | Bearer token for every route except `/healthz` |
| `BANK_WEBHOOK_SECRET` | required | HMAC key for webhook signatures |
| `BANK_ADDR` | `127.0.0.1:8099` | Listen address |
| `BANK_ALLOW_NON_LOOPBACK` | `false` | Must be `true` to listen beyond loopback (needed in a container) |
| `BANK_SIM_CONTROLS` | `false` | Enables `/v1/sim/...` |
| `BANK_SNAPSHOT_PATH` | empty (memory only) | JSON snapshot file |
| `BANK_WEBHOOK_URLS` | empty | Comma-separated targets; the only source of targets |
| `BANK_SETTLE_DELAY` | `2s` | pending to settled/failed |
| `BANK_RETURN_DELAY` | `5s` | settled to a seeded or forced late return |
| `BANK_FAILURE_RATE`, `BANK_RETURN_RATE` | `0` | 0 to 1 |
| `BANK_SEED` | `1` | Random seed |
| `BANK_OVERDRAFT_LIMIT_CENTS` | `0` | Company account only |
| `BANK_FEE_CENTS`, `BANK_FEE_BPS` | `0` | Flat plus basis points per transfer, charged to the company |
| `BANK_WEBHOOK_MAX_ATTEMPTS` | `8` | Then the event is dropped |
| `BANK_WEBHOOK_BACKOFF` | `1s` | First retry delay, doubled up to 1 minute |
| `BANK_WEBHOOK_DUPLICATE_RATE`, `BANK_WEBHOOK_REORDER_RATE` | `0` | Deliberate duplicates and late deliveries |
| `BANK_WEBHOOK_REORDER_DELAY` | `3s` | How late a reordered delivery is |

`bank-sim -healthcheck` probes the local `/healthz` and exits 0 or 1.

## Access

The API accepts only `Authorization: Bearer <BANK_API_KEY>`. The page at `/`
shows names and balances, so it is **always** protected, on loopback too: it
takes the same key as a Basic auth password (any user name). Basic auth is not
accepted by the API, so a browser that remembers it cannot be tricked into
changing anything. There is no TLS: when running in a container, publish the
port on `127.0.0.1` only or not at all.

## API

Every response carries `X-Bank-Simulated: SIMULATED`, and JSON bodies carry
`"notice":"SIMULATED"`.

| Route | Notes |
|---|---|
| `GET /healthz` | No auth. 503 if the snapshot cannot be written |
| `POST /v1/accounts` | `{owner_ref, kind: company\|customer\|driver, name, opening_balance_cents}`. 201; an identical repeat is 200; a different one for the same `owner_ref` and kind, or a second company, is 409 |
| `GET /v1/accounts/{id}` | `balance_cents` (posted) and `available_cents` (posted minus holds) |
| `GET /v1/accounts?owner_ref=` | All accounts without the filter |
| `GET /v1/accounts/{id}/statement?cursor=&limit=` | Newest first, `next_cursor` |
| `POST /v1/transfers` | `Idempotency-Key` header and `{from, to, amount_cents, reference}`. 201 new, 200 replay, 409 same key with a different request |
| `GET /v1/transfers/{id}` | |
| `GET /v1/transfers?reference=` | Oldest first |
| `GET /v1/ledger/check` | `{balanced, total_cents, accounts, transactions}` |

Behaviour a caller must know:

- A transfer without funds, or touching a frozen or closed account, is **201
  with `state: "failed"`** and a `failure_code`. It consumes its key: retry with
  a new one.
- A seeded failure reports `insufficient_funds`.
- A late return appends a reversing transaction and does not refund the fee. It
  never overdraws the recipient: a seeded return waits until the money is there,
  and a forced one is 409. Returns ignore frozen and closed status.

Test controls (only with `BANK_SIM_CONTROLS=true`):

| Route | Body |
|---|---|
| `POST /v1/sim/clock` | `{"advance":"24h"}` moves the bank's clock and processes what is due |
| `POST /v1/sim/accounts/{id}/freeze`, `/unfreeze`, `/close` | Closing is final |
| `POST /v1/sim/outcome` | `{"outcome":"settle\|fail\|return", "failure_code"?, "reference"?}` for the next new transfer (with that reference) |
| `POST /v1/sim/transfers/{id}/return` | Return a settled transfer now |

## Webhooks

`transfer.settled`, `transfer.failed` (also for transfers that fail at
creation) and `transfer.returned`:

```json
{"notice":"SIMULATED","event_id":"evt_...","type":"transfer.settled","transfer":{},"created_at":"..."}
```

Header: `X-Bank-Signature: t=<unix>,v1=<hex hmac-sha256(secret, t + "." + body)>`.

Delivery is at least once. Receivers must verify the signature over the raw
body in constant time, reject `t` more than 5 minutes off, dedupe by `event_id`
and not depend on order. `t` is real wall-clock time at each attempt, even after
`/v1/sim/clock`; `created_at` is the bank's (possibly advanced) time. Redirects
are not followed. Any 2xx acknowledges.

Test vector for receivers:

```
secret    whsec_test_vector_not_secret
t         1700000000
body      {"event_id":"evt_test","type":"transfer.settled"}
header    t=1700000000,v1=93e00efb1b0e84f89e9ef7bac18e8f84241ff9297aa4e1db6063fc701cc68998
```

## Snapshot

With `BANK_SNAPSHOT_PATH` set, every change is written atomically (temporary
file, fsync, rename; mode 0600) before the request is answered. A restart
restores the ledger, pending transfers, idempotency keys and undelivered
webhooks; deliveries to URLs no longer configured are dropped. An unreadable or
inconsistent file stops startup; fix or delete it yourself. If a write fails,
the bank answers 503 until it can write again. Use one process per file. The
whole state is rewritten on each change, which suits simulation volumes only.
