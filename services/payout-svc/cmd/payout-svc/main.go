package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
	// SETTLEMENT_TIMEZONE names an IANA zone; do not depend on the image.
	_ "time/tzdata"

	"github.com/tobiasworkstech/truck_work/pkg/audit"
	"github.com/tobiasworkstech/truck_work/pkg/auth"
	"github.com/tobiasworkstech/truck_work/pkg/events"
	"github.com/tobiasworkstech/truck_work/pkg/httpx"
	"github.com/tobiasworkstech/truck_work/pkg/log"
	"github.com/tobiasworkstech/truck_work/pkg/metrics"
	"github.com/tobiasworkstech/truck_work/pkg/natsx"
	"github.com/tobiasworkstech/truck_work/pkg/objstore"
	"github.com/tobiasworkstech/truck_work/pkg/payments"
	"github.com/tobiasworkstech/truck_work/pkg/pg"
	"github.com/tobiasworkstech/truck_work/pkg/tracing"
	"github.com/tobiasworkstech/truck_work/services/payout-svc/internal/config"
	"github.com/tobiasworkstech/truck_work/services/payout-svc/internal/payout"
	"github.com/tobiasworkstech/truck_work/services/payout-svc/internal/store"
)

func main() {
	logger := log.New("payout-svc")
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

	payCfg, err := payments.ConfigFromEnv(os.Getenv)
	if err != nil {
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

	traceShutdown, err := tracing.Init(ctx, "payout-svc")
	if err != nil {
		logger.Warn("tracing init", "err", err)
	}
	defer func() {
		stopCtx, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		_ = traceShutdown(stopCtx)
	}()

	if err := store.RunMigrations(ctx, pool); err != nil {
		logger.Error("migrations failed", "err", err)
		os.Exit(1)
	}
	logger.Info("migrations applied")

	nc, js, err := natsx.Connect(cfg.NATSURL, "payout-svc")
	if err != nil {
		logger.Error("nats connect", "err", err)
		os.Exit(1)
	}
	defer nc.Drain()
	logger.Info("nats connected")

	if err := events.EnsureStreams(ctx, js); err != nil {
		logger.Warn("ensure streams", "err", err)
	}

	mreg := metrics.New("payout-svc")
	pub := events.NewPublisher(js, pool, "payout-svc")
	pub.OnPublish(mreg.ObservePublish)

	drainer := events.NewDrainer(js, pool, "payout-svc", logger)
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

	rec := audit.NewRecorder("payout-svc")
	repo := payout.NewRepo(pool)
	svc := payout.NewService(repo, pool, pub, rec)
	// The engine exists without a provider too: it reads earlier attempts and
	// reopens returned payouts.
	pay := payments.NewEngine(payout.PaymentOptions(payCfg), pool, payCfg.NewProvider(),
		payout.NewPaymentSubject(svc), pub, rec, logger)
	if pay.Enabled() {
		logger.Warn("payments use a SIMULATED bank; no real money moves", "bank_url", payCfg.BankURL)
		go pay.Run(ctx)
	}
	go pay.RunMetrics(ctx, mreg.Reg)
	h := payout.NewHandler(svc, logger).UsePayments(pay)

	zone, err := time.LoadLocation(cfg.SettlementTimezone)
	if err != nil {
		logger.Error("invalid SETTLEMENT_TIMEZONE: want an IANA name such as America/Chicago", "value", cfg.SettlementTimezone)
		os.Exit(1)
	}
	h.UseSettlementZone(zone)
	// Without object storage, expenses can still be sent, without receipts.
	if obj, err := objstore.New(ctx, objstore.Config{
		Endpoint:  cfg.MinIOEndpoint,
		AccessKey: cfg.MinIOAccessKey,
		SecretKey: cfg.MinIOSecretKey,
		UseSSL:    cfg.MinIOUseSSL,
		Region:    cfg.MinIORegion,
		Bucket:    cfg.MinIOBucket,
	}); err != nil {
		logger.Warn("object storage unavailable; receipt photos disabled", "err", err)
	} else {
		h.UseStore(obj)
	}

	consumer := payout.NewConsumer(js, svc, logger)
	if err := consumer.Run(ctx); err != nil {
		logger.Error("start consumer", "err", err)
		os.Exit(1)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("ok"))
	})
	mux.Handle("GET /metrics", mreg.Handler())

	authMW := func(next http.Handler) http.Handler { return next }
	if verifier != nil {
		authMW = verifier.Middleware
	}

	h.Register(mux, authMW)

	handler := tracing.WrapHandler(mreg.Middleware("/payouts")(mux))

	srv := httpx.NewServer(cfg.HTTPAddr,
		httpx.MaxBytes(httpx.DefaultMaxRequestBytes)(handler),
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
