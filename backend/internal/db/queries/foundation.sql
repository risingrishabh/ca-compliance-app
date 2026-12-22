-- name: CreateUser :one
INSERT INTO users (email, full_name, password_hash, role)
VALUES ($1, $2, $3, $4)
RETURNING id, email, full_name, role, is_active, created_at, updated_at;

-- name: GetUserByEmail :one
SELECT id, email, full_name, password_hash, role, is_active, created_at, updated_at
FROM users
WHERE lower(email) = lower($1);

-- name: GetUserByID :one
SELECT id, email, full_name, role, is_active, created_at, updated_at
FROM users
WHERE id = $1;

-- name: ListUsers :many
SELECT id, email, full_name, role, is_active, created_at, updated_at
FROM users
ORDER BY created_at ASC;

-- name: CountUsers :one
SELECT COUNT(*)::BIGINT FROM users;

-- name: CreateSession :one
INSERT INTO user_sessions (user_id, token_sha256, expires_at)
VALUES ($1, $2, $3)
RETURNING id, user_id, expires_at, created_at;

-- name: GetActiveSessionByHash :one
SELECT
    s.id AS session_id,
    s.user_id,
    s.expires_at,
    u.email,
    u.full_name,
    u.role,
    u.is_active
FROM user_sessions s
JOIN users u ON u.id = s.user_id
WHERE s.token_sha256 = $1
  AND s.revoked_at IS NULL
  AND s.expires_at > NOW()
  AND u.is_active = TRUE;

-- name: RevokeSessionByHash :exec
UPDATE user_sessions
SET revoked_at = NOW()
WHERE token_sha256 = $1 AND revoked_at IS NULL;

-- name: AppendAuditLog :one
INSERT INTO audit_logs (
    actor_user_id,
    actor_role,
    company_id,
    entity_type,
    entity_id,
    action,
    reason,
    old_values_jsonb,
    new_values_jsonb,
    request_id
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
RETURNING id, occurred_at;

-- name: ListAuditLogs :many
SELECT
    id, occurred_at, actor_user_id, actor_role, company_id,
    entity_type, entity_id, action, reason, old_values_jsonb, new_values_jsonb, request_id
FROM audit_logs
ORDER BY occurred_at DESC
LIMIT $1 OFFSET $2;
