package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/audit"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/auth"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/config"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/db"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/db/sqlcgen"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/llm"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/onboarding"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/sse"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/storage"
)

func TestSpec1OnboardingEndToEndHTTP(t *testing.T) {
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		dbURL = "postgres://ca_app:ca_dev_password@127.0.0.1:5432/ca_compliance?sslmode=disable"
	}

	ctx := context.Background()
	pool, err := db.Connect(ctx, dbURL)
	if err != nil {
		t.Skipf("skipping postgres integration test: %v", err)
	}
	defer pool.Close()
	if err := db.MigrateUp(ctx, pool); err != nil {
		t.Fatalf("migrate up: %v", err)
	}

	queries := sqlcgen.New(pool)
	authSvc := auth.NewService(queries, 2*time.Hour)
	_ = authSvc.SeedDefaultUsers(ctx)
	auditLogger := audit.NewLogger(queries)
	broker := sse.NewBroker()
	store, err := storage.NewLocalEncryptedStore(t.TempDir(), bytes.Repeat([]byte{0x11}, 32))
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	onbSvc := onboarding.NewService(onboarding.NewRepository(pool), store, auditLogger, broker)
	mockLLM, _ := llm.NewProvider(llm.ClientConfig{Provider: "mock"})

	ts := httptest.NewServer(NewRouter(ServerDeps{
		Config:     config.Config{AppMode: config.ModeOffline},
		Pool:       pool,
		Queries:    queries,
		Auth:       authSvc,
		Audit:      auditLogger,
		LLM:        llm.NewSafeGateway(mockLLM),
		SSE:        broker,
		Onboarding: onbSvc,
		Logger:     slog.New(slog.NewTextHandler(io.Discard, nil)),
	}))
	defer ts.Close()

	// Login as Partner CA
	loginBody, _ := json.Marshal(map[string]string{"email": "ca@firm.local", "password": "PartnerCA@1234"})
	lRes, err := http.Post(ts.URL+"/api/v1/auth/login", "application/json", bytes.NewReader(loginBody))
	if err != nil || lRes.StatusCode != http.StatusOK {
		t.Fatalf("login failed: err=%v status=%v", err, lRes)
	}
	var loginOut struct {
		Token string `json:"token"`
	}
	_ = json.NewDecoder(lRes.Body).Decode(&loginOut)
	_ = lRes.Body.Close()

	authedReq := func(method, path string, body any) *http.Response {
		t.Helper()
		var reader io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			reader = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, ts.URL+path, reader)
		req.Header.Set("Authorization", "Bearer "+loginOut.Token)
		req.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s error: %v", method, path, err)
		}
		return res
	}

	// 1. Fetch branching question tree
	qtRes := authedReq(http.MethodGet, "/api/v1/onboarding/question-tree", nil)
	if qtRes.StatusCode != http.StatusOK {
		t.Fatalf("question tree returned %d", qtRes.StatusCode)
	}
	_ = qtRes.Body.Close()

	// 2. Create a September-onboarded startup with unique PAN & GSTIN
	uniq := fmt.Sprintf("%04d", time.Now().UnixNano()%9000+1000)
	pan := "AABCS" + uniq + "K"
	gstin := "27" + pan + "1Z5"
	createRes := authedReq(http.MethodPost, "/api/v1/companies", onboarding.CompanyProfile{
		LegalName:           "Spec1 E2E Startup Pvt Ltd",
		TradeName:           "Spec1 Startup",
		EntityType:          "pvt_ltd",
		CIN:                 "U72900MH2024PTC" + uniq + "11",
		DateOfIncorporation: "2024-04-01",
		PAN:                 pan,
		TAN:                 "MUMS" + uniq + "1A",
		RegisteredAddress:   map[string]any{"city": "Mumbai", "pincode": "400001"},
		RegisteredStateCode: "27",
		Email:               "founder@spec1.local",
		Phone:               "9820012345",
		AccountingSoftware:  "none",
		BooksMaintainedUpto: "2026-08-31",
		OnboardingDate:      "2026-09-15",
		GSTINs:              []onboarding.GSTINInput{{GSTIN: gstin, StateCode: "27", FilingFrequency: "qrmp", QRMPDueDay: 22}},
		Directors:           []onboarding.DirectorInput{{FullName: "Founder One", DIN: "09123456", PAN: "ABCPF1234D", Designation: "Director", Email: "d@spec1.local", Mobile: "9820012346"}},
	})
	if createRes.StatusCode != http.StatusCreated {
		raw, _ := io.ReadAll(createRes.Body)
		t.Fatalf("create company returned %d: %s", createRes.StatusCode, raw)
	}
	var created onboarding.CompanyProfile
	_ = json.NewDecoder(createRes.Body).Decode(&created)
	_ = createRes.Body.Close()
	if created.ID == uuid.Nil {
		t.Fatalf("expected created company UUID")
	}

	// 3. Submit onboarding answers (15 employees -> NO EPF yet, YES ESIC/POSH/FLA/QRMP, Sep backlog!)
	evalRes := authedReq(http.MethodPut, "/api/v1/companies/"+created.ID.String()+"/onboarding-answers", map[string]any{
		"financial_year": "2026-27",
		"answers": onboarding.Answers{
			IsSmallCompany:            true,
			IsDPIITStartup:            true,
			PrevFYTurnoverPaise:       3_200_000_000, // ₹3.2 Cr -> GSTR-9 applies
			TotalEmployees:            15,
			EmployeesEarningUpto21000: 2,
			GSTRegistered:             true,
			DeductsTDS:                true,
			TDSPaymentTypes:           []string{"salary", "rent"},
			HasForeignInvestment:      true,
			PTStates:                  []string{"MH"},
		},
	})
	if evalRes.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(evalRes.Body)
		t.Fatalf("evaluate onboarding returned %d: %s", evalRes.StatusCode, raw)
	}
	var summary onboarding.EvaluationSummary
	_ = json.NewDecoder(evalRes.Body).Decode(&summary)
	_ = evalRes.Body.Close()
	if summary.BacklogCount == 0 || len(summary.ApplicableForms) < 10 || len(summary.DocumentChecklist) < 5 {
		t.Fatalf("unexpected evaluation summary: forms=%d backlog=%d docs=%d", len(summary.ApplicableForms), summary.BacklogCount, len(summary.DocumentChecklist))
	}

	// 4. Upload encrypted document against first requirement
	var mpBuf bytes.Buffer
	mw := multipart.NewWriter(&mpBuf)
	_ = mw.WriteField("financial_year", "2026-27")
	_ = mw.WriteField("category", "kyc_pan")
	_ = mw.WriteField("requirement_id", summary.DocumentChecklist[0].ID.String())
	fw, _ := mw.CreateFormFile("file", "pan_card.pdf")
	_, _ = fw.Write([]byte("%PDF-1.4 dummy encrypted pan"))
	_ = mw.Close()

	upReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/companies/"+created.ID.String()+"/documents", &mpBuf)
	upReq.Header.Set("Authorization", "Bearer "+loginOut.Token)
	upReq.Header.Set("Content-Type", mw.FormDataContentType())
	upRes, err := http.DefaultClient.Do(upReq)
	if err != nil || upRes.StatusCode != http.StatusCreated {
		t.Fatalf("document upload failed: err=%v status=%v", err, upRes)
	}
	_ = upRes.Body.Close()

	// 5. Monthly threshold re-check: headcount grows 15 -> 22 => EPF_ECR becomes newly applicable + Spec 3 review alert!
	recheckRes := authedReq(http.MethodPost, "/api/v1/companies/"+created.ID.String()+"/recheck-thresholds", map[string]any{
		"financial_year":          "2026-27",
		"current_total_employees": 22,
	})
	if recheckRes.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(recheckRes.Body)
		t.Fatalf("recheck failed %d: %s", recheckRes.StatusCode, raw)
	}
	var recheckOut struct {
		NewlyApplicable []onboarding.ApplicableForm `json:"newly_applicable_forms"`
		AlertsRaised    int                         `json:"alerts_raised"`
	}
	_ = json.NewDecoder(recheckRes.Body).Decode(&recheckOut)
	_ = recheckRes.Body.Close()

	foundEPF := false
	for _, f := range recheckOut.NewlyApplicable {
		if f.FormCode == "EPF_ECR" {
			foundEPF = true
		}
	}
	if !foundEPF || recheckOut.AlertsRaised < 1 {
		t.Fatalf("expected monthly re-check to trigger EPF_ECR alert, got: %+v", recheckOut)
	}

	// Verify Spec 3 review_queue_items alert row was persisted
	var alertCount int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM review_queue_items WHERE company_id = $1 AND item_type = 'new_form_alert'`, created.ID).Scan(&alertCount); err != nil || alertCount < 1 {
		t.Fatalf("expected persisted new_form_alert in review_queue_items, count=%d err=%v", alertCount, err)
	}

	// 6. Government due-date extension updates calendar effective_due_date
	extRes := authedReq(http.MethodPost, "/api/v1/rules/extensions", map[string]any{
		"form_code":         "GSTR_9",
		"financial_year":    "2026-27",
		"period_key":        "FY2026-27",
		"extended_due_date": "2027-01-31",
		"notification_ref":  "CBIC-42/2026",
	})
	if extRes.StatusCode != http.StatusCreated {
		raw, _ := io.ReadAll(extRes.Body)
		t.Fatalf("extension failed %d: %s", extRes.StatusCode, raw)
	}
	_ = extRes.Body.Close()

	calRes := authedReq(http.MethodGet, "/api/v1/companies/"+created.ID.String()+"/calendar?fy=2026-27", nil)
	var calOut struct {
		Obligations []onboarding.Obligation `json:"obligations"`
	}
	_ = json.NewDecoder(calRes.Body).Decode(&calOut)
	_ = calRes.Body.Close()
	extVerified := false
	for _, ob := range calOut.Obligations {
		if ob.FormCode == "GSTR_9" && ob.EffectiveDueDate.Format("2006-01-02") == "2027-01-31" {
			extVerified = true
		}
	}
	if !extVerified {
		t.Fatalf("expected GSTR_9 effective_due_date to reflect 2027-01-31 extension")
	}
}
