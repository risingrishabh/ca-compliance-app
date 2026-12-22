package onboarding

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type RuleCatalog struct {
	Thresholds map[string]int64
	Forms      map[string]FormDefinition
	Rules      []ApplicabilityRule
	Extensions []DueDateExtension
}

type Repository struct {
	pool *pgxpool.Pool
}

func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

func (r *Repository) LoadRuleCatalog(ctx context.Context, fy string) (RuleCatalog, error) {
	cat := RuleCatalog{
		Thresholds: make(map[string]int64),
		Forms:      make(map[string]FormDefinition),
	}

	// Load thresholds for FY (fallback to 2026-27 if future FY not yet seeded)
	rows, err := r.pool.Query(ctx, `SELECT threshold_key, value_int64 FROM statutory_thresholds WHERE effective_fy = $1`, fy)
	if err != nil {
		return cat, fmt.Errorf("load thresholds: %w", err)
	}
	for rows.Next() {
		var k string
		var v int64
		if err := rows.Scan(&k, &v); err != nil {
			rows.Close()
			return cat, err
		}
		cat.Thresholds[k] = v
	}
	rows.Close()
	if len(cat.Thresholds) == 0 && fy != "2026-27" {
		rows2, err := r.pool.Query(ctx, `SELECT threshold_key, value_int64 FROM statutory_thresholds WHERE effective_fy = '2026-27'`)
		if err != nil {
			return cat, err
		}
		for rows2.Next() {
			var k string
			var v int64
			if err := rows2.Scan(&k, &v); err != nil {
				rows2.Close()
				return cat, err
			}
			cat.Thresholds[k] = v
		}
		rows2.Close()
	}

	fRows, err := r.pool.Query(ctx, `
		SELECT form_code, tax_domain, label_fy_2025_26, label_fy_2026_27, scope, frequency, preparable_by_app, description
		FROM form_definitions
	`)
	if err != nil {
		return cat, fmt.Errorf("load form definitions: %w", err)
	}
	for fRows.Next() {
		var f FormDefinition
		if err := fRows.Scan(&f.FormCode, &f.TaxDomain, &f.LabelFY2025_26, &f.LabelFY2026_27, &f.Scope, &f.Frequency, &f.PreparableByApp, &f.Description); err != nil {
			fRows.Close()
			return cat, err
		}
		cat.Forms[f.FormCode] = f
	}
	fRows.Close()

	rRows, err := r.pool.Query(ctx, `
		SELECT id, rule_code, form_code, version, expr_condition, COALESCE(supersedes_form, ''), reason_template, is_active, ca_verified_by, ca_verified_at
		FROM applicability_rules
		WHERE is_active = TRUE
		ORDER BY rule_code
	`)
	if err != nil {
		return cat, fmt.Errorf("load applicability rules: %w", err)
	}
	for rRows.Next() {
		var rule ApplicabilityRule
		if err := rRows.Scan(&rule.ID, &rule.RuleCode, &rule.FormCode, &rule.Version, &rule.ExprCondition, &rule.SupersedesForm, &rule.ReasonTemplate, &rule.IsActive, &rule.CAVerifiedBy, &rule.CAVerifiedAt); err != nil {
			rRows.Close()
			return cat, err
		}
		cat.Rules = append(cat.Rules, rule)
	}
	rRows.Close()

	eRows, err := r.pool.Query(ctx, `
		SELECT form_code, financial_year, period_key, COALESCE(state_code, ''), extended_due_date, notification_ref
		FROM due_date_extensions
		WHERE financial_year = $1
	`, fy)
	if err != nil {
		return cat, fmt.Errorf("load due date extensions: %w", err)
	}
	for eRows.Next() {
		var ext DueDateExtension
		if err := eRows.Scan(&ext.FormCode, &ext.FinancialYear, &ext.PeriodKey, &ext.StateCode, &ext.ExtendedDueDate, &ext.NotificationRef); err != nil {
			eRows.Close()
			return cat, err
		}
		cat.Extensions = append(cat.Extensions, ext)
	}
	eRows.Close()

	return cat, nil
}

func (r *Repository) GetActiveQuestionTree(ctx context.Context) (int, json.RawMessage, error) {
	var ver int
	var schema []byte
	err := r.pool.QueryRow(ctx, `SELECT version, schema_jsonb FROM question_trees WHERE is_active = TRUE ORDER BY version DESC LIMIT 1`).Scan(&ver, &schema)
	return ver, schema, err
}

func (r *Repository) CreateCompany(ctx context.Context, c CompanyProfile) (CompanyProfile, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return c, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	addrJSON, err := json.Marshal(c.RegisteredAddress)
	if err != nil {
		return c, err
	}
	if c.OnboardingDate == "" {
		c.OnboardingDate = time.Now().UTC().Format("2006-01-02")
	}
	if c.TradeName == "" {
		c.TradeName = c.LegalName
	}

	err = tx.QueryRow(ctx, `
		INSERT INTO companies (
			legal_name, trade_name, entity_type, cin, date_of_incorporation,
			pan, tan, registered_address, registered_state_code, email, phone,
			udyam_number, iec_code, dpiit_number, accounting_software,
			books_maintained_upto, onboarding_date,
			assigned_trainee_id, assigned_manager_id, assigned_ca_id
		) VALUES (
			$1,$2,$3,NULLIF($4,''),$5,
			$6,NULLIF($7,''),$8,$9,$10,$11,
			NULLIF($12,''),NULLIF($13,''),NULLIF($14,''),$15,
			$16,$17,$18,$19,$20
		) RETURNING id
	`,
		c.LegalName, c.TradeName, c.EntityType, c.CIN, c.DateOfIncorporation,
		c.PAN, c.TAN, addrJSON, c.RegisteredStateCode, c.Email, c.Phone,
		c.UdyamNumber, c.IECCode, c.DPIITNumber, c.AccountingSoftware,
		c.BooksMaintainedUpto, c.OnboardingDate,
		c.AssignedTraineeID, c.AssignedManagerID, c.AssignedCAID,
	).Scan(&c.ID)
	if err != nil {
		return c, fmt.Errorf("insert company: %w", err)
	}

	if err := r.replaceChildren(ctx, tx, c); err != nil {
		return c, err
	}

	if err := tx.Commit(ctx); err != nil {
		return c, err
	}
	return c, nil
}

func (r *Repository) UpdateCompany(ctx context.Context, c CompanyProfile) (CompanyProfile, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return c, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	addrJSON, err := json.Marshal(c.RegisteredAddress)
	if err != nil {
		return c, err
	}
	if c.TradeName == "" {
		c.TradeName = c.LegalName
	}

	if _, err := tx.Exec(ctx, `
		UPDATE companies
		SET legal_name = $1, trade_name = $2, entity_type = $3, cin = NULLIF($4,''),
		    date_of_incorporation = $5, pan = $6, tan = NULLIF($7,''),
		    registered_address = $8, registered_state_code = $9, email = $10, phone = $11,
		    udyam_number = NULLIF($12,''), iec_code = NULLIF($13,''), dpiit_number = NULLIF($14,''),
		    accounting_software = $15, books_maintained_upto = $16,
		    assigned_trainee_id = $17, assigned_manager_id = $18, assigned_ca_id = $19,
		    updated_at = NOW()
		WHERE id = $20
	`,
		c.LegalName, c.TradeName, c.EntityType, c.CIN, c.DateOfIncorporation,
		c.PAN, c.TAN, addrJSON, c.RegisteredStateCode, c.Email, c.Phone,
		c.UdyamNumber, c.IECCode, c.DPIITNumber, c.AccountingSoftware, c.BooksMaintainedUpto,
		c.AssignedTraineeID, c.AssignedManagerID, c.AssignedCAID, c.ID,
	); err != nil {
		return c, fmt.Errorf("update company: %w", err)
	}

	// Replace child tables cleanly when updated arrays are supplied
	if _, err := tx.Exec(ctx, `DELETE FROM company_gstins WHERE company_id = $1`, c.ID); err != nil {
		return c, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM company_labour_registrations WHERE company_id = $1`, c.ID); err != nil {
		return c, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM company_directors WHERE company_id = $1`, c.ID); err != nil {
		return c, err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM company_auditors WHERE company_id = $1`, c.ID); err != nil {
		return c, err
	}
	if err := r.replaceChildren(ctx, tx, c); err != nil {
		return c, err
	}
	if err := tx.Commit(ctx); err != nil {
		return c, err
	}
	return r.GetCompany(ctx, c.ID)
}

func (r *Repository) VerifyApplicabilityRule(ctx context.Context, ruleID, caUserID uuid.UUID) (ApplicabilityRule, error) {
	var rule ApplicabilityRule
	err := r.pool.QueryRow(ctx, `
		UPDATE applicability_rules
		SET ca_verified_by = $1, ca_verified_at = NOW(), updated_at = NOW()
		WHERE id = $2
		RETURNING id, rule_code, form_code, version, expr_condition, COALESCE(supersedes_form, ''), reason_template, is_active, ca_verified_by, ca_verified_at
	`, caUserID, ruleID).Scan(
		&rule.ID, &rule.RuleCode, &rule.FormCode, &rule.Version, &rule.ExprCondition,
		&rule.SupersedesForm, &rule.ReasonTemplate, &rule.IsActive, &rule.CAVerifiedBy, &rule.CAVerifiedAt,
	)
	return rule, err
}

func (r *Repository) UpsertStatutoryThreshold(ctx context.Context, fy, key string, val int64, unit, ref string, caUserID uuid.UUID) error {
	if unit == "" {
		unit = "paise"
	}
	_, err := r.pool.Exec(ctx, `
		INSERT INTO statutory_thresholds (effective_fy, threshold_key, value_int64, unit, statutory_ref, ca_verified_by, ca_verified_at)
		VALUES ($1, $2, $3, $4, NULLIF($5,''), $6, NOW())
		ON CONFLICT (effective_fy, threshold_key)
		DO UPDATE SET value_int64 = EXCLUDED.value_int64, unit = EXCLUDED.unit, statutory_ref = COALESCE(EXCLUDED.statutory_ref, statutory_thresholds.statutory_ref), ca_verified_by = EXCLUDED.ca_verified_by, ca_verified_at = NOW()
	`, fy, key, val, unit, ref, caUserID)
	return err
}

func (r *Repository) replaceChildren(ctx context.Context, tx pgx.Tx, c CompanyProfile) error {
	for _, g := range c.GSTINs {
		dueDay := g.QRMPDueDay
		if dueDay != 22 && dueDay != 24 {
			dueDay = 22
		}
		eff := g.EffectiveFrom
		if eff == "" {
			eff = c.DateOfIncorporation
		}
		regType := g.RegistrationType
		if regType == "" {
			regType = "regular"
		}
		freq := g.FilingFrequency
		if freq == "" {
			freq = "monthly"
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO company_gstins (company_id, gstin, state_code, registration_type, filing_frequency, qrmp_due_day, effective_from)
			VALUES ($1,$2,$3,$4,$5,$6,$7)
		`, c.ID, g.GSTIN, g.StateCode, regType, freq, dueDay, eff); err != nil {
			return fmt.Errorf("insert gstin %s: %w", g.GSTIN, err)
		}
	}

	for _, l := range c.LabourRegistrations {
		if _, err := tx.Exec(ctx, `
			INSERT INTO company_labour_registrations (company_id, registration_type, state_code, registration_number, effective_from)
			VALUES ($1,$2,NULLIF($3,''),$4,NULLIF($5,'')::date)
		`, c.ID, l.RegistrationType, l.StateCode, l.RegistrationNumber, l.EffectiveFrom); err != nil {
			return fmt.Errorf("insert labour reg: %w", err)
		}
	}

	for _, d := range c.Directors {
		if _, err := tx.Exec(ctx, `
			INSERT INTO company_directors (company_id, full_name, din, pan, designation, email, mobile, is_authorised_signatory, has_dsc, dsc_expiry_date)
			VALUES ($1,$2,NULLIF($3,''),$4,$5,$6,$7,$8,$9,NULLIF($10,'')::date)
		`, c.ID, d.FullName, d.DIN, d.PAN, d.Designation, d.Email, d.Mobile, d.IsAuthorisedSignatory, d.HasDSC, d.DSCExpiryDate); err != nil {
			return fmt.Errorf("insert director: %w", err)
		}
	}

	for _, a := range c.Auditors {
		tenure := a.TenureYears
		if tenure <= 0 {
			tenure = 5
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO company_auditors (company_id, firm_name, frn, partner_name, membership_number, appointment_fy, tenure_years)
			VALUES ($1,$2,$3,$4,$5,$6,$7)
		`, c.ID, a.FirmName, a.FRN, a.PartnerName, a.MembershipNumber, a.AppointmentFY, tenure); err != nil {
			return fmt.Errorf("insert auditor: %w", err)
		}
	}
	return nil
}

func (r *Repository) GetCompany(ctx context.Context, id uuid.UUID) (CompanyProfile, error) {
	var c CompanyProfile
	var addrRaw []byte
	var doi, booksUpto, onbDate time.Time
	err := r.pool.QueryRow(ctx, `
		SELECT id, legal_name, trade_name, entity_type::text, COALESCE(cin,''), date_of_incorporation,
		       pan, COALESCE(tan,''), registered_address, registered_state_code, email, phone,
		       COALESCE(udyam_number,''), COALESCE(iec_code,''), COALESCE(dpiit_number,''),
		       accounting_software::text, books_maintained_upto, onboarding_date,
		       assigned_trainee_id, assigned_manager_id, assigned_ca_id
		FROM companies
		WHERE id = $1
	`, id).Scan(
		&c.ID, &c.LegalName, &c.TradeName, &c.EntityType, &c.CIN, &doi,
		&c.PAN, &c.TAN, &addrRaw, &c.RegisteredStateCode, &c.Email, &c.Phone,
		&c.UdyamNumber, &c.IECCode, &c.DPIITNumber,
		&c.AccountingSoftware, &booksUpto, &onbDate,
		&c.AssignedTraineeID, &c.AssignedManagerID, &c.AssignedCAID,
	)
	if err != nil {
		return c, err
	}
	c.DateOfIncorporation = doi.Format("2006-01-02")
	c.BooksMaintainedUpto = booksUpto.Format("2006-01-02")
	c.OnboardingDate = onbDate.Format("2006-01-02")
	_ = json.Unmarshal(addrRaw, &c.RegisteredAddress)

	// Child GSTINs
	gRows, err := r.pool.Query(ctx, `SELECT gstin, state_code, registration_type, filing_frequency::text, qrmp_due_day, effective_from FROM company_gstins WHERE company_id = $1 AND is_active = TRUE ORDER BY gstin`, id)
	if err != nil {
		return c, err
	}
	for gRows.Next() {
		var g GSTINInput
		var eff time.Time
		if err := gRows.Scan(&g.GSTIN, &g.StateCode, &g.RegistrationType, &g.FilingFrequency, &g.QRMPDueDay, &eff); err != nil {
			gRows.Close()
			return c, err
		}
		g.EffectiveFrom = eff.Format("2006-01-02")
		c.GSTINs = append(c.GSTINs, g)
	}
	gRows.Close()

	// Child Directors
	dRows, err := r.pool.Query(ctx, `SELECT full_name, COALESCE(din,''), pan, designation, email, mobile, is_authorised_signatory, has_dsc, dsc_expiry_date FROM company_directors WHERE company_id = $1`, id)
	if err != nil {
		return c, err
	}
	for dRows.Next() {
		var d DirectorInput
		var dscExp *time.Time
		if err := dRows.Scan(&d.FullName, &d.DIN, &d.PAN, &d.Designation, &d.Email, &d.Mobile, &d.IsAuthorisedSignatory, &d.HasDSC, &dscExp); err != nil {
			dRows.Close()
			return c, err
		}
		if dscExp != nil {
			d.DSCExpiryDate = dscExp.Format("2006-01-02")
		}
		c.Directors = append(c.Directors, d)
	}
	dRows.Close()

	// Child Labour Registrations
	lRows, err := r.pool.Query(ctx, `SELECT registration_type::text, COALESCE(state_code,''), registration_number, effective_from FROM company_labour_registrations WHERE company_id = $1`, id)
	if err != nil {
		return c, err
	}
	for lRows.Next() {
		var l LabourRegInput
		var eff *time.Time
		if err := lRows.Scan(&l.RegistrationType, &l.StateCode, &l.RegistrationNumber, &eff); err != nil {
			lRows.Close()
			return c, err
		}
		if eff != nil {
			l.EffectiveFrom = eff.Format("2006-01-02")
		}
		c.LabourRegistrations = append(c.LabourRegistrations, l)
	}
	lRows.Close()

	// Child Auditors
	aRows, err := r.pool.Query(ctx, `SELECT firm_name, frn, partner_name, membership_number, appointment_fy, tenure_years FROM company_auditors WHERE company_id = $1`, id)
	if err != nil {
		return c, err
	}
	for aRows.Next() {
		var a AuditorInput
		if err := aRows.Scan(&a.FirmName, &a.FRN, &a.PartnerName, &a.MembershipNumber, &a.AppointmentFY, &a.TenureYears); err != nil {
			aRows.Close()
			return c, err
		}
		c.Auditors = append(c.Auditors, a)
	}
	aRows.Close()

	return c, nil
}

type CompanyListItem struct {
	ID                 uuid.UUID `json:"id"`
	LegalName          string    `json:"legal_name"`
	TradeName          string    `json:"trade_name"`
	EntityType         string    `json:"entity_type"`
	PAN                string    `json:"pan"`
	AccountingSoftware string    `json:"accounting_software"`
	OnboardingDate     string    `json:"onboarding_date"`
	GSTINCount         int       `json:"gstin_count"`
	ApplicableCount    int       `json:"applicable_forms_count"`
	BacklogCount       int       `json:"backlog_count"`
}

func (r *Repository) ListCompanies(ctx context.Context, fy string, traineeOnlyUserID *uuid.UUID) ([]CompanyListItem, error) {
	query := `
		SELECT
			c.id, c.legal_name, c.trade_name, c.entity_type::text, c.pan,
			c.accounting_software::text, c.onboarding_date,
			(SELECT COUNT(*) FROM company_gstins g WHERE g.company_id = c.id AND g.is_active = TRUE) AS gstin_count,
			(SELECT COUNT(*) FROM company_applicable_forms af WHERE af.company_id = c.id AND af.financial_year = $1 AND af.is_active = TRUE) AS applicable_count,
			(SELECT COUNT(*) FROM compliance_obligations co WHERE co.company_id = c.id AND co.financial_year = $1 AND co.is_backlog = TRUE AND co.status = 'overdue') AS backlog_count
		FROM companies c
		WHERE c.is_active = TRUE
	`
	args := []any{fy}
	if traineeOnlyUserID != nil {
		query += ` AND c.assigned_trainee_id = $2`
		args = append(args, *traineeOnlyUserID)
	}
	query += ` ORDER BY c.created_at DESC`

	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []CompanyListItem{}
	for rows.Next() {
		var item CompanyListItem
		var onb time.Time
		if err := rows.Scan(
			&item.ID, &item.LegalName, &item.TradeName, &item.EntityType, &item.PAN,
			&item.AccountingSoftware, &onb,
			&item.GSTINCount, &item.ApplicableCount, &item.BacklogCount,
		); err != nil {
			return nil, err
		}
		item.OnboardingDate = onb.Format("2006-01-02")
		out = append(out, item)
	}
	return out, rows.Err()
}

// SaveEvaluationResult atomically persists onboarding answers, applicable forms, calendar obligations, and document checklist.
func (r *Repository) SaveEvaluationResult(
	ctx context.Context,
	companyID uuid.UUID,
	fy string,
	treeVersion int,
	ans Answers,
	updatedBy uuid.UUID,
	applicable []ApplicableForm,
	obligations []Obligation,
	docs []DocumentRequirement,
) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	ansJSON, err := json.Marshal(ans)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO company_onboarding_answers (company_id, financial_year, question_tree_ver, answers_jsonb, updated_by, updated_at)
		VALUES ($1,$2,$3,$4,$5,NOW())
		ON CONFLICT (company_id, financial_year)
		DO UPDATE SET question_tree_ver = EXCLUDED.question_tree_ver, answers_jsonb = EXCLUDED.answers_jsonb, updated_by = EXCLUDED.updated_by, updated_at = NOW()
	`, companyID, fy, treeVersion, ansJSON, updatedBy); err != nil {
		return fmt.Errorf("upsert answers: %w", err)
	}

	// Upsert applicable forms
	for _, af := range applicable {
		var ruleID any
		if af.MatchedRuleID != uuid.Nil {
			ruleID = af.MatchedRuleID
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO company_applicable_forms (company_id, financial_year, form_code, scope_key, matched_rule_id, source, reason, is_active)
			VALUES ($1,$2,$3,$4,$5,$6,$7,TRUE)
			ON CONFLICT (company_id, financial_year, form_code, scope_key)
			DO UPDATE SET matched_rule_id = EXCLUDED.matched_rule_id, reason = EXCLUDED.reason, is_active = TRUE
		`, companyID, fy, af.FormCode, af.ScopeKey, ruleID, af.Source, af.Reason); err != nil {
			return fmt.Errorf("upsert applicable form %s: %w", af.FormCode, err)
		}
	}

	// Upsert obligations
	for _, ob := range obligations {
		if _, err := tx.Exec(ctx, `
			INSERT INTO compliance_obligations (
				company_id, financial_year, form_code, scope_key, period_key,
				period_start, period_end, statutory_due_date, effective_due_date,
				estimated_due_date, is_backlog, status, filed_date, acknowledgement_number, updated_at
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12::obligation_status_enum,$13,NULLIF($14,''),NOW())
			ON CONFLICT (company_id, financial_year, form_code, scope_key, period_key)
			DO UPDATE SET
				effective_due_date = EXCLUDED.effective_due_date,
				is_backlog = EXCLUDED.is_backlog,
				status = CASE WHEN compliance_obligations.status = 'filed' THEN 'filed' ELSE EXCLUDED.status END,
				filed_date = COALESCE(compliance_obligations.filed_date, EXCLUDED.filed_date),
				acknowledgement_number = COALESCE(compliance_obligations.acknowledgement_number, EXCLUDED.acknowledgement_number),
				updated_at = NOW()
		`,
			companyID, fy, ob.FormCode, ob.ScopeKey, ob.PeriodKey,
			ob.PeriodStart, ob.PeriodEnd, ob.StatutoryDueDate, ob.EffectiveDueDate,
			ob.EstimatedDueDate, ob.IsBacklog, ob.Status, ob.FiledDate, ob.AcknowledgementNumber,
		); err != nil {
			return fmt.Errorf("upsert obligation %s/%s: %w", ob.FormCode, ob.PeriodKey, err)
		}
	}

	// Upsert tailored document requirements
	for _, doc := range docs {
		if _, err := tx.Exec(ctx, `
			INSERT INTO company_document_requirements (company_id, financial_year, cadence, document_code, document_label, required_for_tally, period_key, status)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
			ON CONFLICT (company_id, financial_year, document_code, period_key)
			DO UPDATE SET document_label = EXCLUDED.document_label, required_for_tally = EXCLUDED.required_for_tally
		`, companyID, fy, doc.Cadence, doc.DocumentCode, doc.DocumentLabel, doc.RequiredForTally, doc.PeriodKey, doc.Status); err != nil {
			return fmt.Errorf("upsert document requirement %s: %w", doc.DocumentCode, err)
		}
	}

	return tx.Commit(ctx)
}

func (r *Repository) GetCalendar(ctx context.Context, companyID uuid.UUID, fy string, backlogOnly bool) ([]Obligation, error) {
	query := `
		SELECT
			co.id, co.form_code,
			CASE WHEN co.financial_year = '2025-26' THEN fd.label_fy_2025_26 ELSE fd.label_fy_2026_27 END AS form_label,
			fd.tax_domain, co.scope_key, co.period_key,
			co.period_start, co.period_end, co.statutory_due_date, co.effective_due_date,
			co.estimated_due_date, co.is_backlog, co.status::text, co.filed_date, COALESCE(co.acknowledgement_number,'')
		FROM compliance_obligations co
		JOIN form_definitions fd ON fd.form_code = co.form_code
		WHERE co.company_id = $1 AND co.financial_year = $2
	`
	if backlogOnly {
		query += ` AND co.is_backlog = TRUE`
	}
	query += ` ORDER BY co.effective_due_date ASC, co.form_code ASC`

	rows, err := r.pool.Query(ctx, query, companyID, fy)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Obligation{}
	for rows.Next() {
		var ob Obligation
		if err := rows.Scan(
			&ob.ID, &ob.FormCode, &ob.FormLabel, &ob.TaxDomain, &ob.ScopeKey, &ob.PeriodKey,
			&ob.PeriodStart, &ob.PeriodEnd, &ob.StatutoryDueDate, &ob.EffectiveDueDate,
			&ob.EstimatedDueDate, &ob.IsBacklog, &ob.Status, &ob.FiledDate, &ob.AcknowledgementNumber,
		); err != nil {
			return nil, err
		}
		out = append(out, ob)
	}
	return out, rows.Err()
}

func (r *Repository) GetApplicableForms(ctx context.Context, companyID uuid.UUID, fy string) ([]ApplicableForm, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT
			af.form_code,
			CASE WHEN af.financial_year = '2025-26' THEN fd.label_fy_2025_26 ELSE fd.label_fy_2026_27 END AS form_label,
			fd.tax_domain, af.scope_key, COALESCE(af.matched_rule_id, '00000000-0000-0000-0000-000000000000'::uuid),
			af.source, af.reason
		FROM company_applicable_forms af
		JOIN form_definitions fd ON fd.form_code = af.form_code
		WHERE af.company_id = $1 AND af.financial_year = $2 AND af.is_active = TRUE
		ORDER BY fd.tax_domain, af.form_code, af.scope_key
	`, companyID, fy)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []ApplicableForm{}
	for rows.Next() {
		var af ApplicableForm
		if err := rows.Scan(&af.FormCode, &af.FormLabel, &af.TaxDomain, &af.ScopeKey, &af.MatchedRuleID, &af.Source, &af.Reason); err != nil {
			return nil, err
		}
		out = append(out, af)
	}
	return out, rows.Err()
}

func (r *Repository) GetDocumentChecklist(ctx context.Context, companyID uuid.UUID, fy string) ([]DocumentRequirement, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT id, cadence, document_code, document_label, required_for_tally, period_key, status, uploaded_document_id
		FROM company_document_requirements
		WHERE company_id = $1 AND financial_year = $2
		ORDER BY CASE cadence WHEN 'once' THEN 1 WHEN 'monthly' THEN 2 WHEN 'yearly' THEN 3 ELSE 4 END, document_code
	`, companyID, fy)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []DocumentRequirement{}
	for rows.Next() {
		var d DocumentRequirement
		if err := rows.Scan(&d.ID, &d.Cadence, &d.DocumentCode, &d.DocumentLabel, &d.RequiredForTally, &d.PeriodKey, &d.Status, &d.UploadedDocID); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (r *Repository) RecordUploadedDocument(
	ctx context.Context,
	companyID uuid.UUID,
	fy, periodKey, category, filename, mimeType string,
	sizeBytes int64,
	sha256Hex, storageKey string,
	uploadedBy uuid.UUID,
	requirementID *uuid.UUID,
) (uuid.UUID, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return uuid.Nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var docID uuid.UUID
	err = tx.QueryRow(ctx, `
		INSERT INTO uploaded_documents (
			company_id, financial_year, period_key, category, original_filename,
			mime_type, size_bytes, sha256_hex, storage_key, uploaded_by
		) VALUES ($1,$2,NULLIF($3,''),$4,$5,$6,$7,$8,$9,$10)
		RETURNING id
	`, companyID, fy, periodKey, category, filename, mimeType, sizeBytes, sha256Hex, storageKey, uploadedBy).Scan(&docID)
	if err != nil {
		return uuid.Nil, err
	}

	if requirementID != nil {
		if _, err := tx.Exec(ctx, `
			UPDATE company_document_requirements
			SET status = 'uploaded', uploaded_document_id = $1
			WHERE id = $2 AND company_id = $3
		`, docID, *requirementID, companyID); err != nil {
			return uuid.Nil, err
		}
	}

	return docID, tx.Commit(ctx)
}

func (r *Repository) CreateDueDateExtension(ctx context.Context, ext DueDateExtension, createdBy uuid.UUID) (int64, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `
		INSERT INTO due_date_extensions (form_code, financial_year, period_key, state_code, extended_due_date, notification_ref, created_by)
		VALUES ($1,$2,$3,NULLIF($4,''),$5,$6,$7)
	`, ext.FormCode, ext.FinancialYear, ext.PeriodKey, ext.StateCode, ext.ExtendedDueDate, ext.NotificationRef, createdBy); err != nil {
		return 0, err
	}

	// Immediately recalculate effective_due_date on matching obligations
	tag, err := tx.Exec(ctx, `
		UPDATE compliance_obligations
		SET effective_due_date = $1,
		    status = CASE WHEN status = 'overdue' AND $1 >= CURRENT_DATE THEN 'upcoming' ELSE status END,
		    updated_at = NOW()
		WHERE form_code = $2 AND financial_year = $3 AND period_key = $4
		  AND status <> 'filed'
	`, ext.ExtendedDueDate, ext.FormCode, ext.FinancialYear, ext.PeriodKey)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), tx.Commit(ctx)
}

// GetSavedAnswers retrieves the latest onboarding answers JSON for a company and FY.
func (r *Repository) GetSavedAnswers(ctx context.Context, companyID uuid.UUID, fy string) (Answers, int, error) {
	var raw []byte
	var ver int
	err := r.pool.QueryRow(ctx, `SELECT answers_jsonb, question_tree_ver FROM company_onboarding_answers WHERE company_id = $1 AND financial_year = $2`, companyID, fy).Scan(&raw, &ver)
	if err != nil {
		return Answers{}, 0, err
	}
	var ans Answers
	if err := json.Unmarshal(raw, &ans); err != nil {
		return Answers{}, 0, err
	}
	return ans, ver, nil
}

// AddNewFormAlert inserts a newly detected form (from monthly re-check) and raises a Spec 3 review queue alert.
func (r *Repository) AddNewFormAlert(ctx context.Context, companyID uuid.UUID, fy string, af ApplicableForm, obligations []Obligation) (uuid.UUID, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return uuid.Nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var afID uuid.UUID
	var ruleID any
	if af.MatchedRuleID != uuid.Nil {
		ruleID = af.MatchedRuleID
	}
	if err := tx.QueryRow(ctx, `
		INSERT INTO company_applicable_forms (company_id, financial_year, form_code, scope_key, matched_rule_id, source, reason, is_active)
		VALUES ($1,$2,$3,$4,$5,'monthly_recheck',$6,TRUE)
		ON CONFLICT (company_id, financial_year, form_code, scope_key)
		DO UPDATE SET is_active = TRUE, reason = EXCLUDED.reason
		RETURNING id
	`, companyID, fy, af.FormCode, af.ScopeKey, ruleID, af.Reason).Scan(&afID); err != nil {
		return uuid.Nil, err
	}

	for _, ob := range obligations {
		if _, err := tx.Exec(ctx, `
			INSERT INTO compliance_obligations (
				company_id, financial_year, form_code, scope_key, period_key,
				period_start, period_end, statutory_due_date, effective_due_date,
				estimated_due_date, is_backlog, status
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12::obligation_status_enum)
			ON CONFLICT DO NOTHING
		`, companyID, fy, ob.FormCode, ob.ScopeKey, ob.PeriodKey, ob.PeriodStart, ob.PeriodEnd, ob.StatutoryDueDate, ob.EffectiveDueDate, ob.EstimatedDueDate, ob.IsBacklog, ob.Status); err != nil {
			return uuid.Nil, err
		}
	}

	var queueID uuid.UUID
	title := fmt.Sprintf("New form applicable: %s (%s) — %s", af.FormLabel, af.ScopeKey, af.Reason)
	if err := tx.QueryRow(ctx, `
		INSERT INTO review_queue_items (company_id, financial_year, item_type, reference_id, severity, title, status)
		VALUES ($1,$2,'new_form_alert',$3,'high',$4,'open')
		RETURNING id
	`, companyID, fy, afID, title).Scan(&queueID); err != nil {
		return uuid.Nil, err
	}

	return queueID, tx.Commit(ctx)
}
