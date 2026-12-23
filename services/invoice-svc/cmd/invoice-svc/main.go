package main

import (
	"context"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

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
	"github.com/tobiasworkstech/truck_work/services/invoice-svc/internal/config"
	"github.com/tobiasworkstech/truck_work/services/invoice-svc/internal/invoice"
	"github.com/tobiasworkstech/truck_work/services/invoice-svc/internal/store"
)

func main() {
	logger := log.New("invoice-svc")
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

	traceShutdown, err := tracing.Init(ctx, "invoice-svc")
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

	nc, js, err := natsx.Connect(cfg.NATSURL, "invoice-svc")
	if err != nil {
		logger.Error("nats connect", "err", err)
		os.Exit(1)
	}
	defer nc.Drain()
	logger.Info("nats connected")

	if err := events.EnsureStreams(ctx, js); err != nil {
		logger.Warn("ensure streams", "err", err)
	}

	mreg := metrics.New("invoice-svc")
	pub := events.NewPublisher(js, pool, "invoice-svc")
	pub.OnPublish(mreg.ObservePublish)

	drainer := events.NewDrainer(js, pool, "invoice-svc", logger)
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

	rec := audit.NewRecorder("invoice-svc")
	repo := invoice.NewRepo(pool)
	svc := invoice.NewService(repo, pool, pub, rec)
	enricher := invoice.NewEnricher(pool)

	// MinIO is best-effort: if the bucket isn't reachable, PDFs still render
	// without inline photos. Don't fail invoice-svc startup on this.
	var fetcher invoice.PhotoFetcher
	if ms, err := objstore.New(ctx, objstore.Config{
		Endpoint:  cfg.MinIOEndpoint,
		AccessKey: cfg.MinIOAccessKey,
		SecretKey: cfg.MinIOSecretKey,
		UseSSL:    cfg.MinIOUseSSL,
		Bucket:    cfg.MinIOBucket,
	}); err != nil {
		logger.Warn("minio unavailable — PDFs will render without inline photos", "err", err)
	} else {
		fetcher = invoice.NewObjstoreFetcher(ms)
		logger.Info("minio connected", "bucket", cfg.MinIOBucket)
	}

	// The engine exists without a provider too: it reads earlier attempts and
	// reopens returned invoices.
	pay := payments.NewEngine(invoice.PaymentOptions(payCfg), pool, payCfg.NewProvider(),
		invoice.NewPaymentSubject(svc), pub, rec, logger)
	if pay.Enabled() {
		logger.Warn("payments use a SIMULATED bank; no real money moves", "bank_url", payCfg.BankURL)
		go pay.Run(ctx)
	}
	go pay.RunMetrics(ctx, mreg.Reg)
	h := invoice.NewHandler(svc, enricher, fetcher, logger).UsePayments(pay)

	consumer := invoice.NewConsumer(js, svc, logger)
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

	handler := tracing.WrapHandler(mreg.Middleware("/invoices")(mux))

	srv := httpx.NewServer(cfg.HTTPAddr,
		httpx.MaxBytes(httpx.DefaultMaxRequestBytes)(handler),
	)

	go func() {
		logger.Info("http listening", "addr", cfg.HTTPAddr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Error("http server", "err", err)
		}
	}()

	<-ctx.Done()
	logger.Info("shutting down")
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer shutdownCancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Error("http shutdown", "err", err)
	}
}
