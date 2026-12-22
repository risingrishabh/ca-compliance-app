package audit

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/db/sqlcgen"
)

type Entry struct {
	ActorUserID *uuid.UUID
	ActorRole   string
	CompanyID   *uuid.UUID
	EntityType  string
	EntityID    *uuid.UUID
	Action      string
	Reason      string
	OldValues   any
	NewValues   any
	RequestID   string
}

type Logger struct {
	queries *sqlcgen.Queries
}

func NewLogger(q *sqlcgen.Queries) *Logger {
	return &Logger{queries: q}
}

// Append writes an immutable audit log row. Database triggers prevent UPDATE/DELETE.
func (l *Logger) Append(ctx context.Context, e Entry) (uuid.UUID, error) {
	var oldJSON, newJSON []byte
	if e.OldValues != nil {
		b, err := json.Marshal(e.OldValues)
		if err != nil {
			return uuid.Nil, err
		}
		oldJSON = b
	}
	if e.NewValues != nil {
		b, err := json.Marshal(e.NewValues)
		if err != nil {
			return uuid.Nil, err
		}
		newJSON = b
	}

	params := sqlcgen.AppendAuditLogParams{
		EntityType:     e.EntityType,
		Action:         e.Action,
		OldValuesJsonb: oldJSON,
		NewValuesJsonb: newJSON,
	}
	if e.ActorUserID != nil {
		params.ActorUserID = uuid.NullUUID{UUID: *e.ActorUserID, Valid: true}
	}
	if e.ActorRole != "" {
		params.ActorRole = sqlcgen.NullUserRole{UserRole: sqlcgen.UserRole(e.ActorRole), Valid: true}
	}
	if e.CompanyID != nil {
		params.CompanyID = uuid.NullUUID{UUID: *e.CompanyID, Valid: true}
	}
	if e.EntityID != nil {
		params.EntityID = uuid.NullUUID{UUID: *e.EntityID, Valid: true}
	}
	if e.Reason != "" {
		params.Reason = pgtype.Text{String: e.Reason, Valid: true}
	}
	if e.RequestID != "" {
		params.RequestID = pgtype.Text{String: e.RequestID, Valid: true}
	}

	row, err := l.queries.AppendAuditLog(ctx, params)
	if err != nil {
		return uuid.Nil, err
	}
	return row.ID, nil
}
