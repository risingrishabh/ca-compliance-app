package auth

import (
	"context"
	"net/http"

	"github.com/google/uuid"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/httpx"
)

type Role string

const (
	RoleAdmin   Role = "admin"
	RoleCA      Role = "ca"
	RoleManager Role = "manager"
	RoleTrainee Role = "trainee"
)

// Principal represents the authenticated actor attached to a request context.
type Principal struct {
	UserID   uuid.UUID `json:"user_id"`
	Email    string    `json:"email"`
	FullName string    `json:"full_name"`
	Role     Role      `json:"role"`
}

type ctxKey struct{}

func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, ctxKey{}, p)
}

func PrincipalFromContext(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(ctxKey{}).(Principal)
	return p, ok
}

// CanApproveForm enforces the constitution invariant: ONLY the 'ca' role approves forms and Tally pushes.
func (r Role) CanApproveForm() bool {
	return r == RoleCA
}

func (r Role) CanApproveTallyPush() bool {
	return r == RoleCA
}

func (r Role) CanManageUsers() bool {
	return r == RoleAdmin
}

func (r Role) CanReviewAndQuery() bool {
	return r == RoleCA || r == RoleManager
}

// RequireRoles rejects requests whose authenticated principal lacks one of the allowed roles.
func RequireRoles(allowed ...Role) func(http.Handler) http.Handler {
	allowSet := make(map[Role]struct{}, len(allowed))
	for _, r := range allowed {
		allowSet[r] = struct{}{}
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p, ok := PrincipalFromContext(r.Context())
			if !ok {
				httpx.WriteProblem(w, r, http.StatusUnauthorized, "unauthorized", "Authentication Required", "Please sign in to continue.")
				return
			}
			if _, ok := allowSet[p.Role]; !ok {
				httpx.WriteProblem(w, r, http.StatusForbidden, "forbidden", "Insufficient Role", "Your role does not permit this action.")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
