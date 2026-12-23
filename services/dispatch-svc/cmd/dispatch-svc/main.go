package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
	// Order schedules name IANA zones; do not depend on the image for them.
	_ "time/tzdata"

	"github.com/google/uuid"

	"github.com/tobiasworkstech/truck_work/pkg/audit"
	"github.com/tobiasworkstech/truck_work/pkg/auth"
	"github.com/tobiasworkstech/truck_work/pkg/events"
	"github.com/tobiasworkstech/truck_work/pkg/httpx"
	"github.com/tobiasworkstech/truck_work/pkg/keycloak"
	"github.com/tobiasworkstech/truck_work/pkg/log"
	"github.com/tobiasworkstech/truck_work/pkg/metrics"
	"github.com/tobiasworkstech/truck_work/pkg/natsx"
	"github.com/tobiasworkstech/truck_work/pkg/notify"
	"github.com/tobiasworkstech/truck_work/pkg/objstore"
	"github.com/tobiasworkstech/truck_work/pkg/pg"
	"github.com/tobiasworkstech/truck_work/pkg/tracing"
	"github.com/tobiasworkstech/truck_work/services/dispatch-svc/internal/bookings"
	"github.com/tobiasworkstech/truck_work/services/dispatch-svc/internal/config"
	"github.com/tobiasworkstech/truck_work/services/dispatch-svc/internal/contacts"
	"github.com/tobiasworkstech/truck_work/services/dispatch-svc/internal/customers"
	"github.com/tobiasworkstech/truck_work/services/dispatch-svc/internal/drivers"
	"github.com/tobiasworkstech/truck_work/services/dispatch-svc/internal/incidents"
	"github.com/tobiasworkstech/truck_work/services/dispatch-svc/internal/invite"
	"github.com/tobiasworkstech/truck_work/services/dispatch-svc/internal/jobs"
	"github.com/tobiasworkstech/truck_work/services/dispatch-svc/internal/messages"
	"github.com/tobiasworkstech/truck_work/services/dispatch-svc/internal/orders"
	"github.com/tobiasworkstech/truck_work/services/dispatch-svc/internal/store"
)

func main() {
	logger := log.New("dispatch-svc")
	cfg := config.Load()

	// Fail closed: refuse to run unauthenticated unless explicitly opted in.
	if err := auth.CheckMode(cfg.AuthEnabled); err != nil {
		logger.Error("startup blocked", "err", err)
		os.Exit(1)
	}
	if err := auth.CheckDevLogin(cfg.AuthEnabled, cfg.DevLoginEnabled); err != nil {
		logger.Error("startup blocked", "err", err)
		os.Exit(1)
	}

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	pool, err := pg.Connect(ctx, cfg.PostgresDSN)
	if err != nil {
		logger.Error("postgres connect", "err", err)
		os.Exit(1)
	}
	defer pool.Close()
	logger.Info("postgres connected")

	traceShutdown, err := tracing.Init(ctx, "dispatch-svc")
	if err != nil {
		logger.Warn("tracing init", "err", err)
	}
	defer func() {
		stopCtx, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		_ = traceShutdown(stopCtx)
	}()

	if err := store.Migrate(ctx, pool); err != nil {
		logger.Error("migrate", "err", err)
		os.Exit(1)
	}
	logger.Info("migrations applied")

	nc, js, err := natsx.Connect(cfg.NATSURL, "dispatch-svc")
	if err != nil {
		logger.Error("nats connect", "err", err)
		os.Exit(1)
	}
	defer nc.Drain()
	logger.Info("nats connected")

	if err := events.EnsureStreams(ctx, js); err != nil {
		logger.Warn("ensure streams", "err", err)
	}

	mreg := metrics.New("dispatch-svc")
	pub := events.NewPublisher(js, pool, "dispatch-svc")
	// Enqueue counter — observes the outbox INSERT outcome at the
	// producer side. The drainer below observes the actual NATS
	// publish so the metric reflects both legs.
	pub.OnPublish(mreg.ObservePublish)

	drainer := events.NewDrainer(js, pool, "dispatch-svc", logger)
	drainer.OnPublish(mreg.ObservePublish)
	go drainer.Run(ctx)

	if cfg.ConfigPath != "" {
		logger.Info("config loaded", "path", cfg.ConfigPath)
	}

	var verifier *auth.Verifier
	if cfg.AuthEnabled {
		v, err := auth.NewVerifierWithRetry(ctx, cfg.OIDCIssuer, cfg.OIDCClient, auth.DiscoveryTimeout)
		if err != nil {
			logger.Error("auth enabled but OIDC discovery failed", "issuer", cfg.OIDCIssuer, "err", err)
			os.Exit(1)
		}
		if cfg.DevLoginEnabled {
			v.EnableDevLogin()
		}
		verifier = v
		logger.Info("auth enabled", "issuer", cfg.OIDCIssuer, "dev_login", cfg.DevLoginEnabled)
	} else {
		logger.Warn("auth disabled — all routes are unauthenticated (dev only; flip auth.enabled in config.yml to turn on)")
	}

	rec := audit.NewRecorder("dispatch-svc")
	repo := jobs.NewRepo(pool)
	offerTTL, err := time.ParseDuration(cfg.OfferTTL)
	if err != nil || offerTTL < 0 {
		logger.Error("invalid OFFER_TTL: want a Go duration such as 15m, or 0", "value", cfg.OfferTTL)
		os.Exit(1)
	}
	if cfg.DetentionFreeMinutes < 0 || cfg.DetentionRateCents < 0 || cfg.DetentionDriverRateCents < 0 {
		logger.Error("DETENTION_* settings must be whole numbers, 0 or more")
		os.Exit(1)
	}
	scheduleEvery, err := time.ParseDuration(cfg.ScheduleInterval)
	if err != nil || scheduleEvery <= 0 {
		logger.Error("invalid ORDER_SCHEDULE_INTERVAL: want a Go duration such as 1m", "value", cfg.ScheduleInterval)
		os.Exit(1)
	}
	svc := jobs.NewService(repo, pool, pub, rec).WithOfferTTL(offerTTL).WithDetention(jobs.DetentionRates{
		FreeMinutes:        cfg.DetentionFreeMinutes,
		CustomerCentsPerHr: int64(cfg.DetentionRateCents),
		DriverCentsPerHr:   int64(cfg.DetentionDriverRateCents),
	})
	if cfg.MessageRetentionDays < 0 {
		logger.Error("MESSAGE_RETENTION_DAYS must be a whole number, 0 or more")
		os.Exit(1)
	}
	metricsSet := jobs.NewMetrics(mreg.Reg)
	svc.WithMetrics(metricsSet)
	go svc.RunMetrics(ctx, metricsSet, logger)
	messagesRepo := messages.NewRepo(pool)
	go messagesRepo.RunRetention(ctx, cfg.MessageRetentionDays, logger)
	if err := jobs.ConsumePositions(ctx, js, repo, logger); err != nil {
		logger.Warn("driver positions unavailable", "err", err)
	}
	go svc.RunSweeper(ctx, logger)
	handler := jobs.NewHandler(svc, logger)

	// Identity provider for operator-driven onboarding. Wired ONLY when
	// auth is enabled AND a Keycloak admin URL is configured. Provisioning
	// creates real, persistent Keycloak accounts, so it must never happen
	// for an unauthenticated caller — requiring auth means the onboard
	// handler's admin/dispatcher role guard is actually enforced. With
	// auth off the endpoints degrade to DB-only records (dev behavior).
	var idp *keycloak.Client
	if cfg.AuthEnabled && cfg.KeycloakAdminURL != "" {
		idp = keycloak.New(keycloak.Config{
			BaseURL:        cfg.KeycloakAdminURL,
			Realm:          cfg.KeycloakRealm,
			AdminUser:      cfg.KeycloakAdminUser,
			AdminPassword:  cfg.KeycloakAdminPassword,
			SAClientID:     cfg.KeycloakSAClientID,
			SAClientSecret: cfg.KeycloakSAClientSecret,
		})
		logger.Info("keycloak onboarding enabled", "admin_url", cfg.KeycloakAdminURL, "realm", cfg.KeycloakRealm)
	} else {
		logger.Warn("keycloak onboarding disabled — onboard endpoints create DB-only records (dev)")
	}

	customersRepo := customers.NewRepo(pool)
	customersSvc := customers.NewService(customersRepo)
	driversRepo := drivers.NewRepo(pool)
	driversSvc := drivers.NewService(driversRepo)
	if idp != nil {
		customersSvc.WithIdentity(idp, cfg.LoginURL)
		driversSvc.WithIdentity(idp, cfg.LoginURL)
	}
	contactsRepo := contacts.NewRepo(pool)
	customersSvc.WithContacts(contactsRepo)
	driversSvc.WithContacts(contactsRepo)
	// Invite delivery: email the temp password directly via SMTP (e.g.
	// Mailpit locally). Gated on SMTP_ADDR; without it the invite is
	// shown on-screen in the admin SPA only.
	if cfg.SMTPAddr != "" {
		mailer := invite.NewMailer(notify.NewSMTP(cfg.SMTPAddr, cfg.SMTPFrom, nil, logger), cfg.SMTPFrom, logger)
		customersSvc.WithInvites(mailer)
		driversSvc.WithInvites(mailer)
		logger.Info("onboarding invite email enabled", "smtp", cfg.SMTPAddr, "from", cfg.SMTPFrom)
	}
	customersHandler := customers.NewHandler(customersSvc, logger)
	driversHandler := drivers.NewHandler(driversSvc, logger)
	contactsHandler := contacts.NewHandler(contactsRepo, cfg.InternalAPIToken, logger)
	if cfg.InternalAPIToken == "" {
		logger.Warn("INTERNAL_API_TOKEN unset — /internal/contacts disabled; notification-svc falls back to user subs as recipients")
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	mux.Handle("GET /metrics", mreg.Handler())

	authMW := func(next http.Handler) http.Handler { return next }
	if verifier != nil {
		authMW = verifier.Middleware
	}
	jobsMW := func(next http.Handler) http.Handler {
		return mreg.Middleware("/jobs")(authMW(next))
	}
	handler.Register(mux, jobsMW)
	messages.NewHandler(messagesRepo, logger).Register(mux, jobsMW)

	customersMW := func(next http.Handler) http.Handler {
		return mreg.Middleware("/customers")(authMW(next))
	}
	customersHandler.Register(mux, customersMW)

	driversMW := func(next http.Handler) http.Handler {
		return mreg.Middleware("/drivers")(authMW(next))
	}
	driversHandler.Register(mux, driversMW)

	bookingsSvc := bookings.NewService(bookings.NewRepo(pool), pool, pub, rec, svc)
	bookingsMW := func(next http.Handler) http.Handler {
		return mreg.Middleware("/booking-requests")(authMW(next))
	}
	bookings.NewHandler(bookingsSvc, logger).Register(mux, bookingsMW)

	ordersSvc := orders.NewService(orders.NewRepo(pool), pool, rec, svc)
	go ordersSvc.RunScheduler(ctx, scheduleEvery, logger)
	ordersMW := func(next http.Handler) http.Handler {
		return mreg.Middleware("/orders")(authMW(next))
	}
	schedulesMW := func(next http.Handler) http.Handler {
		return mreg.Middleware("/order-schedules")(authMW(next))
	}
	orders.NewHandler(ordersSvc, logger).Register(mux, ordersMW, schedulesMW)

	// Without object storage, problems can still be reported, without photos.
	obj, err := objstore.New(ctx, objstore.Config{
		Endpoint:  cfg.MinIOEndpoint,
		AccessKey: cfg.MinIOAccessKey,
		SecretKey: cfg.MinIOSecretKey,
		UseSSL:    cfg.MinIOUseSSL,
		Region:    cfg.MinIORegion,
		Bucket:    cfg.MinIOBucket,
	})
	if err != nil {
		logger.Warn("object storage unavailable; incident photos disabled", "err", err)
	}
	incidentsSvc := incidents.NewService(incidents.NewRepo(pool), pool, rec, obj)
	incidentsMW := func(next http.Handler) http.Handler {
		return mreg.Middleware("/incidents")(authMW(next))
	}
	incidents.NewHandler(incidentsSvc, func(ctx context.Context, id uuid.UUID) (*uuid.UUID, bool, error) {
		j, err := svc.Get(ctx, id)
		if errors.Is(err, jobs.ErrNotFound) {
			return nil, false, nil
		}
		return j.DriverID, err == nil, err
	}, logger).Register(mux, incidentsMW)

	// Service-to-service contacts lookup. Deliberately NOT behind the
	// user JWT verifier — it carries its own static-bearer guard and is
	// never routed by the api-gateway.
	contactsMW := func(next http.Handler) http.Handler {
		return mreg.Middleware("/internal")(next)
	}
	contactsHandler.Register(mux, contactsMW)

	srv := httpx.NewServer(cfg.HTTPAddr,
		httpx.MaxBytes(httpx.DefaultMaxRequestBytes)(tracing.WrapHandler(mux)),
	)

	go func() {
		logger.Info("http listening", "addr", cfg.HTTPAddr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("http server", "err", err)
			cancel()
		}
	}()

	<-ctx.Done()
	logger.Info("shutting down")
	shutdownCtx, c2 := context.WithTimeout(context.Background(), 10*time.Second)
	defer c2()
	_ = srv.Shutdown(shutdownCtx)
}
