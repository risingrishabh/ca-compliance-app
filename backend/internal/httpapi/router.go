package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/audit"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/auth"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/config"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/db/sqlcgen"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/forms"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/llm"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/onboarding"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/reconcile"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/reporting"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/review"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/sse"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/tally"
)

type ServerDeps struct {
	Config     config.Config
	Pool       *pgxpool.Pool
	Queries    *sqlcgen.Queries
	Auth       *auth.Service
	Audit      *audit.Logger
	LLM        *llm.SafeGateway
	SSE        *sse.Broker
	Onboarding *onboarding.Service
	Tally      *tally.Service
	Forms      *forms.Service
	Reconcile  *reconcile.Service
	Review     *review.Service
	Reporting  *reporting.Service
	Logger     *slog.Logger
}

func NewRouter(d ServerDeps) http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(middleware.RealIP)
	r.Use(piiFreeLogger(d.Logger))
	r.Use(jsonRecoverer(d.Logger))
	r.Use(corsMiddleware(d.Config.CORSAllowedOrigins))

	// System probes (unauthenticated)
	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		WriteJSON(w, http.StatusOK, map[string]any{
			"status": "ok",
			"mode":   d.Config.AppMode,
		})
	})

	r.Get("/readyz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := d.Pool.Ping(ctx); err != nil {
			WriteProblem(w, r, http.StatusServiceUnavailable, "db_unavailable", "Database Unavailable", "PostgreSQL readiness check failed.")
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{
			"status":       "ready",
			"mode":         d.Config.AppMode,
			"llm_provider": d.LLM.ProviderName(),
		})
	})

	r.Route("/api/v1", func(api chi.Router) {
		// Unauthenticated login
		api.Post("/auth/login", handleLogin(d))

		// Authenticated routes
		api.Group(func(priv chi.Router) {
			priv.Use(auth.SessionMiddleware(d.Auth))

			priv.Post("/auth/logout", handleLogout(d))
			priv.Get("/auth/me", handleMe(d))
			priv.Get("/events/stream", d.SSE.ServeHTTP)

			// User management
			priv.With(auth.RequireRoles(auth.RoleAdmin, auth.RoleCA, auth.RoleManager)).Get("/users", handleListUsers(d))
			priv.With(auth.RequireRoles(auth.RoleAdmin)).Post("/users", handleCreateUser(d))

			// Append-only audit log query
			priv.With(auth.RequireRoles(auth.RoleAdmin, auth.RoleCA, auth.RoleManager)).Get("/audit-logs", handleListAuditLogs(d))

			// Spec 1: Company Onboarding, Applicability Rules, Calendar, Backlog & Documents
			if d.Onboarding != nil {
				onboarding.NewHandlers(d.Onboarding).RegisterRoutes(priv)
			}

			// Spec 2: Tally Integration, Form Preparation, Reconciliation & 5-Step Push Safeguards
			registerSpec2Routes(priv, api, d)

			// Spec 3: CA Review Dashboard, Risk Flags, Dependency Graph & Actions
			registerSpec3Routes(priv, d)

			// Spec 4: Reporting Dashboards, Materialized Views & Excel/PDF Exports
			registerSpec4Routes(priv, d)

			// Foundation CA-only guard endpoint (used by RBAC integration tests & Spec 3 approvals)
			priv.With(auth.RequireRoles(auth.RoleCA)).Post("/ca/verify-approval-authority", func(w http.ResponseWriter, r *http.Request) {
				p, _ := auth.PrincipalFromContext(r.Context())
				WriteJSON(w, http.StatusOK, map[string]any{
					"approved_authority": true,
					"ca_user_id":         p.UserID,
				})
			})
		})
	})

	// Serve compiled React SPA in Cloud Web / Office LAN single-container deployments when WEB_DIST_DIR exists.
	if webDir := strings.TrimSpace(d.Config.WebDistDir); webDir != "" {
		indexPath := filepath.Join(webDir, "index.html")
		if info, err := os.Stat(indexPath); err == nil && !info.IsDir() {
			fileServer := http.FileServer(http.Dir(webDir))
			r.Get("/*", func(w http.ResponseWriter, r *http.Request) {
				if strings.HasPrefix(r.URL.Path, "/api/") {
					http.NotFound(w, r)
					return
				}
				rel := strings.TrimPrefix(filepath.Clean(r.URL.Path), "/")
				if rel != "" && rel != "." {
					target := filepath.Join(webDir, rel)
					if st, err := os.Stat(target); err == nil && !st.IsDir() {
						fileServer.ServeHTTP(w, r)
						return
					}
				}
				http.ServeFile(w, r, indexPath)
			})
		}
	}

	return r
}

func handleLogin(d ServerDeps) http.HandlerFunc {
	type reqBody struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	return func(w http.ResponseWriter, r *http.Request) {
		var body reqBody
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			WriteProblem(w, r, http.StatusBadRequest, "invalid_json", "Invalid Request Body", "Provide email and password.")
			return
		}
		res, err := d.Auth.Login(r.Context(), body.Email, body.Password)
		if err != nil {
			if errors.Is(err, auth.ErrInvalidCredentials) {
				WriteProblem(w, r, http.StatusUnauthorized, "invalid_credentials", "Invalid Credentials", "Email or password is incorrect.")
				return
			}
			WriteProblem(w, r, http.StatusInternalServerError, "login_failed", "Login Failed", "Unable to authenticate at this time.")
			return
		}

		http.SetCookie(w, &http.Cookie{
			Name:     auth.SessionCookieName,
			Value:    res.Token,
			Path:     "/",
			Expires:  res.ExpiresAt,
			HttpOnly: true,
			SameSite: http.SameSiteLaxMode,
			Secure:   d.Config.CookieSecure,
		})

		_, _ = d.Audit.Append(r.Context(), audit.Entry{
			ActorUserID: auth.UUIDPtr(res.User.UserID),
			ActorRole:   string(res.User.Role),
			EntityType:  "user_session",
			EntityID:    auth.UUIDPtr(res.User.UserID),
			Action:      "auth.login",
			RequestID:   middleware.GetReqID(r.Context()),
		})

		WriteJSON(w, http.StatusOK, map[string]any{
			"token":        res.Token,
			"expires_at":   res.ExpiresAt,
			"user":         res.User,
			"app_mode":     d.Config.AppMode,
			"llm_provider": d.LLM.ProviderName(),
		})
	}
}

func handleLogout(d ServerDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token := auth.ExtractToken(r)
		_ = d.Auth.Logout(r.Context(), token)
		http.SetCookie(w, &http.Cookie{
			Name:     auth.SessionCookieName,
			Value:    "",
			Path:     "/",
			MaxAge:   -1,
			HttpOnly: true,
			SameSite: http.SameSiteLaxMode,
			Secure:   d.Config.CookieSecure,
		})
		if p, ok := auth.PrincipalFromContext(r.Context()); ok {
			_, _ = d.Audit.Append(r.Context(), audit.Entry{
				ActorUserID: auth.UUIDPtr(p.UserID),
				ActorRole:   string(p.Role),
				EntityType:  "user_session",
				EntityID:    auth.UUIDPtr(p.UserID),
				Action:      "auth.logout",
				RequestID:   middleware.GetReqID(r.Context()),
			})
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func handleMe(d ServerDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, _ := auth.PrincipalFromContext(r.Context())
		WriteJSON(w, http.StatusOK, map[string]any{
			"user":         p,
			"app_mode":     d.Config.AppMode,
			"llm_provider": d.LLM.ProviderName(),
			"permissions": map[string]bool{
				"can_approve_form":       p.Role.CanApproveForm(),
				"can_approve_tally_push": p.Role.CanApproveTallyPush(),
				"can_manage_users":       p.Role.CanManageUsers(),
				"can_review_and_query":   p.Role.CanReviewAndQuery(),
			},
		})
	}
}

func handleListUsers(d ServerDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		users, err := d.Auth.ListUsers(r.Context())
		if err != nil {
			WriteProblem(w, r, http.StatusInternalServerError, "list_users_failed", "Unable to List Users", "Database query failed.")
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{"users": users})
	}
}

func handleCreateUser(d ServerDeps) http.HandlerFunc {
	type reqBody struct {
		Email    string    `json:"email"`
		FullName string    `json:"full_name"`
		Password string    `json:"password"`
		Role     auth.Role `json:"role"`
	}
	return func(w http.ResponseWriter, r *http.Request) {
		var body reqBody
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			WriteProblem(w, r, http.StatusBadRequest, "invalid_json", "Invalid Request Body", "Provide email, full_name, password, and role.")
			return
		}
		created, err := d.Auth.CreateUser(r.Context(), body.Email, body.FullName, body.Password, body.Role)
		if err != nil {
			WriteProblem(w, r, http.StatusBadRequest, "create_user_failed", "Could Not Create User", err.Error())
			return
		}
		actor, _ := auth.PrincipalFromContext(r.Context())
		_, _ = d.Audit.Append(r.Context(), audit.Entry{
			ActorUserID: auth.UUIDPtr(actor.UserID),
			ActorRole:   string(actor.Role),
			EntityType:  "user",
			EntityID:    auth.UUIDPtr(created.UserID),
			Action:      "user.created",
			NewValues:   map[string]any{"role": created.Role},
			RequestID:   middleware.GetReqID(r.Context()),
		})
		WriteJSON(w, http.StatusCreated, created)
	}
}

func handleListAuditLogs(d ServerDeps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		limit := int32(50)
		offset := int32(0)
		if v, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && v > 0 && v <= 200 {
			limit = int32(v)
		}
		if v, err := strconv.Atoi(r.URL.Query().Get("offset")); err == nil && v >= 0 {
			offset = int32(v)
		}
		logs, err := d.Queries.ListAuditLogs(r.Context(), sqlcgen.ListAuditLogsParams{
			Limit:  limit,
			Offset: offset,
		})
		if err != nil {
			WriteProblem(w, r, http.StatusInternalServerError, "audit_query_failed", "Audit Query Failed", "Could not retrieve audit logs.")
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{"items": logs})
	}
}

// piiFreeLogger records only method, path, status, latency, and request_id — never bodies or client PII.
func piiFreeLogger(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
			next.ServeHTTP(ww, r)
			logger.Info("http_request",
				slog.String("request_id", middleware.GetReqID(r.Context())),
				slog.String("method", r.Method),
				slog.String("path", r.URL.Path),
				slog.Int("status", ww.Status()),
				slog.Int64("duration_ms", time.Since(start).Milliseconds()),
			)
		})
	}
}

func jsonRecoverer(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				if rec := recover(); rec != nil {
					logger.Error("http_panic_recovered", slog.String("request_id", middleware.GetReqID(r.Context())))
					WriteProblem(w, r, http.StatusInternalServerError, "internal_error", "Internal Server Error", "An unexpected error occurred.")
				}
			}()
			next.ServeHTTP(w, r)
		})
	}
}

func corsMiddleware(allowedOrigins []string) func(http.Handler) http.Handler {
	allowed := make(map[string]struct{}, len(allowedOrigins))
	for _, o := range allowedOrigins {
		allowed[strings.TrimRight(o, "/")] = struct{}{}
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin := strings.TrimRight(r.Header.Get("Origin"), "/")
			if _, ok := allowed[origin]; ok {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Access-Control-Allow-Credentials", "true")
				w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
				w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
				w.Header().Add("Vary", "Origin")
			}
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
