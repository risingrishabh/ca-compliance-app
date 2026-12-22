package jobs

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/notify"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/onboarding"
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
type MonthlyThresholdRecheckArgs struct {
	FinancialYear string `json:"financial_year,omitempty"`
}

func (MonthlyThresholdRecheckArgs) Kind() string { return "monthly_threshold_recheck" }

type MonthlyThresholdRecheckWorker struct {
	river.WorkerDefaults[MonthlyThresholdRecheckArgs]
	Pool       *pgxpool.Pool
	Onboarding *onboarding.Service
	Notifier   notify.Notifier
	Logger     *slog.Logger
}

func (w *MonthlyThresholdRecheckWorker) Work(ctx context.Context, job *river.Job[MonthlyThresholdRecheckArgs]) error {
	if w.Pool == nil || w.Onboarding == nil {
		return nil
	}
	fy := job.Args.FinancialYear
	if fy == "" {
		now := time.Now().UTC()
		startYr := now.Year()
		if now.Month() < time.April {
			startYr--
		}
		fy = fmt.Sprintf("%04d-%02d", startYr, (startYr+1)%100)
	}

	rows, err := w.Pool.Query(ctx, `
		SELECT c.id, c.legal_name, COALESCE(u.email, '')
		FROM companies c
		LEFT JOIN users u ON u.id = c.assigned_ca_id
		WHERE c.is_active = TRUE
	`)
	if err != nil {
		return err
	}
	type target struct {
		id      uuid.UUID
		name    string
		caEmail string
	}
	var targets []target
	for rows.Next() {
		var t target
		if err := rows.Scan(&t.id, &t.name, &t.caEmail); err == nil {
			targets = append(targets, t)
		}
	}
	rows.Close()

	totalAlerts := 0
	for _, t := range targets {
		// Compute YTD sales turnover and distinct payroll employees from synced Tally vouchers
		var ytdTurnover int64
		var empCount int
		var hasExports bool
		_ = w.Pool.QueryRow(ctx, `
			SELECT
				COALESCE(SUM(e.amount_paise) FILTER (WHERE NOT e.is_debit AND (lower(e.ledger_name) LIKE '%sales%' OR lower(e.ledger_name) LIKE '%revenue%')), 0)::BIGINT,
				COALESCE(COUNT(DISTINCT e.ledger_name) FILTER (WHERE lower(v.voucher_type) = 'payroll' AND e.is_debit), 0)::INT,
				COALESCE(BOOL_OR(lower(e.ledger_name) LIKE '%export%'), FALSE)
			FROM tally_vouchers v
			JOIN tally_voucher_entries e ON e.voucher_id = v.id AND e.financial_year = v.financial_year
			WHERE v.company_id = $1 AND v.financial_year = $2 AND v.is_cancelled = FALSE AND v.is_optional = FALSE
		`, t.id, fy).Scan(&ytdTurnover, &empCount, &hasExports)

		added, err := w.Onboarding.RunMonthlyThresholdRecheck(ctx, t.id, fy, onboarding.MonthlyFactsDelta{
			YTDTurnoverPaise:      ytdTurnover,
			CurrentTotalEmployees: empCount,
			HasForeignClients:     hasExports,
		})
		if err != nil {
			// Skip companies that haven't completed onboarding answers yet for this FY
			continue
		}
		if len(added) > 0 {
			totalAlerts += len(added)
			if w.Notifier != nil {
				labels := make([]string, 0, len(added))
				for _, a := range added {
					labels = append(labels, a.FormLabel)
				}
				_ = w.Notifier.Send(ctx, notify.Alert{
					CompanyID: t.id,
					Recipient: t.caEmail,
					Subject:   fmt.Sprintf("[%s] New Compliance Obligation(s) Triggered (%s)", t.name, fy),
					Body:      fmt.Sprintf("Monthly threshold re-check detected newly applicable form(s) for %s: %s.", t.name, strings.Join(labels, ", ")),
					EventType: "alert.new_form_applicable",
					EntityID:  t.id.String(),
				})
			}
		}
	}

	w.Logger.Info("completed monthly threshold re-check job",
		slog.String("financial_year", fy),
		slog.Int("companies_checked", len(targets)),
		slog.Int("alerts_raised", totalAlerts),
	)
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

type ClientDeps struct {
	Pool       *pgxpool.Pool
	Onboarding *onboarding.Service
	Notifier   notify.Notifier
	Logger     *slog.Logger
}

// NewClient initializes the PostgreSQL-backed River job client and periodic schedules (no Redis).
func NewClient(deps ClientDeps) (*river.Client[pgx.Tx], error) {
	workers := river.NewWorkers()
	river.AddWorker(workers, &MonthlyThresholdRecheckWorker{
		Pool:       deps.Pool,
		Onboarding: deps.Onboarding,
		Notifier:   deps.Notifier,
		Logger:     deps.Logger,
	})
	river.AddWorker(workers, &RefreshReportingViewsWorker{Pool: deps.Pool, Logger: deps.Logger})

	periodicJobs := []*river.PeriodicJob{
		river.NewPeriodicJob(
			river.PeriodicInterval(24*time.Hour),
			func() (river.JobArgs, *river.InsertOpts) {
				return RefreshReportingViewsArgs{}, &river.InsertOpts{Queue: QueueDefault}
			},
			&river.PeriodicJobOpts{RunOnStart: false},
		),
		river.NewPeriodicJob(
			river.PeriodicInterval(24*time.Hour),
			func() (river.JobArgs, *river.InsertOpts) {
				return MonthlyThresholdRecheckArgs{}, &river.InsertOpts{Queue: QueueNotifications}
			},
			&river.PeriodicJobOpts{RunOnStart: false},
		),
	}

	return river.NewClient(riverpgxv5.New(deps.Pool), &river.Config{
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
