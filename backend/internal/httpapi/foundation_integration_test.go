package httpapi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/risingrishabh/ca-compliance-app/backend/internal/audit"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/auth"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/config"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/db"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/db/sqlcgen"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/llm"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/sse"
)

func TestSharedFoundationIntegration(t *testing.T) {
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		dbURL = "postgres://ca_app:ca_dev_password@127.0.0.1:5432/ca_compliance?sslmode=disable"
	}

	ctx := context.Background()
	pool, err := db.Connect(ctx, dbURL)
	if err != nil {
		t.Skipf("skipping postgres integration test (db not reachable): %v", err)
	}
	defer pool.Close()

	if err := db.MigrateUp(ctx, pool); err != nil {
		t.Fatalf("migrate up failed: %v", err)
	}

	queries := sqlcgen.New(pool)
	authSvc := auth.NewService(queries, 2*time.Hour)
	if err := authSvc.SeedDefaultUsers(ctx); err != nil {
		t.Fatalf("seed default users: %v", err)
	}
	auditLogger := audit.NewLogger(queries)
	broker := sse.NewBroker()
	mockLLM, _ := llm.NewProvider(llm.ClientConfig{Provider: "mock"})

	cfg := config.Config{
		AppMode:            config.ModeOffline,
		CORSAllowedOrigins: []string{"http://localhost:5173"},
	}

	router := NewRouter(ServerDeps{
		Config:  cfg,
		Pool:    pool,
		Queries: queries,
		Auth:    authSvc,
		Audit:   auditLogger,
		LLM:     llm.NewSafeGateway(mockLLM),
		SSE:     broker,
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	ts := httptest.NewServer(router)
	defer ts.Close()

	// 1. Verify /readyz returns 200 OK with PostgreSQL 17 live
	resp, err := http.Get(ts.URL + "/readyz")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on /readyz, got err=%v status=%v", err, resp)
	}
	_ = resp.Body.Close()

	// Helper to login and obtain bearer token
	login := func(email, password string) string {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"email": email, "password": password})
		r, err := http.Post(ts.URL+"/api/v1/auth/login", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatalf("login request %s failed: %v", email, err)
		}
		defer r.Body.Close()
		if r.StatusCode != http.StatusOK {
			t.Fatalf("login %s returned status %d", email, r.StatusCode)
		}
		var out struct {
			Token string `json:"token"`
		}
		if err := json.NewDecoder(r.Body).Decode(&out); err != nil || out.Token == "" {
			t.Fatalf("missing login token for %s", email)
		}
		return out.Token
	}

	adminTok := login("admin@firm.local", "Admin@1234")
	caTok := login("ca@firm.local", "PartnerCA@1234")
	mgrTok := login("manager@firm.local", "Manager@1234")
	traineeTok := login("trainee@firm.local", "Trainee@1234")

	// 2. RBAC Matrix: ONLY 'ca' may hit CA approval endpoint
	caMatrix := []struct {
		name   string
		token  string
		expect int
	}{
		{"ca_allowed", caTok, http.StatusOK},
		{"admin_forbidden", adminTok, http.StatusForbidden},
		{"manager_forbidden", mgrTok, http.StatusForbidden},
		{"trainee_forbidden", traineeTok, http.StatusForbidden},
		{"anon_unauthorized", "", http.StatusUnauthorized},
	}
	for _, tc := range caMatrix {
		req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/ca/verify-approval-authority", nil)
		if tc.token != "" {
			req.Header.Set("Authorization", "Bearer "+tc.token)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s request error: %v", tc.name, err)
		}
		_ = res.Body.Close()
		if res.StatusCode != tc.expect {
			t.Errorf("%s: expected HTTP %d, got %d", tc.name, tc.expect, res.StatusCode)
		}
	}

	// 3. Append-only audit_logs immutability trigger verification
	auditID, err := auditLogger.Append(ctx, audit.Entry{
		EntityType: "foundation_test",
		Action:     "test.immutability",
		NewValues:  map[string]string{"check": "ok"},
	})
	if err != nil {
		t.Fatalf("append audit log: %v", err)
	}
	if _, err := pool.Exec(ctx, "UPDATE audit_logs SET action = 'tampered' WHERE id = $1", auditID); err == nil {
		t.Fatalf("expected PostgreSQL trigger to block UPDATE on audit_logs")
	}
	if _, err := pool.Exec(ctx, "DELETE FROM audit_logs WHERE id = $1", auditID); err == nil {
		t.Fatalf("expected PostgreSQL trigger to block DELETE on audit_logs")
	}

	// 4. Live SSE event delivery
	sseCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	sseReq, _ := http.NewRequestWithContext(sseCtx, http.MethodGet, ts.URL+"/api/v1/events/stream", nil)
	sseReq.Header.Set("Authorization", "Bearer "+caTok)
	sseResp, err := http.DefaultClient.Do(sseReq)
	if err != nil {
		t.Fatalf("sse connect failed: %v", err)
	}
	defer sseResp.Body.Close()

	reader := bufio.NewReader(sseResp.Body)
	firstLine, err := reader.ReadString('\n')
	if err != nil || !strings.Contains(firstLine, "event: connected") {
		t.Fatalf("expected initial SSE connected event, got %q err=%v", firstLine, err)
	}
	broker.Publish(sse.Event{Type: "review_queue.updated", CompanyID: "comp-1"})
	found := false
	for i := 0; i < 6; i++ {
		line, err := reader.ReadString('\n')
		if err != nil {
			break
		}
		if strings.Contains(line, "review_queue.updated") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected published SSE event review_queue.updated")
	}

	// 5. Logout revokes session immediately
	logoutReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/auth/logout", nil)
	logoutReq.Header.Set("Authorization", "Bearer "+traineeTok)
	logoutRes, err := http.DefaultClient.Do(logoutReq)
	if err != nil || logoutRes.StatusCode != http.StatusNoContent {
		t.Fatalf("expected 204 logout, got err=%v res=%v", err, logoutRes)
	}
	_ = logoutRes.Body.Close()

	meReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/auth/me", nil)
	meReq.Header.Set("Authorization", "Bearer "+traineeTok)
	meRes, err := http.DefaultClient.Do(meReq)
	if err != nil || meRes.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 after logout, got err=%v status=%v", err, meRes.StatusCode)
	}
	_ = meRes.Body.Close()
}
