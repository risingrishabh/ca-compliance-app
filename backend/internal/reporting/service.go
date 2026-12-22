package reporting

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/audit"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/auth"
	"github.com/shopspring/decimal"
)

type Filter struct {
	CompanyID     *uuid.UUID
	FinancialYear string
	FormType      string // tax_domain filter e.g. GST, TDS, MCA, Income Tax, Labour
}

type Column struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Type  string `json:"type"` // text, number, money_paise, date
}

type KPI struct {
	Label      string `json:"label"`
	Value      int64  `json:"value"`
	FormatType string `json:"format_type"` // number, money_paise, percent
}

type ChartSeries struct {
	Name string  `json:"name"`
	Type string  `json:"type"` // bar, line
	Data []int64 `json:"data"`
}

type ChartSpec struct {
	Title      string        `json:"title"`
	ValueUnit  string        `json:"value_unit"` // count, money_paise, score
	Categories []string      `json:"categories"`
	Series     []ChartSeries `json:"series"`
}

type BalanceSheetSummary struct {
	DebtorsPaise            int64  `json:"debtors_paise"`
	CreditorsPaise          int64  `json:"creditors_paise"`
	CashAndBankPaise        int64  `json:"cash_and_bank_paise"`
	CurrentAssetsPaise      int64  `json:"current_assets_paise"`
	CurrentLiabilitiesPaise int64  `json:"current_liabilities_paise"`
	FixedAssetsPaise        int64  `json:"fixed_assets_paise"`
	EquityAndReservesPaise  int64  `json:"equity_and_reserves_paise"`
	CurrentRatio            string `json:"current_ratio"`
	DebtorDays              int64  `json:"debtor_days"`
	CreditorDays            int64  `json:"creditor_days"`
}

type ReportDataset struct {
	ReportKey     string               `json:"report_key"`
	Title         string               `json:"title"`
	Description   string               `json:"description"`
	FinancialYear string               `json:"financial_year"`
	DataAsOf      time.Time            `json:"data_as_of"`
	KPIs          []KPI                `json:"kpis"`
	BalanceSheet  *BalanceSheetSummary `json:"balance_sheet,omitempty"`
	Chart         ChartSpec            `json:"chart"`
	Columns       []Column             `json:"columns"`
	Rows          []map[string]any     `json:"rows"`
}

type Service struct {
	pool  *pgxpool.Pool
	audit *audit.Logger
}

func NewService(pool *pgxpool.Pool, auditLogger *audit.Logger) *Service {
	return &Service{pool: pool, audit: auditLogger}
}

var AllMaterializedViews = []string{
	"mv_report_tax_due_vs_paid",
	"mv_report_reconciliation_summary",
	"mv_report_gst_itc",
	"mv_report_tds_credit",
	"mv_report_client_risk_trend",
	"mv_report_monthly_mis",
}

// RefreshMaterializedViews runs REFRESH MATERIALIZED VIEW CONCURRENTLY across all 6 reporting views.
func (s *Service) RefreshMaterializedViews(ctx context.Context) error {
	for _, v := range AllMaterializedViews {
		if _, err := s.pool.Exec(ctx, "REFRESH MATERIALIZED VIEW CONCURRENTLY "+v); err != nil {
			if _, err2 := s.pool.Exec(ctx, "REFRESH MATERIALIZED VIEW "+v); err2 != nil {
				return fmt.Errorf("refresh %s: %w", v, err2)
			}
		}
	}
	return nil
}

// GetReport builds a role-scoped, read-only ReportDataset strictly from Spec 1-3 data.
func (s *Service) GetReport(ctx context.Context, actor auth.Principal, reportKey string, f Filter) (ReportDataset, error) {
	if f.FinancialYear == "" {
		f.FinancialYear = "2026-27"
	}
	var traineeID *uuid.UUID
	if actor.Role == auth.RoleTrainee {
		traineeID = auth.UUIDPtr(actor.UserID)
	}

	switch reportKey {
	case "compliance_status":
		return s.reportComplianceStatus(ctx, f, traineeID)
	case "due_date_calendar":
		return s.reportDueDateCalendar(ctx, f, traineeID)
	case "tax_due_vs_paid":
		return s.reportTaxDueVsPaid(ctx, f, traineeID)
	case "reconciliation_summary":
		return s.reportReconciliationSummary(ctx, f, traineeID)
	case "gst_itc_report":
		return s.reportGSTITC(ctx, f, traineeID)
	case "tds_credit_report":
		return s.reportTDSCredit(ctx, f, traineeID)
	case "client_risk_trend":
		return s.reportClientRiskTrend(ctx, f, traineeID)
	case "team_workload":
		return s.reportTeamWorkload(ctx, f)
	case "monthly_mis":
		return s.reportMonthlyMIS(ctx, f, traineeID)
	case "filing_history":
		return s.reportFilingHistory(ctx, f, traineeID)
	default:
		return ReportDataset{}, fmt.Errorf("unknown report_key %q", reportKey)
	}
}

func (s *Service) reportComplianceStatus(ctx context.Context, f Filter, traineeID *uuid.UUID) (ReportDataset, error) {
	sqlStr := `
		SELECT v.company_name, v.form_label, v.tax_domain, v.scope_key, v.period_key,
		       v.effective_due_date, v.status::text, v.filed_date, COALESCE(v.acknowledgement_number, '')
		FROM vw_report_compliance_status v
		JOIN companies c ON c.id = v.company_id
		WHERE v.financial_year = $1
	`
	args := []any{f.FinancialYear}
	idx := 2
	if f.CompanyID != nil {
		sqlStr += fmt.Sprintf(` AND v.company_id = $%d`, idx)
		args = append(args, *f.CompanyID)
		idx++
	}
	if traineeID != nil {
		sqlStr += fmt.Sprintf(` AND c.assigned_trainee_id = $%d`, idx)
		args = append(args, *traineeID)
		idx++
	}
	if f.FormType != "" {
		sqlStr += fmt.Sprintf(` AND lower(v.tax_domain) = lower($%d)`, idx)
		args = append(args, f.FormType)
	}
	sqlStr += ` ORDER BY v.effective_due_date ASC, v.form_label ASC`

	rows, err := s.pool.Query(ctx, sqlStr, args...)
	if err != nil {
		return ReportDataset{}, err
	}
	defer rows.Close()

	statusCounts := map[string]int64{}
	var outRows []map[string]any
	for rows.Next() {
		var comp, label, domain, scope, period, status, ack string
		var due time.Time
		var filed *time.Time
		if err := rows.Scan(&comp, &label, &domain, &scope, &period, &due, &status, &filed, &ack); err != nil {
			return ReportDataset{}, err
		}
		statusCounts[status]++
		filedStr := ""
		if filed != nil {
			filedStr = filed.Format("2006-01-02")
		}
		outRows = append(outRows, map[string]any{
			"company_name": comp, "form_label": label, "tax_domain": domain,
			"scope_key": scope, "period_key": period, "due_date": due.Format("2006-01-02"),
			"status": status, "filed_date": filedStr, "ack_number": ack,
		})
	}

	return ReportDataset{
		ReportKey:     "compliance_status",
		Title:         "Compliance Status Report",
		Description:   "Every applicable statutory form with due date, live status, filed date, and acknowledgement number.",
		FinancialYear: f.FinancialYear,
		DataAsOf:      time.Now().UTC(),
		KPIs: []KPI{
			{Label: "Total Obligations", Value: int64(len(outRows)), FormatType: "number"},
			{Label: "Filed", Value: statusCounts["filed"], FormatType: "number"},
			{Label: "Approved / Ready", Value: statusCounts["approved"], FormatType: "number"},
			{Label: "Overdue / Backlog", Value: statusCounts["overdue"], FormatType: "number"},
		},
		Chart: ChartSpec{
			Title:      "Obligations by Status",
			ValueUnit:  "count",
			Categories: []string{"Filed", "Approved", "Under Review", "Upcoming", "Overdue"},
			Series: []ChartSeries{
				{Name: "Forms", Type: "bar", Data: []int64{statusCounts["filed"], statusCounts["approved"], statusCounts["under_review"], statusCounts["upcoming"], statusCounts["overdue"]}},
			},
		},
		Columns: []Column{
			{Key: "company_name", Label: "Company", Type: "text"},
			{Key: "form_label", Label: "Form", Type: "text"},
			{Key: "tax_domain", Label: "Domain", Type: "text"},
			{Key: "period_key", Label: "Period", Type: "text"},
			{Key: "due_date", Label: "Due Date", Type: "date"},
			{Key: "status", Label: "Status", Type: "text"},
			{Key: "filed_date", Label: "Filed Date", Type: "date"},
			{Key: "ack_number", Label: "Ack Number", Type: "text"},
		},
		Rows: nonNilRows(outRows),
	}, nil
}

func (s *Service) reportDueDateCalendar(ctx context.Context, f Filter, traineeID *uuid.UUID) (ReportDataset, error) {
	sqlStr := `
		SELECT company_name, form_label, tax_domain, period_key, effective_due_date, status, is_backlog, days_overdue, estimated_late_fee_paise
		FROM vw_report_due_calendar
		WHERE financial_year = $1
	`
	args := []any{f.FinancialYear}
	idx := 2
	if f.CompanyID != nil {
		sqlStr += fmt.Sprintf(` AND company_id = $%d`, idx)
		args = append(args, *f.CompanyID)
		idx++
	}
	if traineeID != nil {
		sqlStr += fmt.Sprintf(` AND assigned_trainee_id = $%d`, idx)
		args = append(args, *traineeID)
		idx++
	}
	if f.FormType != "" {
		sqlStr += fmt.Sprintf(` AND lower(tax_domain) = lower($%d)`, idx)
		args = append(args, f.FormType)
	}
	sqlStr += ` ORDER BY days_overdue DESC, effective_due_date ASC`

	rows, err := s.pool.Query(ctx, sqlStr, args...)
	if err != nil {
		return ReportDataset{}, err
	}
	defer rows.Close()

	var totalLateFee, overdueCnt, backlogCnt int64
	byDomain := map[string]int64{}
	var outRows []map[string]any
	for rows.Next() {
		var comp, label, domain, period, status string
		var due time.Time
		var isBacklog bool
		var daysOverdue int
		var lateFee int64
		if err := rows.Scan(&comp, &label, &domain, &period, &due, &status, &isBacklog, &daysOverdue, &lateFee); err != nil {
			return ReportDataset{}, err
		}
		if status == "overdue" {
			overdueCnt++
		}
		if isBacklog {
			backlogCnt++
		}
		totalLateFee += lateFee
		byDomain[domain] += lateFee
		outRows = append(outRows, map[string]any{
			"company_name": comp, "form_label": label, "tax_domain": domain,
			"period_key": period, "due_date": due.Format("2006-01-02"), "status": status,
			"days_overdue": daysOverdue, "estimated_late_fee_paise": lateFee,
		})
	}

	domains := []string{"GST", "TDS", "Income Tax", "MCA", "Labour"}
	feeSeries := make([]int64, len(domains))
	for i, d := range domains {
		feeSeries[i] = byDomain[d]
	}

	return ReportDataset{
		ReportKey:     "due_date_calendar",
		Title:         "Due-Date Calendar & Overdue Late-Fee Report",
		Description:   "Upcoming and overdue statutory obligations with deterministic late-fee exposure (GST Sec 47, TDS Sec 234E, MCA).",
		FinancialYear: f.FinancialYear,
		DataAsOf:      time.Now().UTC(),
		KPIs: []KPI{
			{Label: "Total Scheduled", Value: int64(len(outRows)), FormatType: "number"},
			{Label: "Overdue Forms", Value: overdueCnt, FormatType: "number"},
			{Label: "Mid-Year Backlog", Value: backlogCnt, FormatType: "number"},
			{Label: "Est. Late Fee Exposure", Value: totalLateFee, FormatType: "money_paise"},
		},
		Chart: ChartSpec{
			Title:      "Estimated Late-Fee Exposure by Tax Domain",
			ValueUnit:  "money_paise",
			Categories: domains,
			Series:     []ChartSeries{{Name: "Est. Late Fee", Type: "bar", Data: feeSeries}},
		},
		Columns: []Column{
			{Key: "company_name", Label: "Company", Type: "text"},
			{Key: "form_label", Label: "Form", Type: "text"},
			{Key: "tax_domain", Label: "Domain", Type: "text"},
			{Key: "period_key", Label: "Period", Type: "text"},
			{Key: "due_date", Label: "Effective Due", Type: "date"},
			{Key: "status", Label: "Status", Type: "text"},
			{Key: "days_overdue", Label: "Days Overdue", Type: "number"},
			{Key: "estimated_late_fee_paise", Label: "Est. Late Fee", Type: "money_paise"},
		},
		Rows: nonNilRows(outRows),
	}, nil
}

func (s *Service) reportTaxDueVsPaid(ctx context.Context, f Filter, traineeID *uuid.UUID) (ReportDataset, error) {
	sqlStr := `
		SELECT m.tax_head, m.period_key,
		       SUM(m.opening_shortfall_paise)::BIGINT,
		       SUM(m.current_due_paise)::BIGINT,
		       SUM(m.total_expected_paise)::BIGINT,
		       SUM(m.paid_paise)::BIGINT,
		       SUM(m.closing_outstanding_paise)::BIGINT,
		       SUM(m.interest_paise)::BIGINT
		FROM mv_report_tax_due_vs_paid m
		JOIN companies c ON c.id = m.company_id
		WHERE m.financial_year = $1
	`
	args := []any{f.FinancialYear}
	idx := 2
	if f.CompanyID != nil {
		sqlStr += fmt.Sprintf(` AND m.company_id = $%d`, idx)
		args = append(args, *f.CompanyID)
		idx++
	}
	if traineeID != nil {
		sqlStr += fmt.Sprintf(` AND c.assigned_trainee_id = $%d`, idx)
		args = append(args, *traineeID)
		idx++
	}
	if f.FormType != "" {
		sqlStr += fmt.Sprintf(` AND lower(m.tax_head) = lower($%d)`, idx)
		args = append(args, f.FormType)
	}
	sqlStr += ` GROUP BY m.tax_head, m.period_key ORDER BY m.period_key ASC, m.tax_head ASC`

	rows, err := s.pool.Query(ctx, sqlStr, args...)
	if err != nil {
		return ReportDataset{}, err
	}
	defer rows.Close()

	var totalDue, totalPaid, totalOut, totalInt int64
	var cats []string
	var dueData, paidData, outData []int64
	var outRows []map[string]any
	for rows.Next() {
		var head, period string
		var openS, currD, exp, paid, closeOut, interest int64
		if err := rows.Scan(&head, &period, &openS, &currD, &exp, &paid, &closeOut, &interest); err != nil {
			return ReportDataset{}, err
		}
		totalDue += currD
		totalPaid += paid
		totalOut += closeOut
		totalInt += interest
		cats = append(cats, period+" "+head)
		dueData = append(dueData, exp)
		paidData = append(paidData, paid)
		outData = append(outData, closeOut)
		outRows = append(outRows, map[string]any{
			"tax_head": head, "period_key": period,
			"opening_shortfall_paise": openS, "current_due_paise": currD,
			"total_expected_paise": exp, "paid_paise": paid,
			"closing_outstanding_paise": closeOut, "interest_paise": interest,
		})
	}

	return ReportDataset{
		ReportKey:     "tax_due_vs_paid",
		Title:         "Tax Due vs Paid (Rolling Liability Ledger)",
		Description:   "Monthly GST, TDS, EPF, and ESIC tax due vs paid with carried-forward shortfalls and accrued interest.",
		FinancialYear: f.FinancialYear,
		DataAsOf:      time.Now().UTC(),
		KPIs: []KPI{
			{Label: "Total Current Tax Due", Value: totalDue, FormatType: "money_paise"},
			{Label: "Total Tax Paid", Value: totalPaid, FormatType: "money_paise"},
			{Label: "Outstanding Shortfall", Value: totalOut, FormatType: "money_paise"},
			{Label: "Accrued Interest", Value: totalInt, FormatType: "money_paise"},
		},
		Chart: ChartSpec{
			Title:      "Expected Tax vs Paid by Period",
			ValueUnit:  "money_paise",
			Categories: nonNilStrings(cats),
			Series: []ChartSeries{
				{Name: "Total Expected", Type: "bar", Data: nonNilInt64s(dueData)},
				{Name: "Paid", Type: "bar", Data: nonNilInt64s(paidData)},
				{Name: "Outstanding", Type: "line", Data: nonNilInt64s(outData)},
			},
		},
		Columns: []Column{
			{Key: "tax_head", Label: "Tax Head", Type: "text"},
			{Key: "period_key", Label: "Period", Type: "text"},
			{Key: "opening_shortfall_paise", Label: "Opening Shortfall", Type: "money_paise"},
			{Key: "current_due_paise", Label: "Current Due", Type: "money_paise"},
			{Key: "total_expected_paise", Label: "Total Expected", Type: "money_paise"},
			{Key: "paid_paise", Label: "Paid", Type: "money_paise"},
			{Key: "closing_outstanding_paise", Label: "Outstanding", Type: "money_paise"},
			{Key: "interest_paise", Label: "Interest", Type: "money_paise"},
		},
		Rows: nonNilRows(outRows),
	}, nil
}

func (s *Service) reportReconciliationSummary(ctx context.Context, f Filter, traineeID *uuid.UUID) (ReportDataset, error) {
	sqlStr := `
		SELECT m.match_pair, m.severity::text,
		       SUM(m.open_count)::BIGINT, SUM(m.closed_count)::BIGINT, SUM(m.open_diff_paise)::BIGINT
		FROM mv_report_reconciliation_summary m
		JOIN companies c ON c.id = m.company_id
		WHERE m.financial_year = $1
	`
	args := []any{f.FinancialYear}
	idx := 2
	if f.CompanyID != nil {
		sqlStr += fmt.Sprintf(` AND m.company_id = $%d`, idx)
		args = append(args, *f.CompanyID)
		idx++
	}
	if traineeID != nil {
		sqlStr += fmt.Sprintf(` AND c.assigned_trainee_id = $%d`, idx)
		args = append(args, *traineeID)
	}
	sqlStr += ` GROUP BY m.match_pair, m.severity ORDER BY SUM(m.open_diff_paise) DESC`

	rows, err := s.pool.Query(ctx, sqlStr, args...)
	if err != nil {
		return ReportDataset{}, err
	}
	defer rows.Close()

	var totalOpen, totalClosed, totalDiff int64
	var cats []string
	var openData, closedData []int64
	var outRows []map[string]any
	for rows.Next() {
		var pair, sev string
		var oCnt, cCnt, diff int64
		if err := rows.Scan(&pair, &sev, &oCnt, &cCnt, &diff); err != nil {
			return ReportDataset{}, err
		}
		totalOpen += oCnt
		totalClosed += cCnt
		totalDiff += diff
		cats = append(cats, pair+" ("+sev+")")
		openData = append(openData, oCnt)
		closedData = append(closedData, cCnt)
		outRows = append(outRows, map[string]any{
			"match_pair": pair, "severity": sev, "open_count": oCnt,
			"closed_count": cCnt, "open_diff_paise": diff,
		})
	}

	return ReportDataset{
		ReportKey:     "reconciliation_summary",
		Title:         "Reconciliation Summary Report",
		Description:   "Open vs closed reconciliation differences grouped by match pair and risk severity.",
		FinancialYear: f.FinancialYear,
		DataAsOf:      time.Now().UTC(),
		KPIs: []KPI{
			{Label: "Open Findings", Value: totalOpen, FormatType: "number"},
			{Label: "Closed / Resolved", Value: totalClosed, FormatType: "number"},
			{Label: "Open Difference Value", Value: totalDiff, FormatType: "money_paise"},
		},
		Chart: ChartSpec{
			Title:      "Open vs Closed Findings by Match Pair",
			ValueUnit:  "count",
			Categories: nonNilStrings(cats),
			Series: []ChartSeries{
				{Name: "Open", Type: "bar", Data: nonNilInt64s(openData)},
				{Name: "Closed", Type: "bar", Data: nonNilInt64s(closedData)},
			},
		},
		Columns: []Column{
			{Key: "match_pair", Label: "Match Pair", Type: "text"},
			{Key: "severity", Label: "Severity", Type: "text"},
			{Key: "open_count", Label: "Open", Type: "number"},
			{Key: "closed_count", Label: "Closed", Type: "number"},
			{Key: "open_diff_paise", Label: "Open Diff Value", Type: "money_paise"},
		},
		Rows: nonNilRows(outRows),
	}, nil
}

func (s *Service) reportGSTITC(ctx context.Context, f Filter, traineeID *uuid.UUID) (ReportDataset, error) {
	sqlStr := `
		SELECT m.match_status, SUM(m.invoice_count)::BIGINT,
		       SUM(m.books_itc_paise)::BIGINT, SUM(m.gstr2b_itc_paise)::BIGINT, SUM(m.diff_paise)::BIGINT
		FROM mv_report_gst_itc m
		JOIN companies c ON c.id = m.company_id
		WHERE m.financial_year = $1
	`
	args := []any{f.FinancialYear}
	idx := 2
	if f.CompanyID != nil {
		sqlStr += fmt.Sprintf(` AND m.company_id = $%d`, idx)
		args = append(args, *f.CompanyID)
		idx++
	}
	if traineeID != nil {
		sqlStr += fmt.Sprintf(` AND c.assigned_trainee_id = $%d`, idx)
		args = append(args, *traineeID)
	}
	sqlStr += ` GROUP BY m.match_status ORDER BY m.match_status`

	rows, err := s.pool.Query(ctx, sqlStr, args...)
	if err != nil {
		return ReportDataset{}, err
	}
	defer rows.Close()

	var totalBooks, total2B, totalDiff int64
	var cats []string
	var booksData, g2bData []int64
	var outRows []map[string]any
	for rows.Next() {
		var st string
		var cnt, bITC, gITC, diff int64
		if err := rows.Scan(&st, &cnt, &bITC, &gITC, &diff); err != nil {
			return ReportDataset{}, err
		}
		totalBooks += bITC
		total2B += gITC
		totalDiff += diff
		cats = append(cats, st)
		booksData = append(booksData, bITC)
		g2bData = append(g2bData, gITC)
		outRows = append(outRows, map[string]any{
			"match_status": st, "invoice_count": cnt,
			"books_itc_paise": bITC, "gstr2b_itc_paise": gITC, "diff_paise": diff,
		})
	}

	return ReportDataset{
		ReportKey:     "gst_itc_report",
		Title:         "GST ITC Reconciliation Report (Books vs GSTR-2B)",
		Description:   "Matched, missing-in-2B, and excess-in-2B input tax credit summary.",
		FinancialYear: f.FinancialYear,
		DataAsOf:      time.Now().UTC(),
		KPIs: []KPI{
			{Label: "Tally Books ITC", Value: totalBooks, FormatType: "money_paise"},
			{Label: "GSTR-2B ITC", Value: total2B, FormatType: "money_paise"},
			{Label: "Net ITC Difference", Value: totalDiff, FormatType: "money_paise"},
		},
		Chart: ChartSpec{
			Title:      "Books ITC vs GSTR-2B ITC by Match Category",
			ValueUnit:  "money_paise",
			Categories: nonNilStrings(cats),
			Series: []ChartSeries{
				{Name: "Books ITC", Type: "bar", Data: nonNilInt64s(booksData)},
				{Name: "GSTR-2B ITC", Type: "bar", Data: nonNilInt64s(g2bData)},
			},
		},
		Columns: []Column{
			{Key: "match_status", Label: "Match Category", Type: "text"},
			{Key: "invoice_count", Label: "Invoices", Type: "number"},
			{Key: "books_itc_paise", Label: "Books ITC", Type: "money_paise"},
			{Key: "gstr2b_itc_paise", Label: "GSTR-2B ITC", Type: "money_paise"},
			{Key: "diff_paise", Label: "Difference", Type: "money_paise"},
		},
		Rows: nonNilRows(outRows),
	}, nil
}

func (s *Service) reportTDSCredit(ctx context.Context, f Filter, traineeID *uuid.UUID) (ReportDataset, error) {
	sqlStr := `
		SELECT m.period_key, SUM(m.entry_count)::BIGINT,
		       SUM(m.books_tds_paise)::BIGINT, SUM(m.form168_tds_paise)::BIGINT, SUM(m.diff_paise)::BIGINT
		FROM mv_report_tds_credit m
		JOIN companies c ON c.id = m.company_id
		WHERE m.financial_year = $1
	`
	args := []any{f.FinancialYear}
	idx := 2
	if f.CompanyID != nil {
		sqlStr += fmt.Sprintf(` AND m.company_id = $%d`, idx)
		args = append(args, *f.CompanyID)
		idx++
	}
	if traineeID != nil {
		sqlStr += fmt.Sprintf(` AND c.assigned_trainee_id = $%d`, idx)
		args = append(args, *traineeID)
	}
	sqlStr += ` GROUP BY m.period_key ORDER BY m.period_key`

	rows, err := s.pool.Query(ctx, sqlStr, args...)
	if err != nil {
		return ReportDataset{}, err
	}
	defer rows.Close()

	var totalBooks, total168, totalDiff int64
	var cats []string
	var bData, fData []int64
	var outRows []map[string]any
	for rows.Next() {
		var period string
		var cnt, bTDS, fTDS, diff int64
		if err := rows.Scan(&period, &cnt, &bTDS, &fTDS, &diff); err != nil {
			return ReportDataset{}, err
		}
		totalBooks += bTDS
		total168 += fTDS
		totalDiff += diff
		cats = append(cats, period)
		bData = append(bData, bTDS)
		fData = append(fData, fTDS)
		outRows = append(outRows, map[string]any{
			"period_key": period, "entry_count": cnt,
			"books_tds_paise": bTDS, "form168_tds_paise": fTDS, "diff_paise": diff,
		})
	}

	form168Name := "Form 168"
	if f.FinancialYear == "2025-26" {
		form168Name = "Form 26AS"
	}

	return ReportDataset{
		ReportKey:     "tds_credit_report",
		Title:         fmt.Sprintf("TDS Credit Report (Books vs %s)", form168Name),
		Description:   "Quarterly TDS differences between Tally books and Income Tax portal credit statements.",
		FinancialYear: f.FinancialYear,
		DataAsOf:      time.Now().UTC(),
		KPIs: []KPI{
			{Label: "Books TDS", Value: totalBooks, FormatType: "money_paise"},
			{Label: form168Name + " TDS", Value: total168, FormatType: "money_paise"},
			{Label: "Net Difference", Value: totalDiff, FormatType: "money_paise"},
		},
		Chart: ChartSpec{
			Title:      "Books TDS vs " + form168Name,
			ValueUnit:  "money_paise",
			Categories: nonNilStrings(cats),
			Series: []ChartSeries{
				{Name: "Books TDS", Type: "bar", Data: nonNilInt64s(bData)},
				{Name: form168Name, Type: "bar", Data: nonNilInt64s(fData)},
			},
		},
		Columns: []Column{
			{Key: "period_key", Label: "Period", Type: "text"},
			{Key: "entry_count", Label: "Discrepancies", Type: "number"},
			{Key: "books_tds_paise", Label: "Books TDS", Type: "money_paise"},
			{Key: "form168_tds_paise", Label: form168Name + " TDS", Type: "money_paise"},
			{Key: "diff_paise", Label: "Difference", Type: "money_paise"},
		},
		Rows: nonNilRows(outRows),
	}, nil
}

func (s *Service) reportClientRiskTrend(ctx context.Context, f Filter, traineeID *uuid.UUID) (ReportDataset, error) {
	sqlStr := `
		SELECT m.company_name, m.snapshot_month, m.risk_score, m.high_count, m.overdue_count
		FROM mv_report_client_risk_trend m
		JOIN companies c ON c.id = m.company_id
		WHERE m.financial_year = $1
	`
	args := []any{f.FinancialYear}
	idx := 2
	if f.CompanyID != nil {
		sqlStr += fmt.Sprintf(` AND m.company_id = $%d`, idx)
		args = append(args, *f.CompanyID)
		idx++
	}
	if traineeID != nil {
		sqlStr += fmt.Sprintf(` AND c.assigned_trainee_id = $%d`, idx)
		args = append(args, *traineeID)
	}
	sqlStr += ` ORDER BY m.snapshot_month ASC, m.risk_score DESC`

	rows, err := s.pool.Query(ctx, sqlStr, args...)
	if err != nil {
		return ReportDataset{}, err
	}
	defer rows.Close()

	var maxScore, totalHigh int64
	var cats []string
	var scores []int64
	var outRows []map[string]any
	for rows.Next() {
		var comp, month string
		var score, highC, overC int
		if err := rows.Scan(&comp, &month, &score, &highC, &overC); err != nil {
			return ReportDataset{}, err
		}
		if int64(score) > maxScore {
			maxScore = int64(score)
		}
		totalHigh += int64(highC)
		cats = append(cats, month+" "+comp)
		scores = append(scores, int64(score))
		outRows = append(outRows, map[string]any{
			"company_name": comp, "snapshot_month": month, "risk_score": score,
			"high_count": highC, "overdue_count": overC,
		})
	}

	return ReportDataset{
		ReportKey:     "client_risk_trend",
		Title:         "Client Risk Score Trend",
		Description:   "Historical monthly client risk scores tracked from Spec 3 snapshots.",
		FinancialYear: f.FinancialYear,
		DataAsOf:      time.Now().UTC(),
		KPIs: []KPI{
			{Label: "Snapshots Tracked", Value: int64(len(outRows)), FormatType: "number"},
			{Label: "Peak Risk Score", Value: maxScore, FormatType: "number"},
			{Label: "Cumulative High Flags", Value: totalHigh, FormatType: "number"},
		},
		Chart: ChartSpec{
			Title:      "Risk Score Trajectory",
			ValueUnit:  "score",
			Categories: nonNilStrings(cats),
			Series:     []ChartSeries{{Name: "Risk Score", Type: "line", Data: nonNilInt64s(scores)}},
		},
		Columns: []Column{
			{Key: "company_name", Label: "Company", Type: "text"},
			{Key: "snapshot_month", Label: "Month", Type: "text"},
			{Key: "risk_score", Label: "Risk Score", Type: "number"},
			{Key: "high_count", Label: "High Flags", Type: "number"},
			{Key: "overdue_count", Label: "Overdue Forms", Type: "number"},
		},
		Rows: nonNilRows(outRows),
	}, nil
}

func (s *Service) reportTeamWorkload(ctx context.Context, f Filter) (ReportDataset, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT full_name, role::text, assigned_clients, open_review_tasks, overdue_obligations
		FROM vw_report_team_workload
		ORDER BY open_review_tasks DESC, assigned_clients DESC
	`)
	if err != nil {
		return ReportDataset{}, err
	}
	defer rows.Close()

	var totalTasks, totalOverdue int64
	var cats []string
	var taskData, overData []int64
	var outRows []map[string]any
	for rows.Next() {
		var name, role string
		var clients, tasks, overdue int64
		if err := rows.Scan(&name, &role, &clients, &tasks, &overdue); err != nil {
			return ReportDataset{}, err
		}
		totalTasks += tasks
		totalOverdue += overdue
		cats = append(cats, name+" ("+strings.ToUpper(role)+")")
		taskData = append(taskData, tasks)
		overData = append(overData, overdue)
		outRows = append(outRows, map[string]any{
			"full_name": name, "role": role, "assigned_clients": clients,
			"open_review_tasks": tasks, "overdue_obligations": overdue,
		})
	}

	return ReportDataset{
		ReportKey:     "team_workload",
		Title:         "CA Firm Team Workload Report",
		Description:   "Assigned clients, open review tasks, and overdue compliance obligations per staff member.",
		FinancialYear: f.FinancialYear,
		DataAsOf:      time.Now().UTC(),
		KPIs: []KPI{
			{Label: "Active Staff", Value: int64(len(outRows)), FormatType: "number"},
			{Label: "Open Review Tasks", Value: totalTasks, FormatType: "number"},
			{Label: "Overdue Obligations", Value: totalOverdue, FormatType: "number"},
		},
		Chart: ChartSpec{
			Title:      "Workload per Team Member",
			ValueUnit:  "count",
			Categories: nonNilStrings(cats),
			Series: []ChartSeries{
				{Name: "Open Review Tasks", Type: "bar", Data: nonNilInt64s(taskData)},
				{Name: "Overdue Forms", Type: "bar", Data: nonNilInt64s(overData)},
			},
		},
		Columns: []Column{
			{Key: "full_name", Label: "Staff Member", Type: "text"},
			{Key: "role", Label: "Role", Type: "text"},
			{Key: "assigned_clients", Label: "Assigned Clients", Type: "number"},
			{Key: "open_review_tasks", Label: "Open Tasks", Type: "number"},
			{Key: "overdue_obligations", Label: "Overdue Forms", Type: "number"},
		},
		Rows: nonNilRows(outRows),
	}, nil
}

func (s *Service) reportMonthlyMIS(ctx context.Context, f Filter, traineeID *uuid.UUID) (ReportDataset, error) {
	sqlStr := `
		SELECT m.period_key,
		       SUM(m.revenue_paise)::BIGINT,
		       SUM(m.direct_cost_paise)::BIGINT,
		       SUM(m.operating_expense_paise)::BIGINT
		FROM mv_report_monthly_mis m
		JOIN companies c ON c.id = m.company_id
		WHERE m.financial_year = $1
	`
	args := []any{f.FinancialYear}
	idx := 2
	if f.CompanyID != nil {
		sqlStr += fmt.Sprintf(` AND m.company_id = $%d`, idx)
		args = append(args, *f.CompanyID)
		idx++
	}
	if traineeID != nil {
		sqlStr += fmt.Sprintf(` AND c.assigned_trainee_id = $%d`, idx)
		args = append(args, *traineeID)
	}
	sqlStr += ` GROUP BY m.period_key ORDER BY m.period_key ASC`

	rows, err := s.pool.Query(ctx, sqlStr, args...)
	if err != nil {
		return ReportDataset{}, err
	}
	defer rows.Close()

	var totalRev, totalCost, totalOpex int64
	var cats []string
	var revData, ebitdaData []int64
	var outRows []map[string]any
	for rows.Next() {
		var period string
		var rev, cost, opex int64
		if err := rows.Scan(&period, &rev, &cost, &opex); err != nil {
			return ReportDataset{}, err
		}
		grossProfit := rev - cost
		ebitda := grossProfit - opex
		totalRev += rev
		totalCost += cost
		totalOpex += opex
		cats = append(cats, period)
		revData = append(revData, rev)
		ebitdaData = append(ebitdaData, ebitda)
		outRows = append(outRows, map[string]any{
			"period_key": period, "revenue_paise": rev, "direct_cost_paise": cost,
			"gross_profit_paise": grossProfit, "operating_expense_paise": opex, "ebitda_paise": ebitda,
		})
	}

	// Aggregate Balance Sheet snapshot & deterministic financial ratios from tally_financial_snapshots
	bsSQL := `
		SELECT s.lines_jsonb
		FROM tally_financial_snapshots s
		JOIN companies c ON c.id = s.company_id
		WHERE s.financial_year = $1 AND s.snapshot_type = 'balance_sheet'
	`
	bsArgs := []any{f.FinancialYear}
	bsIdx := 2
	if f.CompanyID != nil {
		bsSQL += fmt.Sprintf(` AND s.company_id = $%d`, bsIdx)
		bsArgs = append(bsArgs, *f.CompanyID)
		bsIdx++
	}
	if traineeID != nil {
		bsSQL += fmt.Sprintf(` AND c.assigned_trainee_id = $%d`, bsIdx)
		bsArgs = append(bsArgs, *traineeID)
	}
	var bsSummary *BalanceSheetSummary
	if bsRows, err := s.pool.Query(ctx, bsSQL, bsArgs...); err == nil {
		agg := BalanceSheetSummary{CurrentRatio: "N/A"}
		hasBS := false
		for bsRows.Next() {
			var raw []byte
			if err := bsRows.Scan(&raw); err == nil {
				var m map[string]any
				if json.Unmarshal(raw, &m) == nil {
					hasBS = true
					agg.DebtorsPaise += jsonInt64(m["debtors_paise"])
					agg.CreditorsPaise += jsonInt64(m["creditors_paise"])
					agg.CashAndBankPaise += jsonInt64(m["cash_and_bank_paise"])
					agg.CurrentAssetsPaise += jsonInt64(m["current_assets_paise"])
					agg.CurrentLiabilitiesPaise += jsonInt64(m["current_liabilities_paise"])
					agg.FixedAssetsPaise += jsonInt64(m["fixed_assets_paise"])
					agg.EquityAndReservesPaise += jsonInt64(m["equity_and_reserves_paise"])
				}
			}
		}
		bsRows.Close()
		if hasBS {
			if agg.CurrentLiabilitiesPaise > 0 {
				cr := decimal.NewFromInt(agg.CurrentAssetsPaise).Div(decimal.NewFromInt(agg.CurrentLiabilitiesPaise))
				agg.CurrentRatio = cr.StringFixed(2) + "x"
			}
			if totalRev > 0 && agg.DebtorsPaise > 0 {
				agg.DebtorDays = decimal.NewFromInt(agg.DebtorsPaise).Mul(decimal.NewFromInt(365)).Div(decimal.NewFromInt(totalRev)).Round(0).IntPart()
			}
			if totalCost > 0 && agg.CreditorsPaise > 0 {
				agg.CreditorDays = decimal.NewFromInt(agg.CreditorsPaise).Mul(decimal.NewFromInt(365)).Div(decimal.NewFromInt(totalCost)).Round(0).IntPart()
			}
			bsSummary = &agg
		}
	}

	return ReportDataset{
		ReportKey:     "monthly_mis",
		Title:         "Monthly MIS (P&L, Margin Trend & Balance Sheet Ratios)",
		Description:   "Monthly revenue, direct costs, gross profit, operating expenses, EBITDA, and Balance Sheet ratios derived directly from Tally books.",
		FinancialYear: f.FinancialYear,
		DataAsOf:      time.Now().UTC(),
		KPIs: []KPI{
			{Label: "Total Revenue", Value: totalRev, FormatType: "money_paise"},
			{Label: "Gross Profit", Value: totalRev - totalCost, FormatType: "money_paise"},
			{Label: "Operating Expenses", Value: totalOpex, FormatType: "money_paise"},
			{Label: "EBITDA", Value: totalRev - totalCost - totalOpex, FormatType: "money_paise"},
		},
		BalanceSheet: bsSummary,
		Chart: ChartSpec{
			Title:      "Monthly Revenue & EBITDA Trend",
			ValueUnit:  "money_paise",
			Categories: nonNilStrings(cats),
			Series: []ChartSeries{
				{Name: "Revenue", Type: "bar", Data: nonNilInt64s(revData)},
				{Name: "EBITDA", Type: "line", Data: nonNilInt64s(ebitdaData)},
			},
		},
		Columns: []Column{
			{Key: "period_key", Label: "Month", Type: "text"},
			{Key: "revenue_paise", Label: "Revenue", Type: "money_paise"},
			{Key: "direct_cost_paise", Label: "Direct Cost", Type: "money_paise"},
			{Key: "gross_profit_paise", Label: "Gross Profit", Type: "money_paise"},
			{Key: "operating_expense_paise", Label: "Operating Exp", Type: "money_paise"},
			{Key: "ebitda_paise", Label: "EBITDA", Type: "money_paise"},
		},
		Rows: nonNilRows(outRows),
	}, nil
}

func jsonInt64(v any) int64 {
	switch n := v.(type) {
	case float64:
		return int64(n)
	case int64:
		return n
	default:
		return 0
	}
}

func (s *Service) reportFilingHistory(ctx context.Context, f Filter, traineeID *uuid.UUID) (ReportDataset, error) {
	sqlStr := `
		SELECT company_name, financial_year, form_label, tax_domain, period_key, effective_due_date, filed_date, acknowledgement_number
		FROM vw_report_filing_history
		WHERE financial_year = $1
	`
	args := []any{f.FinancialYear}
	idx := 2
	if f.CompanyID != nil {
		sqlStr += fmt.Sprintf(` AND company_id = $%d`, idx)
		args = append(args, *f.CompanyID)
		idx++
	}
	if traineeID != nil {
		sqlStr += fmt.Sprintf(` AND assigned_trainee_id = $%d`, idx)
		args = append(args, *traineeID)
		idx++
	}
	if f.FormType != "" {
		sqlStr += fmt.Sprintf(` AND lower(tax_domain) = lower($%d)`, idx)
		args = append(args, f.FormType)
	}
	sqlStr += ` ORDER BY filed_date DESC NULLS LAST, effective_due_date DESC`

	rows, err := s.pool.Query(ctx, sqlStr, args...)
	if err != nil {
		return ReportDataset{}, err
	}
	defer rows.Close()

	byDomain := map[string]int64{}
	var outRows []map[string]any
	for rows.Next() {
		var comp, fy, label, domain, period, ack string
		var due time.Time
		var filed *time.Time
		if err := rows.Scan(&comp, &fy, &label, &domain, &period, &due, &filed, &ack); err != nil {
			return ReportDataset{}, err
		}
		byDomain[domain]++
		filedStr := ""
		if filed != nil {
			filedStr = filed.Format("2006-01-02")
		}
		outRows = append(outRows, map[string]any{
			"company_name": comp, "financial_year": fy, "form_label": label,
			"tax_domain": domain, "period_key": period, "due_date": due.Format("2006-01-02"),
			"filed_date": filedStr, "ack_number": ack,
		})
	}

	domains := []string{"GST", "TDS", "Income Tax", "MCA", "Labour"}
	counts := make([]int64, len(domains))
	for i, d := range domains {
		counts[i] = byDomain[d]
	}

	return ReportDataset{
		ReportKey:     "filing_history",
		Title:         "Statutory Filing History",
		Description:   "Complete register of filed returns and government acknowledgement numbers.",
		FinancialYear: f.FinancialYear,
		DataAsOf:      time.Now().UTC(),
		KPIs: []KPI{
			{Label: "Total Filed Returns", Value: int64(len(outRows)), FormatType: "number"},
		},
		Chart: ChartSpec{
			Title:      "Completed Filings by Tax Domain",
			ValueUnit:  "count",
			Categories: domains,
			Series:     []ChartSeries{{Name: "Filed", Type: "bar", Data: counts}},
		},
		Columns: []Column{
			{Key: "company_name", Label: "Company", Type: "text"},
			{Key: "form_label", Label: "Form", Type: "text"},
			{Key: "tax_domain", Label: "Domain", Type: "text"},
			{Key: "period_key", Label: "Period", Type: "text"},
			{Key: "due_date", Label: "Due Date", Type: "date"},
			{Key: "filed_date", Label: "Filed Date", Type: "date"},
			{Key: "ack_number", Label: "Acknowledgement No.", Type: "text"},
		},
		Rows: nonNilRows(outRows),
	}, nil
}

func (s *Service) LogExportAudit(ctx context.Context, actor auth.Principal, reportKey, format string, rowCount int, requestID string) {
	if s.audit == nil {
		return
	}
	_, _ = s.audit.Append(ctx, audit.Entry{
		ActorUserID: auth.UUIDPtr(actor.UserID),
		ActorRole:   string(actor.Role),
		EntityType:  "report_export",
		Action:      "report.exported",
		NewValues:   map[string]any{"report_key": reportKey, "format": format, "row_count": rowCount},
		RequestID:   requestID,
	})
}

func nonNilRows(in []map[string]any) []map[string]any {
	if in == nil {
		return []map[string]any{}
	}
	return in
}

func nonNilStrings(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}

func nonNilInt64s(in []int64) []int64 {
	if in == nil {
		return []int64{}
	}
	return in
}
