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
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/audit"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/auth"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/config"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/db"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/db/sqlcgen"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/forms"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/llm"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/onboarding"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/reconcile"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/sse"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/storage"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/tally"
)

// mockTallyPrime simulates TallyPrime's HTTP XML Server (:9000) supporting ledger pulls,
// ALTERID-filtered incremental voucher pulls, and Import Data pushes that become immediately queryable.
type mockTallyPrime struct {
	mu       sync.Mutex
	ledgers  string
	vouchers []mockTallyVoucher
	nextAlt  int64
}

type mockTallyVoucher struct {
	alterID int64
	xmlBody string
}

func (m *mockTallyPrime) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		req := string(raw)

		m.mu.Lock()
		defer m.mu.Unlock()

		switch {
		case strings.Contains(req, "List of Ledgers"):
			_, _ = w.Write([]byte(`<ENVELOPE><BODY><DATA><COLLECTION>` + m.ledgers + `</COLLECTION></DATA></BODY></ENVELOPE>`))
		case strings.Contains(req, "Import Data"):
			// Persist the pushed voucher with incremented ALTERID so post-push pull fetches it!
			m.nextAlt++
			guid := fmt.Sprintf("TALLY-PUSH-%d", m.nextAlt)
			// Extract inner <VOUCHER>...</VOUCHER> and inject GUID + ALTERID + VOUCHERNUMBER
			start := strings.Index(req, "<VOUCHER")
			end := strings.Index(req, "</VOUCHER>")
			if start >= 0 && end > start {
				inner := req[start : end+len("</VOUCHER>")]
				inject := fmt.Sprintf("<GUID>%s</GUID><ALTERID>%d</ALTERID><VOUCHERNUMBER>JV-PUSH-%d</VOUCHERNUMBER>", guid, m.nextAlt, m.nextAlt)
				idx := strings.Index(inner, ">")
				stored := inner[:idx+1] + inject + inner[idx+1:]
				m.vouchers = append(m.vouchers, mockTallyVoucher{alterID: m.nextAlt, xmlBody: stored})
			}
			_, _ = w.Write([]byte(fmt.Sprintf(`<RESPONSE><CREATED>1</CREATED><ALTERED>0</ALTERED><ERRORS>0</ERRORS><GUID>%s</GUID></RESPONSE>`, guid)))
		default:
			var sb strings.Builder
			sb.WriteString(`<ENVELOPE><BODY><DATA><COLLECTION>`)
			for _, v := range m.vouchers {
				sb.WriteString(v.xmlBody)
			}
			sb.WriteString(`</COLLECTION></DATA></BODY></ENVELOPE>`)
			_, _ = w.Write([]byte(sb.String()))
		}
	})
}

func TestSpec2TallyFormsReconcileAndPushEndToEnd(t *testing.T) {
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

	// Verify Rolling Liability Carry-Forward Unit Invariant directly first (₹100 due, ₹80 paid -> ₹20 -> ₹120 expected next month)
	rolled := reconcile.ComputeRollingLiability("GST", "27AAACT1234A1Z5", []reconcile.LiabilityPeriodInput{
		{PeriodKey: "2026-04", CurrentDuePaise: 10000, PaidPaise: 8000},
		{PeriodKey: "2026-05", CurrentDuePaise: 10000, PaidPaise: 12000},
	})
	if rolled[0].ClosingOutstandingPaise != 2000 || rolled[1].OpeningShortfallPaise != 2000 || rolled[1].TotalExpectedPaise != 12000 || rolled[1].ClosingOutstandingPaise != 0 {
		t.Fatalf("rolling shortfall carry-forward mismatch: %+v", rolled)
	}

	// Start Mock TallyPrime HTTP Server
	mockTally := &mockTallyPrime{
		nextAlt: 100,
		ledgers: `
			<LEDGER NAME="Domestic Sales"><GUID>L1</GUID><PARENT>Sales Accounts</PARENT></LEDGER>
			<LEDGER NAME="Output CGST"><GUID>L2</GUID><PARENT>Duties &amp; Taxes</PARENT></LEDGER>
			<LEDGER NAME="Output SGST"><GUID>L3</GUID><PARENT>Duties &amp; Taxes</PARENT></LEDGER>
			<LEDGER NAME="Input IGST"><GUID>L4</GUID><PARENT>Duties &amp; Taxes</PARENT></LEDGER>
			<LEDGER NAME="TDS Payable 194J"><GUID>L5</GUID><PARENT>Duties &amp; Taxes</PARENT></LEDGER>
			<LEDGER NAME="Custom Consulting Revenue"><GUID>L6</GUID><PARENT>Direct Incomes</PARENT></LEDGER>
		`,
		vouchers: []mockTallyVoucher{
			{
				alterID: 10,
				xmlBody: `<VOUCHER>
					<GUID>V-SALE-1</GUID><ALTERID>10</ALTERID><VOUCHERNUMBER>INV-001</VOUCHERNUMBER>
					<VOUCHERTYPENAME>Sales</VOUCHERTYPENAME><DATE>20260410</DATE>
					<PARTYLEDGERNAME>Alpha Client</PARTYLEDGERNAME><PARTYGSTIN>27AAACA1111A1Z5</PARTYGSTIN>
					<REFERENCE>INV-001</REFERENCE>
					<ALLLEDGERENTRIES.LIST><LEDGERNAME>Alpha Client</LEDGERNAME><ISDEEMEDPOSITIVE>Yes</ISDEEMEDPOSITIVE><AMOUNT>-118000.00</AMOUNT></ALLLEDGERENTRIES.LIST>
					<ALLLEDGERENTRIES.LIST><LEDGERNAME>Domestic Sales</LEDGERNAME><ISDEEMEDPOSITIVE>No</ISDEEMEDPOSITIVE><AMOUNT>100000.00</AMOUNT></ALLLEDGERENTRIES.LIST>
					<ALLLEDGERENTRIES.LIST><LEDGERNAME>Output CGST</LEDGERNAME><ISDEEMEDPOSITIVE>No</ISDEEMEDPOSITIVE><AMOUNT>9000.00</AMOUNT></ALLLEDGERENTRIES.LIST>
					<ALLLEDGERENTRIES.LIST><LEDGERNAME>Output SGST</LEDGERNAME><ISDEEMEDPOSITIVE>No</ISDEEMEDPOSITIVE><AMOUNT>9000.00</AMOUNT></ALLLEDGERENTRIES.LIST>
				</VOUCHER>`,
			},
			{
				alterID: 11,
				xmlBody: `<VOUCHER>
					<GUID>V-PUR-1</GUID><ALTERID>11</ALTERID><VOUCHERNUMBER>PUR-001</VOUCHERNUMBER>
					<VOUCHERTYPENAME>Purchase</VOUCHERTYPENAME><DATE>20260412</DATE>
					<PARTYLEDGERNAME>Vendor One</PARTYLEDGERNAME><PARTYGSTIN>29AAACV2222A1Z5</PARTYGSTIN>
					<REFERENCE>SUP/26-27/001</REFERENCE>
					<ALLLEDGERENTRIES.LIST><LEDGERNAME>Purchase Accounts</LEDGERNAME><ISDEEMEDPOSITIVE>Yes</ISDEEMEDPOSITIVE><AMOUNT>-50000.00</AMOUNT></ALLLEDGERENTRIES.LIST>
					<ALLLEDGERENTRIES.LIST><LEDGERNAME>Input IGST</LEDGERNAME><ISDEEMEDPOSITIVE>Yes</ISDEEMEDPOSITIVE><AMOUNT>-9000.00</AMOUNT></ALLLEDGERENTRIES.LIST>
					<ALLLEDGERENTRIES.LIST><LEDGERNAME>Vendor One</LEDGERNAME><ISDEEMEDPOSITIVE>No</ISDEEMEDPOSITIVE><AMOUNT>59000.00</AMOUNT></ALLLEDGERENTRIES.LIST>
				</VOUCHER>`,
			},
			{
				alterID: 12,
				xmlBody: `<VOUCHER>
					<GUID>V-TDS-1</GUID><ALTERID>12</ALTERID><VOUCHERNUMBER>JV-TDS-1</VOUCHERNUMBER>
					<VOUCHERTYPENAME>Journal</VOUCHERTYPENAME><DATE>20260415</DATE>
					<PARTYLEDGERNAME>Legal Counsel</PARTYLEDGERNAME><PARTYPAN>AAACL3333A</PARTYPAN>
					<ALLLEDGERENTRIES.LIST><LEDGERNAME>Professional Fees</LEDGERNAME><ISDEEMEDPOSITIVE>Yes</ISDEEMEDPOSITIVE><AMOUNT>-50000.00</AMOUNT></ALLLEDGERENTRIES.LIST>
					<ALLLEDGERENTRIES.LIST><LEDGERNAME>TDS Payable 194J</LEDGERNAME><ISDEEMEDPOSITIVE>No</ISDEEMEDPOSITIVE><AMOUNT>5000.00</AMOUNT><TDSSECTION>194J</TDSSECTION></ALLLEDGERENTRIES.LIST>
					<ALLLEDGERENTRIES.LIST><LEDGERNAME>Legal Counsel</LEDGERNAME><ISDEEMEDPOSITIVE>No</ISDEEMEDPOSITIVE><AMOUNT>45000.00</AMOUNT></ALLLEDGERENTRIES.LIST>
				</VOUCHER>`,
			},
			{
				// Full tax payments in April so clean baseline has 0 shortfalls
				alterID: 13,
				xmlBody: `<VOUCHER>
					<GUID>V-PAY-1</GUID><ALTERID>13</ALTERID><VOUCHERNUMBER>PMT-001</VOUCHERNUMBER>
					<VOUCHERTYPENAME>Payment</VOUCHERTYPENAME><DATE>20260420</DATE>
					<ALLLEDGERENTRIES.LIST><LEDGERNAME>Output CGST</LEDGERNAME><ISDEEMEDPOSITIVE>Yes</ISDEEMEDPOSITIVE><AMOUNT>-9000.00</AMOUNT></ALLLEDGERENTRIES.LIST>
					<ALLLEDGERENTRIES.LIST><LEDGERNAME>Output SGST</LEDGERNAME><ISDEEMEDPOSITIVE>Yes</ISDEEMEDPOSITIVE><AMOUNT>-9000.00</AMOUNT></ALLLEDGERENTRIES.LIST>
					<ALLLEDGERENTRIES.LIST><LEDGERNAME>TDS Payable 194J</LEDGERNAME><ISDEEMEDPOSITIVE>Yes</ISDEEMEDPOSITIVE><AMOUNT>-5000.00</AMOUNT></ALLLEDGERENTRIES.LIST>
					<ALLLEDGERENTRIES.LIST><LEDGERNAME>HDFC Bank</LEDGERNAME><ISDEEMEDPOSITIVE>No</ISDEEMEDPOSITIVE><AMOUNT>23000.00</AMOUNT></ALLLEDGERENTRIES.LIST>
				</VOUCHER>`,
			},
		},
	}
	tallySrv := httptest.NewServer(mockTally.handler())
	defer tallySrv.Close()

	// Wire full application server
	queries := sqlcgen.New(pool)
	authSvc := auth.NewService(queries, 2*time.Hour)
	_ = authSvc.SeedDefaultUsers(ctx)
	auditLogger := audit.NewLogger(queries)
	broker := sse.NewBroker()
	store, _ := storage.NewLocalEncryptedStore(t.TempDir(), bytes.Repeat([]byte{0x22}, 32))
	mockLLM, _ := llm.NewProvider(llm.ClientConfig{Provider: "mock"})
	llmGW := llm.NewSafeGateway(mockLLM)

	onbSvc := onboarding.NewService(onboarding.NewRepository(pool), store, auditLogger, broker)
	tallySvc := tally.NewService(pool, tally.NewDirectHTTPTransport(), llmGW, auditLogger, broker)
	formsSvc := forms.NewService(pool, store, auditLogger, broker, "java", "")
	reconcileSvc := reconcile.NewService(pool, broker)
	tallySvc.SetPostPushHook(func(hCtx context.Context, companyID uuid.UUID, fy string) error {
		_, err := reconcileSvc.Run(hCtx, companyID, fy, "post_push")
		return err
	})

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
		Logger:     slog.New(slog.NewTextHandler(io.Discard, nil)),
	}))
	defer ts.Close()

	login := func(email, pass string) string {
		b, _ := json.Marshal(map[string]string{"email": email, "password": pass})
		r, err := http.Post(ts.URL+"/api/v1/auth/login", "application/json", bytes.NewReader(b))
		if err != nil || r.StatusCode != http.StatusOK {
			t.Fatalf("login %s failed", email)
		}
		var out struct{ Token string `json:"token"` }
		_ = json.NewDecoder(r.Body).Decode(&out)
		_ = r.Body.Close()
		return out.Token
	}
	caTok := login("ca@firm.local", "PartnerCA@1234")
	traineeTok := login("trainee@firm.local", "Trainee@1234")

	callJSON := func(tok, method, path string, body any) *http.Response {
		t.Helper()
		var rdr io.Reader
		if body != nil {
			switch v := body.(type) {
			case string:
				rdr = strings.NewReader(v)
			default:
				b, _ := json.Marshal(body)
				rdr = bytes.NewReader(b)
			}
		}
		req, _ := http.NewRequest(method, ts.URL+path, rdr)
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s error: %v", method, path, err)
		}
		return res
	}

	// 1. Create & onboard company
	uniq := fmt.Sprintf("%04d", time.Now().UnixNano()%8000+1000)
	pan := "AAACT" + uniq + "M"
	gstin := "27" + pan + "1Z5"
	cRes := callJSON(caTok, http.MethodPost, "/api/v1/companies", onboarding.CompanyProfile{
		LegalName: "Spec2 Tally Co Pvt Ltd", TradeName: "Spec2 Tally Co", EntityType: "pvt_ltd",
		DateOfIncorporation: "2022-04-01", PAN: pan, TAN: "MUMT" + uniq + "2A",
		RegisteredStateCode: "27", Email: "acc@spec2.local", Phone: "9820011111",
		AccountingSoftware: "tally", OnboardingDate: "2026-04-01",
		GSTINs: []onboarding.GSTINInput{{GSTIN: gstin, StateCode: "27", FilingFrequency: "monthly"}},
	})
	var company onboarding.CompanyProfile
	_ = json.NewDecoder(cRes.Body).Decode(&company)
	_ = cRes.Body.Close()

	evRes := callJSON(caTok, http.MethodPut, "/api/v1/companies/"+company.ID.String()+"/onboarding-answers", map[string]any{
		"financial_year": "2026-27",
		"answers": onboarding.Answers{
			GSTRegistered: true, DeductsTDS: true, TDSPaymentTypes: []string{"professionals"}, TotalEmployees: 22,
		},
	})
	var evalSum onboarding.EvaluationSummary
	_ = json.NewDecoder(evRes.Body).Decode(&evalSum)
	_ = evRes.Body.Close()

	// 2. Configure Tally connection & run Full Sync
	cfgRes := callJSON(caTok, http.MethodPut, "/api/v1/companies/"+company.ID.String()+"/tally/connection", tally.ConnectionConfig{
		Mode: "direct_lan", TallyHostURL: tallySrv.URL, TallyCompanyName: "Spec2 Tally Co Pvt Ltd",
	})
	if cfgRes.StatusCode != http.StatusOK {
		t.Fatalf("configure tally returned %d", cfgRes.StatusCode)
	}
	_ = cfgRes.Body.Close()

	syncRes := callJSON(caTok, http.MethodPost, "/api/v1/companies/"+company.ID.String()+"/tally/sync", map[string]string{
		"financial_year": "2026-27", "sync_type": "full",
	})
	var syncSum tally.SyncSummary
	_ = json.NewDecoder(syncRes.Body).Decode(&syncSum)
	_ = syncRes.Body.Close()
	if syncSum.VouchersUpserted != 4 || syncSum.LedgersSynced != 6 || syncSum.ToAlterID != 13 {
		t.Fatalf("unexpected full sync summary: %+v", syncSum)
	}

	// 3. Ingest clean matching portal files (GSTR-1 = ₹1,00,000, GSTR-2B = ₹9,000 IGST, Form 168 = ₹5,000 TDS)
	cleanGSTR1 := `{"gstin":"` + gstin + `","b2b":[{"ctin":"27AAACA1111A1Z5","inv":[{"inum":"INV-001","idt":"10-04-2026","itms":[{"itm_det":{"txval":100000.00,"iamt":0,"camt":9000.00,"samt":9000.00}}]}]}]}`
	cleanGSTR2B := `{"data":{"gstin":"` + gstin + `","docdata":{"b2b":[{"ctin":"29AAACV2222A1Z5","trdnm":"Vendor One","inv":[{"inum":"SUP/26-27/001","dt":"12-04-2026","txval":50000.00,"igst":9000.00,"cgst":0,"sgst":0,"cess":0,"itcavl":"Y"}]}]}}}`
	cleanForm168 := `{"entries":[{"pan":"AAACL3333A","section":"194J","gross_amount":50000.00,"tds_deposited":5000.00,"page":1}]}`

	for _, up := range []struct{ st, pk, body string }{
		{"filed_gstr1", "2026-04", cleanGSTR1},
		{"gstr2b", "2026-04", cleanGSTR2B},
		{"form_168", "2026-Q1", cleanForm168},
	} {
		r := callJSON(caTok, http.MethodPost, fmt.Sprintf("/api/v1/companies/%s/external-filings?fy=2026-27&source_type=%s&period_key=%s", company.ID, up.st, up.pk), up.body)
		if r.StatusCode != http.StatusCreated {
			raw, _ := io.ReadAll(r.Body)
			t.Fatalf("ingest %s failed (%d): %s", up.st, r.StatusCode, raw)
		}
		_ = r.Body.Close()
	}

	// 4. Prepare GSTR-1, GSTR-3B, Form 140 (FVU validated!), and EPF ECR for April / Q1
	var gstr1Ob, gstr3bOb, tdsOb, epfOb uuid.UUID
	for _, ob := range evalSum.Obligations {
		if ob.FormCode == "GSTR_1" && ob.PeriodKey == "2026-04" {
			gstr1Ob = ob.ID
		}
		if ob.FormCode == "GSTR_3B" && ob.PeriodKey == "2026-04" {
			gstr3bOb = ob.ID
		}
		if ob.FormCode == "TDS_RES_Q" && ob.PeriodKey == "2026-Q1" {
			tdsOb = ob.ID
		}
		if ob.FormCode == "EPF_ECR" && ob.PeriodKey == "2026-04" {
			epfOb = ob.ID
		}
	}

	prepForm := func(obID uuid.UUID, payroll []forms.SalaryRow) forms.PreparedFormDetail {
		r := callJSON(caTok, http.MethodPost, "/api/v1/companies/"+company.ID.String()+"/forms/prepare", map[string]any{
			"obligation_id": obID,
			"payroll_rows":  payroll,
		})
		if r.StatusCode != http.StatusCreated {
			raw, _ := io.ReadAll(r.Body)
			t.Fatalf("prepare form failed (%d): %s", r.StatusCode, raw)
		}
		var pf forms.PreparedFormDetail
		_ = json.NewDecoder(r.Body).Decode(&pf)
		_ = r.Body.Close()
		return pf
	}

	pfGSTR1 := prepForm(gstr1Ob, nil)
	pfGSTR3B := prepForm(gstr3bOb, nil)
	pfTDS := prepForm(tdsOb, nil)
	pfEPF := prepForm(epfOb, []forms.SalaryRow{
		{UAN: "100123456789", EmployeeName: "Ananya Sharma", GrossWagePaise: 3000000, EPFWagePaise: 1500000},
	})

	if pfTDS.FVUValidationStatus != "passed" {
		t.Fatalf("expected Form 140 FVU validation passed, got %q (%s)", pfTDS.FVUValidationStatus, pfTDS.FVUValidationReport)
	}
	if pfGSTR1.ID == uuid.Nil || pfGSTR3B.ID == uuid.Nil || pfEPF.ID == uuid.Nil {
		t.Fatalf("expected all 4 forms prepared")
	}

	// 5. Run Reconciliation on CLEAN data -> MUST produce ZERO false findings!
	cleanRecRes := callJSON(caTok, http.MethodPost, "/api/v1/companies/"+company.ID.String()+"/reconciliations/run", map[string]string{"financial_year": "2026-27"})
	var cleanRec reconcile.RunSummary
	_ = json.NewDecoder(cleanRecRes.Body).Decode(&cleanRec)
	_ = cleanRecRes.Body.Close()
	if len(cleanRec.OpenFindings) != 0 {
		t.Fatalf("expected ZERO false findings on clean data, got %d: %+v", len(cleanRec.OpenFindings), cleanRec.OpenFindings)
	}

	// 6. Plant differences:
	// (a) Filed GSTR-1 reports only ₹80,000 instead of ₹1,00,000 (₹20,000 turnover diff -> marks GSTR-3B impacted!)
	// (b) GSTR-2B contains an unbooked supplier invoice INV-MISSING-99 (₹3,600 ITC)
	// (c) Form 168 reports ₹4,000 TDS instead of ₹5,000 (₹1,000 TDS diff)
	plantedGSTR1 := `{"gstin":"` + gstin + `","b2b":[{"ctin":"27AAACA1111A1Z5","inv":[{"inum":"INV-001","idt":"10-04-2026","itms":[{"itm_det":{"txval":80000.00,"iamt":0,"camt":7200.00,"samt":7200.00}}]}]}]}`
	plantedGSTR2B := `{"data":{"gstin":"` + gstin + `","docdata":{"b2b":[{"ctin":"29AAACV2222A1Z5","trdnm":"Vendor One","inv":[{"inum":"SUP/26-27/001","dt":"12-04-2026","txval":50000.00,"igst":9000.00,"cgst":0,"sgst":0,"cess":0,"itcavl":"Y"},{"inum":"INV-MISSING-99","dt":"18-04-2026","txval":20000.00,"igst":3600.00,"cgst":0,"sgst":0,"cess":0,"itcavl":"Y"}]}]}}}`
	plantedForm168 := `{"entries":[{"pan":"AAACL3333A","section":"194J","gross_amount":50000.00,"tds_deposited":4000.00,"page":2}]}`

	for _, up := range []struct{ st, pk, body string }{
		{"filed_gstr1", "2026-04", plantedGSTR1},
		{"gstr2b", "2026-04", plantedGSTR2B},
		{"form_168", "2026-Q1", plantedForm168},
	} {
		r := callJSON(caTok, http.MethodPost, fmt.Sprintf("/api/v1/companies/%s/external-filings?fy=2026-27&source_type=%s&period_key=%s", company.ID, up.st, up.pk), up.body)
		_ = r.Body.Close()
	}

	dirtyRecRes := callJSON(caTok, http.MethodPost, "/api/v1/companies/"+company.ID.String()+"/reconciliations/run", map[string]string{"financial_year": "2026-27"})
	var dirtyRec reconcile.RunSummary
	_ = json.NewDecoder(dirtyRecRes.Body).Decode(&dirtyRec)
	_ = dirtyRecRes.Body.Close()

	var gstr1FindingID uuid.UUID
	foundPairs := map[string]bool{}
	for _, f := range dirtyRec.OpenFindings {
		foundPairs[f.MatchPair] = true
		if strings.Contains(strings.ToLower(f.SummaryText), "wrong") {
			t.Errorf("finding violated neutral wording rule (must never say 'wrong'): %s", f.SummaryText)
		}
		if f.MatchPair == "books_vs_gstr1" {
			gstr1FindingID = f.ID
			if f.DifferencePaise != 2_000_000 { // ₹20,000.00
				t.Errorf("expected GSTR-1 turnover diff 2000000 paise, got %d", f.DifferencePaise)
			}
		}
	}
	for _, pair := range []string{"books_vs_gstr1", "books_vs_gstr2b", "books_vs_form168"} {
		if !foundPairs[pair] {
			t.Errorf("expected planted finding for match pair %s", pair)
		}
	}

	// Verify Forward Dependency Propagation marked prepared GSTR-3B as impacted!
	g3bCheck := callJSON(caTok, http.MethodGet, "/api/v1/forms/"+pfGSTR3B.ID.String(), nil)
	var g3bUpdated forms.PreparedFormDetail
	_ = json.NewDecoder(g3bCheck.Body).Decode(&g3bUpdated)
	_ = g3bCheck.Body.Close()
	if !g3bUpdated.IsImpacted {
		t.Fatalf("expected forward propagation to mark GSTR-3B as is_impacted=true")
	}

	// 7. Safeguarded 5-Step Push to Tally: Create adjustment journal preview reducing Sales by ₹20,000
	pushPreviewRes := callJSON(traineeTok, http.MethodPost, "/api/v1/companies/"+company.ID.String()+"/tally-pushes", map[string]any{
		"financial_year": "2026-27",
		"finding_id":     gstr1FindingID,
		"push_type":      "adjustment_journal",
		"preview": tally.PushPreview{
			VoucherType: "Journal",
			VoucherDate: "2026-04-30",
			Narration:   "Reconcile April Sales with Filed GSTR-1",
			Lines: []tally.PushLine{
				{LedgerName: "Domestic Sales", AmountPaise: 2_000_000, IsDebit: true},
				{LedgerName: "Sales Suspense Adjustment", AmountPaise: 2_000_000, IsDebit: false},
			},
		},
	})
	if pushPreviewRes.StatusCode != http.StatusCreated {
		raw, _ := io.ReadAll(pushPreviewRes.Body)
		t.Fatalf("create push preview failed (%d): %s", pushPreviewRes.StatusCode, raw)
	}
	var pushReq tally.PushRequest
	_ = json.NewDecoder(pushPreviewRes.Body).Decode(&pushReq)
	_ = pushPreviewRes.Body.Close()

	// Safeguard 1 check: Trainee MUST be forbidden (403) from approving & pushing to Tally
	traineeApproveRes := callJSON(traineeTok, http.MethodPost, "/api/v1/tally-pushes/"+pushReq.ID.String()+"/approve-and-push", nil)
	if traineeApproveRes.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden for trainee push approval, got %d", traineeApproveRes.StatusCode)
	}
	_ = traineeApproveRes.Body.Close()

	// CA approves & pushes -> Mock Tally creates tagged voucher -> Post-push pull imports it -> Re-run closes GSTR-1 finding!
	caApproveRes := callJSON(caTok, http.MethodPost, "/api/v1/tally-pushes/"+pushReq.ID.String()+"/approve-and-push", nil)
	if caApproveRes.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(caApproveRes.Body)
		t.Fatalf("CA approve-and-push failed (%d): %s", caApproveRes.StatusCode, raw)
	}
	var verifiedPush tally.PushRequest
	_ = json.NewDecoder(caApproveRes.Body).Decode(&verifiedPush)
	_ = caApproveRes.Body.Close()
	if verifiedPush.Status != "verified_closed" {
		t.Fatalf("expected push status verified_closed after post-push pull & re-reconcile, got %s", verifiedPush.Status)
	}

	// Verify the GSTR-1 finding is now closed_fixed!
	var findingStatus string
	if err := pool.QueryRow(ctx, `SELECT status::text FROM reconciliation_findings WHERE id = $1`, gstr1FindingID).Scan(&findingStatus); err != nil || findingStatus != "closed_fixed" {
		t.Fatalf("expected GSTR-1 finding to be closed_fixed after Tally push, got status=%q err=%v", findingStatus, err)
	}
}
