# Contributing

Thanks for helping. Please follow the [Code of Conduct](./CODE_OF_CONDUCT.md). Security problems go through [SECURITY.md](./SECURITY.md), not the issue tracker.

## Setup

Prerequisites, configuration and how to run the apps are in [Running the apps](./README.md#running-the-apps). Design notes are in [LLD.md](./LLD.md).

To run one service against the local infrastructure: `make up`, stop that service's container (`docker compose stop dispatch-svc`), then `make run-dispatch` (there is a `run-*` target per service).

## Tests

```bash
make test                  # Go unit tests, web tests and Flutter tests
make test-go               # Go only; needs no infrastructure
make test-go-integration   # needs `make up`
make vet
make web-typecheck         # admin app; run `npm run typecheck` in web/customer too
```

Run `npm ci` in `web/admin` and `web/customer`, and `flutter pub get` in `mobile/packages/core` and `mobile/apps/customer`, before the first `make test`. See [Testing](./README.md#testing) for what each command needs.

Integration tests use their own `truckwork_test` database, which the make target creates. Never point them at the development database: they leave data behind, and the running services would publish the test events.

## Project rules

- **Layers.** In each service, `Repo` is the only code that uses SQL, `Service` holds the logic and side effects and knows nothing about HTTP, and `Handler` does parsing, status codes and role checks without touching the database. `cmd/<svc>/main.go` wires them.
- **Tests in the same change.** Go unit tests are in the same package and run without infrastructure. State machines and validation get table-driven tests. New routes or roles get authorization cases. Code that needs a database or NATS goes in `//go:build integration` tests.
- **Migrations are forward-only.** All services share one database and one `schema_migrations` table keyed by file name, so every new migration file name must be unique across services.
- **Auth fails closed.** A service refuses to start with auth off unless `INSECURE_ALLOW_NO_AUTH=true`. Do not weaken this.
- **Authorize in each service.** The gateway authenticates but does not authorize. Check roles and ownership on the server, and answer 404 for another user's resource. Never rely on client-side filtering.
- **Lock rows for status changes.** Read the current status with `SELECT ... FOR UPDATE` in the same transaction that changes it.
- **Events** are written to the outbox in the same transaction as the data ([LLD.md §10](./LLD.md#10-known-gaps-and-follow-ups)). Consumers must tolerate redelivery.
- **Photos** stay out of Postgres. ticket-svc stores them in MinIO, keeps the keys, and streams them through its own route after checking access ([LLD.md §3.3](./LLD.md#33-tickets-ticket-svc-)). The bucket is never public.
- **Rate limiting** ignores `X-Forwarded-For` unless the peer is listed in `TRUSTED_PROXY_CIDRS`.
- **Adding a service** is described under [Project structure](./README.md#adding-a-new-service).
- **New routes** go into the [API reference](./README.md#api-reference) in the same change.
- **Dev-login tokens** are literal strings shared by `pkg/auth/jwt.go` (`devClaims`) and the Flutter `devLogin` path in `mobile/packages/core/lib/src/auth/auth_controller.dart`. Adding a persona means changing both, the login screen and the comment in `config.yml`.
- **Logs** never contain tokens, request bodies or personal data.

## Choosing work

The backlog is [FR.md](./FR.md); start with [Good first issues](./FR.md#good-first-issues). Please open an issue before starting a large change.

## Pull requests

- Branch from `main`. CI must pass.
- Add an entry under `[Unreleased]` in [CHANGELOG.md](./CHANGELOG.md) for user-visible changes.
- Never commit secrets, `.env`, log files or paths from your own machine.

## License

Contributions are accepted under the [Apache License 2.0](./LICENSE), as described in section 5 of the license. There is no CLA or DCO requirement.
