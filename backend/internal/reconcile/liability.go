package reconcile

import (
	"context"
	"sort"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"
)

type LiabilityPeriodInput struct {
	PeriodKey       string
	CurrentDuePaise int64
	PaidPaise       int64
}

type LiabilityRow struct {
	TaxHead                 string `json:"tax_head"`
	SubKey                  string `json:"sub_key"`
	PeriodKey               string `json:"period_key"`
	OpeningShortfallPaise   int64  `json:"opening_shortfall_paise"`
	CurrentDuePaise         int64  `json:"current_due_paise"`
	TotalExpectedPaise      int64  `json:"total_expected_paise"`
	PaidPaise               int64  `json:"paid_paise"`
	ClosingOutstandingPaise int64  `json:"closing_outstanding_paise"`
	InterestPaise           int64  `json:"interest_paise"`
}

// ComputeRollingLiability deterministically rolls any monthly shortfall forward into the next month
// and calculates statutory interest using shopspring/decimal rounded to exact int64 paise.
// Invariant example: ₹100 due, ₹80 paid -> ₹20 outstanding -> ₹120 expected next month (if next due is ₹100).
func ComputeRollingLiability(taxHead, subKey string, periods []LiabilityPeriodInput) []LiabilityRow {
	sorted := make([]LiabilityPeriodInput, len(periods))
	copy(sorted, periods)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].PeriodKey < sorted[j].PeriodKey })

	// Monthly statutory interest rates:
	// GST Sec 50: 18% p.a. = 1.5% / month
	// TDS Sec 201(1A): 1.5% / month
	// EPF / ESIC: 12% p.a. = 1.0% / month
	monthlyRate := decimal.NewFromFloat(0.015)
	if taxHead == "EPF" || taxHead == "ESIC" {
		monthlyRate = decimal.NewFromFloat(0.01)
	}

	var out []LiabilityRow
	var carry int64
	for _, p := range sorted {
		expected := carry + p.CurrentDuePaise
		outstanding := expected - p.PaidPaise
		if outstanding < 0 {
			outstanding = 0
		}
		var interest int64
		if outstanding > 0 {
			interest = decimal.NewFromInt(outstanding).Mul(monthlyRate).Round(0).IntPart()
		}
		out = append(out, LiabilityRow{
			TaxHead:                 taxHead,
			SubKey:                  subKey,
			PeriodKey:               p.PeriodKey,
			OpeningShortfallPaise:   carry,
			CurrentDuePaise:         p.CurrentDuePaise,
			TotalExpectedPaise:      expected,
			PaidPaise:               p.PaidPaise,
			ClosingOutstandingPaise: outstanding,
			InterestPaise:           interest,
		})
		carry = outstanding
	}
	return out
}

// RefreshLiabilityLedger aggregates monthly GST and TDS due vs paid directly from Tally vouchers,
// computes rolling shortfall carry-forward, and persists rows into tax_liability_ledger.
func RefreshLiabilityLedger(ctx context.Context, pool *pgxpool.Pool, companyID uuid.UUID, fy string) ([]LiabilityRow, error) {
	// Aggregate GST Output Tax due (Credit on Output GST ledgers) minus GST Input ITC / GST Cash Challan Paid (Debit on Output GST / GST Payment)
	heads := []struct {
		taxHead string
		dueSQL  string
		paidSQL string
	}{
		{
			taxHead: "GST",
			dueSQL: `
				SELECT to_char(v.voucher_date, 'YYYY-MM') AS pk,
				       COALESCE(SUM(e.amount_paise) FILTER (WHERE NOT e.is_debit AND lower(e.ledger_name) LIKE '%output%' AND (lower(e.ledger_name) LIKE '%gst%' OR lower(e.ledger_name) LIKE '%igst%' OR lower(e.ledger_name) LIKE '%cgst%' OR lower(e.ledger_name) LIKE '%sgst%')), 0)::BIGINT AS due,
				       COALESCE(SUM(e.amount_paise) FILTER (WHERE e.is_debit AND (lower(e.ledger_name) LIKE '%output%gst%' OR lower(e.ledger_name) LIKE '%output%igst%' OR lower(e.ledger_name) LIKE '%output%cgst%' OR lower(e.ledger_name) LIKE '%output%sgst%' OR lower(e.ledger_name) LIKE '%gst payable%' OR lower(e.ledger_name) LIKE '%electronic cash%')), 0)::BIGINT AS paid
				FROM tally_vouchers v
				JOIN tally_voucher_entries e ON e.voucher_id = v.id AND e.financial_year = v.financial_year
				WHERE v.company_id = $1 AND v.financial_year = $2 AND v.is_cancelled = FALSE AND v.is_optional = FALSE
				GROUP BY pk
				ORDER BY pk
			`,
		},
		{
			taxHead: "TDS",
			dueSQL: `
				SELECT to_char(v.voucher_date, 'YYYY-MM') AS pk,
				       COALESCE(SUM(e.amount_paise) FILTER (WHERE NOT e.is_debit AND lower(e.ledger_name) LIKE '%tds%'), 0)::BIGINT AS due,
				       COALESCE(SUM(e.amount_paise) FILTER (WHERE e.is_debit AND lower(e.ledger_name) LIKE '%tds%'), 0)::BIGINT AS paid
				FROM tally_vouchers v
				JOIN tally_voucher_entries e ON e.voucher_id = v.id AND e.financial_year = v.financial_year
				WHERE v.company_id = $1 AND v.financial_year = $2 AND v.is_cancelled = FALSE AND v.is_optional = FALSE
				GROUP BY pk
				ORDER BY pk
			`,
		},
	}

	var allRows []LiabilityRow
	for _, h := range heads {
		rows, err := pool.Query(ctx, h.dueSQL, companyID, fy)
		if err != nil {
			return nil, err
		}
		var inputs []LiabilityPeriodInput
		for rows.Next() {
			var pk string
			var due, paid int64
			if err := rows.Scan(&pk, &due, &paid); err != nil {
				rows.Close()
				return nil, err
			}
			if due == 0 && paid == 0 {
				continue
			}
			inputs = append(inputs, LiabilityPeriodInput{PeriodKey: pk, CurrentDuePaise: due, PaidPaise: paid})
		}
		rows.Close()

		computed := ComputeRollingLiability(h.taxHead, "COMPANY", inputs)
		for _, r := range computed {
			if _, err := pool.Exec(ctx, `
				INSERT INTO tax_liability_ledger (
					company_id, financial_year, tax_head, sub_key, period_key,
					opening_shortfall_paise, current_due_paise, paid_paise, closing_outstanding_paise, interest_paise, updated_at
				) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,NOW())
				ON CONFLICT (company_id, financial_year, tax_head, sub_key, period_key)
				DO UPDATE SET
					opening_shortfall_paise = EXCLUDED.opening_shortfall_paise,
					current_due_paise = EXCLUDED.current_due_paise,
					paid_paise = EXCLUDED.paid_paise,
					closing_outstanding_paise = EXCLUDED.closing_outstanding_paise,
					interest_paise = EXCLUDED.interest_paise,
					updated_at = NOW()
			`, companyID, fy, r.TaxHead, r.SubKey, r.PeriodKey, r.OpeningShortfallPaise, r.CurrentDuePaise, r.PaidPaise, r.ClosingOutstandingPaise, r.InterestPaise); err != nil {
				return nil, err
			}
		}
		allRows = append(allRows, computed...)
	}
	return allRows, nil
}
