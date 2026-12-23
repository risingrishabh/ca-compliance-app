package review

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/audit"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/auth"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/sse"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/tally"
)

type QueueItem struct {
	ID            uuid.UUID  `json:"id"`
	CompanyID     uuid.UUID  `json:"company_id"`
	CompanyName   string     `json:"company_name"`
	FinancialYear string     `json:"financial_year"`
	ItemType      string     `json:"item_type"`
	ReferenceID   uuid.UUID  `json:"reference_id"`
	Severity      string     `json:"severity"`
	Title         string     `json:"title"`
	Status        string     `json:"status"`
	CreatedAt     time.Time  `json:"created_at"`
	ResolvedAt    *time.Time `json:"resolved_at,omitempty"`
}

type SourceVoucher struct {
	ID               uuid.UUID `json:"id"`
	VoucherNumber    string    `json:"voucher_number"`
	VoucherType      string    `json:"voucher_type"`
	VoucherDate      string    `json:"voucher_date"`
	InvoiceNumber    string    `json:"invoice_number,omitempty"`
	TotalAmountPaise int64     `json:"total_amount_paise"`
	Narration        string    `json:"narration,omitempty"`
}

type GraphNode struct {
	ID             string `json:"id"`
	FormCode       string `json:"form_code"`
	FormLabel      string `json:"form_label"`
	Status         string `json:"status"`
	PreparedFormID string `json:"prepared_form_id,omitempty"`
	IsOrigin       bool   `json:"is_origin"`
	IsImpacted     bool   `json:"is_impacted"`
}

type GraphEdge struct {
	ID     string `json:"id"`
	Source string `json:"source"`
	Target string `json:"target"`
	Reason string `json:"reason"`
}

type FindingDetail struct {
	ID                  uuid.UUID       `json:"id"`
	CompanyID           uuid.UUID       `json:"company_id"`
	CompanyName         string          `json:"company_name"`
	FinancialYear       string          `json:"financial_year"`
	PeriodKey           string          `json:"period_key"`
	MatchPair           string          `json:"match_pair"`
	Severity            string          `json:"severity"`
	Status              string          `json:"status"`
	LeftSourceLabel     string          `json:"left_source_label"`
	LeftValuePaise      int64           `json:"left_value_paise"`
	RightSourceLabel    string          `json:"right_source_label"`
	RightValuePaise     int64           `json:"right_value_paise"`
	DifferencePaise     int64           `json:"difference_paise"`
	SummaryText         string          `json:"summary_text"`
	ResolutionReason    string          `json:"resolution_reason,omitempty"`
	SourceVouchers      []SourceVoucher `json:"source_vouchers"`
	SuggestedCorrection map[string]any  `json:"suggested_correction,omitempty"`
	AffectedGraph       struct {
		Nodes []GraphNode `json:"nodes"`
		Edges []GraphEdge `json:"edges"`
	} `json:"affected_graph"`
	ReviewItemID *uuid.UUID `json:"review_item_id,omitempty"`
}

type EditedField struct {
	FieldKey   string `json:"field_key"`
	ValuePaise int64  `json:"value_paise"`
}

type ActionRequest struct {
	Action           string        `json:"action"` // approve, edit_and_approve, reject, ask_client, accept_difference
	Reason           string        `json:"reason"`
	EditedFields     []EditedField `json:"edited_fields,omitempty"`
	ApproveTallyPush bool          `json:"approve_tally_push,omitempty"`
}

type ActionResult struct {
	ItemID                    uuid.UUID   `json:"item_id"`
	Action                    string      `json:"action"`
	NewItemStatus             string      `json:"new_item_status"`
	DownstreamRevertedFormIDs []uuid.UUID `json:"downstream_reverted_form_ids,omitempty"`
	TallyPushStatus           string      `json:"tally_push_status,omitempty"`
	UpdatedRiskScore          int         `json:"updated_risk_score"`
}

var (
	ErrForbiddenAction = errors.New("forbidden: insufficient role for this review action")
	ErrReasonRequired  = errors.New("reason is required for this action")
)

type Service struct {
	pool  *pgxpool.Pool
	tally *tally.Service
	audit *audit.Logger
	sse   *sse.Broker
}

func NewService(pool *pgxpool.Pool, tallySvc *tally.Service, auditLogger *audit.Logger, broker *sse.Broker) *Service {
	return &Service{
		pool:  pool,
		tally: tallySvc,
		audit: auditLogger,
		sse:   broker,
	}
}

// GetClientOverview refreshes missing or stale (>30s) risk scores for accessible clients
// and returns them sorted by risk_score DESC without N+1 write storms on warm dashboards.
func (s *Service) GetClientOverview(ctx context.Context, fy string, actor auth.Principal) ([]RiskSummary, error) {
	query := `
		SELECT c.id
		FROM companies c
		LEFT JOIN company_risk_scores rs ON rs.company_id = c.id AND rs.financial_year = $1
		WHERE c.is_active = TRUE
		  AND (rs.company_id IS NULL OR rs.computed_at < NOW() - INTERVAL '30 seconds')
	`
	args := []any{fy}
	if actor.Role == auth.RoleTrainee {
		query += ` AND c.assigned_trainee_id = $2`
		args = append(args, actor.UserID)
	}
	idRows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	var ids []uuid.UUID
	for idRows.Next() {
		var id uuid.UUID
		if err := idRows.Scan(&id); err == nil {
			ids = append(ids, id)
		}
	}
	idRows.Close()

	for _, id := range ids {
		_, _ = RecalculateCompanyRiskScore(ctx, s.pool, id, fy)
	}

	overviewSQL := `
		SELECT
			c.id, c.legal_name, c.entity_type::text, c.pan,
			(SELECT COUNT(*) FROM company_gstins g WHERE g.company_id = c.id AND g.is_active = TRUE) AS gstin_count,
			COALESCE(rs.risk_score, 0),
			COALESCE(rs.high_findings_count, 0),
			COALESCE(rs.medium_findings_count, 0),
			COALESCE(rs.low_findings_count, 0),
			COALESCE(rs.overdue_forms_count, 0),
			COALESCE(rs.due_soon_forms_count, 0),
			COALESCE(rs.total_exposure_paise, 0),
			ut.full_name AS trainee_name,
			um.full_name AS manager_name,
			tc.last_sync_at
		FROM companies c
		LEFT JOIN company_risk_scores rs ON rs.company_id = c.id
		JOIN users ut ON ut.id = c.assigned_trainee_id
		JOIN users um ON um.id = c.assigned_manager_id
		LEFT JOIN tally_connections tc ON tc.company_id = c.id
		WHERE c.is_active = TRUE
	`
	qArgs := []any{}
	if actor.Role == auth.RoleTrainee {
		overviewSQL += ` AND c.assigned_trainee_id = $1`
		qArgs = append(qArgs, actor.UserID)
	}
	overviewSQL += ` ORDER BY COALESCE(rs.risk_score, 0) DESC, c.legal_name ASC`

	rows, err := s.pool.Query(ctx, overviewSQL, qArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []RiskSummary{}
	for rows.Next() {
		var r RiskSummary
		if err := rows.Scan(
			&r.CompanyID, &r.LegalName, &r.EntityType, &r.PAN, &r.GSTINCount,
			&r.RiskScore, &r.HighFindings, &r.MediumFindings, &r.LowFindings,
			&r.OverdueForms, &r.DueSoonForms, &r.TotalExposurePaise,
			&r.AssignedTrainee, &r.AssignedManager, &r.LastTallySyncAt,
		); err != nil {
			return nil, err
		}
		r.RiskTier = RiskTierFromScore(r.RiskScore)
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListReviewQueue returns unified inbox items filterable by company, type, severity, and status.
func (s *Service) ListReviewQueue(ctx context.Context, fy string, companyID *uuid.UUID, itemType, severity, status string, actor auth.Principal) ([]QueueItem, error) {
	sqlStr := `
		SELECT rqi.id, rqi.company_id, c.legal_name, rqi.financial_year, rqi.item_type,
		       rqi.reference_id, rqi.severity::text, rqi.title, rqi.status, rqi.created_at, rqi.resolved_at
		FROM review_queue_items rqi
		JOIN companies c ON c.id = rqi.company_id
		WHERE rqi.financial_year = $1
	`
	args := []any{fy}
	argIdx := 2

	if actor.Role == auth.RoleTrainee {
		sqlStr += fmt.Sprintf(` AND c.assigned_trainee_id = $%d`, argIdx)
		args = append(args, actor.UserID)
		argIdx++
	}
	if companyID != nil {
		sqlStr += fmt.Sprintf(` AND rqi.company_id = $%d`, argIdx)
		args = append(args, *companyID)
		argIdx++
	}
	if itemType != "" {
		sqlStr += fmt.Sprintf(` AND rqi.item_type = $%d`, argIdx)
		args = append(args, itemType)
		argIdx++
	}
	if severity != "" {
		sqlStr += fmt.Sprintf(` AND rqi.severity = $%d::risk_severity_enum`, argIdx)
		args = append(args, severity)
		argIdx++
	}
	if status == "" {
		sqlStr += ` AND rqi.status IN ('open', 'client_queried')`
	} else if status != "all" {
		sqlStr += fmt.Sprintf(` AND rqi.status = $%d`, argIdx)
		args = append(args, status)
		argIdx++
	}

	sqlStr += ` ORDER BY CASE rqi.severity WHEN 'high' THEN 1 WHEN 'medium' THEN 2 ELSE 3 END, rqi.created_at DESC`

	rows, err := s.pool.Query(ctx, sqlStr, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []QueueItem{}
	for rows.Next() {
		var item QueueItem
		if err := rows.Scan(
			&item.ID, &item.CompanyID, &item.CompanyName, &item.FinancialYear, &item.ItemType,
			&item.ReferenceID, &item.Severity, &item.Title, &item.Status, &item.CreatedAt, &item.ResolvedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// GetFindingDetail returns full forensic details, contributing Tally vouchers, and the React Flow dependency DAG.
func (s *Service) GetFindingDetail(ctx context.Context, findingID uuid.UUID) (FindingDetail, error) {
	var fd FindingDetail
	var voucherIDs []uuid.UUID
	var corrRaw []byte
	err := s.pool.QueryRow(ctx, `
		SELECT f.id, f.company_id, c.legal_name, f.financial_year, f.period_key, f.match_pair,
		       f.severity::text, f.status::text, f.left_source_label, f.left_value_paise,
		       f.right_source_label, f.right_value_paise, f.difference_paise, f.summary_text,
		       COALESCE(f.resolution_reason,''), f.source_voucher_ids, COALESCE(f.suggested_correction_jsonb, '{}'::jsonb)
		FROM reconciliation_findings f
		JOIN companies c ON c.id = f.company_id
		WHERE f.id = $1
	`, findingID).Scan(
		&fd.ID, &fd.CompanyID, &fd.CompanyName, &fd.FinancialYear, &fd.PeriodKey, &fd.MatchPair,
		&fd.Severity, &fd.Status, &fd.LeftSourceLabel, &fd.LeftValuePaise,
		&fd.RightSourceLabel, &fd.RightValuePaise, &fd.DifferencePaise, &fd.SummaryText,
		&fd.ResolutionReason, &voucherIDs, &corrRaw,
	)
	if err != nil {
		return fd, err
	}
	_ = json.Unmarshal(corrRaw, &fd.SuggestedCorrection)

	// Linked open review queue item
	var qID uuid.UUID
	if err := s.pool.QueryRow(ctx, `
		SELECT id FROM review_queue_items
		WHERE item_type = 'reconciliation_finding' AND reference_id = $1
		ORDER BY created_at DESC LIMIT 1
	`, findingID).Scan(&qID); err == nil {
		fd.ReviewItemID = &qID
	}

	// Load source Tally vouchers
	fd.SourceVouchers = []SourceVoucher{}
	if len(voucherIDs) > 0 {
		vRows, err := s.pool.Query(ctx, `
			SELECT id, voucher_number, voucher_type, voucher_date, COALESCE(invoice_number,''), total_amount_paise, COALESCE(narration,'')
			FROM tally_vouchers
			WHERE company_id = $1 AND financial_year = $2 AND id = ANY($3)
			ORDER BY voucher_date, voucher_number
		`, fd.CompanyID, fd.FinancialYear, voucherIDs)
		if err == nil {
			for vRows.Next() {
				var sv SourceVoucher
				var dt time.Time
				if err := vRows.Scan(&sv.ID, &sv.VoucherNumber, &sv.VoucherType, &dt, &sv.InvoiceNumber, &sv.TotalAmountPaise, &sv.Narration); err == nil {
					sv.VoucherDate = dt.Format("2006-01-02")
					fd.SourceVouchers = append(fd.SourceVouchers, sv)
				}
			}
			vRows.Close()
		}
	}

	// Build React Flow affected-forms dependency DAG starting from the origin form
	originForm := originFormCode(fd.MatchPair)
	nodes, edges := s.buildAffectedFormsGraph(ctx, fd.CompanyID, fd.FinancialYear, originForm)
	fd.AffectedGraph.Nodes = nodes
	fd.AffectedGraph.Edges = edges

	return fd, nil
}

func (s *Service) buildAffectedFormsGraph(ctx context.Context, companyID uuid.UUID, fy, originCode string) ([]GraphNode, []GraphEdge) {
	if originCode == "" {
		return []GraphNode{}, []GraphEdge{}
	}

	type depEdge struct {
		from, to, reason string
	}
	rows, err := s.pool.Query(ctx, `SELECT upstream_form_code, downstream_form_code, dependency_reason FROM form_dependencies`)
	if err != nil {
		return []GraphNode{}, []GraphEdge{}
	}
	adj := make(map[string][]depEdge)
	for rows.Next() {
		var e depEdge
		if err := rows.Scan(&e.from, &e.to, &e.reason); err == nil {
			adj[e.from] = append(adj[e.from], e)
		}
	}
	rows.Close()

	// BFS from originCode
	visited := map[string]bool{originCode: true}
	order := []string{originCode}
	var edges []GraphEdge
	for idx := 0; idx < len(order); idx++ {
		curr := order[idx]
		for _, e := range adj[curr] {
			edges = append(edges, GraphEdge{
				ID:     e.from + "->" + e.to,
				Source: e.from,
				Target: e.to,
				Reason: e.reason,
			})
			if !visited[e.to] {
				visited[e.to] = true
				order = append(order, e.to)
			}
		}
	}

	// Enrich each node with FY label and latest prepared_form status
	nodes := make([]GraphNode, 0, len(order))
	for _, code := range order {
		label := code
		_ = s.pool.QueryRow(ctx, `
			SELECT CASE WHEN $2 = '2025-26' THEN label_fy_2025_26 ELSE label_fy_2026_27 END
			FROM form_definitions WHERE form_code = $1
		`, code, fy).Scan(&label)

		status := "not_prepared"
		var pfID string
		var impacted bool
		var id uuid.UUID
		if err := s.pool.QueryRow(ctx, `
			SELECT id, status::text, is_impacted
			FROM prepared_forms
			WHERE company_id = $1 AND financial_year = $2 AND form_code = $3
			ORDER BY revision DESC LIMIT 1
		`, companyID, fy, code).Scan(&id, &status, &impacted); err == nil {
			pfID = id.String()
		}

		nodes = append(nodes, GraphNode{
			ID:             code,
			FormCode:       code,
			FormLabel:      label,
			Status:         status,
			PreparedFormID: pfID,
			IsOrigin:       code == originCode,
			IsImpacted:     impacted || code != originCode,
		})
	}
	return nodes, edges
}

// ExecuteAction atomically applies a role-gated review action (Approve, Edit & Approve, Reject, Ask Client, Accept Difference),
// recalculates dependent forms (reverting approved downstream forms to under_review), updates risk scores, appends audit_logs, and emits SSE.
func (s *Service) ExecuteAction(ctx context.Context, actor auth.Principal, itemID uuid.UUID, req ActionRequest, requestID string) (ActionResult, error) {
	action := strings.ToLower(strings.TrimSpace(req.Action))

	// Strict server-side RBAC per Constitution & Spec 3.4
	switch action {
	case "approve", "edit_and_approve", "accept_difference":
		if !actor.Role.CanApproveForm() {
			return ActionResult{}, ErrForbiddenAction
		}
	case "reject", "ask_client":
		if !actor.Role.CanReviewAndQuery() {
			return ActionResult{}, ErrForbiddenAction
		}
	default:
		return ActionResult{}, fmt.Errorf("unsupported review action %q", req.Action)
	}

	if (action == "reject" || action == "ask_client" || action == "accept_difference") && strings.TrimSpace(req.Reason) == "" {
		return ActionResult{}, ErrReasonRequired
	}

	// Load queue item
	var item QueueItem
	err := s.pool.QueryRow(ctx, `
		SELECT id, company_id, financial_year, item_type, reference_id, severity::text, title, status
		FROM review_queue_items WHERE id = $1
	`, itemID).Scan(&item.ID, &item.CompanyID, &item.FinancialYear, &item.ItemType, &item.ReferenceID, &item.Severity, &item.Title, &item.Status)
	if err != nil {
		return ActionResult{}, fmt.Errorf("review item not found: %w", err)
	}

	res := ActionResult{ItemID: itemID, Action: action}

	switch item.ItemType {
	case "prepared_form":
		reverted, newStatus, err := s.handlePreparedFormAction(ctx, actor, item, req, requestID)
		if err != nil {
			return ActionResult{}, err
		}
		res.DownstreamRevertedFormIDs = reverted
		res.NewItemStatus = newStatus

	case "reconciliation_finding":
		newStatus, err := s.handleFindingAction(ctx, actor, item, req, requestID)
		if err != nil {
			return ActionResult{}, err
		}
		res.NewItemStatus = newStatus

	case "tally_push_preview":
		if action == "approve" {
			if s.tally == nil {
				return ActionResult{}, errors.New("tally service unavailable")
			}
			pr, err := s.tally.ApproveAndExecutePush(ctx, actor, item.ReferenceID, requestID)
			if err != nil {
				return ActionResult{}, err
			}
			res.TallyPushStatus = pr.Status
			res.NewItemStatus = "resolved"
		} else if action == "reject" {
			_, _ = s.pool.Exec(ctx, `UPDATE tally_push_requests SET status = 'rejected', updated_at = NOW() WHERE id = $1`, item.ReferenceID)
			_, _ = s.pool.Exec(ctx, `UPDATE review_queue_items SET status = 'resolved', resolved_at = NOW() WHERE id = $1`, itemID)
			_, _ = s.audit.Append(ctx, audit.Entry{
				ActorUserID: auth.UUIDPtr(actor.UserID), ActorRole: string(actor.Role), CompanyID: auth.UUIDPtr(item.CompanyID),
				EntityType: "tally_push_request", EntityID: auth.UUIDPtr(item.ReferenceID), Action: "tally.push_rejected", Reason: req.Reason, RequestID: requestID,
			})
			res.TallyPushStatus = "rejected"
			res.NewItemStatus = "resolved"
		} else {
			return ActionResult{}, fmt.Errorf("action %q not valid for tally_push_preview", action)
		}

	default:
		// new_form_alert / label_mapping_confirmation
		newStatus := "resolved"
		if action == "ask_client" {
			newStatus = "client_queried"
			_, _ = s.pool.Exec(ctx, `INSERT INTO client_queries (company_id, review_item_id, question_text, asked_by) VALUES ($1,$2,$3,$4)`,
				item.CompanyID, item.ID, req.Reason, actor.UserID)
		}
		_, _ = s.pool.Exec(ctx, `UPDATE review_queue_items SET status = $1, resolved_at = CASE WHEN $1 = 'resolved' THEN NOW() ELSE NULL END WHERE id = $2`, newStatus, itemID)
		_, _ = s.audit.Append(ctx, audit.Entry{
			ActorUserID: auth.UUIDPtr(actor.UserID), ActorRole: string(actor.Role), CompanyID: auth.UUIDPtr(item.CompanyID),
			EntityType: item.ItemType, EntityID: auth.UUIDPtr(item.ReferenceID), Action: "review." + action, Reason: req.Reason, RequestID: requestID,
		})
		res.NewItemStatus = newStatus
	}

	// Recompute client risk score and notify live SSE listeners
	score, _ := RecalculateCompanyRiskScore(ctx, s.pool, item.CompanyID, item.FinancialYear)
	res.UpdatedRiskScore = score
	if s.sse != nil {
		s.sse.Publish(sse.Event{Type: "review_queue.updated", CompanyID: item.CompanyID.String(), EntityID: itemID.String()})
	}
	return res, nil
}

func (s *Service) handlePreparedFormAction(ctx context.Context, actor auth.Principal, item QueueItem, req ActionRequest, requestID string) ([]uuid.UUID, string, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var formCode, oldStatus, periodKey string
	var obligationID uuid.UUID
	if err := tx.QueryRow(ctx, `SELECT form_code, status::text, period_key, obligation_id FROM prepared_forms WHERE id = $1`, item.ReferenceID).Scan(&formCode, &oldStatus, &periodKey, &obligationID); err != nil {
		return nil, "", err
	}

	action := strings.ToLower(req.Action)
	oldVals := map[string]any{"status": oldStatus}
	newVals := map[string]any{}
	var revertedDownstream []uuid.UUID
	newQueueStatus := "resolved"

	switch action {
	case "approve", "edit_and_approve":
		// If Edit & Approve: archive previous_value_paise and apply CA's edits + recalculate totals
		editedChanges := map[string]map[string]int64{}
		if action == "edit_and_approve" && len(req.EditedFields) > 0 {
			for _, ef := range req.EditedFields {
				var prev int64
				if err := tx.QueryRow(ctx, `SELECT COALESCE(value_paise, 0) FROM prepared_form_fields WHERE prepared_form_id = $1 AND field_key = $2`, item.ReferenceID, ef.FieldKey).Scan(&prev); err != nil {
					if errors.Is(err, pgx.ErrNoRows) {
						return nil, "", fmt.Errorf("field %q not found on prepared form", ef.FieldKey)
					}
					return nil, "", err
				}
				editedChanges[ef.FieldKey] = map[string]int64{"old_paise": prev, "new_paise": ef.ValuePaise}
				if _, err := tx.Exec(ctx, `
					UPDATE prepared_form_fields
					SET previous_value_paise = value_paise, value_paise = $1, is_manually_edited = TRUE, is_missing = FALSE
					WHERE prepared_form_id = $2 AND field_key = $3
				`, ef.ValuePaise, item.ReferenceID, ef.FieldKey); err != nil {
					return nil, "", err
				}
			}

			// Deterministic dependent cell recalculation on GSTR-1 (turnover & total tax)
			if formCode == "GSTR_1" {
				_, _ = tx.Exec(ctx, `
					UPDATE prepared_form_fields
					SET previous_value_paise = value_paise,
					    value_paise = (
					      SELECT COALESCE(SUM(value_paise), 0)
					      FROM prepared_form_fields
					      WHERE prepared_form_id = $1 AND field_key IN ('GSTR1.4A.b2b_taxable', 'GSTR1.6A.exp_taxable', 'GSTR1.7.b2cs_taxable', 'GSTR1.9B.cdn_taxable')
					    )
					WHERE prepared_form_id = $1 AND field_key = 'GSTR1.total_turnover'
				`, item.ReferenceID)
				_, _ = tx.Exec(ctx, `
					UPDATE prepared_form_fields
					SET previous_value_paise = value_paise,
					    value_paise = (
					      SELECT COALESCE(SUM(value_paise), 0)
					      FROM prepared_form_fields
					      WHERE prepared_form_id = $1 AND field_key IN ('GSTR1.igst', 'GSTR1.cgst', 'GSTR1.sgst')
					    )
					WHERE prepared_form_id = $1 AND field_key = 'GSTR1.total_tax'
				`, item.ReferenceID)
			}
			newVals["edited_fields"] = editedChanges
		}

		// Mark form approved & clear its own impact flag
		if _, err := tx.Exec(ctx, `
			UPDATE prepared_forms
			SET status = 'approved', is_impacted = FALSE, impact_reason = NULL,
			    approved_by = $1, approved_at = NOW(), updated_at = NOW()
			WHERE id = $2
		`, actor.UserID, item.ReferenceID); err != nil {
			return nil, "", err
		}
		_, _ = tx.Exec(ctx, `UPDATE compliance_obligations SET status = 'approved', updated_at = NOW() WHERE id = $1 AND status <> 'filed'`, obligationID)
		newVals["status"] = "approved"

		// Forward Propagation: if form was edited (or upstream changed), update downstream dependent forms
		// AND revert any previously 'approved' downstream form back to 'under_review' per Spec 3.3!
		if action == "edit_and_approve" && len(req.EditedFields) > 0 {
			reverted, err := propagateEditToDownstreamTx(ctx, tx, item.CompanyID, item.FinancialYear, formCode, periodKey, item.ReferenceID)
			if err != nil {
				return nil, "", err
			}
			revertedDownstream = reverted
			newVals["downstream_reverted"] = reverted
		}

	case "reject":
		_, _ = tx.Exec(ctx, `UPDATE prepared_forms SET status = 'draft', updated_at = NOW() WHERE id = $1`, item.ReferenceID)
		_, _ = tx.Exec(ctx, `UPDATE compliance_obligations SET status = 'draft', updated_at = NOW() WHERE id = $1 AND status <> 'filed'`, obligationID)
		newVals["status"] = "draft"

	case "ask_client":
		newQueueStatus = "client_queried"
		_, _ = tx.Exec(ctx, `INSERT INTO client_queries (company_id, review_item_id, question_text, asked_by) VALUES ($1,$2,$3,$4)`,
			item.CompanyID, item.ID, req.Reason, actor.UserID)
		newVals["client_query"] = req.Reason
	}

	_, _ = tx.Exec(ctx, `
		UPDATE review_queue_items
		SET status = $1, resolved_at = CASE WHEN $1 = 'resolved' THEN NOW() ELSE NULL END
		WHERE id = $2
	`, newQueueStatus, item.ID)

	if err := tx.Commit(ctx); err != nil {
		return nil, "", err
	}

	_, _ = s.audit.Append(ctx, audit.Entry{
		ActorUserID: auth.UUIDPtr(actor.UserID),
		ActorRole:   string(actor.Role),
		CompanyID:   auth.UUIDPtr(item.CompanyID),
		EntityType:  "prepared_form",
		EntityID:    auth.UUIDPtr(item.ReferenceID),
		Action:      "form." + action,
		Reason:      req.Reason,
		OldValues:   oldVals,
		NewValues:   newVals,
		RequestID:   requestID,
	})
	return revertedDownstream, newQueueStatus, nil
}

// propagateEditToDownstreamTx updates dependent downstream forms (e.g. GSTR-1 -> GSTR-3B)
// and reverts any already-approved downstream form back to 'under_review' with a fresh review task.
func propagateEditToDownstreamTx(ctx context.Context, tx pgx.Tx, companyID uuid.UUID, fy, upstreamCode, periodKey string, upstreamFormID uuid.UUID) ([]uuid.UUID, error) {
	// Collect downstream form codes via BFS
	dRows, err := tx.Query(ctx, `SELECT upstream_form_code, downstream_form_code FROM form_dependencies`)
	if err != nil {
		return nil, err
	}
	adj := make(map[string][]string)
	for dRows.Next() {
		var u, d string
		if err := dRows.Scan(&u, &d); err == nil {
			adj[u] = append(adj[u], d)
		}
	}
	dRows.Close()

	visited := map[string]bool{upstreamCode: true}
	queue := []string{upstreamCode}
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
		return nil, nil
	}

	// If GSTR-1 was edited, propagate its new total_turnover and total_tax into GSTR-3B and GSTR-9
	var newGSTR1Turnover, newGSTR1Tax int64
	if upstreamCode == "GSTR_1" {
		_ = tx.QueryRow(ctx, `SELECT COALESCE(value_paise, 0) FROM prepared_form_fields WHERE prepared_form_id = $1 AND field_key = 'GSTR1.total_turnover'`, upstreamFormID).Scan(&newGSTR1Turnover)
		_ = tx.QueryRow(ctx, `SELECT COALESCE(value_paise, 0) FROM prepared_form_fields WHERE prepared_form_id = $1 AND field_key = 'GSTR1.total_tax'`, upstreamFormID).Scan(&newGSTR1Tax)
	}
	// If TDS_CHALLAN was edited, read its updated deposited amount to propagate into quarterly TDS forms
	var newTDSChallan int64
	if upstreamCode == "TDS_CHALLAN" {
		_ = tx.QueryRow(ctx, `
			SELECT COALESCE(value_paise, 0) FROM prepared_form_fields
			WHERE prepared_form_id = $1 AND field_key IN ('TDS.total_deposited', 'TDS.challan_amount', 'TDS.total_tds_deducted')
			ORDER BY field_key LIMIT 1
		`, upstreamFormID).Scan(&newTDSChallan)
	}

	reason := fmt.Sprintf("Upstream %s (%s) was edited and approved by CA; downstream figures recalculated and require re-review.", upstreamCode, periodKey)
	rows, err := tx.Query(ctx, `
		UPDATE prepared_forms
		SET status = CASE WHEN status = 'approved' THEN 'under_review'::prepared_form_status_enum ELSE status END,
		    is_impacted = TRUE,
		    impact_reason = $1,
		    updated_at = NOW()
		WHERE company_id = $2 AND financial_year = $3 AND form_code = ANY($4)
		RETURNING id, form_code, status::text
	`, reason, companyID, fy, downstreamCodes)
	if err != nil {
		return nil, err
	}
	type dsRow struct {
		id       uuid.UUID
		formCode string
		status   string
	}
	var updated []dsRow
	for rows.Next() {
		var r dsRow
		if err := rows.Scan(&r.id, &r.formCode, &r.status); err == nil {
			updated = append(updated, r)
		}
	}
	rows.Close()

	var revertedIDs []uuid.UUID
	for _, r := range updated {
		revertedIDs = append(revertedIDs, r.id)
		if upstreamCode == "GSTR_1" && r.formCode == "GSTR_3B" {
			if newGSTR1Turnover > 0 {
				_, _ = tx.Exec(ctx, `
					UPDATE prepared_form_fields
					SET previous_value_paise = value_paise, value_paise = $1
					WHERE prepared_form_id = $2 AND field_key = 'GSTR3B.3_1_a.taxable'
				`, newGSTR1Turnover, r.id)
			}
			if newGSTR1Tax > 0 {
				_, _ = tx.Exec(ctx, `
					UPDATE prepared_form_fields
					SET previous_value_paise = value_paise, value_paise = $1
					WHERE prepared_form_id = $2 AND field_key = 'GSTR3B.3_1_a.tax'
				`, newGSTR1Tax, r.id)
				// Recalculate Table 6 net_cash_payable deterministically
				var netITC, rcmTax, priorShortfall int64
				_ = tx.QueryRow(ctx, `SELECT COALESCE(value_paise, 0) FROM prepared_form_fields WHERE prepared_form_id = $1 AND field_key IN ('GSTR3B.4_C.net_itc', 'GSTR3B.4_A_5.eligible_itc') ORDER BY field_key DESC LIMIT 1`, r.id).Scan(&netITC)
				_ = tx.QueryRow(ctx, `SELECT COALESCE(value_paise, 0) FROM prepared_form_fields WHERE prepared_form_id = $1 AND field_key = 'GSTR3B.3_1_d.rcm_tax'`, r.id).Scan(&rcmTax)
				_ = tx.QueryRow(ctx, `SELECT COALESCE(value_paise, 0) FROM prepared_form_fields WHERE prepared_form_id = $1 AND field_key = 'GSTR3B.6.prior_shortfall'`, r.id).Scan(&priorShortfall)
				netCash := newGSTR1Tax - netITC
				if netCash < 0 {
					netCash = 0
				}
				netCash += rcmTax + priorShortfall
				_, _ = tx.Exec(ctx, `
					UPDATE prepared_form_fields
					SET previous_value_paise = value_paise, value_paise = $1
					WHERE prepared_form_id = $2 AND field_key = 'GSTR3B.6.net_cash_payable'
				`, netCash, r.id)
			}
		}
		if upstreamCode == "GSTR_1" && r.formCode == "GSTR_9" {
			var annualTurnover int64
			_ = tx.QueryRow(ctx, `
				SELECT COALESCE(SUM(f.value_paise), 0)::BIGINT
				FROM prepared_forms pf
				JOIN prepared_form_fields f ON f.prepared_form_id = pf.id
				WHERE pf.company_id = $1 AND pf.financial_year = $2 AND pf.form_code = 'GSTR_1' AND f.field_key = 'GSTR1.total_turnover'
			`, companyID, fy).Scan(&annualTurnover)
			if annualTurnover > 0 {
				_, _ = tx.Exec(ctx, `
					UPDATE prepared_form_fields
					SET previous_value_paise = value_paise, value_paise = $1
					WHERE prepared_form_id = $2 AND field_key = 'GSTR9.4.total_turnover'
				`, annualTurnover, r.id)
			}
		}
		if upstreamCode == "TDS_CHALLAN" && (r.formCode == "TDS_RES_Q" || r.formCode == "TDS_SAL_Q" || r.formCode == "TDS_NRI_Q") && newTDSChallan > 0 {
			_, _ = tx.Exec(ctx, `
				UPDATE prepared_form_fields
				SET previous_value_paise = value_paise, value_paise = $1
				WHERE prepared_form_id = $2 AND field_key IN ('TDS.total_tds_deducted', 'TDS.challan_credited')
			`, newTDSChallan, r.id)
		}
		_, _ = tx.Exec(ctx, `
			INSERT INTO review_queue_items (company_id, financial_year, item_type, reference_id, severity, title, status)
			VALUES ($1,$2,'prepared_form',$3,'high',$4,'open')
		`, companyID, fy, r.id, fmt.Sprintf("Re-review %s after upstream %s edit", r.formCode, upstreamCode))
	}
	return revertedIDs, nil
}

func (s *Service) handleFindingAction(ctx context.Context, actor auth.Principal, item QueueItem, req ActionRequest, requestID string) (string, error) {
	action := strings.ToLower(req.Action)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var oldStatus string
	if err := tx.QueryRow(ctx, `SELECT status::text FROM reconciliation_findings WHERE id = $1`, item.ReferenceID).Scan(&oldStatus); err != nil {
		return "", err
	}

	newQueueStatus := "resolved"
	newFindingStatus := oldStatus

	switch action {
	case "accept_difference":
		newFindingStatus = "closed_accepted"
		_, _ = tx.Exec(ctx, `
			UPDATE reconciliation_findings
			SET status = 'closed_accepted', resolution_reason = $1, resolved_by = $2, resolved_at = NOW(), updated_at = NOW()
			WHERE id = $3
		`, req.Reason, actor.UserID, item.ReferenceID)
	case "ask_client":
		newQueueStatus = "client_queried"
		newFindingStatus = "client_queried"
		_, _ = tx.Exec(ctx, `UPDATE reconciliation_findings SET status = 'client_queried', updated_at = NOW() WHERE id = $1`, item.ReferenceID)
		_, _ = tx.Exec(ctx, `INSERT INTO client_queries (company_id, review_item_id, finding_id, question_text, asked_by) VALUES ($1,$2,$3,$4,$5)`,
			item.CompanyID, item.ID, item.ReferenceID, req.Reason, actor.UserID)
	case "approve":
		newFindingStatus = "closed_accepted"
		_, _ = tx.Exec(ctx, `
			UPDATE reconciliation_findings
			SET status = 'closed_accepted', resolution_reason = COALESCE(NULLIF($1,''), 'Approved by CA'), resolved_by = $2, resolved_at = NOW(), updated_at = NOW()
			WHERE id = $3
		`, req.Reason, actor.UserID, item.ReferenceID)
	case "reject":
		newQueueStatus = "open"
		_, _ = tx.Exec(ctx, `UPDATE reconciliation_findings SET resolution_reason = $1, updated_at = NOW() WHERE id = $2`, req.Reason, item.ReferenceID)
	}

	_, _ = tx.Exec(ctx, `
		UPDATE review_queue_items
		SET status = $1, resolved_at = CASE WHEN $1 = 'resolved' THEN NOW() ELSE NULL END
		WHERE id = $2
	`, newQueueStatus, item.ID)

	if err := tx.Commit(ctx); err != nil {
		return "", err
	}

	_, _ = s.audit.Append(ctx, audit.Entry{
		ActorUserID: auth.UUIDPtr(actor.UserID),
		ActorRole:   string(actor.Role),
		CompanyID:   auth.UUIDPtr(item.CompanyID),
		EntityType:  "reconciliation_finding",
		EntityID:    auth.UUIDPtr(item.ReferenceID),
		Action:      "finding." + action,
		Reason:      req.Reason,
		OldValues:   map[string]any{"status": oldStatus},
		NewValues:   map[string]any{"status": newFindingStatus},
		RequestID:   requestID,
	})
	return newQueueStatus, nil
}

func originFormCode(matchPair string) string {
	switch matchPair {
	case "books_vs_gstr1":
		return "GSTR_1"
	case "books_vs_gstr2b", "tax_liability_shortfall":
		return "GSTR_3B"
	case "books_vs_form168":
		return "TDS_RES_Q"
	default:
		return "GSTR_1"
	}
}
