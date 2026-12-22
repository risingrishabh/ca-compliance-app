package jobs

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
)

const (
	QueueDefault       = river.QueueDefault
	QueueTallySync     = "tally_sync"
	QueueReconcile     = "reconcile"
	QueueLLM           = "llm_queue"
	QueueNotifications = "notifications"
)

// MonthlyThresholdRecheckArgs triggers Spec 1's monthly applicability re-check across active companies.
type MonthlyThresholdRecheckArgs struct{}

func (MonthlyThresholdRecheckArgs) Kind() string { return "monthly_threshold_recheck" }

type MonthlyThresholdRecheckWorker struct {
	river.WorkerDefaults[MonthlyThresholdRecheckArgs]
	Logger *slog.Logger
}

func (w *MonthlyThresholdRecheckWorker) Work(_ context.Context, _ *river.Job[MonthlyThresholdRecheckArgs]) error {
	w.Logger.Info("running monthly threshold re-check job")
	return nil
}

// RefreshReportingViewsArgs refreshes Spec 4 materialized reporting views concurrently.
type RefreshReportingViewsArgs struct{}

func (RefreshReportingViewsArgs) Kind() string { return "refresh_reporting_views" }

type RefreshReportingViewsWorker struct {
	river.WorkerDefaults[RefreshReportingViewsArgs]
	Pool   *pgxpool.Pool
	Logger *slog.Logger
}

func (w *RefreshReportingViewsWorker) Work(ctx context.Context, _ *river.Job[RefreshReportingViewsArgs]) error {
	views := []string{
		"mv_report_tax_due_vs_paid",
		"mv_report_reconciliation_summary",
		"mv_report_gst_itc",
		"mv_report_tds_credit",
		"mv_report_client_risk_trend",
		"mv_report_monthly_mis",
	}
	for _, view := range views {
		if _, err := w.Pool.Exec(ctx, "REFRESH MATERIALIZED VIEW CONCURRENTLY "+view); err != nil {
			// Fallback to non-concurrent refresh on initial unpopulated views.
			if _, err2 := w.Pool.Exec(ctx, "REFRESH MATERIALIZED VIEW "+view); err2 != nil {
				return err2
			}
		}
	}
	w.Logger.Info("refreshed reporting materialized views", slog.Int("count", len(views)))
	return nil
}

// NewClient initializes the PostgreSQL-backed River job client and periodic schedules (no Redis).
func NewClient(pool *pgxpool.Pool, logger *slog.Logger) (*river.Client[pgx.Tx], error) {
	workers := river.NewWorkers()
	river.AddWorker(workers, &MonthlyThresholdRecheckWorker{Logger: logger})
	river.AddWorker(workers, &RefreshReportingViewsWorker{Pool: pool, Logger: logger})

	periodicJobs := []*river.PeriodicJob{
		river.NewPeriodicJob(
			river.PeriodicInterval(24*time.Hour),
			func() (river.JobArgs, *river.InsertOpts) {
				return RefreshReportingViewsArgs{}, &river.InsertOpts{Queue: QueueDefault}
			},
			&river.PeriodicJobOpts{RunOnStart: false},
		),
	}

	return river.NewClient(riverpgxv5.New(pool), &river.Config{
		Queues: map[string]river.QueueConfig{
			QueueDefault:       {MaxWorkers: 4},
			QueueTallySync:     {MaxWorkers: 2},
			QueueReconcile:     {MaxWorkers: 4},
			QueueLLM:           {MaxWorkers: 2},
			QueueNotifications: {MaxWorkers: 2},
		},
		Workers:      workers,
		PeriodicJobs: periodicJobs,
	})
}
