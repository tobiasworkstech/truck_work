package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/tobiasworkstech/truck_work/pkg/events"
	"github.com/tobiasworkstech/truck_work/pkg/httpx"
	"github.com/tobiasworkstech/truck_work/pkg/log"
	"github.com/tobiasworkstech/truck_work/pkg/metrics"
	"github.com/tobiasworkstech/truck_work/pkg/natsx"
	"github.com/tobiasworkstech/truck_work/pkg/notify"
	"github.com/tobiasworkstech/truck_work/pkg/pg"
	"github.com/tobiasworkstech/truck_work/pkg/tracing"
	"github.com/tobiasworkstech/truck_work/services/notification-svc/internal/config"
	"github.com/tobiasworkstech/truck_work/services/notification-svc/internal/notification"
	"github.com/tobiasworkstech/truck_work/services/notification-svc/internal/store"
)

func main() {
	logger := log.New("notification-svc")
	cfg := config.Load()

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	pool, err := pg.Connect(ctx, cfg.PostgresDSN)
	if err != nil {
		logger.Error("postgres connect", "err", err)
		os.Exit(1)
	}
	defer pool.Close()
	logger.Info("postgres connected")

	traceShutdown, err := tracing.Init(ctx, "notification-svc")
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

	nc, js, err := natsx.Connect(cfg.NATSURL, "notification-svc")
	if err != nil {
		logger.Error("nats connect", "err", err)
		os.Exit(1)
	}
	defer nc.Drain()
	logger.Info("nats connected")

	if err := events.EnsureStreams(ctx, js); err != nil {
		logger.Warn("ensure streams", "err", err)
	}

	st := store.New(pool)

	// Per-channel providers, env-gated: a channel with no credentials
	// falls back to the Log provider so a bare local run stays fully
	// self-contained. Locally, SMTP points at Mailpit (in compose) so
	// emails are real and inspectable at :8025 without leaving the
	// machine; the Twilio/FCM base URLs are seams for local fakes.
	logProv := notify.NewLog(logger)
	var email notify.Provider = logProv
	if cfg.SMTPAddr != "" {
		email = notify.NewSMTP(cfg.SMTPAddr, cfg.SMTPFrom, nil, logger)
		logger.Info("email provider: smtp", "addr", cfg.SMTPAddr, "from", cfg.SMTPFrom)
	}
	var sms notify.Provider = logProv
	if cfg.TwilioAccountSID != "" && cfg.TwilioAuthToken != "" {
		sms = notify.NewTwilio(cfg.TwilioBaseURL, cfg.TwilioAccountSID, cfg.TwilioAuthToken, cfg.TwilioFrom, logger)
		logger.Info("sms provider: twilio", "base_url", cfg.TwilioBaseURL)
	}
	var push notify.Provider = logProv
	if cfg.FCMServerKey != "" {
		push = notify.NewFCM(cfg.FCMBaseURL, cfg.FCMServerKey, logger)
		logger.Info("push provider: fcm", "base_url", cfg.FCMBaseURL)
	}
	router := notify.NewRouter(sms, email, push)

	var contacts notification.Contacts = notification.NoopContacts{}
	if cfg.ContactsURL != "" && cfg.InternalAPIToken != "" {
		contacts = notification.NewHTTPContacts(cfg.ContactsURL, cfg.InternalAPIToken)
		logger.Info("contacts resolver: dispatch-svc", "url", cfg.ContactsURL)
	}

	processor := notification.NewProcessor(js, st, router, contacts, logger)
	processor.SetStaffEmail(cfg.StaffEmail)
	if err := processor.Start(ctx); err != nil {
		logger.Error("processor start", "err", err)
		os.Exit(1)
	}

	mreg := metrics.New("notification-svc")
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	mux.Handle("GET /metrics", mreg.Handler())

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
