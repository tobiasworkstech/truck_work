#!/bin/bash
# rebuild.sh — clean rebuild of the full truck_work stack.
#
# ENV toggles (all have safe defaults for local dev):
#   AUTH_ENABLED=true|false    (default: true)   — Keycloak JWT auth + tenant
#                                                  scoping. Auth-off disables
#                                                  ALL scoping (full data
#                                                  exposure) and masks RBAC
#                                                  bugs — opt out only to
#                                                  debug auth itself.
#   MOBILE=true|false          (default: true)   — launch one driver app per iOS
#                                                  sim + one customer app + one
#                                                  driver app per Android AVD
#   IOS_SIMULATORS="a,b,..."   (default: "iPhone 17,iPhone 17 Pro")
#                              comma-separated — one driver app instance per
#                              sim, with separate log/pid paths (Bob signs in
#                              on the first, Joe on the second).
#   IOS_SIMULATOR="<name>"     (legacy alias — used as IOS_SIMULATORS if set)
#   ANDROID_CUSTOMER_AVD       (default: pixel_8) — hosts the customer app (Carol)
#   ANDROID_DRIVER_AVDS        (default: pixel_7) — comma-separated; one driver
#                              app instance per AVD. Peter signs in on the first.
#   ANDROID_AVD                (legacy alias for ANDROID_CUSTOMER_AVD)
#   ANDROID_SERIAL_TIMEOUT     (default: 300) — seconds to wait for a freshly
#                              booted emulator to register its adb serial.
#                              Rebuilds load the machine heavily (docker
#                              builds + iOS sims), so registration can take
#                              minutes; too small a value skips the app
#                              launch on an emulator that boots fine later.
#
# Web frontends (admin :5173 · customer :5175) are always started as
# Docker services. Drivers use the Flutter mobile app only — the
# legacy web driver SPA was removed.
#
# Keycloak realm bootstrap is fully automatic: deploy/keycloak/realm-export.json
# is imported by --import-realm on first boot (idempotent on subsequent boots).
# Seed users — fixed UUIDs shared between realm-export.json and the DB seed:
#   alice  44444444-…  admin + dispatcher  (uses web admin)
#   bob    22222222-…  driver              (uses driver app on iOS)
#   joe    55555555-…  driver              (uses driver app on iOS)
#   peter  77777777-…  driver              (uses driver app on Android)
#   carol  11111111-…  customer            (uses customer app on Android)
# Trucks:
#   truck1 33333333-…  Volvo VNL 860       → bob
#   truck2 66666666-…  Peterbilt 579       → joe
#   truck3 88888888-…  Kenworth T680       → peter
#
# Observability stack (Loki+Vector, Prometheus, Grafana, OTel) is started when
# the matching flags in config.yml are true (handled by scripts/compose-up.sh).
set -euo pipefail
cd "$(dirname "$0")"

AUTH_ENABLED="${AUTH_ENABLED:-true}"
MOBILE="${MOBILE:-true}"
# Dev login (fixed, public tokens) is off by default everywhere else. This
# script is for local development, so it opts in for its own run. Run
# `DEV_LOGIN_ENABLED=false ./rebuild.sh` to keep it off.
export DEV_LOGIN_ENABLED="${DEV_LOGIN_ENABLED:-true}"
export INSECURE_ALLOW_DEV_LOGIN="${INSECURE_ALLOW_DEV_LOGIN:-$DEV_LOGIN_ENABLED}"

# Auth-on needs a SESSION_KEY for the gateway's encrypted session cookie —
# it fails closed (crash-loop) on an unset/dev-default key. Resolution order:
# shell env > .env (compose reads .env itself). If neither has one, generate
# and persist it in .env so web sessions survive rebuilds.
# An empty `SESSION_KEY=` line (as copied from .env.example) counts as unset.
ensure_session_key() {
  local env_file="${1:-.env}"
  [ -n "${SESSION_KEY:-}" ] && return 0
  grep -qE "^SESSION_KEY=[\"']?[^\"'#[:space:]]" "$env_file" 2>/dev/null && return 0
  echo "==> No SESSION_KEY found — generating one into $env_file"
  # The leading newline protects a file that does not end with one.
  printf '\nSESSION_KEY=%s\n' "$(openssl rand -base64 32)" >> "$env_file"
}
if [ "$AUTH_ENABLED" = "true" ]; then
  ensure_session_key .env
fi
# IOS_SIMULATORS is the canonical knob; IOS_SIMULATOR is a legacy single-sim
# alias kept so older callers don't break.
IOS_SIMULATORS="${IOS_SIMULATORS:-${IOS_SIMULATOR:-iPhone 17,iPhone 17 Pro}}"
# ANDROID_CUSTOMER_AVD hosts the customer app; legacy ANDROID_AVD aliases it.
# ANDROID_DRIVER_AVDS is comma-separated; one driver app per AVD. If a named
# AVD is missing the script warns and skips it — never hard-fails.
ANDROID_CUSTOMER_AVD="${ANDROID_CUSTOMER_AVD:-${ANDROID_AVD:-pixel_8}}"
ANDROID_DRIVER_AVDS="${ANDROID_DRIVER_AVDS:-pixel_7}"
ANDROID_SERIAL_TIMEOUT="${ANDROID_SERIAL_TIMEOUT:-300}"

# ─── Teardown ─────────────────────────────────────────────────────────────────
echo "==> Stopping containers and leftover processes..."
docker compose down --remove-orphans

pkill -f "vite" 2>/dev/null || true
pkill -f "flutter_tools.snapshot run" 2>/dev/null || true
for svc in $(ls services/ | grep -- -svc); do
  pkill -f "go run ./cmd/${svc}" 2>/dev/null || true
  pkill -x "${svc}" 2>/dev/null || true
done

# ─── Infrastructure ───────────────────────────────────────────────────────────
echo "==> Starting infrastructure (Postgres, 3-node NATS, Keycloak, MinIO)..."
AUTH_ENABLED="$AUTH_ENABLED" sh scripts/compose-up.sh up -d \
  postgres nats-1 nats-2 nats-3 keycloak minio

# ─── Auth ─────────────────────────────────────────────────────────────────────
# Official UUIDs — fixed in both deploy/keycloak/realm-export.json (so the JWT
# `sub` claim matches) and the DB seed below. Keep these in lockstep with the
# realm export; do not change one without the other.
ALICE_ID="44444444-4444-4444-4444-444444444444"
BOB_ID="22222222-2222-2222-2222-222222222222"
JOE_ID="55555555-5555-5555-5555-555555555555"
PETER_ID="77777777-7777-7777-7777-777777777777"
CAROL_ID="11111111-1111-1111-1111-111111111111"
TRUCK1_ID="33333333-3333-3333-3333-333333333333"
TRUCK2_ID="66666666-6666-6666-6666-666666666666"
TRUCK3_ID="88888888-8888-8888-8888-888888888888"

if [ "$AUTH_ENABLED" = "true" ]; then
  # Keycloak is ready when its HTTP listener is open AND the truckwork realm
  # (imported via `--import-realm` on first boot) responds. We probe the
  # truckwork realm directly because the master realm has sslRequired="external"
  # and returns 403 "HTTPS required" on plain HTTP from the host — a curl -sSf
  # loop on /realms/master/... never succeeds. The truckwork realm has
  # sslRequired="none" (see deploy/keycloak/realm-export.json) so HTTP works.
  echo "==> Waiting for Keycloak (truckwork realm)..."
  until curl -sSf http://localhost:8080/realms/truckwork/.well-known/openid-configuration \
      >/dev/null 2>&1; do sleep 2; done
  echo "    Realm ready."
fi

# ─── Application services + web frontends ─────────────────────────────────────
# Starts all 7 Go services + admin/customer web SPAs (+ observability
# containers for any profiles enabled in config.yml).
echo "==> Building and starting all services..."
AUTH_ENABLED="$AUTH_ENABLED" sh scripts/compose-up.sh up --build -d

# ─── Database seed ────────────────────────────────────────────────────────────
# Single source of truth: alice (admin), carol (customer), bob & joe (drivers),
# truck1 (Bob's Volvo) and truck2 (Joe's Peterbilt). UUIDs match the realm
# export exactly so JWT `sub` lines up with the DB rows whether auth is on or
# off. The UPSERTs intentionally override the placeholder names seeded by each
# service's migrations (e.g. dispatch-svc 0003_seed_data.sql).
#
# `compose up -d` returns once containers START — services then run their
# forward-only migrations asynchronously. Wait for the tables to exist before
# seeding; otherwise psql silently logs `relation "customers" does not exist`.
echo "==> Waiting for service migrations (customers/drivers/trucks tables)..."
until docker exec truck_work-postgres-1 psql -U truckwork -d truckwork -tAc \
    "SELECT to_regclass('public.customers') IS NOT NULL
        AND to_regclass('public.drivers')   IS NOT NULL
        AND to_regclass('public.trucks')    IS NOT NULL" 2>/dev/null \
    | grep -qx "t"; do sleep 1; done
echo "    Migrations applied."

echo "==> Seeding database..."
docker exec -i truck_work-postgres-1 psql -U truckwork -d truckwork <<EOF
INSERT INTO customers (id, name) VALUES
  ('$CAROL_ID', 'Acme Construction (Carol)')
  ON CONFLICT (id) DO UPDATE SET name = EXCLUDED.name;

INSERT INTO drivers (id, name, status) VALUES
  ('$BOB_ID',   'Bob Driver',   'available'),
  ('$JOE_ID',   'Joe Driver',   'available'),
  ('$PETER_ID', 'Peter Driver', 'available')
  ON CONFLICT (id) DO UPDATE SET name = EXCLUDED.name, status = EXCLUDED.status;

INSERT INTO trucks (id, name, type, status, location, driver_id) VALUES
  ('$TRUCK1_ID', 'Volvo VNL 860',  'truck', 'available', 'North Yard',   '$BOB_ID'),
  ('$TRUCK2_ID', 'Peterbilt 579',  'truck', 'available', 'South Yard',   '$JOE_ID'),
  ('$TRUCK3_ID', 'Kenworth T680',  'truck', 'available', 'Central Yard', '$PETER_ID')
  ON CONFLICT (id) DO UPDATE SET name = EXCLUDED.name, driver_id = EXCLUDED.driver_id, location = EXCLUDED.location;
EOF
echo "    Done."

# ─── Mobile: iOS + Android ────────────────────────────────────────────────────
IOS_UDIDS=()
IOS_NAMES=()
ANDROID_READY=false

if [ "$MOBILE" = "true" ]; then
  # Canonical persona-to-device mapping:
  #   driver   app  → one iPhone simulator per IOS_SIMULATORS entry
  #                   (Bob signs in on sim #1, Joe on sim #2)
  #   customer app  → Android emulator   (carol signs in here)
  # alice (admin/dispatcher) uses the web admin at :5173, not a mobile app.
  echo "==> Launching mobile apps (driver→iOS×N, customer→Android)..."

  # Android SDK — idempotent, skipped if SDK not installed.
  if [ -d "/opt/homebrew/share/android-commandlinetools" ]; then
    export JAVA_HOME="${JAVA_HOME:-/opt/homebrew/opt/openjdk@21}"
    export ANDROID_HOME="${ANDROID_HOME:-/opt/homebrew/share/android-commandlinetools}"
    export ANDROID_SDK_ROOT="$ANDROID_HOME"
    export PATH="$JAVA_HOME/bin:$ANDROID_HOME/platform-tools:$ANDROID_HOME/emulator:$ANDROID_HOME/cmdline-tools/latest/bin:/opt/homebrew/bin:$PATH"
  fi

  # ── iOS ────────────────────────────────────────────────────────────────────
  if command -v xcrun >/dev/null 2>&1; then
    # Split IOS_SIMULATORS on commas, trim, resolve each name to a UDID, boot.
    # Match the device name followed by " (" so "iPhone 17" doesn't greedily
    # hit "iPhone 17 Pro" / "iPhone 17 Pro Max" / "iPhone 17e".
    IFS=',' read -ra _ios_names <<<"$IOS_SIMULATORS"
    for raw in "${_ios_names[@]}"; do
      name="${raw#"${raw%%[![:space:]]*}"}"  # ltrim
      name="${name%"${name##*[![:space:]]}"}"  # rtrim
      [ -z "$name" ] && continue
      udid=$(xcrun simctl list devices available 2>/dev/null \
        | awk -v name="$name" '
            index($0, name " (") && match($0, /\([A-F0-9-]+\)/) {
              print substr($0, RSTART+1, RLENGTH-2); exit
            }')
      if [ -n "$udid" ]; then
        echo "  iOS: $name ($udid)"
        xcrun simctl boot "$udid" >/dev/null 2>&1 || true
        until xcrun simctl list devices booted | grep -q "$udid"; do sleep 1; done
        IOS_UDIDS+=("$udid")
        IOS_NAMES+=("$name")
      else
        echo "  ⚠  iOS sim '$name' not found — skipping that one."
      fi
    done
    if [ "${#IOS_UDIDS[@]}" -gt 0 ]; then
      open -a Simulator >/dev/null 2>&1 || true
      echo "  iOS: ${#IOS_UDIDS[@]} simulator(s) booted."

      # Seed the photo library on each booted sim with sample JPEGs so the
      # ticket-capture "From library" path returns real images. iOS Simulator
      # has no camera hardware (Apple limitation), so "Take photo" is useless
      # in dev — the sample library is the only realistic path.
      sample_dir="$(pwd)/scripts/sample_photos"
      if [ -d "$sample_dir" ] && ls "$sample_dir"/*.jpg >/dev/null 2>&1; then
        for udid in "${IOS_UDIDS[@]}"; do
          xcrun simctl addmedia "$udid" "$sample_dir"/*.jpg >/dev/null 2>&1 && \
            echo "  iOS: seeded sample photos → $udid"
        done
      fi
    else
      echo "     Available: $(xcrun simctl list devices available | grep -E 'iPhone [0-9]' | head -3 | sed 's/^[[:space:]]*/     /')"
    fi
  else
    echo "  ⚠  xcrun not on PATH — skipping iOS."
  fi

  # ── Android ────────────────────────────────────────────────────────────────
  # Boot the customer AVD (Carol) and zero-or-more driver AVDs (Peter).
  # Each booted emulator gets its own ADB serial — first booted is
  # emulator-5554, second is emulator-5556, etc.  We track customer +
  # driver serials separately so the flutter_run loop further down can
  # target each app at the right device.
  ANDROID_CUSTOMER_SERIAL=""
  ANDROID_DRIVER_SERIALS=()
  ANDROID_DRIVER_AVD_NAMES=()

  # Auto-create a missing AVD using whichever system image is already on
  # disk (we won't trigger an SDK download here — that'd be a multi-GB
  # surprise). Returns 0 on success, 1 if no usable image exists and the
  # user has to install one manually.
  #
  # IMPORTANT: progress/status messages MUST go to stderr (>&2). Callers
  # of android_boot_avd capture this function's stdout to recover the
  # emulator serial — any rogue stdout will corrupt the resulting
  # `flutter run -d <serial>` argument.
  android_ensure_avd() {
    local avd="$1"
    if emulator -list-avds 2>/dev/null | grep -qx "$avd"; then
      return 0
    fi
    # Look for any installed system-image; google_apis_playstore is what
    # pixel_8 ships with, plain google_apis is the fallback.
    local sysimg_root="${ANDROID_HOME:-$ANDROID_SDK_ROOT}/system-images"
    [ -d "$sysimg_root" ] || sysimg_root="/opt/homebrew/share/android-commandlinetools/system-images"
    local pkg=""
    while IFS= read -r abi_dir; do
      [ -z "$abi_dir" ] && continue
      # abi_dir is like ".../system-images/android-34/google_apis_playstore/arm64-v8a"
      local abi level tag
      abi="$(basename "$abi_dir")"
      tag="$(basename "$(dirname "$abi_dir")")"
      level="$(basename "$(dirname "$(dirname "$abi_dir")")")"
      pkg="system-images;${level};${tag};${abi}"
      break
    done < <(find "$sysimg_root" -mindepth 3 -maxdepth 3 -type d 2>/dev/null)
    if [ -z "$pkg" ]; then
      echo "  ⚠  No installed Android system image — install one then re-run:" >&2
      echo "       sdkmanager 'system-images;android-34;google_apis_playstore;arm64-v8a'" >&2
      return 1
    fi
    # `--device <id>` only matches if the id is a known device profile;
    # fall back to the default phone profile otherwise.  Pipe "no" to
    # skip the custom-hardware-profile interactive prompt.
    local device_flag=""
    if avdmanager list device 2>/dev/null | grep -q "\"$avd\""; then
      device_flag="--device $avd"
    fi
    echo "  Android: creating AVD '$avd' from $pkg ..." >&2
    if ! echo "no" | avdmanager create avd -n "$avd" -k "$pkg" $device_flag >/tmp/avd_create_${avd}.log 2>&1; then
      echo "  ⚠  avdmanager failed for '$avd' — see /tmp/avd_create_${avd}.log" >&2
      return 1
    fi
    return 0
  }

  # Boots an AVD and prints ONLY the emulator-NNNN serial on stdout.
  # All progress/status output is redirected to stderr so the caller
  # captures a clean serial via `serial=$(android_boot_avd …)`.
  android_boot_avd() {
    local avd="$1" role="$2"
    if ! android_ensure_avd "$avd"; then
      echo "  ⚠  AVD '$avd' unavailable — skipping ${role}." >&2
      return 1
    fi
    # Capture the device list BEFORE boot so we can diff to find the new
    # serial.  Empty result on first boot is fine — diff produces the new line.
    local before; before=$(adb devices 2>/dev/null | awk '/emulator-/ { print $1 }' | sort)
    if ! echo "$before" | grep -q "."; then
      :
    fi
    echo "  Android: booting AVD '$avd' (${role})..." >&2
    nohup emulator -avd "$avd" -no-snapshot-save -no-boot-anim \
      >/tmp/android_emulator_${role}.log 2>&1 &
    # Wait for a new emulator-NNNN to appear. Registration competes with
    # the docker builds + iOS sims for CPU, so allow minutes, not seconds
    # (ANDROID_SERIAL_TIMEOUT, default 300s).
    local newline=""
    for _ in $(seq 1 $(( ANDROID_SERIAL_TIMEOUT / 2 ))); do
      sleep 2
      local after; after=$(adb devices 2>/dev/null | awk '/emulator-/ { print $1 }' | sort)
      newline=$(comm -23 <(echo "$after") <(echo "$before") | head -n1)
      [ -n "$newline" ] && break
    done
    if [ -z "$newline" ]; then
      echo "  ⚠  '$avd' gave no adb serial within ${ANDROID_SERIAL_TIMEOUT}s — skipping ${role}." >&2
      echo "     (raise with ANDROID_SERIAL_TIMEOUT=600 ./rebuild.sh; the emulator may still" >&2
      echo "      finish booting — launch manually with: cd mobile/apps/<app> && flutter run -d <serial>)" >&2
      return 1
    fi
    echo "  Android: ${role} serial = $newline; waiting for system boot..." >&2
    adb -s "$newline" wait-for-device
    until [ "$(adb -s "$newline" shell getprop sys.boot_completed 2>/dev/null | tr -d '\r')" = "1" ]; do
      sleep 2
    done
    echo "  Android: ${role} booted on '$avd'." >&2

    # Force 3-button navigation. The Qt-rendered side toolbar on the
    # emulator (back/home/recents) frequently drops clicks when the
    # process is detached via nohup on macOS; the in-OS triangle/circle/
    # square bar drawn by SystemUI is reliable because it dispatches
    # the keyevents internally. enable-exclusive is a no-op on
    # systems where the overlay doesn't exist, so we ignore failures.
    adb -s "$newline" shell cmd overlay enable-exclusive \
      com.android.internal.systemui.navbar.threebutton >/dev/null 2>&1 || true
    echo "  Android: ${role} switched to 3-button navigation." >&2

    # Sample photos seed — both customer + driver flows benefit (driver
    # captures pickup/dropoff via "From library" since simulators have no
    # camera; customer uses them if a flow ever needs to upload).
    sample_dir="$(pwd)/scripts/sample_photos"
    if [ -d "$sample_dir" ] && ls "$sample_dir"/*.jpg >/dev/null 2>&1; then
      adb -s "$newline" shell mkdir -p /sdcard/Pictures/TruckworkSamples >/dev/null 2>&1
      for f in "$sample_dir"/*.jpg; do
        adb -s "$newline" push "$f" "/sdcard/Pictures/TruckworkSamples/$(basename "$f")" >/dev/null 2>&1
      done
      adb -s "$newline" shell am broadcast -a android.intent.action.MEDIA_SCANNER_SCAN_FILE \
        -d "file:///sdcard/Pictures/TruckworkSamples/" >/dev/null 2>&1
      echo "  Android: seeded sample photos → $newline" >&2
    fi
    # Stdout: emulator serial only — flutter run -d "$serial" needs it
    # un-decorated.
    echo "$newline"
  }

  if command -v emulator >/dev/null 2>&1 && command -v adb >/dev/null 2>&1; then
    # Customer first so its serial is the canonical 5554 in single-AVD setups.
    if serial=$(android_boot_avd "$ANDROID_CUSTOMER_AVD" "customer"); then
      ANDROID_CUSTOMER_SERIAL="$serial"
      ANDROID_READY=true
    fi
    # Driver AVDs — comma-separated; skip any missing names without failing.
    IFS=',' read -ra _drv_avds <<<"$ANDROID_DRIVER_AVDS"
    for raw in "${_drv_avds[@]}"; do
      avd="${raw#"${raw%%[![:space:]]*}"}"; avd="${avd%"${avd##*[![:space:]]}"}"
      [ -z "$avd" ] && continue
      if serial=$(android_boot_avd "$avd" "driver-$avd"); then
        ANDROID_DRIVER_SERIALS+=("$serial")
        ANDROID_DRIVER_AVD_NAMES+=("$avd")
      fi
    done
  else
    echo "  ⚠  Android SDK / adb not on PATH — skipping Android."
  fi

  # ── Flutter runs ───────────────────────────────────────────────────────────
  # One driver instance per booted iOS sim + one customer instance on Android.
  #
  # Concurrent `flutter run` invocations from the same project dir contend on
  # .dart_tool/build/build.lock — the lock serialises them safely, but the
  # second instance hangs until the first finishes its initial build. We
  # stagger them by ~25s so the second flutter run sees an already-warm build
  # cache and incrementally installs to its sim.
  flutter_run() {
    local appdir="$1" device="$2" tag="$3"
    local log="/tmp/${appdir}_${tag}.log"
    local pid="/tmp/${appdir}_${tag}.pid"
    echo "  → $appdir on $tag   (log: $log)"
    (
      cd "mobile/apps/${appdir}"
      nohup flutter run -d "$device" --dart-define=DEV_LOGIN_ENABLED="$DEV_LOGIN_ENABLED" >"$log" 2>&1 &
      echo $! >"$pid"
    )
  }

  if [ "${#IOS_UDIDS[@]}" -gt 0 ]; then
    if [ "${#IOS_UDIDS[@]}" -eq 1 ]; then
      flutter_run driver "${IOS_UDIDS[0]}" ios
    else
      i=1
      for udid in "${IOS_UDIDS[@]}"; do
        flutter_run driver "$udid" "ios_${i}"
        # Let the first run claim the build lock + finish its initial compile
        # before the next one starts. Skip after the last entry.
        if [ "$i" -lt "${#IOS_UDIDS[@]}" ]; then
          sleep 25
        fi
        i=$((i+1))
      done
    fi
  else
    echo "  ⚠  iOS simulator unavailable — driver app not launched."
  fi
  if [ -n "$ANDROID_CUSTOMER_SERIAL" ]; then
    flutter_run customer "$ANDROID_CUSTOMER_SERIAL" android
  else
    echo "  ⚠  Android customer AVD unavailable — customer app not launched."
  fi
  if [ "${#ANDROID_DRIVER_SERIALS[@]}" -gt 0 ]; then
    sleep 10  # let the customer build claim the lock first
    i=1
    for serial in "${ANDROID_DRIVER_SERIALS[@]}"; do
      tag="android_${i}"
      if [ "${#ANDROID_DRIVER_SERIALS[@]}" -eq 1 ]; then tag="android_driver"; fi
      flutter_run driver "$serial" "$tag"
      if [ "$i" -lt "${#ANDROID_DRIVER_SERIALS[@]}" ]; then sleep 25; fi
      i=$((i+1))
    done
  fi

  if [ "${#IOS_UDIDS[@]}" -eq 0 ] && [ "$ANDROID_READY" = "false" ]; then
    echo "  ⚠  No simulator or emulator available — no Flutter apps launched."
    echo "     Re-run with MOBILE=false to suppress this message."
  else
    echo "  First builds take 1–3 min. Watch with:"
    if [ "${#IOS_UDIDS[@]}" -eq 1 ]; then
      echo "    tail -f /tmp/driver_ios.log"
    else
      i=1
      for _ in "${IOS_UDIDS[@]}"; do
        echo "    tail -f /tmp/driver_ios_${i}.log"
        i=$((i+1))
      done
    fi
    [ -n "$ANDROID_CUSTOMER_SERIAL" ] && echo "    tail -f /tmp/customer_android.log"
    if [ "${#ANDROID_DRIVER_SERIALS[@]}" -eq 1 ]; then
      echo "    tail -f /tmp/driver_android_driver.log"
    elif [ "${#ANDROID_DRIVER_SERIALS[@]}" -gt 1 ]; then
      i=1
      for _ in "${ANDROID_DRIVER_SERIALS[@]}"; do
        echo "    tail -f /tmp/driver_android_${i}.log"
        i=$((i+1))
      done
    fi
    echo "  Stop all Flutter:  pkill -f 'flutter_tools.snapshot run'"
  fi
fi

# ─── Summary ──────────────────────────────────────────────────────────────────
echo
echo "Stack:"
docker compose ps --format "table {{.Service}}\t{{.Status}}" 2>/dev/null | sort
echo
echo "── Web ──────────────────────────────────────────────────────────────────"
echo "  Admin UI         →  http://localhost:5173"
echo "  Customer UI      →  http://localhost:5175"
echo
echo "── Backend ──────────────────────────────────────────────────────────────"
echo "  dispatch-svc     →  http://localhost:8081"
echo "  ticket-svc       →  http://localhost:8082"
echo "  tracking-svc     →  http://localhost:8083"
echo "  truck-svc        →  http://localhost:8084"
echo "  invoice-svc      →  http://localhost:8085"
echo "  payout-svc       →  http://localhost:8086"
echo "  notification-svc →  http://localhost:8087"
echo
echo "── Infrastructure ───────────────────────────────────────────────────────"
echo "  Keycloak         →  http://localhost:8080  (admin / admin)"
echo "  MinIO console    →  http://localhost:9001  (minioadmin / minioadmin)"
echo "  NATS monitoring  →  http://localhost:8222  (3-node JetStream cluster)"
echo
echo "── Observability (enable in config.yml) ─────────────────────────────────"
echo "  Prometheus       →  http://localhost:9090  (profile: metrics)"
echo "  Grafana          →  http://localhost:3000  (profile: grafana)"
echo "  Loki             →  http://localhost:3100  (profile: logs, via Vector)"
echo "  OTel Collector   →  http://localhost:4317  (profile: trace)"
echo
if [ "$AUTH_ENABLED" = "true" ]; then
  echo "── Auth ─────────────────────────────────────────────────────────────────"
  echo "  Auth is ON. Password-grant tokens (5 min):"
  for pair in "alice:alice (admin+dispatcher)" "bob:bob (driver)" "joe:joe (driver)" "peter:peter (driver)" "carol:carol (customer)"; do
    user="${pair%%:*}"
    desc="${pair#*:}"
    echo "    # $desc"
    echo "    curl -s -X POST http://localhost:8080/realms/truckwork/protocol/openid-connect/token \\"
    echo "      -d grant_type=password -d client_id=truckwork-api \\"
    echo "      -d username=$user -d password=$user | jq -r .access_token"
    echo
  done
  echo "  Mobile OIDC: tap 'Sign in' → Safari login → redirected back via URL scheme."
else
  echo "── Auth ─────────────────────────────────────────────────────────────────"
  echo "  ⚠  Auth is OFF — all routes unauthenticated and ALL tenant scoping"
  echo "     is disabled (every driver/customer sees everything). Dev-debug"
  echo "     mode only; the default is ON:  ./rebuild.sh"
fi
echo
echo "── Logs ─────────────────────────────────────────────────────────────────"
echo "  All services:    docker compose logs -f"
echo "  Single service:  docker compose logs -f dispatch-svc"
if [ "$MOBILE" = "true" ]; then
  if [ "${#IOS_UDIDS[@]}" -eq 1 ]; then
    echo "  driver app (iOS, ${IOS_NAMES[0]}):     tail -f /tmp/driver_ios.log"
  elif [ "${#IOS_UDIDS[@]}" -gt 1 ]; then
    i=1
    for name in "${IOS_NAMES[@]}"; do
      echo "  driver app (iOS #$i, $name):  tail -f /tmp/driver_ios_${i}.log"
      i=$((i+1))
    done
  fi
  [ -n "$ANDROID_CUSTOMER_SERIAL" ] && echo "  customer app (Android, $ANDROID_CUSTOMER_AVD): tail -f /tmp/customer_android.log"
  if [ "${#ANDROID_DRIVER_SERIALS[@]}" -eq 1 ]; then
    echo "  driver app (Android, ${ANDROID_DRIVER_AVD_NAMES[0]}):  tail -f /tmp/driver_android_driver.log"
  elif [ "${#ANDROID_DRIVER_SERIALS[@]}" -gt 1 ]; then
    i=1
    for avd in "${ANDROID_DRIVER_AVD_NAMES[@]}"; do
      echo "  driver app (Android #$i, $avd):  tail -f /tmp/driver_android_${i}.log"
      i=$((i+1))
    done
  fi
fi
echo
