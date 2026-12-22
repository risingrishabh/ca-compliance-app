-- +goose Up
-- +goose StatementBegin
CREATE TYPE entity_type_enum AS ENUM (
    'pvt_ltd', 'public_ltd', 'opc', 'llp', 'partnership', 'proprietorship'
);
CREATE TYPE accounting_software_enum AS ENUM ('tally', 'other', 'none');
CREATE TYPE gst_filing_freq_enum AS ENUM ('monthly', 'qrmp');
CREATE TYPE labour_reg_type_enum AS ENUM ('pf', 'esic', 'pt', 'lwf');
CREATE TYPE obligation_status_enum AS ENUM (
    'upcoming', 'draft', 'under_review', 'approved', 'filed', 'overdue', 'not_applicable'
);
CREATE TYPE prepared_form_status_enum AS ENUM ('draft', 'under_review', 'approved', 'filed');
CREATE TYPE risk_severity_enum AS ENUM ('high', 'medium', 'low');
CREATE TYPE finding_status_enum AS ENUM ('open', 'client_queried', 'closed_fixed', 'closed_accepted', 'reopened');
CREATE TYPE tally_push_status_enum AS ENUM (
    'draft_preview', 'awaiting_ca_approval', 'approved_queued',
    'pushing', 'pushed_unverified', 'verified_closed', 'failed_retryable', 'rejected'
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
    registration_type   TEXT NOT NULL DEFAULT 'regular',
    filing_frequency    gst_filing_freq_enum NOT NULL DEFAULT 'monthly',
    qrmp_due_day        SMALLINT NOT NULL DEFAULT 22,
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
    financial_year      TEXT NOT NULL,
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
    value_int64     BIGINT NOT NULL,
    unit            TEXT NOT NULL,
    statutory_ref   TEXT,
    ca_verified_by  UUID REFERENCES users(id),
    ca_verified_at  TIMESTAMPTZ,
    UNIQUE (effective_fy, threshold_key)
);

CREATE TABLE form_definitions (
    form_code           TEXT PRIMARY KEY,
    tax_domain          TEXT NOT NULL,
    label_fy_2025_26    TEXT NOT NULL,
    label_fy_2026_27    TEXT NOT NULL,
    scope               TEXT NOT NULL,
    frequency           TEXT NOT NULL,
    preparable_by_app   BOOLEAN NOT NULL DEFAULT FALSE,
    description         TEXT NOT NULL
);

CREATE TABLE applicability_rules (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    rule_code           TEXT NOT NULL UNIQUE,
    form_code           TEXT NOT NULL REFERENCES form_definitions(form_code),
    version             INT NOT NULL DEFAULT 1,
    expr_condition      TEXT NOT NULL,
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
    cadence             TEXT NOT NULL,
    rule_spec_jsonb     JSONB NOT NULL,
    UNIQUE (form_code, effective_fy, cadence)
);

CREATE TABLE due_date_extensions (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    form_code           TEXT NOT NULL REFERENCES form_definitions(form_code),
    financial_year      TEXT NOT NULL,
    period_key          TEXT NOT NULL,
    state_code          CHAR(2),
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
    scope_key           TEXT NOT NULL DEFAULT 'COMPANY',
    matched_rule_id     UUID REFERENCES applicability_rules(id),
    source              TEXT NOT NULL DEFAULT 'onboarding',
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
    period_key              TEXT NOT NULL,
    period_start            DATE NOT NULL,
    period_end              DATE NOT NULL,
    statutory_due_date      DATE NOT NULL,
    effective_due_date      DATE NOT NULL,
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
    category            TEXT NOT NULL,
    original_filename   TEXT NOT NULL,
    mime_type           TEXT NOT NULL,
    size_bytes          BIGINT NOT NULL,
    sha256_hex          CHAR(64) NOT NULL,
    storage_key         TEXT NOT NULL,
    parse_status        TEXT NOT NULL DEFAULT 'pending',
    parse_error         TEXT,
    uploaded_by         UUID REFERENCES users(id),
    uploaded_at         TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX idx_uploaded_docs_company ON uploaded_documents(company_id, financial_year, category);

CREATE TABLE company_document_requirements (
    id                      UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id              UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    financial_year          TEXT NOT NULL,
    cadence                 TEXT NOT NULL,
    document_code           TEXT NOT NULL,
    document_label          TEXT NOT NULL,
    required_for_tally      BOOLEAN NOT NULL DEFAULT TRUE,
    period_key              TEXT NOT NULL DEFAULT 'ONCE',
    status                  TEXT NOT NULL DEFAULT 'pending',
    uploaded_document_id    UUID REFERENCES uploaded_documents(id),
    UNIQUE (company_id, financial_year, document_code, period_key)
);

CREATE TABLE tally_connections (
    id                      UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id              UUID NOT NULL UNIQUE REFERENCES companies(id) ON DELETE CASCADE,
    mode                    TEXT NOT NULL,
    tally_host_url          TEXT,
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
    sync_type           TEXT NOT NULL,
    status              TEXT NOT NULL,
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
    canonical_tag       TEXT,
    gstin               CHAR(15),
    pan                 CHAR(10),
    tax_type            TEXT,
    opening_bal_paise   BIGINT NOT NULL DEFAULT 0,
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (company_id, tally_guid)
);
CREATE INDEX idx_tally_ledgers_name_trgm ON tally_ledgers USING gin (name gin_trgm_ops);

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
    caapp_push_tag      TEXT,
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

CREATE TABLE tally_voucher_entries (
    id                  UUID NOT NULL DEFAULT gen_random_uuid(),
    company_id          UUID NOT NULL,
    financial_year      TEXT NOT NULL,
    voucher_id          UUID NOT NULL,
    ledger_id           UUID REFERENCES tally_ledgers(id),
    ledger_name         TEXT NOT NULL,
    amount_paise        BIGINT NOT NULL,
    is_debit            BOOLEAN NOT NULL,
    hsn_code            TEXT,
    gst_rate_bps        INT,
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
    period_key          TEXT NOT NULL,
    snapshot_type       TEXT NOT NULL,
    lines_jsonb         JSONB NOT NULL,
    captured_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (company_id, financial_year, period_key, snapshot_type)
);

CREATE TABLE label_aliases (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id          UUID REFERENCES companies(id) ON DELETE CASCADE,
    raw_label           TEXT NOT NULL,
    canonical_field     TEXT NOT NULL,
    source              TEXT NOT NULL,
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
    proposed_by         TEXT NOT NULL,
    status              TEXT NOT NULL DEFAULT 'draft',
    approved_by         UUID REFERENCES users(id),
    approved_at         TIMESTAMPTZ,
    UNIQUE (form_code, version)
);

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
    output_storage_key      TEXT,
    fvu_validation_status   TEXT,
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
    source_type             TEXT NOT NULL,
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
    trigger_source      TEXT NOT NULL,
    status              TEXT NOT NULL,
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
    match_pair              TEXT NOT NULL,
    match_status            TEXT NOT NULL,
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
    summary_text                TEXT NOT NULL,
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
    tax_head                    TEXT NOT NULL,
    sub_key                     TEXT NOT NULL DEFAULT 'COMPANY',
    period_key                  TEXT NOT NULL,
    opening_shortfall_paise     BIGINT NOT NULL DEFAULT 0,
    current_due_paise           BIGINT NOT NULL DEFAULT 0,
    total_expected_paise        BIGINT GENERATED ALWAYS AS (opening_shortfall_paise + current_due_paise) STORED,
    paid_paise                  BIGINT NOT NULL DEFAULT 0,
    closing_outstanding_paise   BIGINT NOT NULL DEFAULT 0,
    interest_paise              BIGINT NOT NULL DEFAULT 0,
    updated_at                  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (company_id, financial_year, tax_head, sub_key, period_key)
);

CREATE TABLE tally_push_requests (
    id                      UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id              UUID NOT NULL REFERENCES companies(id) ON DELETE CASCADE,
    financial_year          TEXT NOT NULL,
    finding_id              UUID REFERENCES reconciliation_findings(id),
    push_type               TEXT NOT NULL,
    caapp_reference_tag     TEXT NOT NULL UNIQUE,
    preview_jsonb           JSONB NOT NULL,
    tally_xml_payload       TEXT NOT NULL,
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

CREATE TABLE risk_scoring_config (
    id                       INT PRIMARY KEY CHECK (id = 1),
    high_finding_weight      INT NOT NULL DEFAULT 50,
    medium_finding_weight    INT NOT NULL DEFAULT 20,
    low_finding_weight       INT NOT NULL DEFAULT 5,
    overdue_form_weight      INT NOT NULL DEFAULT 40,
    exposure_unit_paise      BIGINT NOT NULL DEFAULT 10000000,
    exposure_cap_points      INT NOT NULL DEFAULT 200,
    rounding_tolerance_paise BIGINT NOT NULL DEFAULT 100,
    updated_at               TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

INSERT INTO risk_scoring_config (id) VALUES (1) ON CONFLICT DO NOTHING;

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
    snapshot_month  CHAR(7) NOT NULL,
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
    item_type           TEXT NOT NULL,
    reference_id        UUID NOT NULL,
    severity            risk_severity_enum NOT NULL DEFAULT 'medium',
    title               TEXT NOT NULL,
    status              TEXT NOT NULL DEFAULT 'open',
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
    status              TEXT NOT NULL DEFAULT 'open',
    asked_by            UUID NOT NULL REFERENCES users(id),
    asked_at            TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    answered_at         TIMESTAMPTZ
);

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
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP MATERIALIZED VIEW IF EXISTS mv_report_reconciliation_summary;
DROP MATERIALIZED VIEW IF EXISTS mv_report_tax_due_vs_paid;
DROP VIEW IF EXISTS vw_report_team_workload;
DROP VIEW IF EXISTS vw_report_compliance_status;
DROP TABLE IF EXISTS client_queries;
DROP TABLE IF EXISTS review_queue_items;
DROP TABLE IF EXISTS company_risk_score_history;
DROP TABLE IF EXISTS company_risk_scores;
DROP TABLE IF EXISTS risk_scoring_config;
DROP TABLE IF EXISTS tally_push_attempts;
DROP TABLE IF EXISTS tally_push_requests;
DROP TABLE IF EXISTS tax_liability_ledger;
DROP TABLE IF EXISTS reconciliation_findings;
DROP TABLE IF EXISTS reconciliation_matches;
DROP TABLE IF EXISTS reconciliation_runs;
DROP TABLE IF EXISTS form_dependencies;
DROP TABLE IF EXISTS external_filing_records;
DROP TABLE IF EXISTS prepared_form_fields;
DROP TABLE IF EXISTS prepared_forms;
DROP TABLE IF EXISTS form_field_mappings;
DROP TABLE IF EXISTS label_aliases;
DROP TABLE IF EXISTS tally_financial_snapshots;
DROP TABLE IF EXISTS tally_voucher_entries;
DROP TABLE IF EXISTS tally_vouchers;
DROP TABLE IF EXISTS tally_ledgers;
DROP TABLE IF EXISTS tally_sync_runs;
DROP TABLE IF EXISTS tally_connections;
DROP TABLE IF EXISTS company_document_requirements;
DROP TABLE IF EXISTS uploaded_documents;
DROP TABLE IF EXISTS compliance_obligations;
DROP TABLE IF EXISTS company_applicable_forms;
DROP TABLE IF EXISTS due_date_extensions;
DROP TABLE IF EXISTS due_date_rules;
DROP TABLE IF EXISTS applicability_rules;
DROP TABLE IF EXISTS form_definitions;
DROP TABLE IF EXISTS statutory_thresholds;
DROP TABLE IF EXISTS company_onboarding_answers;
DROP TABLE IF EXISTS question_trees;
DROP TABLE IF EXISTS company_auditors;
DROP TABLE IF EXISTS company_directors;
DROP TABLE IF EXISTS company_labour_registrations;
DROP TABLE IF EXISTS company_gstins;
DROP TABLE IF EXISTS companies;
DROP TYPE IF EXISTS tally_push_status_enum;
DROP TYPE IF EXISTS finding_status_enum;
DROP TYPE IF EXISTS risk_severity_enum;
DROP TYPE IF EXISTS prepared_form_status_enum;
DROP TYPE IF EXISTS obligation_status_enum;
DROP TYPE IF EXISTS labour_reg_type_enum;
DROP TYPE IF EXISTS gst_filing_freq_enum;
DROP TYPE IF EXISTS accounting_software_enum;
DROP TYPE IF EXISTS entity_type_enum;
-- +goose StatementEnd
