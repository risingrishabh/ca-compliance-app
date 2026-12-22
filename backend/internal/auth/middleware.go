package auth

import (
	"net/http"
	"strings"

	"github.com/risingrishabh/ca-compliance-app/backend/internal/httpx"
)

const SessionCookieName = "ca_session"

// ExtractToken reads the opaque session token from Authorization Bearer header or HttpOnly cookie.
func ExtractToken(r *http.Request) string {
	if authz := r.Header.Get("Authorization"); strings.HasPrefix(authz, "Bearer ") {
		return strings.TrimSpace(strings.TrimPrefix(authz, "Bearer "))
	}
	if c, err := r.Cookie(SessionCookieName); err == nil && c.Value != "" {
		return c.Value
	}
	return ""
}

// SessionMiddleware authenticates every protected request and attaches Principal to context.
func SessionMiddleware(svc *Service) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			token := ExtractToken(r)
			principal, err := svc.AuthenticateToken(r.Context(), token)
			if err != nil {
				httpx.WriteProblem(w, r, http.StatusUnauthorized, "unauthorized", "Authentication Required", "Valid session cookie or bearer token is required.")
				return
			}
			next.ServeHTTP(w, r.WithContext(WithPrincipal(r.Context(), principal)))
		})
	}
}
