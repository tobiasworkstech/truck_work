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
| latest 0.1.x release | yes |
| `main` | yes |
| anything older | no |

## Development defaults are not for production

This repository is set up to run on a developer machine. Before anyone else can reach a deployment, change or turn off at least these:

- **Default credentials** for Postgres (including the `grafana_ro` role), Keycloak admin, the demo users in `deploy/keycloak/realm-export.json`, MinIO and Grafana (including anonymous viewing).
- **Dev-login tokens**: leave them off (the committed default). `rebuild.sh` turns them on, so do not use it for a deployment.
- **`INSECURE_ALLOW_NO_AUTH`**: leave it unset and run with `AUTH_ENABLED=true`. The Compose file sets it by default.
- **`SESSION_KEY`** and **`INTERNAL_API_TOKEN`**: set long random values.
- **`ALLOWED_ORIGINS`**: list only your own web apps, exactly, with `https`. The gateway accepts cookie-authenticated writes, sign-out and sign-in return addresses from these origins (writes and sign-out also from its own, taken from `OIDC_REDIRECT_URL`).
- **Transport**: terminate TLS in front of the gateway, and do not publish the other service ports.
