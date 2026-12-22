-- +goose Up
-- +goose StatementBegin

-- 1. Real-Time View: Due-Date Calendar & Overdue List with deterministic statutory late-fee estimate
CREATE OR REPLACE VIEW vw_report_due_calendar AS
SELECT
    co.id AS obligation_id,
    co.company_id,
    c.legal_name AS company_name,
    c.assigned_trainee_id,
    co.financial_year,
    co.form_code,
    CASE WHEN co.financial_year = '2025-26' THEN fd.label_fy_2025_26 ELSE fd.label_fy_2026_27 END AS form_label,
    fd.tax_domain,
    co.scope_key,
    co.period_key,
    co.effective_due_date,
    co.status::text AS status,
    co.is_backlog,
    GREATEST(0, (CURRENT_DATE - co.effective_due_date))::INT AS days_overdue,
    CASE
        WHEN co.status = 'filed' OR co.effective_due_date >= CURRENT_DATE THEN 0::BIGINT
        WHEN fd.tax_domain = 'GST' THEN LEAST(500000, GREATEST(0, CURRENT_DATE - co.effective_due_date) * 5000)::BIGINT   -- ₹50/day capped ₹5,000
        WHEN fd.tax_domain IN ('TDS', 'TCS') THEN (GREATEST(0, CURRENT_DATE - co.effective_due_date) * 20000)::BIGINT    -- Sec 234E ₹200/day
        WHEN fd.tax_domain = 'MCA' THEN (GREATEST(0, CURRENT_DATE - co.effective_due_date) * 10000)::BIGINT              -- MCA ₹100/day
        ELSE 0::BIGINT
    END AS estimated_late_fee_paise
FROM compliance_obligations co
JOIN companies c ON c.id = co.company_id
JOIN form_definitions fd ON fd.form_code = co.form_code;

-- 2. Real-Time View: Multi-Year Filing History with Acknowledgement Numbers
CREATE OR REPLACE VIEW vw_report_filing_history AS
SELECT
    co.id AS obligation_id,
    co.company_id,
    c.legal_name AS company_name,
    c.assigned_trainee_id,
    co.financial_year,
    co.form_code,
    CASE WHEN co.financial_year = '2025-26' THEN fd.label_fy_2025_26 ELSE fd.label_fy_2026_27 END AS form_label,
    fd.tax_domain,
    co.scope_key,
    co.period_key,
    co.effective_due_date,
    co.filed_date,
    COALESCE(co.acknowledgement_number, '') AS acknowledgement_number
FROM compliance_obligations co
JOIN companies c ON c.id = co.company_id
JOIN form_definitions fd ON fd.form_code = co.form_code
WHERE co.status = 'filed';

-- 3. Materialized View: GST ITC Report (Books vs GSTR-2B matched / missing / excess)
CREATE MATERIALIZED VIEW mv_report_gst_itc AS
SELECT
    company_id,
    financial_year,
    match_status,
    COUNT(*)::BIGINT AS invoice_count,
    COALESCE(SUM(left_amount_paise), 0)::BIGINT AS books_itc_paise,
    COALESCE(SUM(right_amount_paise), 0)::BIGINT AS gstr2b_itc_paise,
    COALESCE(SUM(diff_paise), 0)::BIGINT AS diff_paise
FROM reconciliation_matches
WHERE match_pair = 'books_vs_gstr2b'
GROUP BY company_id, financial_year, match_status;

CREATE UNIQUE INDEX idx_mv_gst_itc ON mv_report_gst_itc(company_id, financial_year, match_status);

-- 4. Materialized View: TDS Credit Report (Books vs Form 168 / Filed TDS)
CREATE MATERIALIZED VIEW mv_report_tds_credit AS
SELECT
    company_id,
    financial_year,
    period_key,
    COUNT(*)::BIGINT AS entry_count,
    COALESCE(SUM(left_value_paise), 0)::BIGINT AS books_tds_paise,
    COALESCE(SUM(right_value_paise), 0)::BIGINT AS form168_tds_paise,
    COALESCE(SUM(difference_paise), 0)::BIGINT AS diff_paise
FROM reconciliation_findings
WHERE match_pair = 'books_vs_form168'
GROUP BY company_id, financial_year, period_key;

CREATE UNIQUE INDEX idx_mv_tds_credit ON mv_report_tds_credit(company_id, financial_year, period_key);

-- 5. Materialized View: Client Risk Trend over Months
CREATE MATERIALIZED VIEW mv_report_client_risk_trend AS
SELECT
    h.company_id,
    c.legal_name AS company_name,
    h.financial_year,
    h.snapshot_month,
    h.risk_score,
    h.high_count,
    h.overdue_count
FROM company_risk_score_history h
JOIN companies c ON c.id = h.company_id;

CREATE UNIQUE INDEX idx_mv_client_risk_trend ON mv_report_client_risk_trend(company_id, financial_year, snapshot_month);

-- 6. Materialized View: Monthly MIS (Sales, Purchases, Expenses, Net Margin from Tally Vouchers)
CREATE MATERIALIZED VIEW mv_report_monthly_mis AS
SELECT
    v.company_id,
    v.financial_year,
    to_char(v.voucher_date, 'YYYY-MM') AS period_key,
    COALESCE(SUM(e.amount_paise) FILTER (WHERE NOT e.is_debit AND (lower(e.ledger_name) LIKE '%sales%' OR lower(e.ledger_name) LIKE '%revenue%') AND lower(e.ledger_name) NOT LIKE '%suspense%'), 0)::BIGINT AS revenue_paise,
    COALESCE(SUM(e.amount_paise) FILTER (WHERE e.is_debit AND (lower(e.ledger_name) LIKE '%purchase%' OR lower(e.ledger_name) LIKE '%cost%')), 0)::BIGINT AS direct_cost_paise,
    COALESCE(SUM(e.amount_paise) FILTER (WHERE e.is_debit AND (lower(e.ledger_name) LIKE '%salary%' OR lower(e.ledger_name) LIKE '%fees%' OR lower(e.ledger_name) LIKE '%rent%' OR lower(e.ledger_name) LIKE '%expense%')), 0)::BIGINT AS operating_expense_paise
FROM tally_vouchers v
JOIN tally_voucher_entries e ON e.voucher_id = v.id AND e.financial_year = v.financial_year
WHERE v.is_cancelled = FALSE AND v.is_optional = FALSE
GROUP BY v.company_id, v.financial_year, to_char(v.voucher_date, 'YYYY-MM');

CREATE UNIQUE INDEX idx_mv_monthly_mis ON mv_report_monthly_mis(company_id, financial_year, period_key);

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP MATERIALIZED VIEW IF EXISTS mv_report_monthly_mis;
DROP MATERIALIZED VIEW IF EXISTS mv_report_client_risk_trend;
DROP MATERIALIZED VIEW IF EXISTS mv_report_tds_credit;
DROP MATERIALIZED VIEW IF EXISTS mv_report_gst_itc;
DROP VIEW IF EXISTS vw_report_filing_history;
DROP VIEW IF EXISTS vw_report_due_calendar;
-- +goose StatementEnd
