package review

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

type RiskConfig struct {
	HighWeight        int
	MediumWeight      int
	LowWeight         int
	OverdueWeight     int
	ExposureUnitPaise int64
	ExposureCapPoints int
}

type RiskSummary struct {
	CompanyID          uuid.UUID  `json:"company_id"`
	LegalName          string     `json:"legal_name"`
	EntityType         string     `json:"entity_type"`
	PAN                string     `json:"pan"`
	GSTINCount         int        `json:"gstin_count"`
	RiskScore          int        `json:"risk_score"`
	RiskTier           string     `json:"risk_tier"` // high, medium, low
	HighFindings       int        `json:"high_findings_count"`
	MediumFindings     int        `json:"medium_findings_count"`
	LowFindings        int        `json:"low_findings_count"`
	OverdueForms       int        `json:"overdue_forms_count"`
	DueSoonForms       int        `json:"due_soon_forms_count"`
	TotalExposurePaise int64      `json:"total_exposure_paise"`
	AssignedTrainee    string     `json:"assigned_trainee"`
	AssignedManager    string     `json:"assigned_manager"`
	LastTallySyncAt    *time.Time `json:"last_tally_sync_at,omitempty"`
}

// ComputeRiskScore applies the deterministic Spec 3.2 scoring formula using config weights from PostgreSQL.
func ComputeRiskScore(high, medium, low, overdue int, exposurePaise int64, cfg RiskConfig) int {
	score := high*cfg.HighWeight + medium*cfg.MediumWeight + low*cfg.LowWeight + overdue*cfg.OverdueWeight
	if cfg.ExposureUnitPaise > 0 && exposurePaise > 0 {
		expPts := int(exposurePaise / cfg.ExposureUnitPaise)
		if expPts > cfg.ExposureCapPoints {
			expPts = cfg.ExposureCapPoints
		}
		score += expPts
	}
	return score
}

func RiskTierFromScore(score int) string {
	switch {
	case score >= 100:
		return "high"
	case score >= 30:
		return "medium"
	default:
		return "low"
	}
}

func loadRiskConfig(ctx context.Context, pool *pgxpool.Pool) RiskConfig {
	cfg := RiskConfig{
		HighWeight:        50,
		MediumWeight:      20,
		LowWeight:         5,
		OverdueWeight:     40,
		ExposureUnitPaise: 10_000_000, // ₹1,00,000
		ExposureCapPoints: 200,
	}
	_ = pool.QueryRow(ctx, `
		SELECT high_finding_weight, medium_finding_weight, low_finding_weight,
		       overdue_form_weight, exposure_unit_paise, exposure_cap_points
		FROM risk_scoring_config WHERE id = 1
	`).Scan(&cfg.HighWeight, &cfg.MediumWeight, &cfg.LowWeight, &cfg.OverdueWeight, &cfg.ExposureUnitPaise, &cfg.ExposureCapPoints)
	return cfg
}

// RecalculateCompanyRiskScore recomputes a company's deterministic risk score,
// updates company_risk_scores, and records the monthly snapshot in company_risk_score_history.
func RecalculateCompanyRiskScore(ctx context.Context, pool *pgxpool.Pool, companyID uuid.UUID, fy string) (int, error) {
	cfg := loadRiskConfig(ctx, pool)

	var highCnt, medCnt, lowCnt, overdueCnt, dueSoonCnt int
	var exposure int64

	err := pool.QueryRow(ctx, `
		SELECT
			COUNT(*) FILTER (WHERE severity = 'high' AND status IN ('open', 'client_queried', 'reopened')) AS h,
			COUNT(*) FILTER (WHERE severity = 'medium' AND status IN ('open', 'client_queried', 'reopened')) AS m,
			COUNT(*) FILTER (WHERE severity = 'low' AND status IN ('open', 'client_queried', 'reopened')) AS l,
			COALESCE(SUM(ABS(difference_paise)) FILTER (WHERE severity = 'high' AND status IN ('open', 'client_queried', 'reopened')), 0)::BIGINT AS exp
		FROM reconciliation_findings
		WHERE company_id = $1 AND financial_year = $2
	`, companyID, fy).Scan(&highCnt, &medCnt, &lowCnt, &exposure)
	if err != nil {
		return 0, err
	}

	err = pool.QueryRow(ctx, `
		SELECT
			COUNT(*) FILTER (WHERE status = 'overdue') AS overdue_cnt,
			COUNT(*) FILTER (WHERE status IN ('upcoming', 'draft', 'under_review') AND effective_due_date BETWEEN CURRENT_DATE AND CURRENT_DATE + INTERVAL '15 days') AS due_soon_cnt
		FROM compliance_obligations
		WHERE company_id = $1 AND financial_year = $2
	`, companyID, fy).Scan(&overdueCnt, &dueSoonCnt)
	if err != nil {
		return 0, err
	}

	score := ComputeRiskScore(highCnt, medCnt, lowCnt, overdueCnt, exposure, cfg)

	_, err = pool.Exec(ctx, `
		INSERT INTO company_risk_scores (
			company_id, financial_year, risk_score, high_findings_count, medium_findings_count,
			low_findings_count, overdue_forms_count, due_soon_forms_count, total_exposure_paise, computed_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,NOW())
		ON CONFLICT (company_id)
		DO UPDATE SET
			financial_year = EXCLUDED.financial_year,
			risk_score = EXCLUDED.risk_score,
			high_findings_count = EXCLUDED.high_findings_count,
			medium_findings_count = EXCLUDED.medium_findings_count,
			low_findings_count = EXCLUDED.low_findings_count,
			overdue_forms_count = EXCLUDED.overdue_forms_count,
			due_soon_forms_count = EXCLUDED.due_soon_forms_count,
			total_exposure_paise = EXCLUDED.total_exposure_paise,
			computed_at = NOW()
	`, companyID, fy, score, highCnt, medCnt, lowCnt, overdueCnt, dueSoonCnt, exposure)
	if err != nil {
		return 0, err
	}

	snapshotMonth := time.Now().UTC().Format("2006-01")
	_, _ = pool.Exec(ctx, `
		INSERT INTO company_risk_score_history (company_id, financial_year, snapshot_month, risk_score, high_count, overdue_count)
		VALUES ($1,$2,$3,$4,$5,$6)
		ON CONFLICT (company_id, financial_year, snapshot_month)
		DO UPDATE SET risk_score = EXCLUDED.risk_score, high_count = EXCLUDED.high_count, overdue_count = EXCLUDED.overdue_count, captured_at = NOW()
	`, companyID, fy, snapshotMonth, score, highCnt, overdueCnt)

	return score, nil
}
