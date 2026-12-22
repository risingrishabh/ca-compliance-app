package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/risingrishabh/ca-compliance-app/backend/internal/audit"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/auth"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/config"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/db"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/db/sqlcgen"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/forms"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/llm"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/onboarding"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/reconcile"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/reporting"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/review"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/sse"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/storage"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/tally"
	"github.com/xuri/excelize/v2"
)

func TestSpec4ReportingAccuracyExportsAndRBAC(t *testing.T) {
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

	// Mock Tally with exact known April MIS figures:
	// Revenue = ₹2,00,000 (20_000_000 paise)
	// Direct Purchase Cost = ₹80,000 (8_000_000 paise) -> Gross Profit = ₹1,20,000
	// Salary Expense = ₹50,000 (5_000_000 paise) -> EBITDA = ₹70,000 (7_000_000 paise)
	mockTally := &mockTallyPrime{
		nextAlt: 10,
		ledgers: `<LEDGER NAME="Domestic Sales"><GUID>S4L1</GUID><PARENT>Sales Accounts</PARENT></LEDGER>`,
		vouchers: []mockTallyVoucher{
			{
				alterID: 1,
				xmlBody: `<VOUCHER>
					<GUID>S4-SALE-1</GUID><ALTERID>1</ALTERID><VOUCHERNUMBER>S4-INV-1</VOUCHERNUMBER>
					<VOUCHERTYPENAME>Sales</VOUCHERTYPENAME><DATE>20260410</DATE>
					<PARTYLEDGERNAME>Buyer</PARTYLEDGERNAME><PARTYGSTIN>27AAACB1111A1Z5</PARTYGSTIN>
					<ALLLEDGERENTRIES.LIST><LEDGERNAME>Buyer</LEDGERNAME><ISDEEMEDPOSITIVE>Yes</ISDEEMEDPOSITIVE><AMOUNT>-236000.00</AMOUNT></ALLLEDGERENTRIES.LIST>
					<ALLLEDGERENTRIES.LIST><LEDGERNAME>Domestic Sales</LEDGERNAME><ISDEEMEDPOSITIVE>No</ISDEEMEDPOSITIVE><AMOUNT>200000.00</AMOUNT></ALLLEDGERENTRIES.LIST>
					<ALLLEDGERENTRIES.LIST><LEDGERNAME>Output IGST</LEDGERNAME><ISDEEMEDPOSITIVE>No</ISDEEMEDPOSITIVE><AMOUNT>36000.00</AMOUNT></ALLLEDGERENTRIES.LIST>
				</VOUCHER>`,
			},
			{
				alterID: 2,
				xmlBody: `<VOUCHER>
					<GUID>S4-PUR-1</GUID><ALTERID>2</ALTERID><VOUCHERNUMBER>S4-PUR-1</VOUCHERNUMBER>
					<VOUCHERTYPENAME>Purchase</VOUCHERTYPENAME><DATE>20260415</DATE>
					<ALLLEDGERENTRIES.LIST><LEDGERNAME>Purchase Accounts</LEDGERNAME><ISDEEMEDPOSITIVE>Yes</ISDEEMEDPOSITIVE><AMOUNT>-80000.00</AMOUNT></ALLLEDGERENTRIES.LIST>
					<ALLLEDGERENTRIES.LIST><LEDGERNAME>Supplier</LEDGERNAME><ISDEEMEDPOSITIVE>No</ISDEEMEDPOSITIVE><AMOUNT>80000.00</AMOUNT></ALLLEDGERENTRIES.LIST>
				</VOUCHER>`,
			},
			{
				alterID: 3,
				xmlBody: `<VOUCHER>
					<GUID>S4-SAL-1</GUID><ALTERID>3</ALTERID><VOUCHERNUMBER>S4-SAL-1</VOUCHERNUMBER>
					<VOUCHERTYPENAME>Journal</VOUCHERTYPENAME><DATE>20260430</DATE>
					<ALLLEDGERENTRIES.LIST><LEDGERNAME>Salary Expense</LEDGERNAME><ISDEEMEDPOSITIVE>Yes</ISDEEMEDPOSITIVE><AMOUNT>-50000.00</AMOUNT></ALLLEDGERENTRIES.LIST>
					<ALLLEDGERENTRIES.LIST><LEDGERNAME>Salary Payable</LEDGERNAME><ISDEEMEDPOSITIVE>No</ISDEEMEDPOSITIVE><AMOUNT>50000.00</AMOUNT></ALLLEDGERENTRIES.LIST>
				</VOUCHER>`,
			},
		},
	}
	tallySrv := httptest.NewServer(mockTally.handler())
	defer tallySrv.Close()

	queries := sqlcgen.New(pool)
	authSvc := auth.NewService(queries, 2*time.Hour)
	_ = authSvc.SeedDefaultUsers(ctx)
	auditLogger := audit.NewLogger(queries)
	broker := sse.NewBroker()
	store, _ := storage.NewLocalEncryptedStore(t.TempDir(), bytes.Repeat([]byte{0x44}, 32))
	mockLLM, _ := llm.NewProvider(llm.ClientConfig{Provider: "mock"})
	llmGW := llm.NewSafeGateway(mockLLM)

	onbSvc := onboarding.NewService(onboarding.NewRepository(pool), store, auditLogger, broker)
	tallySvc := tally.NewService(pool, tally.NewDirectHTTPTransport(), llmGW, auditLogger, broker)
	formsSvc := forms.NewService(pool, store, auditLogger, broker, "java", "")
	reconcileSvc := reconcile.NewService(pool, broker)
	reviewSvc := review.NewService(pool, tallySvc, auditLogger, broker)
	reportingSvc := reporting.NewService(pool, auditLogger)

	ts := httptest.NewServer(NewRouter(ServerDeps{
		Config:     config.Config{AppMode: config.ModeOffline},
		Pool:       pool,
		Queries:    queries,
		Auth:       authSvc,
		Audit:      auditLogger,
		LLM:        llmGW,
		SSE:        broker,
		Onboarding: onbSvc,
		Tally:      tallySvc,
		Forms:      formsSvc,
		Reconcile:  reconcileSvc,
		Review:     reviewSvc,
		Reporting:  reportingSvc,
		Logger:     slog.New(slog.NewTextHandler(io.Discard, nil)),
	}))
	defer ts.Close()

	login := func(email, pass string) string {
		b, _ := json.Marshal(map[string]string{"email": email, "password": pass})
		r, _ := http.Post(ts.URL+"/api/v1/auth/login", "application/json", bytes.NewReader(b))
		var out struct{ Token string `json:"token"` }
		_ = json.NewDecoder(r.Body).Decode(&out)
		_ = r.Body.Close()
		return out.Token
	}
	caTok := login("ca@firm.local", "PartnerCA@1234")
	traineeTok := login("trainee@firm.local", "Trainee@1234")

	call := func(tok, method, path string, body any) *http.Response {
		t.Helper()
		var rdr io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, ts.URL+path, rdr)
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s err: %v", method, path, err)
		}
		return res
	}

	// Create company owned/assigned to Partner CA (NOT assigned to Trainee -> verifies Trainee RBAC scoping!)
	uniq := fmt.Sprintf("%04d", time.Now().UnixNano()%8000+1000)
	pan := "AAACF" + uniq + "R"
	gstin := "27" + pan + "1Z5"
	cRes := call(caTok, http.MethodPost, "/api/v1/companies", onboarding.CompanyProfile{
		LegalName: "Spec4 Reporting Corp Pvt Ltd", EntityType: "pvt_ltd",
		DateOfIncorporation: "2022-04-01", PAN: pan, RegisteredStateCode: "27",
		Email: "cfo@spec4.local", Phone: "9820033333", AccountingSoftware: "tally", OnboardingDate: "2026-04-01",
		GSTINs: []onboarding.GSTINInput{{GSTIN: gstin, StateCode: "27", FilingFrequency: "monthly"}},
	})
	var comp onboarding.CompanyProfile
	_ = json.NewDecoder(cRes.Body).Decode(&comp)
	_ = cRes.Body.Close()

	_ = call(caTok, http.MethodPut, "/api/v1/companies/"+comp.ID.String()+"/onboarding-answers", map[string]any{
		"financial_year": "2026-27",
		"answers": onboarding.Answers{
			GSTRegistered: true,
			FiledForms:    []onboarding.FiledFormHistory{{FormCode: "GSTR_1", PeriodKey: "2026-04", FiledDate: "2026-05-10", AcknowledgementNumber: "ARN-S4-001"}},
		},
	}).Body.Close()

	_ = call(caTok, http.MethodPut, "/api/v1/companies/"+comp.ID.String()+"/tally/connection", tally.ConnectionConfig{
		Mode: "direct_lan", TallyHostURL: tallySrv.URL, TallyCompanyName: "Spec4 Reporting Corp Pvt Ltd",
	}).Body.Close()
	_ = call(caTok, http.MethodPost, "/api/v1/companies/"+comp.ID.String()+"/tally/sync", map[string]string{"financial_year": "2026-27", "sync_type": "full"}).Body.Close()
	_ = call(caTok, http.MethodPost, "/api/v1/companies/"+comp.ID.String()+"/reconciliations/run", map[string]string{"financial_year": "2026-27"}).Body.Close()
	_ = call(caTok, http.MethodGet, "/api/v1/review/overview?fy=2026-27", nil).Body.Close()

	// 1. Concurrent refresh of all 6 materialized views
	refRes := call(caTok, http.MethodPost, "/api/v1/reports/refresh", nil)
	if refRes.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(refRes.Body)
		t.Fatalf("materialized view refresh failed (%d): %s", refRes.StatusCode, raw)
	}
	_ = refRes.Body.Close()

	// 2. Verify ALL 10 Spec 4 reports return 200 OK
	allReportKeys := []string{
		"compliance_status", "due_date_calendar", "tax_due_vs_paid", "reconciliation_summary",
		"gst_itc_report", "tds_credit_report", "client_risk_trend", "team_workload",
		"monthly_mis", "filing_history",
	}
	for _, key := range allReportKeys {
		r := call(caTok, http.MethodGet, fmt.Sprintf("/api/v1/reports/%s?fy=2026-27&company_id=%s", key, comp.ID), nil)
		if r.StatusCode != http.StatusOK {
			raw, _ := io.ReadAll(r.Body)
			t.Fatalf("report %s returned %d: %s", key, r.StatusCode, raw)
		}
		var ds reporting.ReportDataset
		if err := json.NewDecoder(r.Body).Decode(&ds); err != nil {
			t.Fatalf("decode report %s: %v", key, err)
		}
		_ = r.Body.Close()

		// Exact hand-calculated numerical parity check on Monthly MIS:
		// Revenue = 20_000_000, Gross Profit = 12_000_000, Opex = 5_000_000, EBITDA = 7_000_000 paise!
		if key == "monthly_mis" {
			if len(ds.KPIs) < 4 || ds.KPIs[0].Value != 20_000_000 || ds.KPIs[1].Value != 12_000_000 || ds.KPIs[2].Value != 5_000_000 || ds.KPIs[3].Value != 7_000_000 {
				t.Fatalf("Monthly MIS hand-calculated paise parity failed: %+v", ds.KPIs)
			}
		}
		// Exact filing history verification
		if key == "filing_history" && len(ds.Rows) < 1 {
			t.Fatalf("expected >=1 filed return in filing_history for ARN-S4-001")
		}
	}

	// 3. Verify Trainee RBAC scoping: Trainee sees 0 rows for this CA-assigned company
	trRes := call(traineeTok, http.MethodGet, fmt.Sprintf("/api/v1/reports/monthly_mis?fy=2026-27&company_id=%s", comp.ID), nil)
	var trDS reporting.ReportDataset
	_ = json.NewDecoder(trRes.Body).Decode(&trDS)
	_ = trRes.Body.Close()
	if len(trDS.Rows) != 0 {
		t.Fatalf("RBAC leak: trainee saw %d MIS rows for an unassigned company", len(trDS.Rows))
	}

	// 4. Verify Excel (.xlsx) export integrity via excelize round-trip
	xlsxRes := call(caTok, http.MethodGet, fmt.Sprintf("/api/v1/reports/monthly_mis/export?format=xlsx&fy=2026-27&company_id=%s", comp.ID), nil)
	if xlsxRes.StatusCode != http.StatusOK {
		t.Fatalf("xlsx export failed: %d", xlsxRes.StatusCode)
	}
	xlsxBytes, _ := io.ReadAll(xlsxRes.Body)
	_ = xlsxRes.Body.Close()
	wb, err := excelize.OpenReader(bytes.NewReader(xlsxBytes))
	if err != nil {
		t.Fatalf("generated xlsx invalid: %v", err)
	}
	rows, err := wb.GetRows("Data")
	_ = wb.Close()
	if err != nil || len(rows) < 2 {
		t.Fatalf("expected header + data row in Excel Data sheet, got len=%d err=%v", len(rows), err)
	}

	// 5. Verify PDF (.pdf) export integrity via maroto/v2
	pdfRes := call(caTok, http.MethodGet, fmt.Sprintf("/api/v1/reports/monthly_mis/export?format=pdf&fy=2026-27&company_id=%s", comp.ID), nil)
	if pdfRes.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(pdfRes.Body)
		t.Fatalf("pdf export failed (%d): %s", pdfRes.StatusCode, raw)
	}
	pdfBytes, _ := io.ReadAll(pdfRes.Body)
	_ = pdfRes.Body.Close()
	if len(pdfBytes) < 100 || !bytes.HasPrefix(pdfBytes, []byte("%PDF-")) {
		t.Fatalf("generated PDF missing valid %%PDF- header (len=%d)", len(pdfBytes))
	}
}
