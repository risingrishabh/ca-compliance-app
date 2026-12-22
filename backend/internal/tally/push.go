package tally

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/audit"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/auth"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/sse"
)

type PushRequest struct {
	ID                uuid.UUID   `json:"id"`
	CompanyID         uuid.UUID   `json:"company_id"`
	FinancialYear     string      `json:"financial_year"`
	FindingID         *uuid.UUID  `json:"finding_id,omitempty"`
	PushType          string      `json:"push_type"`
	CAAppReferenceTag string      `json:"caapp_reference_tag"`
	Preview           PushPreview `json:"preview"`
	TallyXMLPayload   string      `json:"tally_xml_payload"`
	Status            string      `json:"status"`
	ApprovedBy        *uuid.UUID  `json:"approved_by,omitempty"`
	ApprovedAt        *time.Time  `json:"approved_at,omitempty"`
}

// CreatePushPreview implements Safeguards 2 & 3:
// Validates balanced Dr/Cr double-entry, injects [CAAPP:<short>] tag, freezes exact Tally XML,
// persists as awaiting_ca_approval, and queues a Spec 3 CA review item.
func (s *Service) CreatePushPreview(
	ctx context.Context,
	actor auth.Principal,
	companyID uuid.UUID,
	fy string,
	findingID *uuid.UUID,
	pushType string,
	preview PushPreview,
) (PushRequest, error) {
	conn, err := s.GetConnection(ctx, companyID)
	if err != nil {
		return PushRequest{}, fmt.Errorf("tally connection required before creating push preview: %w", err)
	}
	id := uuid.New()
	tag := fmt.Sprintf("[CAAPP:%s]", id.String()[:8])
	preview.Tag = tag

	xmlPayload, err := BuildVoucherPushXML(conn.TallyCompanyName, preview)
	if err != nil {
		return PushRequest{}, err
	}
	if err := preview.ValidateBalanced(); err != nil {
		return PushRequest{}, err
	}
	previewJSON, err := json.Marshal(preview)
	if err != nil {
		return PushRequest{}, err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return PushRequest{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `
		INSERT INTO tally_push_requests (
			id, company_id, financial_year, finding_id, push_type,
			caapp_reference_tag, preview_jsonb, tally_xml_payload, status, created_by
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,'awaiting_ca_approval',$9)
	`, id, companyID, fy, findingID, pushType, tag, previewJSON, xmlPayload, actor.UserID); err != nil {
		return PushRequest{}, err
	}

	// Queue Spec 3 review task so the CA sees the push preview in their inbox
	if _, err := tx.Exec(ctx, `
		INSERT INTO review_queue_items (company_id, financial_year, item_type, reference_id, severity, title, status)
		VALUES ($1,$2,'tally_push_preview',$3,'high',$4,'open')
	`, companyID, fy, id, fmt.Sprintf("Tally Push Preview (%s) %s", pushType, tag)); err != nil {
		return PushRequest{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return PushRequest{}, err
	}

	return PushRequest{
		ID:                id,
		CompanyID:         companyID,
		FinancialYear:     fy,
		FindingID:         findingID,
		PushType:          pushType,
		CAAppReferenceTag: tag,
		Preview:           preview,
		TallyXMLPayload:   xmlPayload,
		Status:            "awaiting_ca_approval",
	}, nil
}

func (s *Service) GetPushRequest(ctx context.Context, pushID uuid.UUID) (PushRequest, error) {
	var pr PushRequest
	var previewRaw []byte
	err := s.pool.QueryRow(ctx, `
		SELECT id, company_id, financial_year, finding_id, push_type, caapp_reference_tag,
		       preview_jsonb, tally_xml_payload, status::text, approved_by, approved_at
		FROM tally_push_requests
		WHERE id = $1
	`, pushID).Scan(
		&pr.ID, &pr.CompanyID, &pr.FinancialYear, &pr.FindingID, &pr.PushType, &pr.CAAppReferenceTag,
		&previewRaw, &pr.TallyXMLPayload, &pr.Status, &pr.ApprovedBy, &pr.ApprovedAt,
	)
	if err != nil {
		return pr, err
	}
	_ = json.Unmarshal(previewRaw, &pr.Preview)
	return pr, nil
}

func (s *Service) ListPushRequests(ctx context.Context, companyID uuid.UUID, fy string) ([]PushRequest, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, company_id, financial_year, finding_id, push_type, caapp_reference_tag,
		       preview_jsonb, tally_xml_payload, status::text, approved_by, approved_at
		FROM tally_push_requests
		WHERE company_id = $1 AND financial_year = $2
		ORDER BY created_at DESC
	`, companyID, fy)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []PushRequest{}
	for rows.Next() {
		var pr PushRequest
		var previewRaw []byte
		if err := rows.Scan(
			&pr.ID, &pr.CompanyID, &pr.FinancialYear, &pr.FindingID, &pr.PushType, &pr.CAAppReferenceTag,
			&previewRaw, &pr.TallyXMLPayload, &pr.Status, &pr.ApprovedBy, &pr.ApprovedAt,
		); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(previewRaw, &pr.Preview)
		out = append(out, pr)
	}
	return out, rows.Err()
}

// ApproveAndExecutePush enforces ALL 5 Push Safeguards:
// 1. CA-only approval check
// 2. Uses frozen preview & XML payload
// 3. Preserves [CAAPP:<id>] tag
// 4. Logs execution attempt + XML SHA-256 + Tally response XML (never silent failures)
// 5. Triggers immediate post-push incremental Tally pull + reconciliation re-run -> verified_closed
func (s *Service) ApproveAndExecutePush(ctx context.Context, actor auth.Principal, pushID uuid.UUID, requestID string) (PushRequest, error) {
	if !actor.Role.CanApproveTallyPush() {
		return PushRequest{}, errors.New("forbidden: only CA role may approve and execute Tally pushes")
	}

	pr, err := s.GetPushRequest(ctx, pushID)
	if err != nil {
		return PushRequest{}, err
	}
	if pr.Status != "awaiting_ca_approval" && pr.Status != "failed_retryable" {
		return PushRequest{}, fmt.Errorf("push %s cannot be executed from status %s", pushID, pr.Status)
	}

	conn, err := s.GetConnection(ctx, pr.CompanyID)
	if err != nil {
		return PushRequest{}, err
	}

	now := time.Now().UTC()
	_, err = s.pool.Exec(ctx, `
		UPDATE tally_push_requests
		SET status = 'pushing', approved_by = $1, approved_at = $2, updated_at = NOW()
		WHERE id = $3
	`, actor.UserID, now, pushID)
	if err != nil {
		return PushRequest{}, err
	}

	// Calculate next attempt number and SHA-256 of frozen XML
	var attemptNo int
	_ = s.pool.QueryRow(ctx, `SELECT COALESCE(MAX(attempt_no), 0) + 1 FROM tally_push_attempts WHERE push_request_id = $1`, pushID).Scan(&attemptNo)
	xmlHash := sha256.Sum256([]byte(pr.TallyXMLPayload))
	xmlHashHex := hex.EncodeToString(xmlHash[:])

	httpStatus, respBytes, sendErr := s.transport.SendXML(ctx, resolveTargetURL(conn, "push_voucher"), []byte(pr.TallyXMLPayload))
	parsedResp, parseErr := ParsePushResponseXML(respBytes)

	errMsg := ""
	if sendErr != nil {
		errMsg = sendErr.Error()
	} else if parseErr != nil {
		errMsg = parseErr.Error()
	} else if parsedResp.LineError != "" || parsedResp.Errors > 0 || (parsedResp.Created == 0 && parsedResp.Altered == 0) {
		errMsg = fmt.Sprintf("tally rejected voucher: created=%d errors=%d lineerror=%q", parsedResp.Created, parsedResp.Errors, parsedResp.LineError)
	}

	// Safeguard 4: Record execution attempt in tally_push_attempts
	_, _ = s.pool.Exec(ctx, `
		INSERT INTO tally_push_attempts (push_request_id, attempt_no, attempted_by, request_xml_sha256, http_status, tally_response_xml, tally_created_guid, error_message)
		VALUES ($1,$2,$3,$4,$5,NULLIF($6,''),NULLIF($7,''),NULLIF($8,''))
	`, pushID, attemptNo, actor.UserID, xmlHashHex, httpStatus, string(respBytes), parsedResp.CreatedGUID, errMsg)

	if errMsg != "" {
		_, _ = s.pool.Exec(ctx, `UPDATE tally_push_requests SET status = 'failed_retryable', updated_at = NOW() WHERE id = $1`, pushID)
		_, _ = s.audit.Append(ctx, audit.Entry{
			ActorUserID: auth.UUIDPtr(actor.UserID),
			ActorRole:   string(actor.Role),
			CompanyID:   auth.UUIDPtr(pr.CompanyID),
			EntityType:  "tally_push_request",
			EntityID:    auth.UUIDPtr(pushID),
			Action:      "tally.push_failed",
			Reason:      errMsg,
			RequestID:   requestID,
		})
		pr.Status = "failed_retryable"
		return pr, errors.New(errMsg)
	}

	_, _ = s.pool.Exec(ctx, `UPDATE tally_push_requests SET status = 'pushed_unverified', updated_at = NOW() WHERE id = $1`, pushID)

	// Safeguard 5: Pull affected Tally data again & re-run reconciliation
	if _, err := s.SyncCompany(ctx, &actor, pr.CompanyID, pr.FinancialYear, "post_push_verify"); err != nil {
		return pr, fmt.Errorf("push succeeded in Tally but post-push pull failed: %w", err)
	}

	// Confirm the pushed voucher landed back in tally_vouchers with our [CAAPP] tag
	var landedCount int
	_ = s.pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM tally_vouchers
		WHERE company_id = $1 AND financial_year = $2 AND caapp_push_tag = $3
	`, pr.CompanyID, pr.FinancialYear, pr.CAAppReferenceTag).Scan(&landedCount)

	if s.postPushHook != nil {
		if err := s.postPushHook(ctx, pr.CompanyID, pr.FinancialYear); err != nil {
			return pr, fmt.Errorf("post-push reconciliation failed: %w", err)
		}
	}

	finalStatus := "pushed_unverified"
	if landedCount > 0 {
		finalStatus = "verified_closed"
	}
	_, _ = s.pool.Exec(ctx, `UPDATE tally_push_requests SET status = $1::tally_push_status_enum, updated_at = NOW() WHERE id = $2`, finalStatus, pushID)
	_, _ = s.pool.Exec(ctx, `UPDATE review_queue_items SET status = 'resolved', resolved_at = NOW() WHERE reference_id = $1 AND item_type = 'tally_push_preview'`, pushID)

	_, _ = s.audit.Append(ctx, audit.Entry{
		ActorUserID: auth.UUIDPtr(actor.UserID),
		ActorRole:   string(actor.Role),
		CompanyID:   auth.UUIDPtr(pr.CompanyID),
		EntityType:  "tally_push_request",
		EntityID:    auth.UUIDPtr(pushID),
		Action:      "tally.push_verified",
		NewValues:   map[string]any{"tag": pr.CAAppReferenceTag, "status": finalStatus, "landed_vouchers": landedCount},
		RequestID:   requestID,
	})

	if s.sse != nil {
		s.sse.Publish(sse.Event{
			Type:      "tally_push.status",
			CompanyID: pr.CompanyID.String(),
			EntityID:  pushID.String(),
		})
	}

	pr.Status = finalStatus
	pr.ApprovedBy = &actor.UserID
	pr.ApprovedAt = &now
	return pr, nil
}
