-- +goose Up
-- +goose StatementBegin

-- 1. Seed Form Dependency DAG for Spec 2 forward propagation & Spec 3 React Flow visualization
INSERT INTO form_dependencies (upstream_form_code, downstream_form_code, dependency_reason) VALUES
('GSTR_1',      'GSTR_3B',      'Outward supply turnover and tax liability flow from GSTR-1 into GSTR-3B Table 3.1'),
('GSTR_3B',     'GSTR_9',       'Monthly/quarterly GSTR-3B summaries aggregate into annual GSTR-9'),
('GSTR_1',      'GSTR_9',       'Annual outward supplies in GSTR-9 reconcile against GSTR-1'),
('GSTR_9',      'GSTR_9C',      'GSTR-9C reconciles audited financial statements against GSTR-9'),
('TDS_CHALLAN', 'TDS_SAL_Q',    'Deposited TDS challans map to quarterly salary TDS return (Form 138 / 24Q)'),
('TDS_CHALLAN', 'TDS_RES_Q',    'Deposited TDS challans map to quarterly resident TDS return (Form 140 / 26Q)'),
('TDS_CHALLAN', 'TDS_NRI_Q',    'Deposited TDS challans map to quarterly non-resident TDS return (Form 144 / 27Q)'),
('TDS_SAL_Q',   'TDS_SAL_CERT', 'Quarterly salary TDS returns generate annual Form 130 / Form 16'),
('TDS_RES_Q',   'TDS_RES_CERT', 'Quarterly resident TDS returns generate Form 131 / Form 16A'),
('TDS_RES_Q',   'TAX_AUDIT',    'Clause 34 of Tax Audit (Form 26 / 3CD) verifies TDS deductions and filings'),
('TAX_AUDIT',   'ITR_6',        'Tax Audit disallowances and schedules feed directly into ITR-6'),
('MAT_REPORT',  'ITR_6',        'MAT computation (Form 66 / 29B) feeds Schedule MAT of ITR-6'),
('ITR_6',       'AOC_4',        'Income tax provision and deferred tax reconcile with audited financials in AOC-4')
ON CONFLICT (upstream_form_code, downstream_form_code) DO NOTHING;

-- 2. Seed common global Tally ledger label aliases (company_id IS NULL)
INSERT INTO label_aliases (company_id, raw_label, canonical_field, source, confidence_bps) VALUES
(NULL, 'Sales Accounts',       'revenue_sales',         'seed', 10000),
(NULL, 'Domestic Sales',       'revenue_sales',         'seed', 10000),
(NULL, 'Export Sales',         'revenue_export_sales',  'seed', 10000),
(NULL, 'Purchase Accounts',    'expense_purchase',      'seed', 10000),
(NULL, 'Output CGST',          'gst_output_cgst',       'seed', 10000),
(NULL, 'Output SGST',          'gst_output_sgst',       'seed', 10000),
(NULL, 'Output IGST',          'gst_output_igst',       'seed', 10000),
(NULL, 'Input CGST',           'gst_input_cgst',        'seed', 10000),
(NULL, 'Input SGST',           'gst_input_sgst',        'seed', 10000),
(NULL, 'Input IGST',           'gst_input_igst',        'seed', 10000),
(NULL, 'TDS Payable',          'tds_payable',           'seed', 10000),
(NULL, 'TDS Payable 194C',     'tds_payable_194c',      'seed', 10000),
(NULL, 'TDS Payable 194J',     'tds_payable_194j',      'seed', 10000),
(NULL, 'TDS Payable 194I',     'tds_payable_194i',      'seed', 10000),
(NULL, 'TDS Payable 192',      'tds_payable_192',       'seed', 10000),
(NULL, 'Salary Expense',       'payroll_salary_expense','seed', 10000),
(NULL, 'EPF Payable',          'epf_payable',           'seed', 10000),
(NULL, 'ESIC Payable',         'esic_payable',          'seed', 10000)
ON CONFLICT DO NOTHING;

-- 3. Web-mode Tally Connector job queue (for Windows connector relay over HTTPS)
CREATE TABLE IF NOT EXISTS tally_connector_jobs (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id          UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    job_type            TEXT NOT NULL, -- 'pull_full', 'pull_incremental', 'push_voucher'
    request_xml         TEXT NOT NULL,
    status              TEXT NOT NULL DEFAULT 'queued', -- 'queued', 'leased', 'completed', 'failed'
    response_xml        TEXT,
    error_message       TEXT,
    leased_at           TIMESTAMPTZ,
    completed_at        TIMESTAMPTZ,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_connector_jobs_company_status ON tally_connector_jobs(company_id, status, created_at);

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS tally_connector_jobs;
DELETE FROM label_aliases WHERE company_id IS NULL AND source = 'seed';
DELETE FROM form_dependencies;
-- +goose StatementEnd
