#!/usr/bin/env sh
# Wait until every service of the simulator stack answers through its gateway
# and the dev identities are seeded. Used by `make sim-up`.
set -eu

gateway="http://127.0.0.1:18090"
auth="Authorization: Bearer truckwork-dev-admin"
deadline=$(($(date +%s) + 300))

ready() {
  for svc in dispatch tickets tracking trucks invoices payouts notifications; do
    curl -fsS -m 5 -o /dev/null -H "$auth" "$gateway/api/$svc/healthz" 2>/dev/null || return 1
  done
  # Peter is the last of the seeded drivers.
  curl -fsS -m 5 -H "$auth" "$gateway/api/dispatch/drivers" 2>/dev/null |
    grep -q 77777777-7777-7777-7777-777777777777
}

printf 'waiting for the simulator stack'
until ready; do
  if [ "$(date +%s)" -ge "$deadline" ]; then
    printf '\nnot ready after 300s; see: docker compose -p truck_work_sim logs\n' >&2
    exit 1
  fi
  printf '.'
  sleep 3
done
printf '\nready: %s\n' "$gateway"
