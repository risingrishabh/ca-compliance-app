package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/kardianos/service"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/audit"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/auth"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/config"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/db"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/db/sqlcgen"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/forms"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/httpapi"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/jobs"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/llm"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/notify"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/onboarding"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/reconcile"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/reporting"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/review"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/sse"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/storage"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/tally"
	"github.com/riverqueue/river"
)

type serverProgram struct {
	logger  *slog.Logger
	cancel  context.CancelFunc
	stopped chan struct{}
}

func (p *serverProgram) Start(_ service.Service) error {
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel = cancel
	p.stopped = make(chan struct{})
	go func() {
		defer close(p.stopped)
		if err := runServer(ctx, p.logger); err != nil && !errors.Is(err, context.Canceled) {
			p.logger.Error("server exited with error", slog.String("error", err.Error()))
		}
	}()
	return nil
}

func (p *serverProgram) Stop(_ service.Service) error {
	if p.cancel != nil {
		p.cancel()
	}
	if p.stopped != nil {
		<-p.stopped
	}
	return nil
}

func runServer(ctx context.Context, logger *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	pool, err := db.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	if cfg.AutoMigrate {
		if err := db.MigrateUp(ctx, pool); err != nil {
			return err
		}
	}

	queries := sqlcgen.New(pool)
	authSvc := auth.NewService(queries, cfg.SessionTTL)
	if err := authSvc.SeedDefaultUsers(ctx); err != nil {
		return err
	}
	auditLogger := audit.NewLogger(queries)

	var fileStore storage.FileStore
	if cfg.StorageDriver == "gcs" {
		fileStore, err = storage.NewGCSEncryptedStore(storage.GCSConfig{
			Bucket:   cfg.StorageGCSBucket,
			Prefix:   cfg.StorageGCSPrefix,
			Endpoint: cfg.StorageGCSEndpoint,
			EncKey:   cfg.StorageEncKey,
		})
	} else {
		fileStore, err = storage.NewLocalEncryptedStore(cfg.StorageLocalDir, cfg.StorageEncKey)
	}
	if err != nil {
		return err
	}

	llmProv, err := llm.NewProvider(llm.ClientConfig{
		Provider: cfg.LLMProvider,
		BaseURL:  cfg.LLMBaseURL,
		Model:    cfg.LLMModel,
		APIKey:   cfg.LLMAPIKey,
	})
	if err != nil {
		return err
	}
	llmGW := llm.NewSafeGateway(llmProv)
	broker := sse.NewBroker()
	onboardingSvc := onboarding.NewService(onboarding.NewRepository(pool), fileStore, auditLogger, broker)
	tallySvc := tally.NewService(pool, tally.NewDirectHTTPTransport(), llmGW, auditLogger, broker)
	formsSvc := forms.NewService(pool, fileStore, auditLogger, broker, cfg.JavaBin, cfg.FVUJarPath)
	reconcileSvc := reconcile.NewService(pool, broker)
	reviewSvc := review.NewService(pool, tallySvc, auditLogger, broker)
	reportingSvc := reporting.NewService(pool, auditLogger)
	tallySvc.SetPostPushHook(func(hCtx context.Context, companyID uuid.UUID, fy string) error {
		_, err := reconcileSvc.Run(hCtx, companyID, fy, "post_push")
		return err
	})

	notifier := &notify.MultiNotifier{
		Channels: []notify.Notifier{
			&notify.SSENotifier{Broker: broker},
			&notify.SMTPNotifier{
				Cfg: notify.SMTPConfig{
					Host: cfg.SMTPHost,
					Port: cfg.SMTPPort,
					User: cfg.SMTPUser,
					Pass: cfg.SMTPPass,
					From: cfg.SMTPFrom,
				},
				Logger: logger,
			},
		},
	}

	riverClient, err := jobs.NewClient(jobs.ClientDeps{
		Pool:       pool,
		Onboarding: onboardingSvc,
		Notifier:   notifier,
		LLMGW:      llmGW,
		Logger:     logger,
	})
	if err != nil {
		return err
	}
	tallySvc.SetDeferredLLMHook(func(hCtx context.Context, task tally.DeferredLLMTask) error {
		_, insertErr := riverClient.Insert(hCtx, jobs.DeferredLLMClassificationArgs{
			CompanyID:   task.CompanyID,
			LedgerID:    task.LedgerID,
			FY:          task.FY,
			CompanyName: task.CompanyName,
			LedgerName:  task.LedgerName,
			ParentGroup: task.ParentGroup,
		}, &river.InsertOpts{Queue: jobs.QueueLLM, MaxAttempts: 25})
		return insertErr
	})
	if err := riverClient.Start(ctx); err != nil {
		return err
	}
	defer func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = riverClient.Stop(stopCtx)
	}()

	router := httpapi.NewRouter(httpapi.ServerDeps{
		Config:     cfg,
		Pool:       pool,
		Queries:    queries,
		Auth:       authSvc,
		Audit:      auditLogger,
		LLM:        llmGW,
		SSE:        broker,
		Onboarding: onboardingSvc,
		Tally:      tallySvc,
		Forms:      formsSvc,
		Reconcile:  reconcileSvc,
		Review:     reviewSvc,
		Reporting:  reportingSvc,
		Logger:     logger,
	})

	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("ca_compliance_server_listening",
			slog.String("addr", cfg.HTTPAddr),
			slog.String("mode", string(cfg.AppMode)),
			slog.String("llm_provider", llmGW.ProviderName()),
		)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(shutdownCtx)
	case err := <-errCh:
		return err
	}
}

func main() {
	svcFlag := flag.String("service", "", "Windows service control: install, uninstall, start, stop")
	flag.Parse()

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	if *svcFlag != "" {
		prg := &serverProgram{logger: logger}
		s, err := service.New(prg, &service.Config{
			Name:        "CAComplianceServer",
			DisplayName: "CA Compliance and Reconciliation Server",
			Description: "Local/LAN Go HTTP API and background job engine for the CA Compliance app.",
		})
		if err != nil {
			logger.Error("service init failed", slog.String("error", err.Error()))
			os.Exit(1)
		}
		if err := service.Control(s, *svcFlag); err != nil {
			logger.Error("service control failed", slog.String("action", *svcFlag), slog.String("error", err.Error()))
			os.Exit(1)
		}
		return
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := runServer(ctx, logger); err != nil {
		logger.Error("server terminated", slog.String("error", err.Error()))
		os.Exit(1)
	}
}
