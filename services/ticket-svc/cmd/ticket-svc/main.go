package main

import (
	"context"
	"errors"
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
	"github.com/tobiasworkstech/truck_work/pkg/pg"
	"github.com/tobiasworkstech/truck_work/pkg/tracing"
	"github.com/tobiasworkstech/truck_work/services/ticket-svc/internal/config"
	"github.com/tobiasworkstech/truck_work/services/ticket-svc/internal/store"
	"github.com/tobiasworkstech/truck_work/services/ticket-svc/internal/tickets"
)

func main() {
	logger := log.New("ticket-svc")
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

	traceShutdown, err := tracing.Init(ctx, "ticket-svc")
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

	nc, js, err := natsx.Connect(cfg.NATSURL, "ticket-svc")
	if err != nil {
		logger.Error("nats connect", "err", err)
		os.Exit(1)
	}
	defer nc.Drain()
	logger.Info("nats connected")

	if err := events.EnsureStreams(ctx, js); err != nil {
		logger.Warn("ensure streams", "err", err)
	}

	mreg := metrics.New("ticket-svc")
	pub := events.NewPublisher(js, pool, "ticket-svc")
	pub.OnPublish(mreg.ObservePublish)

	drainer := events.NewDrainer(js, pool, "ticket-svc", logger)
	drainer.OnPublish(mreg.ObservePublish)
	go drainer.Run(ctx)

	obj, err := objstore.New(ctx, objstore.Config{
		Endpoint:  cfg.MinIOEndpoint,
		AccessKey: cfg.MinIOAccessKey,
		SecretKey: cfg.MinIOSecretKey,
		UseSSL:    cfg.MinIOUseSSL,
		Region:    cfg.MinIORegion,
		Bucket:    cfg.MinIOBucket,
	})
	if err != nil {
		logger.Warn("object storage unavailable; uploads disabled", "err", err)
	}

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

	rec := audit.NewRecorder("ticket-svc")
	repo := tickets.NewRepo(pool)
	routing := tickets.NewRoutingClient(cfg.OSRMBaseURL, cfg.TrackingURL)
	svc := tickets.NewService(repo, pool, pub, rec, obj, routing)
	handler := tickets.NewHandler(svc, logger)

	consumer := tickets.NewConsumer(js, svc, logger)
	if err := consumer.Run(ctx); err != nil {
		logger.Error("start consumer", "err", err)
		os.Exit(1)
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
	ticketsMW := func(next http.Handler) http.Handler {
		return mreg.Middleware("/tickets")(authMW(next))
	}
	handler.Register(mux, ticketsMW)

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
