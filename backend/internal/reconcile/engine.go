package reconcile

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/sse"
	"github.com/shopspring/decimal"
)

type Finding struct {
	ID                  uuid.UUID      `json:"id"`
	CompanyID           uuid.UUID      `json:"company_id"`
	FinancialYear       string         `json:"financial_year"`
	PeriodKey           string         `json:"period_key"`
	FingerprintHash     string         `json:"fingerprint_hash"`
	MatchPair           string         `json:"match_pair"`
	Severity            string         `json:"severity"`
	Status              string         `json:"status"`
	LeftSourceLabel     string         `json:"left_source_label"`
	LeftValuePaise      int64          `json:"left_value_paise"`
	RightSourceLabel    string         `json:"right_source_label"`
	RightValuePaise     int64          `json:"right_value_paise"`
	DifferencePaise     int64          `json:"difference_paise"`
	SummaryText         string         `json:"summary_text"`
	SourceVoucherIDs    []uuid.UUID    `json:"source_voucher_ids"`
	AffectedFormIDs     []uuid.UUID    `json:"affected_form_ids"`
	SuggestedCorrection map[string]any `json:"suggested_correction,omitempty"`
}

type RunSummary struct {
	RunID           uuid.UUID      `json:"run_id"`
	CompanyID       uuid.UUID      `json:"company_id"`
	FinancialYear   string         `json:"financial_year"`
	FindingsOpened  int            `json:"findings_opened"`
	FindingsClosed  int            `json:"findings_closed"`
	OpenFindings    []Finding      `json:"open_findings"`
	LiabilityLedger []LiabilityRow `json:"liability_ledger"`
}

type Service struct {
	pool *pgxpool.Pool
	sse  *sse.Broker
}

func NewService(pool *pgxpool.Pool, broker *sse.Broker) *Service {
	return &Service{pool: pool, sse: broker}
}

func formatINRNeutral(paise int64) string {
	abs := paise
	if abs < 0 {
		abs = -abs
	}
	return "₹" + decimal.NewFromInt(abs).Div(decimal.NewFromInt(100)).StringFixed(2)
}

func fingerprint(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "|")))
	return hex.EncodeToString(sum[:])
}

// Run executes deterministic reconciliation across all 4 match pairs, backward provenance check,
// forward dependency propagation, rolling liability ledger, and deterministic finding close/reopen lifecycle.
func (s *Service) Run(ctx context.Context, companyID uuid.UUID, fy, triggerSource string) (RunSummary, error) {
	if triggerSource == "" {
		triggerSource = "manual"
	}

	var tolerancePaise int64 = 100 // ₹1.00 default from risk_scoring_config
	_ = s.pool.QueryRow(ctx, `SELECT rounding_tolerance_paise FROM risk_scoring_config WHERE id = 1`).Scan(&tolerancePaise)

	var runID uuid.UUID
	if err := s.pool.QueryRow(ctx, `
		INSERT INTO reconciliation_runs (company_id, financial_year, trigger_source, status)
		VALUES ($1,$2,$3,'running')
		RETURNING id
	`, companyID, fy, triggerSource).Scan(&runID); err != nil {
		return RunSummary{}, err
	}

	// 1. Refresh rolling tax liability ledger (shortfall carry-forward + interest)
	ledgerRows, err := RefreshLiabilityLedger(ctx, s.pool, companyID, fy)
	if err != nil {
		return RunSummary{}, err
	}

	var detected []Finding

	// Emit High findings for any rolling tax shortfall
	for _, lr := range ledgerRows {
		if lr.ClosingOutstandingPaise > tolerancePaise {
			detected = append(detected, Finding{
				CompanyID:        companyID,
				FinancialYear:    fy,
				PeriodKey:        lr.PeriodKey,
				FingerprintHash:  fingerprint("shortfall", lr.TaxHead, lr.SubKey, lr.PeriodKey),
				MatchPair:        "tax_liability_shortfall",
				Severity:         "high",
				LeftSourceLabel:  fmt.Sprintf("Tally %s Expected (%s)", lr.TaxHead, lr.PeriodKey),
				LeftValuePaise:   lr.TotalExpectedPaise,
				RightSourceLabel: fmt.Sprintf("%s Paid (%s)", lr.TaxHead, lr.PeriodKey),
				RightValuePaise:  lr.PaidPaise,
				DifferencePaise:  lr.ClosingOutstandingPaise,
				SummaryText:      fmt.Sprintf("%s liability for %s differs from tax paid by %s (carried forward with %s estimated interest)", lr.TaxHead, lr.PeriodKey, formatINRNeutral(lr.ClosingOutstandingPaise), formatINRNeutral(lr.InterestPaise)),
				SourceVoucherIDs: []uuid.UUID{},
			})
		}
	}

	// 2. Match Pair 1: Tally Sales Books vs Filed GSTR-1 (turnover & output tax)
	gstr1Findings, err := s.reconcileBooksVsFiledGSTR1(ctx, companyID, fy, tolerancePaise)
	if err != nil {
		return RunSummary{}, err
	}
	detected = append(detected, gstr1Findings...)

	// 3. Match Pair 2: Tally Purchases vs GSTR-2B (invoice-by-invoice exact + pg_trgm fuzzy)
	gstr2bFindings, err := s.reconcilePurchasesVsGSTR2B(ctx, runID, companyID, fy, tolerancePaise)
	if err != nil {
		return RunSummary{}, err
	}
	detected = append(detected, gstr2bFindings...)

	// 4. Match Pair 3: Tally TDS Deductions vs Form 168 (26AS) / Filed TDS
	tdsFindings, err := s.reconcileTDSVsForm168(ctx, companyID, fy, tolerancePaise)
	if err != nil {
		return RunSummary{}, err
	}
	detected = append(detected, tdsFindings...)

	// 4b. Match Pair 4: Tally Trial Balance / Balance Sheet vs Uploaded Annual Returns (Form 26/3CD, Form 66/29B, ITR-6)
	annualFindings, err := s.reconcileTBVsAnnual(ctx, companyID, fy, tolerancePaise)
	if err != nil {
		return RunSummary{}, err
	}
	detected = append(detected, annualFindings...)

	// 5. Backward Provenance Check: verify prepared form fields still match current Tally vouchers
	backFindings, err := s.runBackwardProvenanceCheck(ctx, companyID, fy, tolerancePaise)
	if err != nil {
		return RunSummary{}, err
	}
	detected = append(detected, backFindings...)

	// 6. Forward Dependency Propagation (BFS over form_dependencies DAG)
	for i := range detected {
		upstreamCode := upstreamFormForMatchPair(detected[i].MatchPair)
		if upstreamCode != "" {
			affectedIDs, err := s.propagateForwardImpact(ctx, companyID, fy, upstreamCode, detected[i].SummaryText)
			if err == nil {
				detected[i].AffectedFormIDs = affectedIDs
			}
		}
	}

	// 7. Upsert active findings & auto-close resolved findings (closed_fixed), reopen returning ones (reopened)
	opened, closed, err := s.syncFindingsLifecycle(ctx, companyID, fy, detected)
	if err != nil {
		return RunSummary{}, err
	}

	_, _ = s.pool.Exec(ctx, `
		UPDATE reconciliation_runs
		SET status = 'completed', findings_opened = $1, findings_closed = $2, finished_at = NOW()
		WHERE id = $3
	`, opened, closed, runID)

	if s.sse != nil {
		s.sse.Publish(sse.Event{Type: "reconciliation.completed", CompanyID: companyID.String(), EntityID: runID.String()})
	}

	openList, err := s.ListFindings(ctx, companyID, fy, true)
	if err != nil {
		return RunSummary{}, err
	}
	return RunSummary{
		RunID:           runID,
		CompanyID:       companyID,
		FinancialYear:   fy,
		FindingsOpened:  opened,
		FindingsClosed:  closed,
		OpenFindings:    openList,
		LiabilityLedger: ledgerRows,
	}, nil
}

func (s *Service) reconcileBooksVsFiledGSTR1(ctx context.Context, companyID uuid.UUID, fy string, tolerance int64) ([]Finding, error) {
	// Sum Filed GSTR-1 per period_key
	rows, err := s.pool.Query(ctx, `
		SELECT period_key, COALESCE(SUM(taxable_value_paise), 0)::BIGINT, COALESCE(SUM(tax_amount_paise), 0)::BIGINT
		FROM external_filing_records
		WHERE company_id = $1 AND financial_year = $2 AND source_type = 'filed_gstr1'
		GROUP BY period_key
		ORDER BY period_key
	`, companyID, fy)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	type filedAgg struct {
		period  string
		taxable int64
		tax     int64
	}
	var filedList []filedAgg
	for rows.Next() {
		var f filedAgg
		if err := rows.Scan(&f.period, &f.taxable, &f.tax); err != nil {
			return nil, err
		}
		filedList = append(filedList, f)
	}

	var findings []Finding
	for _, f := range filedList {
		var bookTaxable int64
		var voucherIDs []uuid.UUID
		err := s.pool.QueryRow(ctx, `
			SELECT
				COALESCE(SUM(CASE WHEN lower(v.voucher_type) = 'credit note' THEN -e.amount_paise ELSE e.amount_paise END)
					FILTER (WHERE NOT e.is_debit AND (lower(e.ledger_name) LIKE '%sales%' OR lower(e.ledger_name) LIKE '%revenue%') AND lower(e.ledger_name) NOT LIKE '%suspense%'), 0)::BIGINT,
				COALESCE(array_agg(DISTINCT v.id), '{}')
			FROM tally_vouchers v
			JOIN tally_voucher_entries e ON e.voucher_id = v.id AND e.financial_year = v.financial_year
			WHERE v.company_id = $1 AND v.financial_year = $2
			  AND to_char(v.voucher_date, 'YYYY-MM') = $3
			  AND lower(v.voucher_type) IN ('sales', 'credit note', 'journal')
			  AND v.is_cancelled = FALSE AND v.is_optional = FALSE
		`, companyID, fy, f.period).Scan(&bookTaxable, &voucherIDs)
		if err != nil {
			return nil, err
		}

		// Also account for debit adjustments posted directly to Sales ledgers (e.g., CA-approved adjustment journal reducing sales)
		var salesDebitAdj int64
		_ = s.pool.QueryRow(ctx, `
			SELECT COALESCE(SUM(e.amount_paise), 0)::BIGINT
			FROM tally_vouchers v
			JOIN tally_voucher_entries e ON e.voucher_id = v.id AND e.financial_year = v.financial_year
			WHERE v.company_id = $1 AND v.financial_year = $2
			  AND to_char(v.voucher_date, 'YYYY-MM') = $3
			  AND lower(v.voucher_type) = 'journal'
			  AND e.is_debit = TRUE
			  AND (lower(e.ledger_name) LIKE '%sales%' OR lower(e.ledger_name) LIKE '%revenue%')
			  AND lower(e.ledger_name) NOT LIKE '%suspense%'
			  AND v.is_cancelled = FALSE
		`, companyID, fy, f.period).Scan(&salesDebitAdj)
		netBookTaxable := bookTaxable - salesDebitAdj

		diff := netBookTaxable - f.taxable
		absDiff := diff
		if absDiff < 0 {
			absDiff = -absDiff
		}
		if absDiff > tolerance {
			findings = append(findings, Finding{
				CompanyID:        companyID,
				FinancialYear:    fy,
				PeriodKey:        f.period,
				FingerprintHash:  fingerprint("books_vs_gstr1", f.period),
				MatchPair:        "books_vs_gstr1",
				Severity:         "high",
				LeftSourceLabel:  "Tally Books Outward Turnover",
				LeftValuePaise:   netBookTaxable,
				RightSourceLabel: "Filed GSTR-1 Turnover",
				RightValuePaise:  f.taxable,
				DifferencePaise:  diff,
				SummaryText:      fmt.Sprintf("GSTR-1 turnover for %s differs from Tally books by %s; GSTR-3B and GSTR-9 are affected", f.period, formatINRNeutral(diff)),
				SourceVoucherIDs: voucherIDs,
				SuggestedCorrection: map[string]any{
					"push_type":    "adjustment_journal",
					"amount_paise": absDiff,
					"description":  "Adjustment journal to reconcile Sales Accounts with Filed GSTR-1",
				},
			})
		}
	}
	return findings, nil
}

func (s *Service) reconcilePurchasesVsGSTR2B(ctx context.Context, runID, companyID uuid.UUID, fy string, tolerance int64) ([]Finding, error) {
	// Load Tally Purchase vouchers
	type bookInv struct {
		id       uuid.UUID
		period   string
		gstin    string
		invNo    string
		taxPaise int64
	}
	bRows, err := s.pool.Query(ctx, `
		SELECT
			v.id, to_char(v.voucher_date, 'YYYY-MM'),
			COALESCE(v.party_gstin,''), COALESCE(v.invoice_number, v.voucher_number),
			COALESCE(SUM(e.amount_paise) FILTER (WHERE e.is_debit AND (lower(e.ledger_name) LIKE '%input%gst%' OR lower(e.ledger_name) LIKE '%input%igst%' OR lower(e.ledger_name) LIKE '%input%cgst%' OR lower(e.ledger_name) LIKE '%input%sgst%')), 0)::BIGINT
		FROM tally_vouchers v
		JOIN tally_voucher_entries e ON e.voucher_id = v.id AND e.financial_year = v.financial_year
		WHERE v.company_id = $1 AND v.financial_year = $2
		  AND lower(v.voucher_type) = 'purchase'
		  AND v.is_cancelled = FALSE AND v.is_optional = FALSE
		GROUP BY v.id, v.voucher_date, v.party_gstin, v.invoice_number, v.voucher_number
	`, companyID, fy)
	if err != nil {
		return nil, err
	}
	var books []bookInv
	for bRows.Next() {
		var b bookInv
		if err := bRows.Scan(&b.id, &b.period, &b.gstin, &b.invNo, &b.taxPaise); err != nil {
			bRows.Close()
			return nil, err
		}
		books = append(books, b)
	}
	bRows.Close()

	// Load GSTR-2B external records
	type extInv struct {
		id       uuid.UUID
		period   string
		gstin    string
		invNo    string
		taxPaise int64
		taxable  int64
	}
	eRows, err := s.pool.Query(ctx, `
		SELECT id, period_key, COALESCE(counterparty_gstin,''), COALESCE(invoice_number,''), tax_amount_paise, taxable_value_paise
		FROM external_filing_records
		WHERE company_id = $1 AND financial_year = $2 AND source_type = 'gstr2b'
	`, companyID, fy)
	if err != nil {
		return nil, err
	}
	var g2b []extInv
	for eRows.Next() {
		var e extInv
		if err := eRows.Scan(&e.id, &e.period, &e.gstin, &e.invNo, &e.taxPaise, &e.taxable); err != nil {
			eRows.Close()
			return nil, err
		}
		g2b = append(g2b, e)
	}
	eRows.Close()

	if len(g2b) == 0 {
		return nil, nil
	}

	matchedExt := make(map[uuid.UUID]bool)
	matchedBook := make(map[uuid.UUID]bool)
	var findings []Finding

	// Pass 1 (Exact) + Pass 2 (PostgreSQL pg_trgm similarity >= 0.60 on invoice number for same GSTIN)
	for _, b := range books {
		var bestIdx = -1
		var bestSim float32 = 0

		for idx, e := range g2b {
			if matchedExt[e.id] || !strings.EqualFold(b.gstin, e.gstin) {
				continue
			}
			if normalizeInv(b.invNo) == normalizeInv(e.invNo) {
				bestIdx = idx
				bestSim = 1.0
				break
			}
			var sim float32
			_ = s.pool.QueryRow(ctx, `SELECT similarity($1, $2)`, b.invNo, e.invNo).Scan(&sim)
			if sim >= 0.60 && sim > bestSim {
				bestIdx = idx
				bestSim = sim
			}
		}

		if bestIdx >= 0 {
			e := g2b[bestIdx]
			matchedBook[b.id] = true
			matchedExt[e.id] = true
			diff := b.taxPaise - e.taxPaise
			absDiff := diff
			if absDiff < 0 {
				absDiff = -absDiff
			}
			status := "matched"
			if absDiff > tolerance {
				status = "matched_with_diff"
				findings = append(findings, Finding{
					CompanyID:        companyID,
					FinancialYear:    fy,
					PeriodKey:        e.period,
					FingerprintHash:  fingerprint("gstr2b_diff", b.gstin, normalizeInv(e.invNo)),
					MatchPair:        "books_vs_gstr2b",
					Severity:         "medium",
					LeftSourceLabel:  "Tally Purchase ITC (" + b.invNo + ")",
					LeftValuePaise:   b.taxPaise,
					RightSourceLabel: "GSTR-2B ITC (" + e.invNo + ")",
					RightValuePaise:  e.taxPaise,
					DifferencePaise:  diff,
					SummaryText:      fmt.Sprintf("ITC on invoice %s from %s differs between Tally books and GSTR-2B by %s", e.invNo, e.gstin, formatINRNeutral(diff)),
					SourceVoucherIDs: []uuid.UUID{b.id},
				})
			}
			_, _ = s.pool.Exec(ctx, `
				INSERT INTO reconciliation_matches (company_id, financial_year, reconciliation_run_id, match_pair, match_status, left_voucher_id, right_external_id, left_amount_paise, right_amount_paise, diff_paise, similarity_score)
				VALUES ($1,$2,$3,'books_vs_gstr2b',$4,$5,$6,$7,$8,$9,$10)
			`, companyID, fy, runID, status, b.id, e.id, b.taxPaise, e.taxPaise, diff, bestSim)
		}
	}

	// Unmatched Books purchases -> ITC in books not in GSTR-2B (Medium risk)
	for _, b := range books {
		if matchedBook[b.id] || b.taxPaise <= tolerance {
			continue
		}
		_, _ = s.pool.Exec(ctx, `
			INSERT INTO reconciliation_matches (company_id, financial_year, reconciliation_run_id, match_pair, match_status, left_voucher_id, left_amount_paise, right_amount_paise, diff_paise)
			VALUES ($1,$2,$3,'books_vs_gstr2b','left_only',$4,$5,0,$5)
		`, companyID, fy, runID, b.id, b.taxPaise)
		findings = append(findings, Finding{
			CompanyID:        companyID,
			FinancialYear:    fy,
			PeriodKey:        b.period,
			FingerprintHash:  fingerprint("gstr2b_books_only", b.gstin, normalizeInv(b.invNo)),
			MatchPair:        "books_vs_gstr2b",
			Severity:         "medium",
			LeftSourceLabel:  "Tally Purchase ITC (" + b.invNo + ")",
			LeftValuePaise:   b.taxPaise,
			RightSourceLabel: "GSTR-2B ITC",
			RightValuePaise:  0,
			DifferencePaise:  b.taxPaise,
			SummaryText:      fmt.Sprintf("ITC for invoice %s (%s) differs by %s: present in Tally books but not reflected in GSTR-2B", b.invNo, b.gstin, formatINRNeutral(b.taxPaise)),
			SourceVoucherIDs: []uuid.UUID{b.id},
		})
	}

	// Unmatched GSTR-2B invoices -> Missing purchase voucher in books (candidate for Tally push!)
	for _, e := range g2b {
		if matchedExt[e.id] || e.taxPaise <= tolerance {
			continue
		}
		_, _ = s.pool.Exec(ctx, `
			INSERT INTO reconciliation_matches (company_id, financial_year, reconciliation_run_id, match_pair, match_status, right_external_id, left_amount_paise, right_amount_paise, diff_paise)
			VALUES ($1,$2,$3,'books_vs_gstr2b','right_only',$4,0,$5,$6)
		`, companyID, fy, runID, e.id, e.taxPaise, -e.taxPaise)
		findings = append(findings, Finding{
			CompanyID:        companyID,
			FinancialYear:    fy,
			PeriodKey:        e.period,
			FingerprintHash:  fingerprint("gstr2b_portal_only", e.gstin, normalizeInv(e.invNo)),
			MatchPair:        "books_vs_gstr2b",
			Severity:         "medium",
			LeftSourceLabel:  "Tally Purchase Books",
			LeftValuePaise:   0,
			RightSourceLabel: "GSTR-2B Invoice (" + e.invNo + ")",
			RightValuePaise:  e.taxPaise,
			DifferencePaise:  -e.taxPaise,
			SummaryText:      fmt.Sprintf("GSTR-2B invoice %s (%s) differs from Tally books by %s: present in GSTR-2B but not yet booked in Tally", e.invNo, e.gstin, formatINRNeutral(e.taxPaise)),
			SourceVoucherIDs: []uuid.UUID{},
			SuggestedCorrection: map[string]any{
				"push_type":           "missing_voucher",
				"supplier_gstin":      e.gstin,
				"invoice_number":      e.invNo,
				"taxable_value_paise": e.taxable,
				"tax_amount_paise":    e.taxPaise,
			},
		})
	}
	return findings, nil
}

func (s *Service) reconcileTDSVsForm168(ctx context.Context, companyID uuid.UUID, fy string, tolerance int64) ([]Finding, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT period_key, COALESCE(counterparty_pan,''), COALESCE(SUM(tax_amount_paise), 0)::BIGINT
		FROM external_filing_records
		WHERE company_id = $1 AND financial_year = $2 AND source_type IN ('form_168', 'filed_tds')
		GROUP BY period_key, counterparty_pan
	`, companyID, fy)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	type extTDS struct {
		period string
		pan    string
		tds    int64
	}
	var list []extTDS
	for rows.Next() {
		var x extTDS
		if err := rows.Scan(&x.period, &x.pan, &x.tds); err != nil {
			return nil, err
		}
		list = append(list, x)
	}

	var findings []Finding
	for _, x := range list {
		var bookTDS int64
		var vIDs []uuid.UUID
		_ = s.pool.QueryRow(ctx, `
			SELECT
				COALESCE(SUM(e.amount_paise) FILTER (WHERE NOT e.is_debit AND lower(e.ledger_name) LIKE '%tds%'), 0)::BIGINT,
				COALESCE(array_agg(DISTINCT v.id), '{}')
			FROM tally_vouchers v
			JOIN tally_voucher_entries e ON e.voucher_id = v.id AND e.financial_year = v.financial_year
			WHERE v.company_id = $1 AND v.financial_year = $2
			  AND upper(COALESCE(v.party_pan,'')) = upper($3)
			  AND v.is_cancelled = FALSE AND v.is_optional = FALSE
		`, companyID, fy, x.pan).Scan(&bookTDS, &vIDs)

		diff := bookTDS - x.tds
		absDiff := diff
		if absDiff < 0 {
			absDiff = -absDiff
		}
		if absDiff > tolerance {
			findings = append(findings, Finding{
				CompanyID:        companyID,
				FinancialYear:    fy,
				PeriodKey:        x.period,
				FingerprintHash:  fingerprint("books_vs_form168", x.period, x.pan),
				MatchPair:        "books_vs_form168",
				Severity:         "medium",
				LeftSourceLabel:  "Tally TDS Books (" + x.pan + ")",
				LeftValuePaise:   bookTDS,
				RightSourceLabel: "Form 168 / Filed TDS (" + x.pan + ")",
				RightValuePaise:  x.tds,
				DifferencePaise:  diff,
				SummaryText:      fmt.Sprintf("TDS for PAN %s (%s) differs between Tally books and Form 168 by %s", x.pan, x.period, formatINRNeutral(diff)),
				SourceVoucherIDs: vIDs,
			})
		}
	}
	return findings, nil
}

func (s *Service) reconcileTBVsAnnual(ctx context.Context, companyID uuid.UUID, fy string, tolerance int64) ([]Finding, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT source_type, period_key, taxable_value_paise, tax_amount_paise, COALESCE(source_page_number, 1), COALESCE(payload_jsonb, '{}'::jsonb)
		FROM external_filing_records
		WHERE company_id = $1 AND financial_year = $2 AND source_type IN ('form_26_3cd', 'form_66_29b', 'itr_6')
	`, companyID, fy)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	type annRec struct {
		sourceType string
		periodKey  string
		turnover   int64
		taxPayable int64
		page       int
		netProfit  int64
	}
	var recs []annRec
	for rows.Next() {
		var r annRec
		var payloadRaw []byte
		if err := rows.Scan(&r.sourceType, &r.periodKey, &r.turnover, &r.taxPayable, &r.page, &payloadRaw); err != nil {
			return nil, err
		}
		var p map[string]any
		if json.Unmarshal(payloadRaw, &p) == nil {
			if np, ok := p["net_profit_paise"].(float64); ok {
				r.netProfit = int64(np)
			}
		}
		recs = append(recs, r)
	}
	if len(recs) == 0 {
		return nil, nil
	}

	// Read Tally Balance Sheet / TB snapshot revenue & net profit
	var bsRaw []byte
	var tbTurnover, tbNetProfit int64
	if err := s.pool.QueryRow(ctx, `
		SELECT lines_jsonb FROM tally_financial_snapshots
		WHERE company_id = $1 AND financial_year = $2 AND snapshot_type = 'balance_sheet'
		ORDER BY captured_at DESC LIMIT 1
	`, companyID, fy).Scan(&bsRaw); err == nil {
		var bs map[string]any
		if json.Unmarshal(bsRaw, &bs) == nil {
			if rev, ok := bs["revenue_paise"].(float64); ok {
				tbTurnover = int64(rev)
			}
			if np, ok := bs["net_profit_paise"].(float64); ok {
				tbNetProfit = int64(np)
			}
		}
	}

	var findings []Finding
	for _, r := range recs {
		if r.turnover > 0 {
			diff := tbTurnover - r.turnover
			absDiff := diff
			if absDiff < 0 {
				absDiff = -absDiff
			}
			if absDiff > tolerance {
				findings = append(findings, Finding{
					CompanyID:        companyID,
					FinancialYear:    fy,
					PeriodKey:        r.periodKey,
					FingerprintHash:  fingerprint("tb_vs_annual_turnover", r.sourceType, r.periodKey),
					MatchPair:        "tb_vs_annual",
					Severity:         "high",
					LeftSourceLabel:  "Tally Trial Balance Turnover (" + fy + ")",
					LeftValuePaise:   tbTurnover,
					RightSourceLabel: fmt.Sprintf("%s Turnover (p.%d)", strings.ToUpper(r.sourceType), r.page),
					RightValuePaise:  r.turnover,
					DifferencePaise:  diff,
					SummaryText:      fmt.Sprintf("Tally Trial Balance turnover differs from %s (page %d) by %s", strings.ToUpper(r.sourceType), r.page, formatINRNeutral(diff)),
					SourceVoucherIDs: []uuid.UUID{},
				})
			}
		}
		if r.netProfit != 0 {
			diff := tbNetProfit - r.netProfit
			absDiff := diff
			if absDiff < 0 {
				absDiff = -absDiff
			}
			if absDiff > tolerance {
				findings = append(findings, Finding{
					CompanyID:        companyID,
					FinancialYear:    fy,
					PeriodKey:        r.periodKey,
					FingerprintHash:  fingerprint("tb_vs_annual_profit", r.sourceType, r.periodKey),
					MatchPair:        "tb_vs_annual",
					Severity:         "medium",
					LeftSourceLabel:  "Tally Trial Balance Net Profit (" + fy + ")",
					LeftValuePaise:   tbNetProfit,
					RightSourceLabel: fmt.Sprintf("%s Net/Book Profit (p.%d)", strings.ToUpper(r.sourceType), r.page),
					RightValuePaise:  r.netProfit,
					DifferencePaise:  diff,
					SummaryText:      fmt.Sprintf("Tally Trial Balance net profit differs from %s (page %d) by %s", strings.ToUpper(r.sourceType), r.page, formatINRNeutral(diff)),
					SourceVoucherIDs: []uuid.UUID{},
				})
			}
		}
	}
	return findings, nil
}

// runBackwardProvenanceCheck traces prepared form totals back to source_voucher_ids and flags drift.
func (s *Service) runBackwardProvenanceCheck(ctx context.Context, companyID uuid.UUID, fy string, tolerance int64) ([]Finding, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT pf.id, pf.form_code, pf.period_key, f.field_key, COALESCE(f.value_paise, 0), f.source_voucher_ids
		FROM prepared_forms pf
		JOIN prepared_form_fields f ON f.prepared_form_id = pf.id
		WHERE pf.company_id = $1 AND pf.financial_year = $2
		  AND f.field_key = 'GSTR1.total_turnover'
		  AND array_length(f.source_voucher_ids, 1) > 0
	`, companyID, fy)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var findings []Finding
	for rows.Next() {
		var pfID uuid.UUID
		var formCode, periodKey, fieldKey string
		var storedVal int64
		var vIDs []uuid.UUID
		if err := rows.Scan(&pfID, &formCode, &periodKey, &fieldKey, &storedVal, &vIDs); err != nil {
			return nil, err
		}
		var liveVal int64
		_ = s.pool.QueryRow(ctx, `
			SELECT COALESCE(SUM(e.amount_paise) FILTER (WHERE NOT e.is_debit AND (lower(e.ledger_name) LIKE '%sales%' OR lower(e.ledger_name) LIKE '%revenue%')), 0)::BIGINT
			FROM tally_vouchers v
			JOIN tally_voucher_entries e ON e.voucher_id = v.id AND e.financial_year = v.financial_year
			WHERE v.company_id = $1 AND v.financial_year = $2 AND v.id = ANY($3) AND v.is_cancelled = FALSE
		`, companyID, fy, vIDs).Scan(&liveVal)

		diff := liveVal - storedVal
		absDiff := diff
		if absDiff < 0 {
			absDiff = -absDiff
		}
		if absDiff > tolerance {
			findings = append(findings, Finding{
				CompanyID:        companyID,
				FinancialYear:    fy,
				PeriodKey:        periodKey,
				FingerprintHash:  fingerprint("backward_drift", pfID.String(), fieldKey),
				MatchPair:        "backward_provenance",
				Severity:         "high",
				LeftSourceLabel:  "Current Tally Source Vouchers",
				LeftValuePaise:   liveVal,
				RightSourceLabel: fmt.Sprintf("Prepared %s (%s)", formCode, fieldKey),
				RightValuePaise:  storedVal,
				DifferencePaise:  diff,
				SummaryText:      fmt.Sprintf("Prepared %s (%s) differs from live Tally source vouchers by %s after subsequent voucher modification", formCode, periodKey, formatINRNeutral(diff)),
				SourceVoucherIDs: vIDs,
				AffectedFormIDs:  []uuid.UUID{pfID},
			})
		}
	}
	return findings, nil
}

// propagateForwardImpact runs BFS on form_dependencies and marks all downstream prepared_forms impacted.
func (s *Service) propagateForwardImpact(ctx context.Context, companyID uuid.UUID, fy, upstreamFormCode, reason string) ([]uuid.UUID, error) {
	rows, err := s.pool.Query(ctx, `SELECT upstream_form_code, downstream_form_code FROM form_dependencies`)
	if err != nil {
		return nil, err
	}
	adj := make(map[string][]string)
	for rows.Next() {
		var u, d string
		if err := rows.Scan(&u, &d); err == nil {
			adj[u] = append(adj[u], d)
		}
	}
	rows.Close()

	visited := map[string]bool{upstreamFormCode: true}
	queue := []string{upstreamFormCode}
	var downstreamCodes []string
	for len(queue) > 0 {
		curr := queue[0]
		queue = queue[1:]
		for _, nxt := range adj[curr] {
			if !visited[nxt] {
				visited[nxt] = true
				downstreamCodes = append(downstreamCodes, nxt)
				queue = append(queue, nxt)
			}
		}
	}
	if len(downstreamCodes) == 0 {
		return []uuid.UUID{}, nil
	}

	var affectedIDs []uuid.UUID
	fRows, err := s.pool.Query(ctx, `
		UPDATE prepared_forms
		SET is_impacted = TRUE, impact_reason = $1, updated_at = NOW()
		WHERE company_id = $2 AND financial_year = $3 AND form_code = ANY($4)
		RETURNING id
	`, reason, companyID, fy, downstreamCodes)
	if err != nil {
		return nil, err
	}
	defer fRows.Close()
	for fRows.Next() {
		var id uuid.UUID
		if err := fRows.Scan(&id); err == nil {
			affectedIDs = append(affectedIDs, id)
		}
	}
	return affectedIDs, nil
}

func (s *Service) syncFindingsLifecycle(ctx context.Context, companyID uuid.UUID, fy string, detected []Finding) (int, int, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	activeHashes := make([]string, 0, len(detected))
	opened := 0

	for _, f := range detected {
		activeHashes = append(activeHashes, f.FingerprintHash)
		corrJSON, _ := json.Marshal(f.SuggestedCorrection)
		vIDs := f.SourceVoucherIDs
		if vIDs == nil {
			vIDs = []uuid.UUID{}
		}
		afIDs := f.AffectedFormIDs
		if afIDs == nil {
			afIDs = []uuid.UUID{}
		}

		var existingID uuid.UUID
		var existingStatus string
		err := tx.QueryRow(ctx, `
			SELECT id, status::text FROM reconciliation_findings
			WHERE company_id = $1 AND financial_year = $2 AND fingerprint_hash = $3
		`, companyID, fy, f.FingerprintHash).Scan(&existingID, &existingStatus)

		if err == pgx.ErrNoRows {
			var newID uuid.UUID
			if err := tx.QueryRow(ctx, `
				INSERT INTO reconciliation_findings (
					company_id, financial_year, period_key, fingerprint_hash, match_pair, severity, status,
					left_source_label, left_value_paise, right_source_label, right_value_paise, difference_paise,
					summary_text, source_voucher_ids, affected_form_ids, suggested_correction_jsonb
				) VALUES ($1,$2,$3,$4,$5,$6::risk_severity_enum,'open',$7,$8,$9,$10,$11,$12,$13,$14,$15)
				RETURNING id
			`,
				companyID, fy, f.PeriodKey, f.FingerprintHash, f.MatchPair, f.Severity,
				f.LeftSourceLabel, f.LeftValuePaise, f.RightSourceLabel, f.RightValuePaise, f.DifferencePaise,
				f.SummaryText, vIDs, afIDs, corrJSON,
			).Scan(&newID); err != nil {
				return 0, 0, err
			}
			_, _ = tx.Exec(ctx, `
				INSERT INTO review_queue_items (company_id, financial_year, item_type, reference_id, severity, title, status)
				VALUES ($1,$2,'reconciliation_finding',$3,$4::risk_severity_enum,$5,'open')
			`, companyID, fy, newID, f.Severity, f.SummaryText)
			opened++
		} else if err == nil {
			newStatus := existingStatus
			if existingStatus == "closed_fixed" {
				newStatus = "reopened"
				opened++
				_, _ = tx.Exec(ctx, `
					INSERT INTO review_queue_items (company_id, financial_year, item_type, reference_id, severity, title, status)
					VALUES ($1,$2,'reconciliation_finding',$3,$4::risk_severity_enum,$5,'open')
				`, companyID, fy, existingID, f.Severity, "[Reopened] "+f.SummaryText)
			}
			if _, err := tx.Exec(ctx, `
				UPDATE reconciliation_findings
				SET status = $1::finding_status_enum, left_value_paise = $2, right_value_paise = $3,
				    difference_paise = $4, summary_text = $5, affected_form_ids = $6, updated_at = NOW()
				WHERE id = $7
			`, newStatus, f.LeftValuePaise, f.RightValuePaise, f.DifferencePaise, f.SummaryText, afIDs, existingID); err != nil {
				return 0, 0, err
			}
		} else {
			return 0, 0, err
		}
	}

	// Auto-close any open/reopened findings that no longer exist in this clean re-run
	var closedIDs []uuid.UUID
	var cRows pgx.Rows
	if len(activeHashes) == 0 {
		cRows, err = tx.Query(ctx, `
			UPDATE reconciliation_findings
			SET status = 'closed_fixed', resolved_at = NOW(), resolution_reason = 'Resolved on reconciliation re-run', updated_at = NOW()
			WHERE company_id = $1 AND financial_year = $2 AND status IN ('open', 'reopened')
			RETURNING id
		`, companyID, fy)
	} else {
		cRows, err = tx.Query(ctx, `
			UPDATE reconciliation_findings
			SET status = 'closed_fixed', resolved_at = NOW(), resolution_reason = 'Resolved on reconciliation re-run', updated_at = NOW()
			WHERE company_id = $1 AND financial_year = $2 AND status IN ('open', 'reopened')
			  AND NOT (fingerprint_hash = ANY($3))
			RETURNING id
		`, companyID, fy, activeHashes)
	}
	if err != nil {
		return 0, 0, err
	}
	for cRows.Next() {
		var id uuid.UUID
		if err := cRows.Scan(&id); err == nil {
			closedIDs = append(closedIDs, id)
		}
	}
	cRows.Close()

	if len(closedIDs) > 0 {
		_, _ = tx.Exec(ctx, `
			UPDATE review_queue_items
			SET status = 'resolved', resolved_at = NOW()
			WHERE item_type = 'reconciliation_finding' AND reference_id = ANY($1) AND status <> 'resolved'
		`, closedIDs)
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, 0, err
	}
	return opened, len(closedIDs), nil
}

func (s *Service) ListFindings(ctx context.Context, companyID uuid.UUID, fy string, openOnly bool) ([]Finding, error) {
	query := `
		SELECT id, company_id, financial_year, period_key, fingerprint_hash, match_pair, severity::text, status::text,
		       left_source_label, left_value_paise, right_source_label, right_value_paise, difference_paise,
		       summary_text, source_voucher_ids, affected_form_ids, COALESCE(suggested_correction_jsonb, '{}'::jsonb)
		FROM reconciliation_findings
		WHERE company_id = $1 AND financial_year = $2
	`
	if openOnly {
		query += ` AND status IN ('open', 'client_queried', 'reopened')`
	}
	query += ` ORDER BY CASE severity WHEN 'high' THEN 1 WHEN 'medium' THEN 2 ELSE 3 END, created_at DESC`

	rows, err := s.pool.Query(ctx, query, companyID, fy)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Finding{}
	for rows.Next() {
		var f Finding
		var corrRaw []byte
		if err := rows.Scan(
			&f.ID, &f.CompanyID, &f.FinancialYear, &f.PeriodKey, &f.FingerprintHash, &f.MatchPair, &f.Severity, &f.Status,
			&f.LeftSourceLabel, &f.LeftValuePaise, &f.RightSourceLabel, &f.RightValuePaise, &f.DifferencePaise,
			&f.SummaryText, &f.SourceVoucherIDs, &f.AffectedFormIDs, &corrRaw,
		); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(corrRaw, &f.SuggestedCorrection)
		out = append(out, f)
	}
	return out, rows.Err()
}

func (s *Service) GetLiabilityLedger(ctx context.Context, companyID uuid.UUID, fy string) ([]LiabilityRow, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT tax_head, sub_key, period_key, opening_shortfall_paise, current_due_paise,
		       total_expected_paise, paid_paise, closing_outstanding_paise, interest_paise
		FROM tax_liability_ledger
		WHERE company_id = $1 AND financial_year = $2
		ORDER BY tax_head, period_key
	`, companyID, fy)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []LiabilityRow{}
	for rows.Next() {
		var r LiabilityRow
		if err := rows.Scan(
			&r.TaxHead, &r.SubKey, &r.PeriodKey, &r.OpeningShortfallPaise, &r.CurrentDuePaise,
			&r.TotalExpectedPaise, &r.PaidPaise, &r.ClosingOutstandingPaise, &r.InterestPaise,
		); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func upstreamFormForMatchPair(pair string) string {
	switch pair {
	case "books_vs_gstr1":
		return "GSTR_1"
	case "books_vs_gstr2b":
		return "GSTR_3B"
	case "books_vs_form168":
		return "TDS_RES_Q"
	case "tb_vs_annual":
		return "TAX_AUDIT"
	default:
		return ""
	}
}

func normalizeInv(s string) string {
	cleaned := strings.ToUpper(strings.TrimSpace(s))
	cleaned = strings.ReplaceAll(cleaned, " ", "")
	cleaned = strings.ReplaceAll(cleaned, "-", "")
	cleaned = strings.ReplaceAll(cleaned, "/", "")
	return cleaned
}
