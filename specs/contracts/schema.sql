-- =============================================================================
-- CA Compliance and Reconciliation App — Canonical PostgreSQL 17 Schema Contract
-- =============================================================================
-- Money convention: ALL monetary values are BIGINT whole paise (₹1 = 100 paise).
-- Time convention: TIMESTAMPTZ (UTC stored, IST Asia/Kolkata displayed).
-- High-volume tables are LIST-partitioned by financial_year (e.g., '2025-26').
-- Note: River background job tables are managed separately by rivermigrate.
-- =============================================================================

CREATE EXTENSION IF NOT EXISTS pgcrypto;
CREATE EXTENSION IF NOT EXISTS pg_trgm;

-- -----------------------------------------------------------------------------
-- 0. SHARED FOUNDATION: AUTH, RBAC, AUDIT LOG & FILE METADATA
-- -----------------------------------------------------------------------------

CREATE TYPE user_role AS ENUM ('admin', 'ca', 'manager', 'trainee');

CREATE TABLE users (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    email           TEXT NOT NULL UNIQUE,
    full_name       TEXT NOT NULL,
    password_hash   TEXT NOT NULL, -- Argon2id encoded hash
    role            user_role NOT NULL,
    is_active       BOOLEAN NOT NULL DEFAULT TRUE,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE user_sessions (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id         UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    token_sha256    BYTEA NOT NULL UNIQUE,
    expires_at      TIMESTAMPTZ NOT NULL,
    revoked_at      TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX idx_user_sessions_user ON user_sessions(user_id) WHERE revoked_at IS NULL;

CREATE TABLE audit_logs (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    occurred_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    actor_user_id    UUID REFERENCES users(id),
    actor_role       user_role,
    company_id       UUID,
    entity_type      TEXT NOT NULL,
    entity_id        UUID,
    action           TEXT NOT NULL,
    reason           TEXT,
    old_values_jsonb JSONB,
    new_values_jsonb JSONB,
    request_id       TEXT
);
CREATE INDEX idx_audit_logs_entity ON audit_logs(entity_type, entity_id, occurred_at DESC);
CREATE INDEX idx_audit_logs_company ON audit_logs(company_id, occurred_at DESC);

-- Enforce append-only immutability on audit_logs
CREATE OR REPLACE FUNCTION prevent_audit_log_mutation() RETURNS TRIGGER AS $$
BEGIN
    RAISE EXCEPTION 'audit_logs is append-only: % is forbidden', TG_OP;
END;
$$ LANGUAGE plpgsql;

CREATE TRIGGER trg_audit_logs_immutable
BEFORE UPDATE OR DELETE ON audit_logs
FOR EACH ROW EXECUTE FUNCTION prevent_audit_log_mutation();

-- -----------------------------------------------------------------------------
-- 1. SPEC 1: COMPANY ONBOARDING, RULES ENGINE, CALENDAR & DOCUMENTS
-- -----------------------------------------------------------------------------

CREATE TYPE entity_type_enum AS ENUM (
    'pvt_ltd', 'public_ltd', 'opc', 'llp', 'partnership', 'proprietorship'
);
CREATE TYPE accounting_software_enum AS ENUM ('tally', 'other', 'none');
CREATE TYPE gst_filing_freq_enum AS ENUM ('monthly', 'qrmp');
CREATE TYPE labour_reg_type_enum AS ENUM ('pf', 'esic', 'pt', 'lwf');
CREATE TYPE obligation_status_enum AS ENUM (
    'upcoming', 'draft', 'under_review', 'approved', 'filed', 'overdue', 'not_applicable'
);

CREATE TABLE companies (
    id                      UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    legal_name              TEXT NOT NULL,
    trade_name              TEXT NOT NULL,
    entity_type             entity_type_enum NOT NULL,
    cin                     TEXT,
    date_of_incorporation   DATE NOT NULL,
    pan                     CHAR(10) NOT NULL UNIQUE,
    tan                     CHAR(10),
    registered_address      JSONB NOT NULL,
    registered_state_code   CHAR(2) NOT NULL,
    email                   TEXT NOT NULL,
    phone                   TEXT NOT NULL,
    udyam_number            TEXT,
    iec_code                TEXT,
    dpiit_number            TEXT,
    accounting_software     accounting_software_enum NOT NULL,
    books_maintained_upto   DATE NOT NULL,
    onboarding_date         DATE NOT NULL DEFAULT CURRENT_DATE,
    assigned_trainee_id     UUID NOT NULL REFERENCES users(id),
    assigned_manager_id     UUID NOT NULL REFERENCES users(id),
    assigned_ca_id          UUID NOT NULL REFERENCES users(id),
    is_active               BOOLEAN NOT NULL DEFAULT TRUE,
    created_at              TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE company_gstins (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id          UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    gstin               CHAR(15) NOT NULL UNIQUE,
    state_code          CHAR(2) NOT NULL,
    registration_type   TEXT NOT NULL DEFAULT 'regular', -- regular, composition, isd, sez
    filing_frequency    gst_filing_freq_enum NOT NULL DEFAULT 'monthly',
    qrmp_due_day        SMALLINT NOT NULL DEFAULT 22, -- 22 or 24 based on state
    effective_from      DATE NOT NULL,
    is_active           BOOLEAN NOT NULL DEFAULT TRUE
);
CREATE INDEX idx_company_gstins_company ON company_gstins(company_id);

CREATE TABLE company_labour_registrations (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id          UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    registration_type   labour_reg_type_enum NOT NULL,
    state_code          CHAR(2),
    registration_number TEXT NOT NULL,
    effective_from      DATE,
    UNIQUE (company_id, registration_type, state_code)
);

CREATE TABLE company_directors (
    id                      UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id              UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    full_name               TEXT NOT NULL,
    din                     CHAR(8),
    pan                     CHAR(10) NOT NULL,
    designation             TEXT NOT NULL,
    email                   TEXT NOT NULL,
    mobile                  TEXT NOT NULL,
    is_authorised_signatory BOOLEAN NOT NULL DEFAULT FALSE,
    has_dsc                 BOOLEAN NOT NULL DEFAULT FALSE,
    dsc_expiry_date         DATE
);
CREATE INDEX idx_company_directors_company ON company_directors(company_id);

CREATE TABLE company_auditors (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id          UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    firm_name           TEXT NOT NULL,
    frn                 TEXT NOT NULL,
    partner_name        TEXT NOT NULL,
    membership_number   TEXT NOT NULL,
    appointment_fy      TEXT NOT NULL,
    tenure_years        SMALLINT NOT NULL DEFAULT 5
);

CREATE TABLE question_trees (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    version         INT NOT NULL UNIQUE,
    schema_jsonb    JSONB NOT NULL,
    is_active       BOOLEAN NOT NULL DEFAULT FALSE,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE company_onboarding_answers (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id          UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    financial_year      TEXT NOT NULL, -- e.g. '2025-26', '2026-27'
    question_tree_ver   INT NOT NULL REFERENCES question_trees(version),
    answers_jsonb       JSONB NOT NULL,
    updated_by          UUID REFERENCES users(id),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (company_id, financial_year)
);

CREATE TABLE statutory_thresholds (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    effective_fy    TEXT NOT NULL,
    threshold_key   TEXT NOT NULL,
    value_int64     BIGINT NOT NULL, -- Paise for money, counts for headcount
    unit            TEXT NOT NULL,   -- 'paise', 'employees', 'days', 'bps'
    statutory_ref   TEXT,
    ca_verified_by  UUID REFERENCES users(id),
    ca_verified_at  TIMESTAMPTZ,
    UNIQUE (effective_fy, threshold_key)
);

CREATE TABLE form_definitions (
    form_code           TEXT PRIMARY KEY,          -- Canonical code e.g. 'TDS_RES_Q'
    tax_domain          TEXT NOT NULL,             -- 'GST', 'TDS', 'TCS', 'Income Tax', 'MCA', 'FEMA', 'Labour'
    label_fy_2025_26    TEXT NOT NULL,             -- Old 1961 Act label e.g. 'Form 26Q'
    label_fy_2026_27    TEXT NOT NULL,             -- New 2025 Act label e.g. 'Form 140'
    scope               TEXT NOT NULL,             -- 'company', 'gstin', 'state', 'director'
    frequency           TEXT NOT NULL,             -- 'monthly', 'quarterly', 'half_yearly', 'annual', 'installment', 'event'
    preparable_by_app   BOOLEAN NOT NULL DEFAULT FALSE,
    description         TEXT NOT NULL
);

CREATE TABLE applicability_rules (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    rule_code           TEXT NOT NULL UNIQUE,
    form_code           TEXT NOT NULL REFERENCES form_definitions(form_code),
    version             INT NOT NULL DEFAULT 1,
    expr_condition      TEXT NOT NULL,             -- Evaluated via expr-lang/expr
    supersedes_form     TEXT REFERENCES form_definitions(form_code),
    reason_template     TEXT NOT NULL,
    is_active           BOOLEAN NOT NULL DEFAULT FALSE,
    ca_verified_by      UUID REFERENCES users(id),
    ca_verified_at      TIMESTAMPTZ,
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE due_date_rules (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    form_code           TEXT NOT NULL REFERENCES form_definitions(form_code),
    effective_fy        TEXT NOT NULL,
    cadence             TEXT NOT NULL,             -- 'monthly', 'qrmp_quarterly', 'quarterly', 'half_yearly', 'annual', 'agm_relative', 'installment'
    rule_spec_jsonb     JSONB NOT NULL,            -- e.g. {"day": 11, "next_month": true} or {"march_override": "04-30"}
    UNIQUE (form_code, effective_fy, cadence)
);

CREATE TABLE due_date_extensions (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    form_code           TEXT NOT NULL REFERENCES form_definitions(form_code),
    financial_year      TEXT NOT NULL,
    period_key          TEXT NOT NULL,             -- e.g. '2026-04', '2026-Q1', 'FY2026-27'
    state_code          CHAR(2),                   -- NULL = pan-India
    extended_due_date   DATE NOT NULL,
    notification_ref    TEXT NOT NULL,
    created_by          UUID REFERENCES users(id),
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE company_applicable_forms (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id          UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    financial_year      TEXT NOT NULL,
    form_code           TEXT NOT NULL REFERENCES form_definitions(form_code),
    scope_key           TEXT NOT NULL DEFAULT 'COMPANY', -- GSTIN, state_code, DIN, or 'COMPANY'
    matched_rule_id     UUID REFERENCES applicability_rules(id),
    source              TEXT NOT NULL DEFAULT 'onboarding', -- 'onboarding', 'monthly_recheck', 'manual'
    reason              TEXT NOT NULL,
    is_active           BOOLEAN NOT NULL DEFAULT TRUE,
    detected_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (company_id, financial_year, form_code, scope_key)
);

CREATE TABLE compliance_obligations (
    id                      UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id              UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    financial_year          TEXT NOT NULL,
    form_code               TEXT NOT NULL REFERENCES form_definitions(form_code),
    scope_key               TEXT NOT NULL DEFAULT 'COMPANY',
    period_key              TEXT NOT NULL, -- '2026-04', '2026-Q1', '2026-H1', 'FY2026-27'
    period_start            DATE NOT NULL,
    period_end              DATE NOT NULL,
    statutory_due_date      DATE NOT NULL,
    effective_due_date      DATE NOT NULL, -- Incorporates due_date_extensions
    estimated_due_date      BOOLEAN NOT NULL DEFAULT FALSE,
    is_backlog              BOOLEAN NOT NULL DEFAULT FALSE,
    status                  obligation_status_enum NOT NULL DEFAULT 'upcoming',
    filed_date              DATE,
    acknowledgement_number  TEXT,
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (company_id, financial_year, form_code, scope_key, period_key)
);
CREATE INDEX idx_obligations_due ON compliance_obligations(company_id, financial_year, status, effective_due_date);

CREATE TABLE uploaded_documents (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id          UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    financial_year      TEXT NOT NULL,
    period_key          TEXT,
    category            TEXT NOT NULL, -- 'gstr2b_json', 'filed_gstr1', 'form_168_pdf', 'salary_excel', 'kyc_pan', etc.
    original_filename   TEXT NOT NULL,
    mime_type           TEXT NOT NULL,
    size_bytes          BIGINT NOT NULL,
    sha256_hex          CHAR(64) NOT NULL,
    storage_key         TEXT NOT NULL, -- Relative encrypted vault key or GCS URI
    parse_status        TEXT NOT NULL DEFAULT 'pending', -- 'pending', 'parsed', 'failed'
    parse_error         TEXT,
    uploaded_by         UUID REFERENCES users(id),
    uploaded_at         TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX idx_uploaded_docs_company ON uploaded_documents(company_id, financial_year, category);

CREATE TABLE company_document_requirements (
    id                      UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id              UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    financial_year          TEXT NOT NULL,
    cadence                 TEXT NOT NULL, -- 'once', 'monthly', 'yearly', 'large_extra'
    document_code           TEXT NOT NULL,
    document_label          TEXT NOT NULL,
    required_for_tally      BOOLEAN NOT NULL DEFAULT TRUE,
    period_key              TEXT NOT NULL DEFAULT 'ONCE',
    status                  TEXT NOT NULL DEFAULT 'pending', -- 'pending', 'uploaded', 'verified', 'waived'
    uploaded_document_id    UUID REFERENCES uploaded_documents(id),
    UNIQUE (company_id, financial_year, document_code, period_key)
);

-- -----------------------------------------------------------------------------
-- 2. SPEC 2: TALLY INTEGRATION, FORM PREPARATION, RECONCILIATION & PUSH
-- -----------------------------------------------------------------------------

CREATE TABLE tally_connections (
    id                      UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id              UUID NOT NULL UNIQUE REFERENCES companies(id) ON DELETE CASCADE,
    mode                    TEXT NOT NULL, -- 'direct_lan', 'cloud_connector', 'file_export'
    tally_host_url          TEXT,          -- e.g. 'http://127.0.0.1:9000'
    tally_company_name      TEXT NOT NULL,
    connector_token_sha256  BYTEA UNIQUE,
    last_heartbeat_at       TIMESTAMPTZ,
    last_sync_at            TIMESTAMPTZ,
    last_max_alter_id       BIGINT NOT NULL DEFAULT 0,
    is_active               BOOLEAN NOT NULL DEFAULT TRUE
);

CREATE TABLE tally_sync_runs (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id          UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    financial_year      TEXT NOT NULL,
    sync_type           TEXT NOT NULL, -- 'full', 'incremental', 'post_push_verify'
    status              TEXT NOT NULL, -- 'queued', 'running', 'completed', 'failed'
    from_alter_id       BIGINT NOT NULL DEFAULT 0,
    to_alter_id         BIGINT,
    vouchers_upserted   INT NOT NULL DEFAULT 0,
    error_message       TEXT,
    triggered_by        UUID REFERENCES users(id),
    started_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    finished_at         TIMESTAMPTZ
);

CREATE TABLE tally_ledgers (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id          UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    tally_guid          TEXT NOT NULL,
    name                TEXT NOT NULL,
    parent_group        TEXT NOT NULL,
    canonical_tag       TEXT, -- Resolved via alias / pg_trgm / masked LLM
    gstin               CHAR(15),
    pan                 CHAR(10),
    tax_type            TEXT, -- 'CGST', 'SGST', 'IGST', 'TDS', 'Sales', 'Purchase', etc.
    opening_bal_paise   BIGINT NOT NULL DEFAULT 0,
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (company_id, tally_guid)
);
CREATE INDEX idx_tally_ledgers_name_trgm ON tally_ledgers USING gin (name gin_trgm_ops);

-- Partitioned high-volume table: Tally Vouchers
CREATE TABLE tally_vouchers (
    id                  UUID NOT NULL DEFAULT gen_random_uuid(),
    company_id          UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    financial_year      TEXT NOT NULL,
    tally_guid          TEXT NOT NULL,
    alter_id            BIGINT NOT NULL,
    voucher_number      TEXT NOT NULL,
    voucher_type        TEXT NOT NULL,
    voucher_date        DATE NOT NULL,
    party_ledger_id     UUID REFERENCES tally_ledgers(id),
    party_gstin         CHAR(15),
    party_pan           CHAR(10),
    invoice_number      TEXT,
    invoice_date        DATE,
    total_amount_paise  BIGINT NOT NULL,
    narration           TEXT,
    caapp_push_tag      TEXT, -- Populated when voucher originated from our Push to Tally
    is_cancelled        BOOLEAN NOT NULL DEFAULT FALSE,
    is_optional         BOOLEAN NOT NULL DEFAULT FALSE,
    synced_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (id, financial_year),
    UNIQUE (company_id, financial_year, tally_guid)
) PARTITION BY LIST (financial_year);

CREATE TABLE tally_vouchers_fy2025_26 PARTITION OF tally_vouchers FOR VALUES IN ('2025-26');
CREATE TABLE tally_vouchers_fy2026_27 PARTITION OF tally_vouchers FOR VALUES IN ('2026-27');
CREATE TABLE tally_vouchers_fy2027_28 PARTITION OF tally_vouchers FOR VALUES IN ('2027-28');

CREATE INDEX idx_tally_vouchers_lookup ON tally_vouchers(company_id, financial_year, voucher_type, voucher_date);
CREATE INDEX idx_tally_vouchers_inv_trgm ON tally_vouchers USING gin (invoice_number gin_trgm_ops);

-- Partitioned high-volume table: Tally Voucher Line Entries
CREATE TABLE tally_voucher_entries (
    id                  UUID NOT NULL DEFAULT gen_random_uuid(),
    company_id          UUID NOT NULL,
    financial_year      TEXT NOT NULL,
    voucher_id          UUID NOT NULL,
    ledger_id           UUID REFERENCES tally_ledgers(id),
    ledger_name         TEXT NOT NULL,
    amount_paise        BIGINT NOT NULL, -- Always positive; direction in is_debit
    is_debit            BOOLEAN NOT NULL,
    hsn_code            TEXT,
    gst_rate_bps        INT,             -- Basis points: 18% = 1800
    tds_section         TEXT,
    PRIMARY KEY (id, financial_year),
    FOREIGN KEY (voucher_id, financial_year) REFERENCES tally_vouchers(id, financial_year) ON DELETE CASCADE
) PARTITION BY LIST (financial_year);

CREATE TABLE tally_voucher_entries_fy2025_26 PARTITION OF tally_voucher_entries FOR VALUES IN ('2025-26');
CREATE TABLE tally_voucher_entries_fy2026_27 PARTITION OF tally_voucher_entries FOR VALUES IN ('2026-27');
CREATE TABLE tally_voucher_entries_fy2027_28 PARTITION OF tally_voucher_entries FOR VALUES IN ('2027-28');

CREATE INDEX idx_tally_entries_voucher ON tally_voucher_entries(company_id, financial_year, voucher_id);

CREATE TABLE tally_financial_snapshots (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id          UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    financial_year      TEXT NOT NULL,
    period_key          TEXT NOT NULL, -- '2026-04' .. '2027-03' or 'FY2026-27'
    snapshot_type       TEXT NOT NULL, -- 'trial_balance', 'pnl', 'balance_sheet'
    lines_jsonb         JSONB NOT NULL, -- Array of {group, ledger, debit_paise, credit_paise, closing_paise}
    captured_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (company_id, financial_year, period_key, snapshot_type)
);

CREATE TABLE label_aliases (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id          UUID REFERENCES companies(id) ON DELETE CASCADE, -- NULL = global alias
    raw_label           TEXT NOT NULL,
    canonical_field     TEXT NOT NULL,
    source              TEXT NOT NULL, -- 'manual', 'llm_confirmed', 'seed'
    confidence_bps      INT NOT NULL DEFAULT 10000,
    confirmed_by        UUID REFERENCES users(id),
    confirmed_at        TIMESTAMPTZ,
    UNIQUE (company_id, raw_label)
);

CREATE TABLE form_field_mappings (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    form_code           TEXT NOT NULL REFERENCES form_definitions(form_code),
    version             INT NOT NULL,
    mapping_spec_jsonb  JSONB NOT NULL,
    proposed_by         TEXT NOT NULL, -- 'human', 'llm'
    status              TEXT NOT NULL DEFAULT 'draft', -- 'draft', 'approved', 'deprecated'
    approved_by         UUID REFERENCES users(id),
    approved_at         TIMESTAMPTZ,
    UNIQUE (form_code, version)
);

CREATE TYPE prepared_form_status_enum AS ENUM ('draft', 'under_review', 'approved', 'filed');

CREATE TABLE prepared_forms (
    id                      UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    obligation_id           UUID NOT NULL REFERENCES compliance_obligations(id) ON DELETE CASCADE,
    company_id              UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    financial_year          TEXT NOT NULL,
    form_code               TEXT NOT NULL REFERENCES form_definitions(form_code),
    scope_key               TEXT NOT NULL DEFAULT 'COMPANY',
    period_key              TEXT NOT NULL,
    revision                INT NOT NULL DEFAULT 1,
    status                  prepared_form_status_enum NOT NULL DEFAULT 'draft',
    is_impacted             BOOLEAN NOT NULL DEFAULT FALSE,
    impact_reason           TEXT,
    output_storage_key      TEXT, -- Generated GST JSON / TDS FVU txt / EPF ECR
    fvu_validation_status   TEXT, -- 'not_applicable', 'passed', 'failed'
    fvu_validation_report   TEXT,
    approved_by             UUID REFERENCES users(id),
    approved_at             TIMESTAMPTZ,
    filed_ack_number        TEXT,
    filed_at                TIMESTAMPTZ,
    created_at              TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX idx_prepared_forms_company ON prepared_forms(company_id, financial_year, form_code, status);

CREATE TABLE prepared_form_fields (
    id                      UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    prepared_form_id        UUID NOT NULL REFERENCES prepared_forms(id) ON DELETE CASCADE,
    field_key               TEXT NOT NULL,
    section_name            TEXT NOT NULL,
    label                   TEXT NOT NULL,
    value_paise             BIGINT,
    value_text              TEXT,
    previous_value_paise    BIGINT,
    is_missing              BOOLEAN NOT NULL DEFAULT FALSE,
    is_manually_edited      BOOLEAN NOT NULL DEFAULT FALSE,
    formula_description     TEXT NOT NULL,
    source_voucher_ids      UUID[] NOT NULL DEFAULT '{}',
    source_document_refs    JSONB NOT NULL DEFAULT '[]'::jsonb,
    UNIQUE (prepared_form_id, field_key)
);

CREATE TABLE external_filing_records (
    id                      UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id              UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    financial_year          TEXT NOT NULL,
    source_type             TEXT NOT NULL, -- 'filed_gstr1', 'filed_gstr3b', 'gstr2b', 'form_168', 'filed_tds', 'form_26', 'itr6'
    period_key              TEXT NOT NULL,
    scope_key               TEXT NOT NULL DEFAULT 'COMPANY',
    uploaded_document_id    UUID REFERENCES uploaded_documents(id),
    counterparty_gstin      CHAR(15),
    counterparty_pan        CHAR(10),
    invoice_number          TEXT,
    invoice_date            DATE,
    taxable_value_paise     BIGINT NOT NULL DEFAULT 0,
    tax_amount_paise        BIGINT NOT NULL DEFAULT 0,
    payload_jsonb           JSONB NOT NULL DEFAULT '{}'::jsonb,
    source_page_number      INT
);
CREATE INDEX idx_ext_records_lookup ON external_filing_records(company_id, financial_year, source_type, period_key);
CREATE INDEX idx_ext_records_inv_trgm ON external_filing_records USING gin (invoice_number gin_trgm_ops);

CREATE TABLE form_dependencies (
    upstream_form_code      TEXT NOT NULL REFERENCES form_definitions(form_code),
    downstream_form_code    TEXT NOT NULL REFERENCES form_definitions(form_code),
    dependency_reason       TEXT NOT NULL,
    PRIMARY KEY (upstream_form_code, downstream_form_code)
);

CREATE TABLE reconciliation_runs (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id          UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    financial_year      TEXT NOT NULL,
    period_key          TEXT,
    trigger_source      TEXT NOT NULL, -- 'manual', 'tally_sync', 'post_push', 'document_upload'
    status              TEXT NOT NULL, -- 'running', 'completed', 'failed'
    findings_opened     INT NOT NULL DEFAULT 0,
    findings_closed     INT NOT NULL DEFAULT 0,
    started_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    finished_at         TIMESTAMPTZ
);

CREATE TABLE reconciliation_matches (
    id                      UUID NOT NULL DEFAULT gen_random_uuid(),
    company_id              UUID NOT NULL,
    financial_year          TEXT NOT NULL,
    reconciliation_run_id   UUID NOT NULL REFERENCES reconciliation_runs(id) ON DELETE CASCADE,
    match_pair              TEXT NOT NULL, -- 'books_vs_gstr2b', 'books_vs_gstr1', 'books_vs_form168', 'tb_vs_annual'
    match_status            TEXT NOT NULL, -- 'matched', 'matched_with_diff', 'left_only', 'right_only'
    left_voucher_id         UUID,
    right_external_id       UUID,
    left_amount_paise       BIGINT NOT NULL DEFAULT 0,
    right_amount_paise      BIGINT NOT NULL DEFAULT 0,
    diff_paise              BIGINT NOT NULL DEFAULT 0,
    similarity_score        REAL,
    PRIMARY KEY (id, financial_year)
) PARTITION BY LIST (financial_year);

CREATE TABLE reconciliation_matches_fy2025_26 PARTITION OF reconciliation_matches FOR VALUES IN ('2025-26');
CREATE TABLE reconciliation_matches_fy2026_27 PARTITION OF reconciliation_matches FOR VALUES IN ('2026-27');
CREATE TABLE reconciliation_matches_fy2027_28 PARTITION OF reconciliation_matches FOR VALUES IN ('2027-28');

CREATE TYPE risk_severity_enum AS ENUM ('high', 'medium', 'low');
CREATE TYPE finding_status_enum AS ENUM ('open', 'client_queried', 'closed_fixed', 'closed_accepted', 'reopened');

CREATE TABLE reconciliation_findings (
    id                          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id                  UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    financial_year              TEXT NOT NULL,
    period_key                  TEXT NOT NULL,
    fingerprint_hash            CHAR(64) NOT NULL,
    match_pair                  TEXT NOT NULL,
    severity                    risk_severity_enum NOT NULL,
    status                      finding_status_enum NOT NULL DEFAULT 'open',
    left_source_label           TEXT NOT NULL,
    left_value_paise            BIGINT NOT NULL,
    right_source_label          TEXT NOT NULL,
    right_value_paise           BIGINT NOT NULL,
    difference_paise            BIGINT NOT NULL,
    summary_text                TEXT NOT NULL, -- Neutral language: "Differs by ₹X"
    source_voucher_ids          UUID[] NOT NULL DEFAULT '{}',
    source_document_refs        JSONB NOT NULL DEFAULT '[]'::jsonb,
    affected_form_ids           UUID[] NOT NULL DEFAULT '{}',
    suggested_correction_jsonb  JSONB,
    resolution_reason           TEXT,
    resolved_by                 UUID REFERENCES users(id),
    resolved_at                 TIMESTAMPTZ,
    created_at                  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at                  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (company_id, financial_year, fingerprint_hash)
);
CREATE INDEX idx_findings_company_open ON reconciliation_findings(company_id, financial_year, status, severity);

CREATE TABLE tax_liability_ledger (
    id                          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id                  UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    financial_year              TEXT NOT NULL,
    tax_head                    TEXT NOT NULL, -- 'GST', 'TDS', 'EPF', 'ESIC'
    sub_key                     TEXT NOT NULL DEFAULT 'COMPANY', -- GSTIN / TAN / State
    period_key                  TEXT NOT NULL, -- '2026-04' .. '2027-03'
    opening_shortfall_paise     BIGINT NOT NULL DEFAULT 0,
    current_due_paise           BIGINT NOT NULL DEFAULT 0,
    total_expected_paise        BIGINT GENERATED ALWAYS AS (opening_shortfall_paise + current_due_paise) STORED,
    paid_paise                  BIGINT NOT NULL DEFAULT 0,
    closing_outstanding_paise   BIGINT NOT NULL DEFAULT 0,
    interest_paise              BIGINT NOT NULL DEFAULT 0,
    updated_at                  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (company_id, financial_year, tax_head, sub_key, period_key)
);

CREATE TYPE tally_push_status_enum AS ENUM (
    'draft_preview', 'awaiting_ca_approval', 'approved_queued',
    'pushing', 'pushed_unverified', 'verified_closed', 'failed_retryable', 'rejected'
);

CREATE TABLE tally_push_requests (
    id                      UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id              UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    financial_year          TEXT NOT NULL,
    finding_id              UUID REFERENCES reconciliation_findings(id),
    push_type               TEXT NOT NULL, -- 'adjustment_journal', 'tax_liability_entry', 'missing_voucher', 'master_creation'
    caapp_reference_tag     TEXT NOT NULL UNIQUE, -- '[CAAPP:abcd1234]'
    preview_jsonb           JSONB NOT NULL,       -- Balanced Dr/Cr preview shown to CA
    tally_xml_payload       TEXT NOT NULL,        -- Frozen exact XML sent to Tally
    status                  tally_push_status_enum NOT NULL DEFAULT 'awaiting_ca_approval',
    approved_by             UUID REFERENCES users(id),
    approved_at             TIMESTAMPTZ,
    created_by              UUID REFERENCES users(id),
    created_at              TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE tally_push_attempts (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    push_request_id     UUID NOT NULL REFERENCES tally_push_requests(id) ON DELETE CASCADE,
    attempt_no          INT NOT NULL,
    attempted_by        UUID REFERENCES users(id),
    request_xml_sha256  CHAR(64) NOT NULL,
    http_status         INT,
    tally_response_xml  TEXT,
    tally_created_guid  TEXT,
    error_message       TEXT,
    attempted_at        TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- -----------------------------------------------------------------------------
-- 3. SPEC 3: CA REVIEW DASHBOARD, RISK SCORING & CLIENT QUERIES
-- -----------------------------------------------------------------------------

CREATE TABLE risk_scoring_config (
    id                      INT PRIMARY KEY CHECK (id = 1),
    high_finding_weight     INT NOT NULL DEFAULT 50,
    medium_finding_weight   INT NOT NULL DEFAULT 20,
    low_finding_weight      INT NOT NULL DEFAULT 5,
    overdue_form_weight     INT NOT NULL DEFAULT 40,
    exposure_unit_paise     BIGINT NOT NULL DEFAULT 10000000, -- ₹1,00,000
    exposure_cap_points     INT NOT NULL DEFAULT 200,
    rounding_tolerance_paise BIGINT NOT NULL DEFAULT 100,     -- ₹1.00
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE company_risk_scores (
    company_id              UUID PRIMARY KEY REFERENCES companies(id) ON DELETE CASCADE,
    financial_year          TEXT NOT NULL,
    risk_score              INT NOT NULL DEFAULT 0,
    high_findings_count     INT NOT NULL DEFAULT 0,
    medium_findings_count   INT NOT NULL DEFAULT 0,
    low_findings_count      INT NOT NULL DEFAULT 0,
    overdue_forms_count     INT NOT NULL DEFAULT 0,
    due_soon_forms_count    INT NOT NULL DEFAULT 0,
    total_exposure_paise    BIGINT NOT NULL DEFAULT 0,
    computed_at             TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE company_risk_score_history (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id      UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    financial_year  TEXT NOT NULL,
    snapshot_month  CHAR(7) NOT NULL, -- '2026-04'
    risk_score      INT NOT NULL,
    high_count      INT NOT NULL,
    overdue_count   INT NOT NULL,
    captured_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (company_id, financial_year, snapshot_month)
);

CREATE TABLE review_queue_items (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id          UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    financial_year      TEXT NOT NULL,
    item_type           TEXT NOT NULL, -- 'prepared_form', 'reconciliation_finding', 'tally_push_preview', 'new_form_alert', 'label_mapping_confirmation'
    reference_id        UUID NOT NULL,
    severity            risk_severity_enum NOT NULL DEFAULT 'medium',
    title               TEXT NOT NULL,
    status              TEXT NOT NULL DEFAULT 'open', -- 'open', 'client_queried', 'resolved'
    assigned_to         UUID REFERENCES users(id),
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    resolved_at         TIMESTAMPTZ
);
CREATE INDEX idx_review_queue_open ON review_queue_items(status, severity, created_at DESC);

CREATE TABLE client_queries (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id          UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    review_item_id      UUID REFERENCES review_queue_items(id) ON DELETE SET NULL,
    finding_id          UUID REFERENCES reconciliation_findings(id) ON DELETE SET NULL,
    question_text       TEXT NOT NULL,
    client_response     TEXT,
    status              TEXT NOT NULL DEFAULT 'open', -- 'open', 'answered', 'closed'
    asked_by            UUID NOT NULL REFERENCES users(id),
    asked_at            TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    answered_at         TIMESTAMPTZ
);

-- -----------------------------------------------------------------------------
-- 4. SPEC 4: REPORTING VIEWS & MATERIALIZED VIEWS (READ-ONLY OVER SPECS 1-3)
-- -----------------------------------------------------------------------------

CREATE OR REPLACE VIEW vw_report_compliance_status AS
SELECT
    co.id AS obligation_id,
    co.company_id,
    c.legal_name AS company_name,
    co.financial_year,
    co.form_code,
    CASE WHEN co.financial_year = '2025-26' THEN fd.label_fy_2025_26 ELSE fd.label_fy_2026_27 END AS form_label,
    fd.tax_domain,
    co.scope_key,
    co.period_key,
    co.statutory_due_date,
    co.effective_due_date,
    co.is_backlog,
    co.status,
    co.filed_date,
    co.acknowledgement_number
FROM compliance_obligations co
JOIN companies c ON c.id = co.company_id
JOIN form_definitions fd ON fd.form_code = co.form_code;

CREATE OR REPLACE VIEW vw_report_team_workload AS
SELECT
    u.id AS user_id,
    u.full_name,
    u.role,
    COUNT(DISTINCT c.id) AS assigned_clients,
    COUNT(DISTINCT rqi.id) FILTER (WHERE rqi.status IN ('open', 'client_queried')) AS open_review_tasks,
    COUNT(DISTINCT co.id) FILTER (WHERE co.status = 'overdue') AS overdue_obligations
FROM users u
LEFT JOIN companies c ON (c.assigned_trainee_id = u.id OR c.assigned_manager_id = u.id OR c.assigned_ca_id = u.id)
LEFT JOIN review_queue_items rqi ON rqi.company_id = c.id
LEFT JOIN compliance_obligations co ON co.company_id = c.id
WHERE u.is_active = TRUE
GROUP BY u.id, u.full_name, u.role;

CREATE MATERIALIZED VIEW mv_report_tax_due_vs_paid AS
SELECT
    company_id,
    financial_year,
    tax_head,
    period_key,
    SUM(opening_shortfall_paise)::BIGINT AS opening_shortfall_paise,
    SUM(current_due_paise)::BIGINT AS current_due_paise,
    SUM(total_expected_paise)::BIGINT AS total_expected_paise,
    SUM(paid_paise)::BIGINT AS paid_paise,
    SUM(closing_outstanding_paise)::BIGINT AS closing_outstanding_paise,
    SUM(interest_paise)::BIGINT AS interest_paise
FROM tax_liability_ledger
GROUP BY company_id, financial_year, tax_head, period_key;

CREATE UNIQUE INDEX idx_mv_tax_due_vs_paid ON mv_report_tax_due_vs_paid(company_id, financial_year, tax_head, period_key);

CREATE MATERIALIZED VIEW mv_report_reconciliation_summary AS
SELECT
    company_id,
    financial_year,
    match_pair,
    severity,
    COUNT(*) FILTER (WHERE status IN ('open', 'client_queried', 'reopened')) AS open_count,
    COUNT(*) FILTER (WHERE status IN ('closed_fixed', 'closed_accepted')) AS closed_count,
    COALESCE(SUM(ABS(difference_paise)) FILTER (WHERE status IN ('open', 'client_queried', 'reopened')), 0)::BIGINT AS open_diff_paise
FROM reconciliation_findings
GROUP BY company_id, financial_year, match_pair, severity;

CREATE UNIQUE INDEX idx_mv_reconcile_summary ON mv_report_reconciliation_summary(company_id, financial_year, match_pair, severity);
