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

	"github.com/google/uuid"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/audit"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/auth"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/config"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/db"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/db/sqlcgen"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/forms"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/jobs"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/llm"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/onboarding"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/reconcile"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/reporting"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/review"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/sse"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/storage"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/tally"
	"github.com/riverqueue/river"
)

// TestGapClosureEndToEnd verifies all closed production gaps across Specs 1-4:
// - Web-mode Tally Connector relay (queued job -> connector poll -> result submission -> Balance Sheet snapshot)
// - Offline Tally XML backup import + TB-vs-Annual (Form 26/3CD) reconciliation
// - Form Field Mapping masked LLM proposal + CA-only approval
// - Company PATCH update + CA applicability rule verification
// - Spec 3 Client Queries lifecycle + dry-run Pre-Commit Edit Impact Preview
// - Spec 4 Monthly MIS Balance Sheet ratios + multi-section PDF export
func TestGapClosureEndToEnd(t *testing.T) {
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
	store, _ := storage.NewLocalEncryptedStore(t.TempDir(), bytes.Repeat([]byte{0x55}, 32))
	llmProv, _ := llm.NewProvider(llm.ClientConfig{Provider: "mock"})
	llmGW := llm.NewSafeGateway(llmProv)

	onboardingSvc := onboarding.NewService(onboarding.NewRepository(pool), store, auditLogger, broker)
	tallySvc := tally.NewService(pool, nil, llmGW, auditLogger, broker)
	formsSvc := forms.NewService(pool, store, auditLogger, broker, "java", "")
	reconcileSvc := reconcile.NewService(pool, broker)
	reviewSvc := review.NewService(pool, tallySvc, auditLogger, broker)
	reportingSvc := reporting.NewService(pool, auditLogger)

	router := NewRouter(ServerDeps{
		Config:     config.Config{AppMode: config.ModeWeb, SessionTTL: 2 * time.Hour},
		Pool:       pool,
		Queries:    queries,
		Auth:       authSvc,
		Audit:      auditLogger,
		LLM:        llmGW,
		SSE:        broker,
		Onboarding: onboardingSvc,
		Tally:      tallySvc,
		Forms:      formsSvc,
		Reconcile:  reconcileSvc,
		Review:     reviewSvc,
		Reporting:  reportingSvc,
		Logger:     slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	ts := httptest.NewServer(router)
	defer ts.Close()

	login := func(email, pass string) string {
		b, _ := json.Marshal(map[string]string{"email": email, "password": pass})
		r, err := http.Post(ts.URL+"/api/v1/auth/login", "application/json", bytes.NewReader(b))
		if err != nil {
			t.Fatalf("login %s failed: %v", email, err)
		}
		var out struct {
			Token string `json:"token"`
		}
		_ = json.NewDecoder(r.Body).Decode(&out)
		_ = r.Body.Close()
		return out.Token
	}
	caTok := login("ca@firm.local", "PartnerCA@1234")
	traineeTok := login("trainee@firm.local", "Trainee@1234")

	doReq := func(method, url, token string, body any) *http.Response {
		t.Helper()
		var rdr io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		}
		req, err := http.NewRequest(method, url, rdr)
		if err != nil {
			t.Fatalf("build req: %v", err)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s failed: %v", method, url, err)
		}
		return resp
	}

	// 1. Create a company, PATCH its profile, and run onboarding
	uniq4 := fmt.Sprintf("%04d", time.Now().UnixNano()%10000)
	pan := "AAACG" + uniq4 + "A"
	tan := "MUMG" + uniq4 + "1B"
	gstin := "27" + pan + "1Z5"
	res := doReq(http.MethodPost, ts.URL+"/api/v1/companies", caTok, map[string]any{
		"legal_name":            "GapClose Engineering Pvt Ltd " + uniq4,
		"trade_name":            "GapClose",
		"entity_type":           "pvt_ltd",
		"cin":                   "U72900MH2023PTC88" + uniq4,
		"date_of_incorporation": "2023-04-01",
		"pan":                   pan,
		"tan":                   tan,
		"registered_state_code": "27",
		"email":                 "cfo+" + uniq4 + "@gapclose.in",
		"phone":                 "9820099988",
		"accounting_software":   "tally",
		"onboarding_date":       "2026-06-15",
		"gstins": []map[string]any{
			{
				"gstin":             gstin,
				"state_code":        "27",
				"registration_type": "regular",
				"filing_frequency":  "monthly",
				"qrmp_due_day":      22,
				"effective_from":    "2023-04-01",
			},
		},
	})
	if res.StatusCode != http.StatusCreated {
		raw, _ := io.ReadAll(res.Body)
		t.Fatalf("create company failed (%d): %s", res.StatusCode, string(raw))
	}
	var comp struct {
		ID string `json:"id"`
	}
	_ = json.NewDecoder(res.Body).Decode(&comp)
	res.Body.Close()

	// PATCH company profile
	patchRes := doReq(http.MethodPatch, ts.URL+"/api/v1/companies/"+comp.ID, caTok, map[string]any{
		"trade_name": "GapClose Systems",
	})
	if patchRes.StatusCode != http.StatusOK {
		t.Fatalf("PATCH company failed: %d", patchRes.StatusCode)
	}
	patchRes.Body.Close()

	// Verify applicability rule (CA-only)
	rulesRes := doReq(http.MethodGet, ts.URL+"/api/v1/rules/applicability?fy=2026-27", caTok, nil)
	var catalog struct {
		Rules []struct {
			ID string `json:"id"`
		} `json:"rules"`
	}
	_ = json.NewDecoder(rulesRes.Body).Decode(&catalog)
	rulesRes.Body.Close()
	if len(catalog.Rules) == 0 {
		t.Fatalf("expected seeded applicability rules")
	}

	trVerify := doReq(http.MethodPost, ts.URL+"/api/v1/rules/applicability/"+catalog.Rules[0].ID+"/verify", traineeTok, nil)
	if trVerify.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for trainee rule verify, got %d", trVerify.StatusCode)
	}
	trVerify.Body.Close()

	caVerify := doReq(http.MethodPost, ts.URL+"/api/v1/rules/applicability/"+catalog.Rules[0].ID+"/verify", caTok, nil)
	if caVerify.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for CA rule verify, got %d", caVerify.StatusCode)
	}
	caVerify.Body.Close()

	// Save onboarding answers
	ansRes := doReq(http.MethodPut, ts.URL+"/api/v1/companies/"+comp.ID+"/onboarding-answers", caTok, map[string]any{
		"financial_year": "2026-27",
		"answers": map[string]any{
			"gst_registered":             true,
			"deducts_tds":                true,
			"tds_payment_types":          []string{"professionals"},
			"prev_fy_turnover_paise":     2_000_000_000,
			"expected_fy_turnover_paise": 2_500_000_000,
			"above_tax_audit_limit":      true,
		},
	})
	if ansRes.StatusCode != http.StatusOK {
		t.Fatalf("onboarding answers failed: %d", ansRes.StatusCode)
	}
	var evalSummary struct {
		Obligations []struct {
			ID        string `json:"id"`
			FormCode  string `json:"form_code"`
			PeriodKey string `json:"period_key"`
		} `json:"obligations"`
	}
	_ = json.NewDecoder(ansRes.Body).Decode(&evalSummary)
	ansRes.Body.Close()

	// 2. Web-Mode Tally Connector Relay End-to-End
	connRes := doReq(http.MethodPut, ts.URL+"/api/v1/companies/"+comp.ID+"/tally/connection", caTok, map[string]any{
		"mode":               "cloud_connector",
		"tally_company_name": "GapClose Engineering",
	})
	if connRes.StatusCode != http.StatusOK {
		t.Fatalf("configure cloud_connector failed: %d", connRes.StatusCode)
	}
	var connCfg struct {
		ConnectorToken string `json:"connector_token"`
	}
	_ = json.NewDecoder(connRes.Body).Decode(&connCfg)
	connRes.Body.Close()
	if connCfg.ConnectorToken == "" {
		t.Fatalf("expected non-empty connector token")
	}

	ledgersXML := `<ENVELOPE><BODY><DATA><COLLECTION>
		<LEDGER NAME="Acme Debtor"><GUID>L-DEB-1</GUID><PARENT>Sundry Debtors</PARENT></LEDGER>
		<LEDGER NAME="Domestic Sales"><GUID>L-SAL-1</GUID><PARENT>Sales Accounts</PARENT></LEDGER>
		<LEDGER NAME="Output IGST"><GUID>L-IGST-1</GUID><PARENT>Duties &amp; Taxes</PARENT></LEDGER>
		<LEDGER NAME="Vendor Creditor"><GUID>L-CRED-1</GUID><PARENT>Sundry Creditors</PARENT></LEDGER>
		<LEDGER NAME="Purchase Accounts"><GUID>L-PUR-1</GUID><PARENT>Purchase Accounts</PARENT></LEDGER>
	</COLLECTION></DATA></BODY></ENVELOPE>`

	vouchersXML := `<ENVELOPE><BODY><DATA><COLLECTION>
		<VOUCHER>
			<GUID>V-REL-1</GUID><ALTERID>101</ALTERID><VOUCHERNUMBER>INV-101</VOUCHERNUMBER>
			<VOUCHERTYPENAME>Sales</VOUCHERTYPENAME><DATE>20260410</DATE>
			<PARTYLEDGERNAME>Acme Debtor</PARTYLEDGERNAME><PARTYGSTIN>27AAACA1234A1Z5</PARTYGSTIN>
			<REFERENCE>INV-101</REFERENCE>
			<ALLLEDGERENTRIES.LIST><LEDGERNAME>Acme Debtor</LEDGERNAME><ISDEEMEDPOSITIVE>Yes</ISDEEMEDPOSITIVE><AMOUNT>-118000.00</AMOUNT></ALLLEDGERENTRIES.LIST>
			<ALLLEDGERENTRIES.LIST><LEDGERNAME>Domestic Sales</LEDGERNAME><ISDEEMEDPOSITIVE>No</ISDEEMEDPOSITIVE><AMOUNT>100000.00</AMOUNT><HSNCODE>998314</HSNCODE><GSTRATE>18</GSTRATE></ALLLEDGERENTRIES.LIST>
			<ALLLEDGERENTRIES.LIST><LEDGERNAME>Output IGST</LEDGERNAME><ISDEEMEDPOSITIVE>No</ISDEEMEDPOSITIVE><AMOUNT>18000.00</AMOUNT></ALLLEDGERENTRIES.LIST>
		</VOUCHER>
		<VOUCHER>
			<GUID>V-REL-2</GUID><ALTERID>102</ALTERID><VOUCHERNUMBER>PUR-102</VOUCHERNUMBER>
			<VOUCHERTYPENAME>Purchase</VOUCHERTYPENAME><DATE>20260412</DATE>
			<PARTYLEDGERNAME>Vendor Creditor</PARTYLEDGERNAME>
			<ALLLEDGERENTRIES.LIST><LEDGERNAME>Purchase Accounts</LEDGERNAME><ISDEEMEDPOSITIVE>Yes</ISDEEMEDPOSITIVE><AMOUNT>-40000.00</AMOUNT></ALLLEDGERENTRIES.LIST>
			<ALLLEDGERENTRIES.LIST><LEDGERNAME>Vendor Creditor</LEDGERNAME><ISDEEMEDPOSITIVE>No</ISDEEMEDPOSITIVE><AMOUNT>40000.00</AMOUNT></ALLLEDGERENTRIES.LIST>
		</VOUCHER>
	</COLLECTION></DATA></BODY></ENVELOPE>`

	connCtx, stopConn := context.WithCancel(context.Background())
	defer stopConn()
	go func() {
		httpClient := &http.Client{Timeout: 5 * time.Second}
		for {
			select {
			case <-connCtx.Done():
				return
			case <-time.After(25 * time.Millisecond):
				req, _ := http.NewRequestWithContext(connCtx, http.MethodGet, ts.URL+"/api/v1/connector/jobs/next", nil)
				req.Header.Set("Authorization", "Bearer "+connCfg.ConnectorToken)
				resp, err := httpClient.Do(req)
				if err != nil {
					continue
				}
				if resp.StatusCode == http.StatusNoContent {
					resp.Body.Close()
					continue
				}
				var job struct {
					ID      string `json:"id"`
					JobType string `json:"job_type"`
				}
				_ = json.NewDecoder(resp.Body).Decode(&job)
				resp.Body.Close()

				xmlOut := vouchersXML
				if job.JobType == "pull_ledgers" {
					xmlOut = ledgersXML
				}
				payload, _ := json.Marshal(map[string]string{"response_xml": xmlOut})
				pReq, _ := http.NewRequestWithContext(connCtx, http.MethodPost, ts.URL+"/api/v1/connector/jobs/"+job.ID+"/result", bytes.NewReader(payload))
				pReq.Header.Set("Authorization", "Bearer "+connCfg.ConnectorToken)
				pReq.Header.Set("Content-Type", "application/json")
				if pResp, err := httpClient.Do(pReq); err == nil {
					pResp.Body.Close()
				}
			}
		}
	}()

	syncRes := doReq(http.MethodPost, ts.URL+"/api/v1/companies/"+comp.ID+"/tally/sync", caTok, map[string]any{
		"financial_year": "2026-27",
		"sync_type":      "full",
	})
	stopConn()
	if syncRes.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(syncRes.Body)
		t.Fatalf("cloud_connector relay sync failed (%d): %s", syncRes.StatusCode, string(raw))
	}
	var syncSummary struct {
		LedgersSynced    int `json:"ledgers_synced"`
		VouchersUpserted int `json:"vouchers_upserted"`
	}
	_ = json.NewDecoder(syncRes.Body).Decode(&syncSummary)
	syncRes.Body.Close()
	if syncSummary.LedgersSynced != 5 || syncSummary.VouchersUpserted != 2 {
		t.Fatalf("unexpected relay sync summary: %+v", syncSummary)
	}

	// 3. Ingest Form 26/3CD annual return with different turnover and run reconciliation -> tb_vs_annual finding
	annReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/companies/"+comp.ID+"/external-filings?fy=2026-27&source_type=form_26_3cd&period_key=FY2026-27",
		bytes.NewReader([]byte(`{"turnover": 95000.00, "net_profit": 60000.00, "page": 12}`)))
	annReq.Header.Set("Authorization", "Bearer "+caTok)
	annResp, err := http.DefaultClient.Do(annReq)
	if err != nil || annResp.StatusCode != http.StatusCreated {
		t.Fatalf("ingest form_26_3cd failed: %v", err)
	}
	annResp.Body.Close()

	recRes := doReq(http.MethodPost, ts.URL+"/api/v1/companies/"+comp.ID+"/reconciliations/run", caTok, map[string]any{
		"financial_year": "2026-27",
	})
	if recRes.StatusCode != http.StatusOK {
		t.Fatalf("reconcile run failed: %d", recRes.StatusCode)
	}
	var recOut struct {
		OpenFindings []struct {
			ID        string `json:"id"`
			MatchPair string `json:"match_pair"`
		} `json:"open_findings"`
	}
	_ = json.NewDecoder(recRes.Body).Decode(&recOut)
	recRes.Body.Close()

	foundAnnual := false
	for _, f := range recOut.OpenFindings {
		if f.MatchPair == "tb_vs_annual" {
			foundAnnual = true
		}
	}
	if !foundAnnual {
		t.Fatalf("expected tb_vs_annual reconciliation finding, got %+v", recOut.OpenFindings)
	}

	// 4. Form Field Mapping proposal + CA-only approval
	propRes := doReq(http.MethodPost, ts.URL+"/api/v1/form-mappings/propose", traineeTok, map[string]any{
		"form_code":    "GSTR_1",
		"schema_notes": "Add Table 12 HSN summary mapping",
	})
	if propRes.StatusCode != http.StatusCreated {
		t.Fatalf("propose mapping failed: %d", propRes.StatusCode)
	}
	var mapping struct {
		ID string `json:"id"`
	}
	_ = json.NewDecoder(propRes.Body).Decode(&mapping)
	propRes.Body.Close()

	trApproveMap := doReq(http.MethodPost, ts.URL+"/api/v1/form-mappings/"+mapping.ID+"/approve", traineeTok, nil)
	if trApproveMap.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for trainee mapping approve, got %d", trApproveMap.StatusCode)
	}
	trApproveMap.Body.Close()

	caApproveMap := doReq(http.MethodPost, ts.URL+"/api/v1/form-mappings/"+mapping.ID+"/approve", caTok, nil)
	if caApproveMap.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for CA mapping approve, got %d", caApproveMap.StatusCode)
	}
	caApproveMap.Body.Close()

	// 5. Spec 3: Prepare GSTR-1 + GSTR-3B, test Pre-Commit Edit Impact Preview, and Client Queries workflow
	var gstr1ObID, gstr3bObID string
	for _, ob := range evalSummary.Obligations {
		if ob.FormCode == "GSTR_1" && ob.PeriodKey == "2026-04" {
			gstr1ObID = ob.ID
		}
		if ob.FormCode == "GSTR_3B" && ob.PeriodKey == "2026-04" {
			gstr3bObID = ob.ID
		}
	}
	p1 := doReq(http.MethodPost, ts.URL+"/api/v1/companies/"+comp.ID+"/forms/prepare", caTok, map[string]any{"obligation_id": gstr1ObID})
	p1.Body.Close()
	p3 := doReq(http.MethodPost, ts.URL+"/api/v1/companies/"+comp.ID+"/forms/prepare", caTok, map[string]any{"obligation_id": gstr3bObID})
	p3.Body.Close()

	qRes := doReq(http.MethodGet, ts.URL+"/api/v1/review/queue?fy=2026-27&company_id="+comp.ID, caTok, nil)
	var qOut struct {
		Items []struct {
			ID       string `json:"id"`
			ItemType string `json:"item_type"`
			Title    string `json:"title"`
		} `json:"items"`
	}
	_ = json.NewDecoder(qRes.Body).Decode(&qOut)
	qRes.Body.Close()

	var gstr1ItemID, findingItemID string
	for _, it := range qOut.Items {
		if it.ItemType == "prepared_form" && bytes.Contains([]byte(it.Title), []byte("GSTR-1")) {
			gstr1ItemID = it.ID
		}
		if it.ItemType == "reconciliation_finding" && findingItemID == "" {
			findingItemID = it.ID
		}
	}
	if gstr1ItemID == "" || findingItemID == "" {
		t.Fatalf("expected both GSTR-1 and finding review items in queue: %+v", qOut.Items)
	}

	prevRes := doReq(http.MethodPost, ts.URL+"/api/v1/review/items/"+gstr1ItemID+"/preview-edit", caTok, map[string]any{
		"edited_fields": []map[string]any{{"field_key": "GSTR1.4A.b2b_taxable", "value_paise": 12_000_000}},
	})
	if prevRes.StatusCode != http.StatusOK {
		t.Fatalf("preview-edit failed: %d", prevRes.StatusCode)
	}
	var prevOut struct {
		SelfChanges      []any `json:"self_changes"`
		DownstreamImpact []any `json:"downstream_impact"`
	}
	_ = json.NewDecoder(prevRes.Body).Decode(&prevOut)
	prevRes.Body.Close()
	if len(prevOut.SelfChanges) == 0 || len(prevOut.DownstreamImpact) == 0 {
		t.Fatalf("expected self_changes and downstream_impact in preview, got %+v", prevOut)
	}

	// Client Queries: raise via ask_client, list, respond -> re-opens item
	askRes := doReq(http.MethodPost, ts.URL+"/api/v1/review/items/"+findingItemID+"/action", caTok, map[string]any{
		"action": "ask_client",
		"reason": "Please confirm ₹5,000 turnover variance against Form 26.",
	})
	if askRes.StatusCode != http.StatusOK {
		t.Fatalf("ask_client failed: %d", askRes.StatusCode)
	}
	askRes.Body.Close()

	cqListRes := doReq(http.MethodGet, ts.URL+"/api/v1/client-queries?company_id="+comp.ID, caTok, nil)
	var cqOut struct {
		Queries []struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		} `json:"queries"`
	}
	_ = json.NewDecoder(cqListRes.Body).Decode(&cqOut)
	cqListRes.Body.Close()
	if len(cqOut.Queries) == 0 || cqOut.Queries[0].Status != "open" {
		t.Fatalf("expected open client query, got %+v", cqOut.Queries)
	}

	respRes := doReq(http.MethodPost, ts.URL+"/api/v1/client-queries/"+cqOut.Queries[0].ID+"/respond", caTok, map[string]any{
		"client_response": "Invoice INV-101 included ₹5,000 advance billed in April.",
		"close":           false,
	})
	if respRes.StatusCode != http.StatusOK {
		t.Fatalf("respond client query failed: %d", respRes.StatusCode)
	}
	respRes.Body.Close()

	// 6. Spec 4: Refresh views & verify Monthly MIS returns Balance Sheet ratios + PDF export succeeds
	refRes := doReq(http.MethodPost, ts.URL+"/api/v1/reports/refresh", caTok, nil)
	refRes.Body.Close()

	misRes := doReq(http.MethodGet, ts.URL+"/api/v1/reports/monthly_mis?fy=2026-27&company_id="+comp.ID, caTok, nil)
	if misRes.StatusCode != http.StatusOK {
		t.Fatalf("monthly_mis failed: %d", misRes.StatusCode)
	}
	var misOut struct {
		BalanceSheet *struct {
			DebtorsPaise   int64  `json:"debtors_paise"`
			CreditorsPaise int64  `json:"creditors_paise"`
			CurrentRatio   string `json:"current_ratio"`
		} `json:"balance_sheet"`
	}
	_ = json.NewDecoder(misRes.Body).Decode(&misOut)
	misRes.Body.Close()
	if misOut.BalanceSheet == nil || misOut.BalanceSheet.DebtorsPaise != 11_800_000 || misOut.BalanceSheet.CreditorsPaise != 4_000_000 {
		t.Fatalf("expected Balance Sheet debtors=11800000 and creditors=4000000, got %+v", misOut.BalanceSheet)
	}

	pdfRes := doReq(http.MethodGet, ts.URL+"/api/v1/reports/monthly_mis/export?format=pdf&fy=2026-27&company_id="+comp.ID, caTok, nil)
	if pdfRes.StatusCode != http.StatusOK {
		t.Fatalf("MIS PDF export failed: %d", pdfRes.StatusCode)
	}
	pdfBuf := make([]byte, 5)
	_, _ = pdfRes.Body.Read(pdfBuf)
	pdfRes.Body.Close()
	if string(pdfBuf) != "%PDF-" {
		t.Fatalf("expected valid PDF header, got %q", string(pdfBuf))
	}
}

func TestDualFYLabelsRegistrationsAndDeferredLLMWorker(t *testing.T) {
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		dbURL = "postgres://ca_app:ca_dev_password@127.0.0.1:5432/ca_compliance?sslmode=disable"
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, dbURL)
	if err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	defer pool.Close()

	if err := db.MigrateUp(ctx, pool); err != nil {
		t.Fatalf("migrate up: %v", err)
	}

	queries := sqlcgen.New(pool)
	authSvc := auth.NewService(queries, time.Hour)
	_ = authSvc.SeedDefaultUsers(ctx)
	auditLogger := audit.NewLogger(queries)
	broker := sse.NewBroker()
	store, _ := storage.NewLocalEncryptedStore(t.TempDir(), bytes.Repeat([]byte{9}, 32))
	llmProv, _ := llm.NewProvider(llm.ClientConfig{Provider: "mock"})
	llmGW := llm.NewSafeGateway(llmProv)

	onboardingSvc := onboarding.NewService(onboarding.NewRepository(pool), store, auditLogger, broker)
	caLogin, err := authSvc.Login(ctx, "ca@firm.local", "PartnerCA@1234")
	if err != nil {
		t.Fatalf("login CA: %v", err)
	}

	uniq4 := fmt.Sprintf("%04d", (time.Now().UnixNano()/100)%10000)
	pan := "AAACF" + uniq4 + "B"
	comp, err := onboardingSvc.CreateCompany(ctx, caLogin.User, onboarding.CompanyProfile{
		LegalName:           "DualFY Compliance Pvt Ltd " + uniq4,
		TradeName:           "DualFY",
		EntityType:          "pvt_ltd",
		CIN:                 "U72900MH2021PTC77" + uniq4,
		DateOfIncorporation: "2021-04-01",
		PAN:                 pan,
		TAN:                 "MUMF" + uniq4 + "2C",
		RegisteredStateCode: "27",
		Email:               "dual+" + uniq4 + "@example.in",
		Phone:               "9820011223",
		UdyamNumber:         "UDYAM-MH-01-000" + uniq4,
		IECCode:             pan,
		DPIITNumber:         "DIPP" + uniq4,
		AccountingSoftware:  "tally",
		OnboardingDate:      "2025-06-15",
		LabourRegistrations: []onboarding.LabourRegInput{
			{RegistrationType: "pf", StateCode: "27", RegistrationNumber: "MH/BAN/00" + uniq4, EffectiveFrom: "2021-04-01"},
		},
	}, "req-dual-fy")
	if err != nil {
		t.Fatalf("CreateCompany failed: %v", err)
	}

	// Verify extra registrations & labour registrations persisted
	loaded, err := onboardingSvc.GetCompany(ctx, comp.ID)
	if err != nil {
		t.Fatalf("GetCompany failed: %v", err)
	}
	if loaded.UdyamNumber == "" || loaded.IECCode == "" || loaded.DPIITNumber == "" || len(loaded.LabourRegistrations) != 1 {
		t.Fatalf("expected Udyam/IEC/DPIIT and 1 labour reg, got %+v", loaded)
	}

	ans := onboarding.Answers{
		DeductsTDS:         true,
		TDSPaymentTypes:    []string{"salary", "professionals"},
		AboveTaxAuditLimit: true,
		PreviousCA:         "M/s Mehta & Co",
		PreviousSoftware:   "Tally ERP 9",
		OpenNotices:        true,
		KnownUnpaidDues:    false,
	}

	// Evaluate for FY 2025-26 -> must display 1961 Act form labels (Form 24Q, Form 26Q, Form 3CA/3CB/3CD)
	sum25, err := onboardingSvc.EvaluateAndSaveOnboarding(ctx, caLogin.User, comp.ID, "2025-26", ans, "req-fy25")
	if err != nil {
		t.Fatalf("Evaluate FY 2025-26 failed: %v", err)
	}
	labels25 := map[string]string{}
	for _, f := range sum25.ApplicableForms {
		labels25[f.FormCode] = f.FormLabel
	}
	if labels25["TDS_RES_Q"] != "Form 26Q" || labels25["TDS_SAL_Q"] != "Form 24Q" || labels25["TAX_AUDIT"] != "Form 3CA/3CB/3CD" {
		t.Fatalf("expected FY 2025-26 legacy labels (26Q/24Q/3CA-3CB-3CD), got %+v", labels25)
	}

	// Evaluate for FY 2026-27 -> must display Income Tax Act 2025 form labels (Form 140, Form 138, Form 26)
	sum26, err := onboardingSvc.EvaluateAndSaveOnboarding(ctx, caLogin.User, comp.ID, "2026-27", ans, "req-fy26")
	if err != nil {
		t.Fatalf("Evaluate FY 2026-27 failed: %v", err)
	}
	labels26 := map[string]string{}
	for _, f := range sum26.ApplicableForms {
		labels26[f.FormCode] = f.FormLabel
	}
	if labels26["TDS_RES_Q"] != "Form 140" || labels26["TDS_SAL_Q"] != "Form 138" || labels26["TAX_AUDIT"] != "Form 26" {
		t.Fatalf("expected FY 2026-27 2025-Act labels (140/138/26), got %+v", labels26)
	}

	// Verify DeferredLLMClassificationWorker classifies a deferred ledger when connectivity returns
	var ledgerID uuid.UUID
	if err := pool.QueryRow(ctx, `
		INSERT INTO tally_ledgers (company_id, tally_guid, name, parent_group, opening_bal_paise)
		VALUES ($1, $2, 'Output CGST Payable @ 9%', 'Duties & Taxes', 0)
		RETURNING id
	`, comp.ID, "DEFERRED-GUID-"+uniq4).Scan(&ledgerID); err != nil {
		t.Fatalf("insert test ledger: %v", err)
	}

	worker := &jobs.DeferredLLMClassificationWorker{
		Pool:   pool,
		LLMGW:  llmGW,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	if err := worker.Work(ctx, &river.Job[jobs.DeferredLLMClassificationArgs]{
		Args: jobs.DeferredLLMClassificationArgs{
			CompanyID:   comp.ID,
			LedgerID:    ledgerID,
			FY:          "2026-27",
			CompanyName: loaded.LegalName,
			LedgerName:  "Output CGST Payable @ 9%",
			ParentGroup: "Duties & Taxes",
		},
	}); err != nil {
		t.Fatalf("DeferredLLMClassificationWorker failed: %v", err)
	}

	var resolvedTag string
	_ = pool.QueryRow(ctx, `SELECT COALESCE(canonical_tag,'') FROM tally_ledgers WHERE id = $1`, ledgerID).Scan(&resolvedTag)
	if resolvedTag == "" {
		t.Fatalf("expected DeferredLLMClassificationWorker to populate canonical_tag on tally_ledgers")
	}
}

