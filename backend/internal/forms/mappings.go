package forms

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/audit"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/auth"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/llm"
)

type FormFieldMapping struct {
	ID         uuid.UUID      `json:"id"`
	FormCode   string         `json:"form_code"`
	Version    int            `json:"version"`
	Spec       map[string]any `json:"mapping_spec"`
	ProposedBy string         `json:"proposed_by"`
	Status     string         `json:"status"`
	ApprovedBy *uuid.UUID     `json:"approved_by,omitempty"`
	ApprovedAt *time.Time     `json:"approved_at,omitempty"`
}

func (s *Service) ListFieldMappings(ctx context.Context, formCode string) ([]FormFieldMapping, error) {
	query := `
		SELECT id, form_code, version, mapping_spec_jsonb, proposed_by, status, approved_by, approved_at
		FROM form_field_mappings
	`
	var args []any
	if strings.TrimSpace(formCode) != "" {
		query += ` WHERE form_code = $1`
		args = append(args, formCode)
	}
	query += ` ORDER BY form_code, version DESC`

	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []FormFieldMapping{}
	for rows.Next() {
		var m FormFieldMapping
		var raw []byte
		if err := rows.Scan(&m.ID, &m.FormCode, &m.Version, &raw, &m.ProposedBy, &m.Status, &m.ApprovedBy, &m.ApprovedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(raw, &m.Spec)
		out = append(out, m)
	}
	return out, rows.Err()
}

// ProposeFieldMapping drafts a new form-field mapping version using the masked LLM gateway
// (when available) or explicit caller-provided schema rules; it always saves as 'draft' until CA approval.
func (s *Service) ProposeFieldMapping(
	ctx context.Context,
	actor auth.Principal,
	llmGW *llm.SafeGateway,
	formCode string,
	schemaNotes string,
	explicitSpec map[string]any,
) (FormFieldMapping, error) {
	if strings.TrimSpace(formCode) == "" {
		return FormFieldMapping{}, errors.New("form_code is required")
	}

	proposedBy := "human:" + actor.Email
	spec := explicitSpec
	if len(spec) == 0 {
		if llmGW != nil {
			resp, _, err := llmGW.CompleteMaskedJSON(
				ctx,
				"Propose deterministic Indian statutory form field mapping JSON: {fields: [{field_key, canonical_source, formula}]}",
				fmt.Sprintf("Form: %s | Notes: %s", formCode, schemaNotes),
				llm.EntityDictionary{},
			)
			if err == nil {
				var parsed map[string]any
				if json.Unmarshal(resp.RawJSON, &parsed) == nil && len(parsed) > 0 {
					spec = parsed
					proposedBy = "llm_masked"
				}
			}
		}
		if len(spec) == 0 {
			spec = map[string]any{
				"form_code": formCode,
				"notes":     schemaNotes,
				"fields":    []map[string]any{},
			}
		}
	}

	var nextVer int
	_ = s.pool.QueryRow(ctx, `SELECT COALESCE(MAX(version), 0) + 1 FROM form_field_mappings WHERE form_code = $1`, formCode).Scan(&nextVer)

	specJSON, err := json.Marshal(spec)
	if err != nil {
		return FormFieldMapping{}, err
	}

	var m FormFieldMapping
	err = s.pool.QueryRow(ctx, `
		INSERT INTO form_field_mappings (form_code, version, mapping_spec_jsonb, proposed_by, status)
		VALUES ($1, $2, $3, $4, 'draft')
		RETURNING id, form_code, version, proposed_by, status
	`, formCode, nextVer, specJSON, proposedBy).Scan(&m.ID, &m.FormCode, &m.Version, &m.ProposedBy, &m.Status)
	if err != nil {
		return FormFieldMapping{}, err
	}
	m.Spec = spec
	return m, nil
}

// ApproveFieldMapping is CA-only: marks a draft form_field_mapping approved and logs an audit entry.
func (s *Service) ApproveFieldMapping(ctx context.Context, actor auth.Principal, mappingID uuid.UUID, requestID string) (FormFieldMapping, error) {
	if !actor.Role.CanApproveForm() {
		return FormFieldMapping{}, errors.New("forbidden: only CA role may approve form field mappings")
	}
	var m FormFieldMapping
	var raw []byte
	err := s.pool.QueryRow(ctx, `
		UPDATE form_field_mappings
		SET status = 'approved', approved_by = $1, approved_at = NOW()
		WHERE id = $2
		RETURNING id, form_code, version, mapping_spec_jsonb, proposed_by, status, approved_by, approved_at
	`, actor.UserID, mappingID).Scan(&m.ID, &m.FormCode, &m.Version, &raw, &m.ProposedBy, &m.Status, &m.ApprovedBy, &m.ApprovedAt)
	if err != nil {
		return FormFieldMapping{}, err
	}
	_ = json.Unmarshal(raw, &m.Spec)

	if s.audit != nil {
		_, _ = s.audit.Append(ctx, audit.Entry{
			ActorUserID: auth.UUIDPtr(actor.UserID),
			ActorRole:   string(actor.Role),
			EntityType:  "form_field_mapping",
			EntityID:    auth.UUIDPtr(m.ID),
			Action:      "form_mapping.approved",
			NewValues:   map[string]any{"form_code": m.FormCode, "version": m.Version},
			RequestID:   requestID,
		})
	}
	return m, nil
}
