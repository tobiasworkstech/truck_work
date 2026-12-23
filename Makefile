GO_MODULES := pkg \
              services/api-gateway services/dispatch-svc services/ticket-svc \
              services/tracking-svc services/truck-svc services/invoice-svc \
              services/payout-svc services/notification-svc \
              tools/bank-sim tools/sim

.PHONY: up down logs ps tidy build build-dispatch build-ticket build-tracking build-truck build-invoice build-payout build-notification \
        run-dispatch run-ticket run-tracking run-truck run-invoice run-payout run-notification docker-dispatch docker-ticket docker-tracking docker-truck docker-invoice docker-payout docker-notification vet \
        compose-tracking-up compose-tracking-build \
        k6-dispatch-ticket stress \
        test test-go test-go-integration test-web test-mobile \
        tls-dev-cert \
        sim-up sim sim-down \
        web-install web-dev web-build web-typecheck

# Generate a self-signed dev cert for gateway TLS termination (deploy/tls/,
# gitignored). For prod use a real CA-issued cert or terminate at an ingress.
# Then run the gateway with TLS_CERT_FILE/TLS_KEY_FILE pointed at these.
tls-dev-cert:
	mkdir -p deploy/tls
	openssl req -x509 -newkey rsa:2048 -nodes \
	  -keyout deploy/tls/dev-key.pem -out deploy/tls/dev-cert.pem \
	  -days 365 -subj "/CN=localhost" \
	  -addext "subjectAltName=DNS:localhost,IP:127.0.0.1"
	@echo "wrote deploy/tls/dev-cert.pem + dev-key.pem (self-signed, localhost)"

up:
	sh scripts/compose-up.sh up -d

down:
	docker compose down

logs:
	docker compose logs -f

ps:
	docker compose ps

tidy:
	cd pkg && go mod tidy
	cd services/api-gateway && go mod tidy
	cd services/dispatch-svc && go mod tidy
	cd services/ticket-svc && go mod tidy
	cd services/tracking-svc && go mod tidy
	cd services/truck-svc && go mod tidy
	cd services/invoice-svc && go mod tidy
	cd services/payout-svc && go mod tidy
	cd services/notification-svc && go mod tidy
	cd tools/bank-sim && go mod tidy
	cd tools/sim && go mod tidy

vet:
	cd pkg && go vet ./...
	cd services/api-gateway && go vet ./...
	cd services/dispatch-svc && go vet ./...
	cd services/ticket-svc && go vet ./...
	cd services/tracking-svc && go vet ./...
	cd services/truck-svc && go vet ./...
	cd services/invoice-svc && go vet ./...
	cd services/payout-svc && go vet ./...
	cd services/notification-svc && go vet ./...
	cd tools/bank-sim && go vet ./...
	cd tools/sim && go vet ./...

# Run every fast test in the repo: Go unit tests across all modules,
# the web unit tests, and the shared Flutter package tests. Integration
# tests (DB-backed, build-tagged) are excluded — see test-go-integration.
test: test-go test-web test-mobile

# Go unit tests across all modules. go.work makes the cross-module
# imports resolve when we cd into each module.
test-go:
	@for m in $(GO_MODULES); do \
		echo "==> go test $$m"; \
		(cd $$m && go test ./...) || exit 1; \
	done

# DB-backed integration tests, gated behind the `integration` build tag
# and TEST_DATABASE_DSN. Bring infra up first (`make up`), then:
#   make test-go-integration
#
# Local default is a dedicated `truckwork_test` database (created on
# demand), NOT the dev `truckwork` one: tests seed jobs/payouts/pings
# and don't clean up, and worse, the live services' outbox drainers
# would publish the test events and cascade them into invoices,
# notifications, and the admin UI. Isolation kills all of that — the
# test DB's outbox rows just sit there with nothing draining them.
# CI overrides TEST_DATABASE_DSN explicitly (throwaway container).
TEST_DATABASE_DSN ?= postgres://truckwork:truckwork@localhost:5432/truckwork_test?sslmode=disable
test-go-integration:
	@docker compose exec -T postgres sh -c \
		"psql -U truckwork -d postgres -tAc \"SELECT 1 FROM pg_database WHERE datname='truckwork_test'\" | grep -q 1 \
		 || createdb -U truckwork truckwork_test" 2>/dev/null || true
	cd pkg && TEST_DATABASE_DSN="$(TEST_DATABASE_DSN)" go test -tags=integration ./migrate/
	cd services/dispatch-svc && TEST_DATABASE_DSN="$(TEST_DATABASE_DSN)" go test -tags=integration ./...
	# After dispatch-svc: the ticket migrations need its tables.
	cd services/ticket-svc && TEST_DATABASE_DSN="$(TEST_DATABASE_DSN)" go test -tags=integration ./...
	cd services/payout-svc && TEST_DATABASE_DSN="$(TEST_DATABASE_DSN)" go test -tags=integration ./...
	cd services/invoice-svc && TEST_DATABASE_DSN="$(TEST_DATABASE_DSN)" go test -tags=integration ./...
	cd services/tracking-svc && TEST_DATABASE_DSN="$(TEST_DATABASE_DSN)" go test -tags=integration ./...
	cd services/truck-svc && TEST_DATABASE_DSN="$(TEST_DATABASE_DSN)" go test -tags=integration ./...

test-web:
	cd web/admin && npm run test
	cd web/customer && npm run test

test-mobile:
	cd mobile/packages/core && flutter test
	cd mobile/apps/customer && flutter test
	cd mobile/apps/driver && flutter test

build: build-gateway build-dispatch build-ticket build-tracking build-truck build-invoice build-payout build-notification

build-gateway:
	cd services/api-gateway && go build -o ../../bin/api-gateway ./cmd/api-gateway

build-dispatch:
	cd services/dispatch-svc && go build -o ../../bin/dispatch-svc ./cmd/dispatch-svc

build-ticket:
	cd services/ticket-svc && go build -o ../../bin/ticket-svc ./cmd/ticket-svc

build-tracking:
	cd services/tracking-svc && go build -o ../../bin/tracking-svc ./cmd/tracking-svc

build-truck:
	cd services/truck-svc && go build -o ../../bin/truck-svc ./cmd/truck-svc

build-invoice:
	cd services/invoice-svc && go build -o ../../bin/invoice-svc ./cmd/invoice-svc

build-payout:
	cd services/payout-svc && go build -o ../../bin/payout-svc ./cmd/payout-svc

build-notification:
	cd services/notification-svc && go build -o ../../bin/notification-svc ./cmd/notification-svc

# The run-* targets serve auth-off for local dev, so they pass the explicit
# INSECURE_ALLOW_NO_AUTH opt-in the services now require to boot unauthenticated.
run-dispatch:
	cd services/dispatch-svc && INSECURE_ALLOW_NO_AUTH=true go run ./cmd/dispatch-svc

run-ticket:
	cd services/ticket-svc && INSECURE_ALLOW_NO_AUTH=true go run ./cmd/ticket-svc

run-tracking:
	cd services/tracking-svc && INSECURE_ALLOW_NO_AUTH=true go run ./cmd/tracking-svc

run-truck:
	cd services/truck-svc && INSECURE_ALLOW_NO_AUTH=true go run ./cmd/truck-svc

run-invoice:
	cd services/invoice-svc && INSECURE_ALLOW_NO_AUTH=true go run ./cmd/invoice-svc

run-payout:
	cd services/payout-svc && INSECURE_ALLOW_NO_AUTH=true go run ./cmd/payout-svc

run-notification:
	cd services/notification-svc && go run ./cmd/notification-svc

docker-dispatch:
	docker build -f services/dispatch-svc/Dockerfile -t truckwork/dispatch-svc:dev .

docker-ticket:
	docker build -f services/ticket-svc/Dockerfile -t truckwork/ticket-svc:dev .

docker-tracking:
	docker build -f services/tracking-svc/Dockerfile -t truckwork/tracking-svc:dev .

docker-truck:
	docker build -f services/truck-svc/Dockerfile -t truckwork/truck-svc:dev .

docker-invoice:
	docker build -f services/invoice-svc/Dockerfile -t truckwork/invoice-svc:dev .

docker-payout:
	docker build -f services/payout-svc/Dockerfile -t truckwork/payout-svc:dev .

docker-notification:
	docker build -f services/notification-svc/Dockerfile -t truckwork/notification-svc:dev .

# Compose-managed tracking-svc (image built locally + run alongside infra).
compose-tracking-build:
	docker compose build tracking-svc

compose-tracking-up:
	docker compose up -d tracking-svc

k6-dispatch-ticket:
	k6 run tests/k6/dispatch-ticket-load.js

# Full-lifecycle stress: create→assign→accept→en_route→on_site→
# en_route_dropoff→photos→close→completed→invoice/payout, looped N
# times across Bob / Joe / Peter. Default N=100; override with `make
# stress N=500`. Requires the dev stack to be up (`make up`).
stress:
	N=$${N:-100} bash scripts/stress100.sh

# Role-agent simulator (tools/sim) and its own throwaway stack, compose
# project truck_work_sim. It runs beside the dev stack: only the gateway
# (127.0.0.1:18090) and Mailpit (127.0.0.1:18025) are published. The .env file
# is deliberately not read. See tools/sim/README.md.
# PAYMENTS=sim turns on payments through the SIMULATED bank (loopback 18099);
# the default is none. `make sim` detects the mode by itself; with PAYMENTS
# given it also fails when the stack is not in that mode. SIM_FLAGS adds
# simulator flags, for example SIM_FLAGS='-feed 127.0.0.1:18100'.
PAYMENTS ?= none
SIM_COMPOSE := SIM_PAYMENTS=$(PAYMENTS) docker compose --env-file /dev/null -p truck_work_sim -f docker-compose.sim.yml
# Unset, the scenario decides: 10, or 30 for fullday.
JOBS ?=
SIM_FLAGS ?=
SEED ?= 1
SCENARIO ?= steady
SPEED ?= 60

sim-up:
	$(SIM_COMPOSE) up -d --build
	sh scripts/sim-wait.sh

sim:
	cd tools/sim && go build -o ../../bin/sim .
	./bin/sim $(if $(JOBS),-jobs $(JOBS)) -seed $(SEED) -scenario $(SCENARIO) -speed $(SPEED) \
		$(if $(filter command line environment,$(origin PAYMENTS)),-payments $(PAYMENTS)) $(SIM_FLAGS)

sim-down:
	$(SIM_COMPOSE) down -v --remove-orphans

web-install:
	cd web/admin && npm install

web-dev:
	cd web/admin && npm run dev

web-build:
	cd web/admin && npm run build

web-typecheck:
	cd web/admin && npm run typecheck
