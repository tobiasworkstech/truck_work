#!/usr/bin/env bash
# 100-job stress test. Runs N full lifecycles in sequence (default 100),
# distributing the work across Bob / Joe / Peter so no single driver
# bottlenecks. Each job walks:
#   create → assign → accept → en_route → on_site → PATCH notes →
#   photos × 2 → /complete (empty notes; COALESCE preserves) → /status completed
# then verifies invoice + payout were auto-drafted.
#
# Output: per-job line "[NN] driver  job=…  result"  + final summary
# with pass/fail counts. Exits non-zero if anything failed.

set -u
N="${N:-100}"
PARALLEL="${PARALLEL:-1}"  # currently sequential; set >1 for batched.

BOB="22222222-2222-2222-2222-222222222222"
JOE="55555555-5555-5555-5555-555555555555"
PETER="77777777-7777-7777-7777-777777777777"
DRIVERS=("$BOB" "$JOE" "$PETER")
DRIVER_NAMES=("bob" "joe" "peter")
DRIVER_TOKENS=("Authorization: Bearer truckwork-dev-driver-bob"
               "Authorization: Bearer truckwork-dev-driver-joe"
               "Authorization: Bearer truckwork-dev-driver-peter")

ADMIN="Authorization: Bearer truckwork-dev-admin"
JT='Content-Type: application/json'

code=$(curl -s -o /dev/null -w '%{http_code}' "http://localhost:8081/customers" -H "$ADMIN")
if [ "$code" = "401" ]; then
  echo "dev login is off: this script uses the dev tokens. Restart the stack with DEV_LOGIN_ENABLED=true INSECURE_ALLOW_DEV_LOGIN=true (rebuild.sh does this)." >&2
  exit 2
fi

# Resolve repo root from the script's own location so the harness works
# from anywhere (including a fresh git clone). Falls back to $PWD if the
# script is being piped from stdin and BASH_SOURCE is empty.
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]:-$0}")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"
PHOTO="$(ls "$REPO_ROOT/scripts/sample_photos"/*.jpg 2>/dev/null | head -1)"
[ -z "$PHOTO" ] && { echo "no sample photo at $REPO_ROOT/scripts/sample_photos/*.jpg"; exit 2; }

CUST=$(curl -s "http://localhost:8081/customers" -H "$ADMIN" \
  | python3 -c "import json,sys; print(json.load(sys.stdin)[0]['id'])")
echo "customer = $CUST"
echo "running N=$N jobs"
echo

pass=0; fail=0
declare -a FAILS
start=$(date +%s)

run_one() {
  local n="$1"
  local idx=$((n % ${#DRIVERS[@]}))
  local drv="${DRIVERS[$idx]}"
  local name="${DRIVER_NAMES[$idx]}"
  local auth="${DRIVER_TOKENS[$idx]}"

  # 1. Create job
  local job
  job=$(curl -s -X POST "http://localhost:8081/jobs" -H "$ADMIN" -H "$JT" \
    -d "{\"customer_id\":\"$CUST\",\"pickup\":\"Pickup $n\",\"pickup_lat\":37.79,\"pickup_lng\":-122.4,\"dropoff\":\"Dropoff $n\",\"dropoff_lat\":37.62,\"dropoff_lng\":-122.38,\"scheduled_at\":\"$(date -u +%Y-%m-%dT%H:%M:%SZ)\"}" \
    | python3 -c "import json,sys; d=json.load(sys.stdin); print(d.get('id',''))")
  if [ -z "$job" ]; then echo "[$n] $name FAIL create"; return 1; fi

  # 2. Admin assigns + driver accepts
  local code
  code=$(curl -s -o /dev/null -w "%{http_code}" -X POST \
    "http://localhost:8081/jobs/$job/assign" -H "$ADMIN" -H "$JT" \
    -d "{\"driver_id\":\"$drv\"}")
  [ "$code" = "200" ] || { echo "[$n] $name FAIL assign job=$job HTTP=$code"; return 1; }

  code=$(curl -s -o /dev/null -w "%{http_code}" -X POST \
    "http://localhost:8081/jobs/$job/accept" -H "$auth" -H "$JT" -d '{}')
  [ "$code" = "200" ] || { echo "[$n] $name FAIL accept job=$job HTTP=$code"; return 1; }

  # 3. Walk the FSM (en_route → on_site → en_route_dropoff)
  for s in en_route on_site en_route_dropoff; do
    code=$(curl -s -o /dev/null -w "%{http_code}" -X POST \
      "http://localhost:8081/jobs/$job/status" -H "$auth" -H "$JT" \
      -d "{\"status\":\"$s\"}")
    [ "$code" = "200" ] || { echo "[$n] $name FAIL status→$s job=$job HTTP=$code"; return 1; }
  done

  # 4. Find auto-created ticket
  local ticket
  for _ in 1 2 3 4 5 6 8 10; do
    ticket=$(curl -s "http://localhost:8082/tickets" -H "$ADMIN" \
      | python3 -c "
import json,sys
d=json.load(sys.stdin)
for t in d.get('tickets', []):
  if t['job_id']=='$job':
    print(t['id']); break
")
    [ -n "$ticket" ] && break
    sleep 1
  done
  [ -n "$ticket" ] || { echo "[$n] $name FAIL ticket-missing job=$job"; return 1; }

  # 5. PATCH notes mid-trip
  code=$(curl -s -o /dev/null -w "%{http_code}" -X PATCH \
    "http://localhost:8082/tickets/$ticket" -H "$auth" -H "$JT" \
    -d "{\"notes\":\"job #$n by $name — load secured, signed off\"}")
  [ "$code" = "200" ] || { echo "[$n] $name FAIL patch-notes job=$job HTTP=$code"; return 1; }

  # 6. Upload 2 photos
  for k in 1 2; do
    code=$(curl -s -o /dev/null -w "%{http_code}" -X POST \
      "http://localhost:8082/tickets/$ticket/photo" -H "$auth" -F "photo=@$PHOTO")
    [ "$code" = "200" ] || { echo "[$n] $name FAIL photo$k job=$job HTTP=$code"; return 1; }
  done

  # 7. Close ticket with empty notes (COALESCE preserves)
  code=$(curl -s -o /dev/null -w "%{http_code}" -X POST \
    "http://localhost:8082/tickets/$ticket/complete" -H "$auth" -H "$JT" -d '{"notes":""}')
  [ "$code" = "200" ] || { echo "[$n] $name FAIL ticket-close job=$job HTTP=$code"; return 1; }

  # 8. Job → completed
  code=$(curl -s -o /dev/null -w "%{http_code}" -X POST \
    "http://localhost:8081/jobs/$job/status" -H "$auth" -H "$JT" \
    -d '{"status":"completed"}')
  [ "$code" = "200" ] || { echo "[$n] $name FAIL job-complete job=$job HTTP=$code"; return 1; }

  # 9. Verify invoice + payout were auto-drafted (allow up to 8s for consumers)
  local inv_ok=0 pay_ok=0
  for _ in 1 2 3 4 5 6 8 10; do
    inv_ok=$(curl -s "http://localhost:8085/invoices" -H "$ADMIN" \
      | python3 -c "import json,sys; print(1 if any(i.get('job_id')=='$job' for i in json.load(sys.stdin).get('items',[])) else 0)")
    pay_ok=$(curl -s "http://localhost:8086/payouts" -H "$ADMIN" \
      | python3 -c "import json,sys; print(1 if any(p.get('job_id')=='$job' for p in json.load(sys.stdin).get('items',[])) else 0)")
    [ "$inv_ok" = "1" ] && [ "$pay_ok" = "1" ] && break
    sleep 1
  done
  [ "$inv_ok" = "1" ] || { echo "[$n] $name FAIL no-invoice job=$job"; return 1; }
  [ "$pay_ok" = "1" ] || { echo "[$n] $name FAIL no-payout job=$job"; return 1; }

  # 10. Sanity-check notes survived
  notes=$(curl -s "http://localhost:8082/tickets/$ticket" -H "$ADMIN" \
    | python3 -c "import json,sys; print(json.load(sys.stdin)['ticket'].get('notes',''))")
  case "$notes" in
    *"job #$n by $name"*) : ;;
    *) echo "[$n] $name FAIL notes-lost job=$job notes='$notes'"; return 1 ;;
  esac

  printf "[%3d] %-5s OK  job=%s ticket=%s\n" "$n" "$name" "${job:0:8}" "${ticket:0:8}"
  return 0
}

for n in $(seq 1 "$N"); do
  if run_one "$n"; then
    pass=$((pass+1))
  else
    fail=$((fail+1))
    FAILS+=("$n")
  fi
done

elapsed=$(( $(date +%s) - start ))
echo
echo "============================================================"
echo "  total : $N"
echo "  pass  : $pass"
echo "  fail  : $fail"
echo "  time  : ${elapsed}s"
if [ $fail -gt 0 ]; then
  echo "  failed indexes: ${FAILS[*]}"
fi
echo "============================================================"

exit $fail
