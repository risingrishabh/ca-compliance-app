package review

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/audit"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/auth"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/sse"
)

type ClientQueryItem struct {
	ID             uuid.UUID  `json:"id"`
	CompanyID      uuid.UUID  `json:"company_id"`
	CompanyName    string     `json:"company_name"`
	ReviewItemID   *uuid.UUID `json:"review_item_id,omitempty"`
	FindingID      *uuid.UUID `json:"finding_id,omitempty"`
	QuestionText   string     `json:"question_text"`
	ClientResponse string     `json:"client_response,omitempty"`
	Status         string     `json:"status"` // open, answered, closed
	AskedByName    string     `json:"asked_by_name"`
	AskedAt        time.Time  `json:"asked_at"`
	AnsweredAt     *time.Time `json:"answered_at,omitempty"`
}

func (s *Service) ListClientQueries(ctx context.Context, companyID *uuid.UUID, status string, actor auth.Principal) ([]ClientQueryItem, error) {
	query := `
		SELECT q.id, q.company_id, c.legal_name, q.review_item_id, q.finding_id,
		       q.question_text, COALESCE(q.client_response, ''), q.status,
		       COALESCE(u.full_name, 'CA'), q.asked_at, q.answered_at
		FROM client_queries q
		JOIN companies c ON c.id = q.company_id
		LEFT JOIN users u ON u.id = q.asked_by
		WHERE 1=1
	`
	var args []any
	argPos := 1
	if companyID != nil {
		query += fmt.Sprintf(" AND q.company_id = $%d", argPos)
		args = append(args, *companyID)
		argPos++
	}
	if strings.TrimSpace(status) != "" && status != "all" {
		query += fmt.Sprintf(" AND q.status = $%d", argPos)
		args = append(args, status)
		argPos++
	}
	if actor.Role == auth.RoleTrainee {
		query += fmt.Sprintf(" AND c.assigned_trainee_id = $%d", argPos)
		args = append(args, actor.UserID)
		argPos++
	}
	query += ` ORDER BY CASE q.status WHEN 'open' THEN 1 WHEN 'answered' THEN 2 ELSE 3 END, q.asked_at DESC`

	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []ClientQueryItem{}
	for rows.Next() {
		var q ClientQueryItem
		if err := rows.Scan(
			&q.ID, &q.CompanyID, &q.CompanyName, &q.ReviewItemID, &q.FindingID,
			&q.QuestionText, &q.ClientResponse, &q.Status, &q.AskedByName, &q.AskedAt, &q.AnsweredAt,
		); err != nil {
			return nil, err
		}
		out = append(out, q)
	}
	return out, rows.Err()
}

// RespondClientQuery records a client's answer (or closes a query) and re-opens the linked review queue item for CA sign-off.
func (s *Service) RespondClientQuery(
	ctx context.Context,
	actor auth.Principal,
	queryID uuid.UUID,
	clientResponse string,
	closeQuery bool,
	requestID string,
) (ClientQueryItem, error) {
	if !closeQuery && strings.TrimSpace(clientResponse) == "" {
		return ClientQueryItem{}, errors.New("client_response is required unless closing query")
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return ClientQueryItem{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	newStatus := "answered"
	if closeQuery {
		newStatus = "closed"
	}

	var companyID uuid.UUID
	var reviewItemID, findingID *uuid.UUID
	err = tx.QueryRow(ctx, `
		UPDATE client_queries
		SET client_response = CASE WHEN $1 <> '' THEN $1 ELSE client_response END,
		    status = $2,
		    answered_at = COALESCE(answered_at, NOW())
		WHERE id = $3
		RETURNING company_id, review_item_id, finding_id
	`, strings.TrimSpace(clientResponse), newStatus, queryID).Scan(&companyID, &reviewItemID, &findingID)
	if err != nil {
		return ClientQueryItem{}, err
	}

	// Re-open the linked review queue item so the CA/Manager sees the client's reply ready for resolution
	if reviewItemID != nil {
		_, _ = tx.Exec(ctx, `
			UPDATE review_queue_items
			SET status = 'open'
			WHERE id = $1 AND status = 'client_queried'
		`, *reviewItemID)
	}
	if findingID != nil {
		_, _ = tx.Exec(ctx, `
			UPDATE reconciliation_findings
			SET status = 'open', updated_at = NOW()
			WHERE id = $1 AND status = 'client_queried'
		`, *findingID)
	}

	if err := tx.Commit(ctx); err != nil {
		return ClientQueryItem{}, err
	}

	if s.audit != nil {
		_, _ = s.audit.Append(ctx, audit.Entry{
			ActorUserID: auth.UUIDPtr(actor.UserID),
			ActorRole:   string(actor.Role),
			CompanyID:   auth.UUIDPtr(companyID),
			EntityType:  "client_query",
			EntityID:    auth.UUIDPtr(queryID),
			Action:      "client_query." + newStatus,
			NewValues:   map[string]any{"status": newStatus, "has_response": strings.TrimSpace(clientResponse) != ""},
			RequestID:   requestID,
		})
	}
	if s.sse != nil {
		s.sse.Publish(sse.Event{Type: "review_queue.updated", CompanyID: companyID.String(), EntityID: queryID.String()})
	}

	items, err := s.ListClientQueries(ctx, &companyID, "all", actor)
	if err != nil {
		return ClientQueryItem{}, err
	}
	for _, it := range items {
		if it.ID == queryID {
			return it, nil
		}
	}
	return ClientQueryItem{ID: queryID, CompanyID: companyID, Status: newStatus, ClientResponse: clientResponse}, nil
}

// EditPreviewCell describes one cell change computed during a dry-run Edit & Approve preview.
type EditPreviewCell struct {
	FieldKey       string `json:"field_key"`
	Label          string `json:"label"`
	OldValuePaise  int64  `json:"old_value_paise"`
	NewValuePaise  int64  `json:"new_value_paise"`
}

type DownstreamImpactPreview struct {
	PreparedFormID uuid.UUID         `json:"prepared_form_id"`
	FormCode       string            `json:"form_code"`
	PeriodKey      string            `json:"period_key"`
	CurrentStatus  string            `json:"current_status"`
	WillRevert     bool              `json:"will_revert_to_under_review"`
	RecalcCells    []EditPreviewCell `json:"recalculated_cells"`
}

type EditImpactPreview struct {
	PreparedFormID   uuid.UUID                 `json:"prepared_form_id"`
	FormCode         string                    `json:"form_code"`
	SelfChanges      []EditPreviewCell         `json:"self_changes"`
	DownstreamImpact []DownstreamImpactPreview `json:"downstream_impact"`
}

// PreviewEditImpact runs a read-only dry-run showing exact recalculated cells on the current form
// AND all downstream dependent forms (GSTR-3B, GSTR-9, etc.) before the CA commits Edit & Approve.
func (s *Service) PreviewEditImpact(ctx context.Context, itemID uuid.UUID, editedFields []EditedField) (EditImpactPreview, error) {
	var companyID, refID uuid.UUID
	var fy, itemType string
	if err := s.pool.QueryRow(ctx, `
		SELECT company_id, financial_year, item_type, reference_id FROM review_queue_items WHERE id = $1
	`, itemID).Scan(&companyID, &fy, &itemType, &refID); err != nil {
		return EditImpactPreview{}, fmt.Errorf("review item not found: %w", err)
	}
	if itemType != "prepared_form" {
		return EditImpactPreview{}, errors.New("edit preview is only supported for prepared_form items")
	}

	var formCode, periodKey string
	if err := s.pool.QueryRow(ctx, `SELECT form_code, period_key FROM prepared_forms WHERE id = $1`, refID).Scan(&formCode, &periodKey); err != nil {
		return EditImpactPreview{}, err
	}

	// Load current form cells
	fRows, err := s.pool.Query(ctx, `SELECT field_key, label, COALESCE(value_paise, 0) FROM prepared_form_fields WHERE prepared_form_id = $1`, refID)
	if err != nil {
		return EditImpactPreview{}, err
	}
	currentVals := map[string]int64{}
	labels := map[string]string{}
	for fRows.Next() {
		var k, lbl string
		var v int64
		if err := fRows.Scan(&k, &lbl, &v); err == nil {
			currentVals[k] = v
			labels[k] = lbl
		}
	}
	fRows.Close()

	simVals := make(map[string]int64, len(currentVals))
	for k, v := range currentVals {
		simVals[k] = v
	}
	for _, ef := range editedFields {
		simVals[ef.FieldKey] = ef.ValuePaise
	}

	// Simulate deterministic intra-form totals for GSTR-1
	if formCode == "GSTR_1" {
		simVals["GSTR1.total_turnover"] = simVals["GSTR1.4A.b2b_taxable"] + simVals["GSTR1.6A.exp_taxable"] + simVals["GSTR1.7.b2cs_taxable"] + simVals["GSTR1.9B.cdn_taxable"]
		simVals["GSTR1.total_tax"] = simVals["GSTR1.igst"] + simVals["GSTR1.cgst"] + simVals["GSTR1.sgst"]
	}

	var selfChanges []EditPreviewCell
	for k, newV := range simVals {
		oldV := currentVals[k]
		if newV != oldV {
			selfChanges = append(selfChanges, EditPreviewCell{
				FieldKey:      k,
				Label:         labels[k],
				OldValuePaise: oldV,
				NewValuePaise: newV,
			})
		}
	}

	// BFS over form_dependencies
	dRows, err := s.pool.Query(ctx, `SELECT upstream_form_code, downstream_form_code FROM form_dependencies`)
	if err != nil {
		return EditImpactPreview{}, err
	}
	adj := map[string][]string{}
	for dRows.Next() {
		var u, d string
		if err := dRows.Scan(&u, &d); err == nil {
			adj[u] = append(adj[u], d)
		}
	}
	dRows.Close()

	visited := map[string]bool{formCode: true}
	queue := []string{formCode}
	var dsCodes []string
	for len(queue) > 0 {
		curr := queue[0]
		queue = queue[1:]
		for _, nxt := range adj[curr] {
			if !visited[nxt] {
				visited[nxt] = true
				dsCodes = append(dsCodes, nxt)
				queue = append(queue, nxt)
			}
		}
	}

	var impacts []DownstreamImpactPreview
	if len(dsCodes) > 0 {
		pRows, err := s.pool.Query(ctx, `
			SELECT id, form_code, period_key, status::text
			FROM prepared_forms
			WHERE company_id = $1 AND financial_year = $2 AND form_code = ANY($3)
		`, companyID, fy, dsCodes)
		if err == nil {
			for pRows.Next() {
				var imp DownstreamImpactPreview
				if err := pRows.Scan(&imp.PreparedFormID, &imp.FormCode, &imp.PeriodKey, &imp.CurrentStatus); err == nil {
					imp.WillRevert = imp.CurrentStatus == "approved"
					if formCode == "GSTR_1" && imp.FormCode == "GSTR_3B" {
						var oldTx, oldTax int64
						_ = s.pool.QueryRow(ctx, `SELECT COALESCE(value_paise,0) FROM prepared_form_fields WHERE prepared_form_id = $1 AND field_key = 'GSTR3B.3_1_a.taxable'`, imp.PreparedFormID).Scan(&oldTx)
						_ = s.pool.QueryRow(ctx, `SELECT COALESCE(value_paise,0) FROM prepared_form_fields WHERE prepared_form_id = $1 AND field_key = 'GSTR3B.3_1_a.tax'`, imp.PreparedFormID).Scan(&oldTax)
						if newTx := simVals["GSTR1.total_turnover"]; newTx != oldTx {
							imp.RecalcCells = append(imp.RecalcCells, EditPreviewCell{
								FieldKey: "GSTR3B.3_1_a.taxable", Label: "Outward Taxable Value", OldValuePaise: oldTx, NewValuePaise: newTx,
							})
						}
						if newTax := simVals["GSTR1.total_tax"]; newTax != oldTax {
							imp.RecalcCells = append(imp.RecalcCells, EditPreviewCell{
								FieldKey: "GSTR3B.3_1_a.tax", Label: "Total Output Tax Liability", OldValuePaise: oldTax, NewValuePaise: newTax,
							})
						}
					}
					if formCode == "TDS_CHALLAN" && (imp.FormCode == "TDS_RES_Q" || imp.FormCode == "TDS_SAL_Q" || imp.FormCode == "TDS_NRI_Q") {
						newTDS := simVals["TDS.total_deposited"]
						if newTDS == 0 {
							newTDS = simVals["TDS.challan_amount"]
						}
						if newTDS == 0 {
							newTDS = simVals["TDS.total_tds_deducted"]
						}
						var oldTDS int64
						_ = s.pool.QueryRow(ctx, `SELECT COALESCE(value_paise,0) FROM prepared_form_fields WHERE prepared_form_id = $1 AND field_key IN ('TDS.total_tds_deducted','TDS.challan_credited') ORDER BY field_key LIMIT 1`, imp.PreparedFormID).Scan(&oldTDS)
						if newTDS > 0 && newTDS != oldTDS {
							imp.RecalcCells = append(imp.RecalcCells, EditPreviewCell{
								FieldKey: "TDS.total_tds_deducted", Label: "Quarterly TDS Credited / Deducted", OldValuePaise: oldTDS, NewValuePaise: newTDS,
							})
						}
					}
					impacts = append(impacts, imp)
				}
			}
			pRows.Close()
		}
	}

	return EditImpactPreview{
		PreparedFormID:   refID,
		FormCode:         formCode,
		SelfChanges:      selfChanges,
		DownstreamImpact: impacts,
	}, nil
}
