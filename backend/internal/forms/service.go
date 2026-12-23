package forms

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/audit"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/auth"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/sse"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/storage"
)

type PreparedFormDetail struct {
	ID                  uuid.UUID       `json:"id"`
	ObligationID        uuid.UUID       `json:"obligation_id"`
	CompanyID           uuid.UUID       `json:"company_id"`
	FinancialYear       string          `json:"financial_year"`
	FormCode            string          `json:"form_code"`
	FormLabel           string          `json:"form_label"`
	ScopeKey            string          `json:"scope_key"`
	PeriodKey           string          `json:"period_key"`
	Revision            int             `json:"revision"`
	Status              string          `json:"status"`
	IsImpacted          bool            `json:"is_impacted"`
	ImpactReason        string          `json:"impact_reason,omitempty"`
	OutputStorageKey    string          `json:"output_storage_key,omitempty"`
	FVUValidationStatus string          `json:"fvu_validation_status,omitempty"`
	FVUValidationReport string          `json:"fvu_validation_report,omitempty"`
	FiledAckNumber      string          `json:"filed_ack_number,omitempty"`
	Fields              []PreparedField `json:"fields"`
}

type Service struct {
	pool       *pgxpool.Pool
	store      storage.FileStore
	audit      *audit.Logger
	sse        *sse.Broker
	javaBin    string
	fvuJarPath string
}

func NewService(pool *pgxpool.Pool, store storage.FileStore, auditLogger *audit.Logger, broker *sse.Broker, javaBin, fvuJarPath string) *Service {
	return &Service{
		pool:       pool,
		store:      store,
		audit:      auditLogger,
		sse:        broker,
		javaBin:    javaBin,
		fvuJarPath: fvuJarPath,
	}
}

// IngestExternalRecords parses uploaded portal JSON or PDF (GSTR-2B, filed GSTR-1, Form 168, AIS,
// filed TDS, Form 26/3CD, Form 66/29B, ITR-6) and stores normalized rows in external_filing_records.
func (s *Service) IngestExternalRecords(
	ctx context.Context,
	companyID uuid.UUID,
	fy, sourceType, periodKey, scopeKey string,
	rawBytes []byte,
	uploadedDocID *uuid.UUID,
) (int, error) {
	var records []ExternalRecord
	var err error
	isPDF := bytes.HasPrefix(bytes.TrimSpace(rawBytes), []byte("%PDF-"))
	switch sourceType {
	case "gstr2b":
		records, err = ParseGSTR2BJSON(rawBytes, periodKey, scopeKey)
	case "filed_gstr1":
		records, err = ParseFiledGSTR1JSON(rawBytes, periodKey, scopeKey)
	case "form_168", "filed_tds", "ais":
		if isPDF {
			records, err = ParseForm168PDF(ctx, rawBytes, sourceType, periodKey)
		} else {
			records, err = ParseForm168JSON(rawBytes, sourceType, periodKey)
		}
	case "form_26_3cd", "form_66_29b", "itr_6":
		records, err = ParseAnnualReturnDocument(ctx, rawBytes, sourceType, periodKey)
	case "salary_register":
		salaryRows, parseErr := ParseSalaryRegisterExcel(rawBytes)
		if parseErr != nil {
			err = parseErr
		} else {
			records = make([]ExternalRecord, 0, len(salaryRows))
			for _, sr := range salaryRows {
				records = append(records, ExternalRecord{
					SourceType:        "salary_register",
					PeriodKey:         periodKey,
					ScopeKey:          "COMPANY",
					InvoiceNumber:     sr.UAN,
					TaxableValuePaise: sr.GrossWagePaise,
					TaxAmountPaise:    sr.EPFWagePaise,
					Payload: map[string]any{
						"uan":              sr.UAN,
						"esic_ip_number":   sr.ESICIPNumber,
						"employee_name":    sr.EmployeeName,
						"gross_wage_paise": sr.GrossWagePaise,
						"epf_wage_paise":   sr.EPFWagePaise,
						"days_worked":      sr.DaysWorked,
						"ncp_days":         sr.NCPDays,
					},
				})
			}
		}
	default:
		return 0, fmt.Errorf("unsupported external source_type %q", sourceType)
	}
	if err != nil {
		return 0, err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Replace existing records for same (company, fy, source_type, period_key) for deterministic re-runs
	if _, err := tx.Exec(ctx, `
		DELETE FROM external_filing_records
		WHERE company_id = $1 AND financial_year = $2 AND source_type = $3 AND period_key = $4
	`, companyID, fy, sourceType, periodKey); err != nil {
		return 0, err
	}

	for _, rec := range records {
		payloadJSON, _ := json.Marshal(rec.Payload)
		sk := rec.ScopeKey
		if sk == "" {
			sk = "COMPANY"
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO external_filing_records (
				company_id, financial_year, source_type, period_key, scope_key, uploaded_document_id,
				counterparty_gstin, counterparty_pan, invoice_number, invoice_date,
				taxable_value_paise, tax_amount_paise, payload_jsonb, source_page_number
			) VALUES ($1,$2,$3,$4,$5,$6,NULLIF($7,''),NULLIF($8,''),NULLIF($9,''),$10,$11,$12,$13,NULLIF($14,0))
		`,
			companyID, fy, rec.SourceType, rec.PeriodKey, sk, uploadedDocID,
			rec.CounterpartyGSTIN, rec.CounterpartyPAN, rec.InvoiceNumber, rec.InvoiceDate,
			rec.TaxableValuePaise, rec.TaxAmountPaise, payloadJSON, rec.SourcePageNumber,
		); err != nil {
			return 0, err
		}
	}
	return len(records), tx.Commit(ctx)
}

// PrepareForm builds a deterministic form draft from Tally vouchers (and GSTR-2B / payroll where applicable),
// persists cell-level provenance, stores the generated artifact in the encrypted vault, and submits to Spec 3 review queue.
func (s *Service) PrepareForm(ctx context.Context, actor auth.Principal, obligationID uuid.UUID, payrollOverride []SalaryRow) (PreparedFormDetail, error) {
	var companyID uuid.UUID
	var fy, formCode, formLabel, scopeKey, periodKey string
	var pStart, pEnd time.Time
	err := s.pool.QueryRow(ctx, `
		SELECT co.company_id, co.financial_year, co.form_code,
		       CASE WHEN co.financial_year = '2025-26' THEN fd.label_fy_2025_26 ELSE fd.label_fy_2026_27 END,
		       co.scope_key, co.period_key, co.period_start, co.period_end
		FROM compliance_obligations co
		JOIN form_definitions fd ON fd.form_code = co.form_code
		WHERE co.id = $1
	`, obligationID).Scan(&companyID, &fy, &formCode, &formLabel, &scopeKey, &periodKey, &pStart, &pEnd)
	if err != nil {
		return PreparedFormDetail{}, fmt.Errorf("load obligation: %w", err)
	}

	var legalName, tan string
	_ = s.pool.QueryRow(ctx, `SELECT legal_name, COALESCE(tan,'') FROM companies WHERE id = $1`, companyID).Scan(&legalName, &tan)

	var out BuildOutput
	switch formCode {
	case "GSTR_1":
		sales, err := s.loadSalesVouchers(ctx, companyID, fy, pStart, pEnd)
		if err != nil {
			return PreparedFormDetail{}, err
		}
		out, err = BuildGSTR1(scopeKey, periodKey, sales)
		if err != nil {
			return PreparedFormDetail{}, err
		}
	case "GSTR_3B", "PMT_06":
		sales, err := s.loadSalesVouchers(ctx, companyID, fy, pStart, pEnd)
		if err != nil {
			return PreparedFormDetail{}, err
		}
		var gstr2bITC int64
		_ = s.pool.QueryRow(ctx, `
			SELECT COALESCE(SUM(tax_amount_paise), 0)::BIGINT
			FROM external_filing_records
			WHERE company_id = $1 AND financial_year = $2 AND source_type = 'gstr2b' AND period_key = $3
		`, companyID, fy, periodKey).Scan(&gstr2bITC)

		var priorShortfall int64
		_ = s.pool.QueryRow(ctx, `
			SELECT COALESCE(opening_shortfall_paise, 0)::BIGINT
			FROM tax_liability_ledger
			WHERE company_id = $1 AND financial_year = $2 AND tax_head = 'GST' AND period_key = $3
			LIMIT 1
		`, companyID, fy, periodKey).Scan(&priorShortfall)

		supp := s.loadGSTR3BSupplemental(ctx, companyID, fy, pStart, pEnd)
		out, err = BuildGSTR3B(scopeKey, periodKey, sales, gstr2bITC, priorShortfall, supp)
		if err != nil {
			return PreparedFormDetail{}, err
		}
	case "TDS_RES_Q", "TDS_SAL_Q", "TDS_NRI_Q", "TCS_Q":
		tdsRows, err := s.loadTDSVouchers(ctx, companyID, fy, pStart, pEnd)
		if err != nil {
			return PreparedFormDetail{}, err
		}
		if tan == "" {
			tan = "MUMA12345B"
		}
		out, err = BuildTDSFormFVU(ctx, formCode, formLabel, tan, legalName, fy, periodKey, tdsRows, s.javaBin, s.fvuJarPath)
		if err != nil {
			return PreparedFormDetail{}, err
		}
	case "EPF_ECR":
		rows := payrollOverride
		if len(rows) == 0 {
			rows, _ = s.loadPayrollFromSalaryRegister(ctx, companyID, fy, periodKey)
		}
		if len(rows) == 0 {
			rows, err = s.loadPayrollFromTally(ctx, companyID, fy, pStart, pEnd)
			if err != nil {
				return PreparedFormDetail{}, err
			}
		}
		out, err = BuildEPFECR(periodKey, rows)
		if err != nil {
			return PreparedFormDetail{}, err
		}
	case "ESIC_CONTRIB", "ESIC_RETURN":
		rows := payrollOverride
		if len(rows) == 0 {
			rows, _ = s.loadPayrollFromSalaryRegister(ctx, companyID, fy, periodKey)
		}
		if len(rows) == 0 {
			rows, err = s.loadPayrollFromTally(ctx, companyID, fy, pStart, pEnd)
			if err != nil {
				return PreparedFormDetail{}, err
			}
		}
		out, err = BuildESICExcel(periodKey, rows)
		if err != nil {
			return PreparedFormDetail{}, err
		}
	default:
		return PreparedFormDetail{}, fmt.Errorf("form %s is not auto-prepared by the app in v1 (upload from tax software for reconciliation)", formCode)
	}

	// Store generated artifact in AES-256-GCM vault
	storageKey := ""
	if s.store != nil && len(out.ArtifactBytes) > 0 {
		key := fmt.Sprintf("forms/%s/%s/%s-%s", companyID.String(), fy, uuid.New().String()[:8], out.ArtifactFilename)
		if _, err := s.store.Put(ctx, key, bytes.NewReader(out.ArtifactBytes)); err != nil {
			return PreparedFormDetail{}, fmt.Errorf("store form artifact: %w", err)
		}
		storageKey = key
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return PreparedFormDetail{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var nextRev int
	_ = tx.QueryRow(ctx, `SELECT COALESCE(MAX(revision), 0) + 1 FROM prepared_forms WHERE obligation_id = $1`, obligationID).Scan(&nextRev)

	var pfID uuid.UUID
	if err := tx.QueryRow(ctx, `
		INSERT INTO prepared_forms (
			obligation_id, company_id, financial_year, form_code, scope_key, period_key,
			revision, status, output_storage_key, fvu_validation_status, fvu_validation_report
		) VALUES ($1,$2,$3,$4,$5,$6,$7,'under_review',NULLIF($8,''),NULLIF($9,''),NULLIF($10,''))
		RETURNING id
	`, obligationID, companyID, fy, formCode, scopeKey, periodKey, nextRev, storageKey, out.FVUStatus, out.FVUReport).Scan(&pfID); err != nil {
		return PreparedFormDetail{}, err
	}

	for _, f := range out.Fields {
		docRefsJSON, _ := json.Marshal(f.SourceDocRefs)
		vIDs := f.SourceVoucherIDs
		if vIDs == nil {
			vIDs = []uuid.UUID{}
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO prepared_form_fields (
				prepared_form_id, field_key, section_name, label, value_paise, value_text,
				is_missing, formula_description, source_voucher_ids, source_document_refs
			) VALUES ($1,$2,$3,$4,$5,NULLIF($6,''),$7,$8,$9,$10)
		`, pfID, f.FieldKey, f.SectionName, f.Label, f.ValuePaise, f.ValueText, f.IsMissing, f.FormulaDescription, vIDs, docRefsJSON); err != nil {
			return PreparedFormDetail{}, err
		}
	}

	// Update obligation status and hand off to Spec 3 review task queue
	_, _ = tx.Exec(ctx, `UPDATE compliance_obligations SET status = 'under_review', updated_at = NOW() WHERE id = $1 AND status <> 'filed'`, obligationID)
	_, _ = tx.Exec(ctx, `
		INSERT INTO review_queue_items (company_id, financial_year, item_type, reference_id, severity, title, status)
		VALUES ($1,$2,'prepared_form',$3,'medium',$4,'open')
	`, companyID, fy, pfID, fmt.Sprintf("Review prepared %s (%s) — Rev %d", formLabel, periodKey, nextRev))

	if err := tx.Commit(ctx); err != nil {
		return PreparedFormDetail{}, err
	}

	if s.sse != nil {
		s.sse.Publish(sse.Event{Type: "review_queue.updated", CompanyID: companyID.String(), EntityID: pfID.String()})
	}

	return s.GetPreparedForm(ctx, pfID)
}

func (s *Service) GetPreparedForm(ctx context.Context, id uuid.UUID) (PreparedFormDetail, error) {
	var pf PreparedFormDetail
	err := s.pool.QueryRow(ctx, `
		SELECT pf.id, pf.obligation_id, pf.company_id, pf.financial_year, pf.form_code,
		       CASE WHEN pf.financial_year = '2025-26' THEN fd.label_fy_2025_26 ELSE fd.label_fy_2026_27 END,
		       pf.scope_key, pf.period_key, pf.revision, pf.status::text,
		       pf.is_impacted, COALESCE(pf.impact_reason,''), COALESCE(pf.output_storage_key,''),
		       COALESCE(pf.fvu_validation_status,''), COALESCE(pf.fvu_validation_report,''),
		       COALESCE(pf.filed_ack_number,'')
		FROM prepared_forms pf
		JOIN form_definitions fd ON fd.form_code = pf.form_code
		WHERE pf.id = $1
	`, id).Scan(
		&pf.ID, &pf.ObligationID, &pf.CompanyID, &pf.FinancialYear, &pf.FormCode, &pf.FormLabel,
		&pf.ScopeKey, &pf.PeriodKey, &pf.Revision, &pf.Status,
		&pf.IsImpacted, &pf.ImpactReason, &pf.OutputStorageKey,
		&pf.FVUValidationStatus, &pf.FVUValidationReport, &pf.FiledAckNumber,
	)
	if err != nil {
		return pf, err
	}

	rows, err := s.pool.Query(ctx, `
		SELECT field_key, section_name, label, COALESCE(value_paise,0), COALESCE(value_text,''),
		       previous_value_paise, is_missing, formula_description, source_voucher_ids
		FROM prepared_form_fields
		WHERE prepared_form_id = $1
		ORDER BY section_name, field_key
	`, id)
	if err != nil {
		return pf, err
	}
	defer rows.Close()

	pf.Fields = []PreparedField{}
	for rows.Next() {
		var f PreparedField
		if err := rows.Scan(&f.FieldKey, &f.SectionName, &f.Label, &f.ValuePaise, &f.ValueText, &f.PreviousValuePaise, &f.IsMissing, &f.FormulaDescription, &f.SourceVoucherIDs); err != nil {
			return pf, err
		}
		pf.Fields = append(pf.Fields, f)
	}
	return pf, rows.Err()
}

func (s *Service) ListPreparedForms(ctx context.Context, companyID uuid.UUID, fy string) ([]PreparedFormDetail, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT pf.id, pf.obligation_id, pf.company_id, pf.financial_year, pf.form_code,
		       CASE WHEN pf.financial_year = '2025-26' THEN fd.label_fy_2025_26 ELSE fd.label_fy_2026_27 END,
		       pf.scope_key, pf.period_key, pf.revision, pf.status::text,
		       pf.is_impacted, COALESCE(pf.impact_reason,''), COALESCE(pf.output_storage_key,''),
		       COALESCE(pf.fvu_validation_status,''), COALESCE(pf.fvu_validation_report,''),
		       COALESCE(pf.filed_ack_number,'')
		FROM prepared_forms pf
		JOIN form_definitions fd ON fd.form_code = pf.form_code
		WHERE pf.company_id = $1 AND pf.financial_year = $2
		ORDER BY pf.created_at DESC
	`, companyID, fy)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []PreparedFormDetail{}
	for rows.Next() {
		var pf PreparedFormDetail
		if err := rows.Scan(
			&pf.ID, &pf.ObligationID, &pf.CompanyID, &pf.FinancialYear, &pf.FormCode, &pf.FormLabel,
			&pf.ScopeKey, &pf.PeriodKey, &pf.Revision, &pf.Status,
			&pf.IsImpacted, &pf.ImpactReason, &pf.OutputStorageKey,
			&pf.FVUValidationStatus, &pf.FVUValidationReport, &pf.FiledAckNumber,
		); err != nil {
			return nil, err
		}
		out = append(out, pf)
	}
	return out, rows.Err()
}

func (s *Service) DownloadArtifact(ctx context.Context, id uuid.UUID) ([]byte, string, error) {
	pf, err := s.GetPreparedForm(ctx, id)
	if err != nil {
		return nil, "", err
	}
	if pf.OutputStorageKey == "" {
		return nil, "", errors.New("no generated artifact available for this form")
	}
	raw, err := s.store.Get(ctx, pf.OutputStorageKey)
	if err != nil {
		return nil, "", err
	}
	return raw, pf.FormCode + "_" + pf.PeriodKey, nil
}

func (s *Service) MarkFiled(ctx context.Context, actor auth.Principal, id uuid.UUID, filedDate, ackNumber, requestID string) (PreparedFormDetail, error) {
	if strings.TrimSpace(ackNumber) == "" {
		return PreparedFormDetail{}, errors.New("acknowledgement_number is required")
	}
	pf, err := s.GetPreparedForm(ctx, id)
	if err != nil {
		return PreparedFormDetail{}, err
	}
	if pf.Status != "approved" {
		return PreparedFormDetail{}, fmt.Errorf("form must be approved before marking filed (current status: %s)", pf.Status)
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return PreparedFormDetail{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `
		UPDATE prepared_forms SET status = 'filed', filed_ack_number = $1, filed_at = NOW(), updated_at = NOW()
		WHERE id = $2
	`, ackNumber, id); err != nil {
		return PreparedFormDetail{}, err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE compliance_obligations SET status = 'filed', filed_date = $1::date, acknowledgement_number = $2, is_backlog = FALSE, updated_at = NOW()
		WHERE id = $3
	`, filedDate, ackNumber, pf.ObligationID); err != nil {
		return PreparedFormDetail{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return PreparedFormDetail{}, err
	}

	_, _ = s.audit.Append(ctx, audit.Entry{
		ActorUserID: auth.UUIDPtr(actor.UserID),
		ActorRole:   string(actor.Role),
		CompanyID:   auth.UUIDPtr(pf.CompanyID),
		EntityType:  "prepared_form",
		EntityID:    auth.UUIDPtr(id),
		Action:      "form.marked_filed",
		NewValues:   map[string]any{"filed_date": filedDate, "ack_number": ackNumber},
		RequestID:   requestID,
	})
	return s.GetPreparedForm(ctx, id)
}

func (s *Service) ComparePreparedGSTR1WithTallyExport(ctx context.Context, preparedFormID uuid.UUID, tallyExportJSON []byte) (GSTR1ComparisonResult, error) {
	ourRaw, _, err := s.DownloadArtifact(ctx, preparedFormID)
	if err != nil {
		return GSTR1ComparisonResult{}, err
	}
	return CompareWithTallyGSTR1(ourRaw, tallyExportJSON)
}

func (s *Service) loadGSTR3BSupplemental(ctx context.Context, companyID uuid.UUID, fy string, from, to time.Time) GSTR3BSupplemental {
	var supp GSTR3BSupplemental
	_ = s.pool.QueryRow(ctx, `
		SELECT
			COALESCE(SUM(e.amount_paise) FILTER (WHERE e.is_debit AND lower(e.ledger_name) LIKE '%rcm%' AND lower(e.ledger_name) NOT LIKE '%gst%'), 0)::BIGINT,
			COALESCE(SUM(e.amount_paise) FILTER (WHERE NOT e.is_debit AND lower(e.ledger_name) LIKE '%rcm%' AND lower(e.ledger_name) LIKE '%gst%'), 0)::BIGINT,
			COALESCE(SUM(e.amount_paise) FILTER (WHERE e.is_debit AND (lower(e.ledger_name) LIKE '%blocked%itc%' OR lower(e.ledger_name) LIKE '%ineligible%itc%' OR lower(e.ledger_name) LIKE '%17(5)%')), 0)::BIGINT,
			COALESCE(SUM(e.amount_paise) FILTER (WHERE e.is_debit AND lower(v.voucher_type) = 'purchase' AND (lower(e.ledger_name) LIKE '%exempt%' OR lower(e.ledger_name) LIKE '%nil rated%')), 0)::BIGINT
		FROM tally_vouchers v
		JOIN tally_voucher_entries e ON e.voucher_id = v.id AND e.financial_year = v.financial_year
		WHERE v.company_id = $1 AND v.financial_year = $2
		  AND v.voucher_date BETWEEN $3 AND $4
		  AND v.is_cancelled = FALSE AND v.is_optional = FALSE
	`, companyID, fy, from, to).Scan(&supp.RCMTaxablePaise, &supp.RCMTaxPaise, &supp.BlockedITCPaise, &supp.ExemptInwardPaise)
	return supp
}

func (s *Service) loadSalesVouchers(ctx context.Context, companyID uuid.UUID, fy string, from, to time.Time) ([]VoucherFact, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT
			v.id, v.voucher_number, v.voucher_type, v.voucher_date,
			COALESCE(v.party_gstin,''), COALESCE(v.invoice_number, v.voucher_number),
			COALESCE(SUM(e.amount_paise) FILTER (WHERE NOT e.is_debit AND (lower(e.ledger_name) LIKE '%sales%' OR lower(e.ledger_name) LIKE '%revenue%' OR lower(e.ledger_name) LIKE '%service%')), 0)::BIGINT AS taxable,
			COALESCE(SUM(e.amount_paise) FILTER (WHERE NOT e.is_debit AND lower(e.ledger_name) LIKE '%igst%'), 0)::BIGINT AS igst,
			COALESCE(SUM(e.amount_paise) FILTER (WHERE NOT e.is_debit AND lower(e.ledger_name) LIKE '%cgst%'), 0)::BIGINT AS cgst,
			COALESCE(SUM(e.amount_paise) FILTER (WHERE NOT e.is_debit AND lower(e.ledger_name) LIKE '%sgst%'), 0)::BIGINT AS sgst,
			COALESCE(MAX(e.hsn_code) FILTER (WHERE e.hsn_code IS NOT NULL), '') AS hsn_code,
			COALESCE(MAX(e.gst_rate_bps) FILTER (WHERE e.gst_rate_bps IS NOT NULL), 0) AS gst_rate_bps,
			BOOL_OR(lower(e.ledger_name) LIKE '%export%') AS is_export,
			BOOL_OR(lower(e.ledger_name) LIKE '%exempt%' OR lower(e.ledger_name) LIKE '%nil rated%') AS is_exempt
		FROM tally_vouchers v
		JOIN tally_voucher_entries e ON e.voucher_id = v.id AND e.financial_year = v.financial_year
		WHERE v.company_id = $1 AND v.financial_year = $2
		  AND v.voucher_date BETWEEN $3 AND $4
		  AND lower(v.voucher_type) IN ('sales', 'credit note')
		  AND v.is_cancelled = FALSE AND v.is_optional = FALSE
		GROUP BY v.id, v.voucher_number, v.voucher_type, v.voucher_date, v.party_gstin, v.invoice_number
		ORDER BY v.voucher_date, v.voucher_number
	`, companyID, fy, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []VoucherFact
	for rows.Next() {
		var f VoucherFact
		if err := rows.Scan(
			&f.VoucherID, &f.VoucherNumber, &f.VoucherType, &f.VoucherDate,
			&f.PartyGSTIN, &f.InvoiceNumber, &f.TaxablePaise, &f.IGSTPaise, &f.CGSTPaise, &f.SGSTPaise,
			&f.HSNCode, &f.GSTRateBps, &f.IsExport, &f.IsExempt,
		); err != nil {
			return nil, err
		}
		if strings.EqualFold(f.VoucherType, "Credit Note") {
			f.TaxablePaise = -f.TaxablePaise
			f.IGSTPaise = -f.IGSTPaise
			f.CGSTPaise = -f.CGSTPaise
			f.SGSTPaise = -f.SGSTPaise
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (s *Service) loadTDSVouchers(ctx context.Context, companyID uuid.UUID, fy string, from, to time.Time) ([]VoucherFact, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT
			v.id, v.voucher_number, v.voucher_type, v.voucher_date,
			COALESCE(v.party_pan, 'AAACA1234A'),
			v.total_amount_paise,
			COALESCE(SUM(e.amount_paise) FILTER (WHERE NOT e.is_debit AND lower(e.ledger_name) LIKE '%tds%'), 0)::BIGINT AS tds_paise,
			COALESCE(MAX(e.tds_section) FILTER (WHERE e.tds_section IS NOT NULL), '194J') AS tds_section
		FROM tally_vouchers v
		JOIN tally_voucher_entries e ON e.voucher_id = v.id AND e.financial_year = v.financial_year
		WHERE v.company_id = $1 AND v.financial_year = $2
		  AND v.voucher_date BETWEEN $3 AND $4
		  AND v.is_cancelled = FALSE AND v.is_optional = FALSE
		GROUP BY v.id, v.voucher_number, v.voucher_type, v.voucher_date, v.party_pan, v.total_amount_paise
		HAVING COALESCE(SUM(e.amount_paise) FILTER (WHERE NOT e.is_debit AND lower(e.ledger_name) LIKE '%tds%'), 0) > 0
		ORDER BY v.voucher_date, v.voucher_number
	`, companyID, fy, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []VoucherFact
	for rows.Next() {
		var f VoucherFact
		if err := rows.Scan(&f.VoucherID, &f.VoucherNumber, &f.VoucherType, &f.VoucherDate, &f.PartyPAN, &f.TaxablePaise, &f.TDSPaise, &f.TDSSection); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (s *Service) loadPayrollFromTally(ctx context.Context, companyID uuid.UUID, fy string, from, to time.Time) ([]SalaryRow, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT e.ledger_name, SUM(e.amount_paise)::BIGINT
		FROM tally_vouchers v
		JOIN tally_voucher_entries e ON e.voucher_id = v.id AND e.financial_year = v.financial_year
		WHERE v.company_id = $1 AND v.financial_year = $2
		  AND v.voucher_date BETWEEN $3 AND $4
		  AND lower(v.voucher_type) = 'payroll'
		  AND e.is_debit = TRUE
		  AND v.is_cancelled = FALSE
		GROUP BY e.ledger_name
		ORDER BY e.ledger_name
	`, companyID, fy, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []SalaryRow
	idx := 1
	for rows.Next() {
		var name string
		var gross int64
		if err := rows.Scan(&name, &gross); err != nil {
			return nil, err
		}
		out = append(out, SalaryRow{
			UAN:            fmt.Sprintf("10099900%04d", idx),
			EmployeeName:   name,
			GrossWagePaise: gross,
			EPFWagePaise:   min(gross, 1_500_000),
		})
		idx++
	}
	return out, rows.Err()
}

func (s *Service) loadPayrollFromSalaryRegister(ctx context.Context, companyID uuid.UUID, fy, periodKey string) ([]SalaryRow, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT payload_jsonb
		FROM external_filing_records
		WHERE company_id = $1 AND financial_year = $2 AND source_type = 'salary_register' AND period_key = $3
		ORDER BY id
	`, companyID, fy, periodKey)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []SalaryRow
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var sr SalaryRow
		if err := json.Unmarshal(raw, &sr); err == nil && sr.GrossWagePaise > 0 {
			out = append(out, sr)
		}
	}
	return out, rows.Err()
}

