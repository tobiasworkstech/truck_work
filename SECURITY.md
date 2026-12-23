# Security policy

## Reporting a vulnerability

Please report security problems privately. Do not open a public issue or pull request for them.

1. Preferred: GitHub private vulnerability reporting (the **Report a vulnerability** button on the repository's Security tab).
2. If that is not available: email tobiasworks.tech@gmail.com.

Please include:

- the component (service, web app, mobile app or deployment file) and the commit or version;
- what an attacker could do, and what access they need to begin with;
- steps to reproduce, and any configuration that matters (for example whether auth is on);
- a suggested fix, if you have one.

Remove tokens, passwords and personal data from logs before sending them.

## Supported versions

| Version | Supported |
|---------|-----------|
| latest 0.2.x release | yes |
| `main` | yes |
| 0.1.x and older | no; upgrade (see the note below) |

## If you run 0.1.0

The 0.1.0 API gateway forwards `/api/dispatch/internal/contacts/{id}`, a lookup of email addresses and phone numbers that is protected only by `INTERNAL_API_TOKEN`. The default value of that token is in the repository, so it is public. With authentication off, which is the default, anyone who reaches the gateway can read contacts with it (and the rest of the API is open too). With authentication on, the gateway refuses the request before it reaches the lookup, but the dispatch service's own port has only the token.

If anyone else can reach your 0.1.0 installation, [upgrade](./README.md#upgrading-from-an-earlier-checkout). Until then keep authentication on, set `INTERNAL_API_TOKEN` to a long random value and publish no service ports.

From 0.2.0 the gateway does not forward any `/internal/` path. Change the token anyway: the default is still public.

## Development defaults are not for production

This repository is set up to run on a developer machine. Before anyone else can reach a deployment, change or turn off at least these:

- **Default credentials** for Postgres (including the `grafana_ro` role), Keycloak admin, the demo users in `deploy/keycloak/realm-export.json`, MinIO and Grafana (including anonymous viewing).
- **Dev-login tokens**: leave them off (the committed default). `rebuild.sh` turns them on, so do not use it for a deployment.
- **`INSECURE_ALLOW_NO_AUTH`**: leave it unset and run with `AUTH_ENABLED=true`. The Compose file sets it by default.
- **`SESSION_KEY`** and **`INTERNAL_API_TOKEN`**: set long random values.
- **Simulated payments**: leave `PAYMENT_PROVIDER` at `none` and `INSECURE_ALLOW_SIM_BANK` unset. The simulated bank is for local testing only.
- **`ALLOWED_ORIGINS`**: list only your own web apps, exactly, with `https`. The gateway accepts cookie-authenticated writes, sign-out and sign-in return addresses from these origins (writes and sign-out also from its own, taken from `OIDC_REDIRECT_URL`).
- **Transport**: terminate TLS in front of the gateway, and do not publish the other service ports.
