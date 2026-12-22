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
	"github.com/risingrishabh/ca-compliance-app/backend/internal/review"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/sse"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/storage"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/tally"
)

func TestSpec3CAReviewWorkflowRiskScoringAndForwardRegression(t *testing.T) {
	// 1. Deterministic risk score formula check
	cfg := review.RiskConfig{HighWeight: 50, MediumWeight: 20, LowWeight: 5, OverdueWeight: 40, ExposureUnitPaise: 10_000_000, ExposureCapPoints: 200}
	if s := review.ComputeRiskScore(2, 1, 1, 1, 35_000_000, cfg); s != 168 {
		// 2*50 + 1*20 + 1*5 + 1*40 + floor(35M/10M)=3 => 168
		t.Fatalf("expected deterministic risk score 168, got %d", s)
	}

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

	// Mock TallyPrime with 1 sales voucher (₹1,00,000)
	mockTally := &mockTallyPrime{
		nextAlt: 50,
		ledgers: `<LEDGER NAME="Domestic Sales"><GUID>S3L1</GUID><PARENT>Sales Accounts</PARENT></LEDGER>`,
		vouchers: []mockTallyVoucher{
			{
				alterID: 1,
				xmlBody: `<VOUCHER>
					<GUID>S3-SALE-1</GUID><ALTERID>1</ALTERID><VOUCHERNUMBER>S3-001</VOUCHERNUMBER>
					<VOUCHERTYPENAME>Sales</VOUCHERTYPENAME><DATE>20260410</DATE>
					<PARTYLEDGERNAME>Client A</PARTYLEDGERNAME><PARTYGSTIN>27AAACA1111A1Z5</PARTYGSTIN>
					<REFERENCE>S3-001</REFERENCE>
					<ALLLEDGERENTRIES.LIST><LEDGERNAME>Client A</LEDGERNAME><ISDEEMEDPOSITIVE>Yes</ISDEEMEDPOSITIVE><AMOUNT>-118000.00</AMOUNT></ALLLEDGERENTRIES.LIST>
					<ALLLEDGERENTRIES.LIST><LEDGERNAME>Domestic Sales</LEDGERNAME><ISDEEMEDPOSITIVE>No</ISDEEMEDPOSITIVE><AMOUNT>100000.00</AMOUNT></ALLLEDGERENTRIES.LIST>
					<ALLLEDGERENTRIES.LIST><LEDGERNAME>Output CGST</LEDGERNAME><ISDEEMEDPOSITIVE>No</ISDEEMEDPOSITIVE><AMOUNT>9000.00</AMOUNT></ALLLEDGERENTRIES.LIST>
					<ALLLEDGERENTRIES.LIST><LEDGERNAME>Output SGST</LEDGERNAME><ISDEEMEDPOSITIVE>No</ISDEEMEDPOSITIVE><AMOUNT>9000.00</AMOUNT></ALLLEDGERENTRIES.LIST>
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
	store, _ := storage.NewLocalEncryptedStore(t.TempDir(), bytes.Repeat([]byte{0x33}, 32))
	mockLLM, _ := llm.NewProvider(llm.ClientConfig{Provider: "mock"})
	llmGW := llm.NewSafeGateway(mockLLM)

	onbSvc := onboarding.NewService(onboarding.NewRepository(pool), store, auditLogger, broker)
	tallySvc := tally.NewService(pool, tally.NewDirectHTTPTransport(), llmGW, auditLogger, broker)
	formsSvc := forms.NewService(pool, store, auditLogger, broker, "java", "")
	reconcileSvc := reconcile.NewService(pool, broker)
	reviewSvc := review.NewService(pool, tallySvc, auditLogger, broker)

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
	mgrTok := login("manager@firm.local", "Manager@1234")
	traineeTok := login("trainee@firm.local", "Trainee@1234")

	call := func(tok, method, path string, body any) *http.Response {
		t.Helper()
		var rdr io.Reader
		if body != nil {
			if s, ok := body.(string); ok {
				rdr = strings.NewReader(s)
			} else {
				b, _ := json.Marshal(body)
				rdr = bytes.NewReader(b)
			}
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

	// Setup company, sync Tally, prepare GSTR-1 & GSTR-3B, ingest mismatched GSTR-1 -> triggers finding + review queue
	uniq := fmt.Sprintf("%04d", time.Now().UnixNano()%8000+1000)
	pan := "AAACR" + uniq + "P"
	gstin := "27" + pan + "1Z5"

	cRes := call(caTok, http.MethodPost, "/api/v1/companies", onboarding.CompanyProfile{
		LegalName: "Spec3 Review Client Pvt Ltd", EntityType: "pvt_ltd",
		DateOfIncorporation: "2023-04-01", PAN: pan, RegisteredStateCode: "27",
		Email: "cfo@spec3.local", Phone: "9820022222", AccountingSoftware: "tally", OnboardingDate: "2026-04-01",
		GSTINs: []onboarding.GSTINInput{{GSTIN: gstin, StateCode: "27", FilingFrequency: "monthly"}},
	})
	var comp onboarding.CompanyProfile
	_ = json.NewDecoder(cRes.Body).Decode(&comp)
	_ = cRes.Body.Close()

	evRes := call(caTok, http.MethodPut, "/api/v1/companies/"+comp.ID.String()+"/onboarding-answers", map[string]any{
		"financial_year": "2026-27",
		"answers":        onboarding.Answers{GSTRegistered: true},
	})
	var evSum onboarding.EvaluationSummary
	_ = json.NewDecoder(evRes.Body).Decode(&evSum)
	_ = evRes.Body.Close()

	_ = call(caTok, http.MethodPut, "/api/v1/companies/"+comp.ID.String()+"/tally/connection", tally.ConnectionConfig{
		Mode: "direct_lan", TallyHostURL: tallySrv.URL, TallyCompanyName: "Spec3 Review Client Pvt Ltd",
	}).Body.Close()
	_ = call(caTok, http.MethodPost, "/api/v1/companies/"+comp.ID.String()+"/tally/sync", map[string]string{"financial_year": "2026-27", "sync_type": "full"}).Body.Close()

	var g1Ob, g3bOb uuid.UUID
	for _, ob := range evSum.Obligations {
		if ob.FormCode == "GSTR_1" && ob.PeriodKey == "2026-04" {
			g1Ob = ob.ID
		}
		if ob.FormCode == "GSTR_3B" && ob.PeriodKey == "2026-04" {
			g3bOb = ob.ID
		}
	}

	prep := func(obID uuid.UUID) forms.PreparedFormDetail {
		r := call(caTok, http.MethodPost, "/api/v1/companies/"+comp.ID.String()+"/forms/prepare", map[string]any{"obligation_id": obID})
		var pf forms.PreparedFormDetail
		_ = json.NewDecoder(r.Body).Decode(&pf)
		_ = r.Body.Close()
		return pf
	}
	pfG1 := prep(g1Ob)
	pfG3B := prep(g3bOb)

	// Ingest mismatched filed GSTR-1 (₹85,000 vs ₹1,00,000 books) and reconcile
	_ = call(caTok, http.MethodPost, fmt.Sprintf("/api/v1/companies/%s/external-filings?fy=2026-27&source_type=filed_gstr1&period_key=2026-04", comp.ID),
		`{"gstin":"`+gstin+`","b2b":[{"ctin":"27AAACA1111A1Z5","inv":[{"inum":"S3-001","idt":"10-04-2026","itms":[{"itm_det":{"txval":85000.00,"iamt":0,"camt":7650.00,"samt":7650.00}}]}]}]}`).Body.Close()
	recRes := call(caTok, http.MethodPost, "/api/v1/companies/"+comp.ID.String()+"/reconciliations/run", map[string]string{"financial_year": "2026-27"})
	var recSum reconcile.RunSummary
	_ = json.NewDecoder(recRes.Body).Decode(&recSum)
	_ = recRes.Body.Close()

	// 2. Verify Client Overview returns company ranked with >0 risk score
	ovRes := call(caTok, http.MethodGet, "/api/v1/review/overview?fy=2026-27", nil)
	var ovOut struct{ Clients []review.RiskSummary `json:"clients"` }
	_ = json.NewDecoder(ovRes.Body).Decode(&ovOut)
	_ = ovRes.Body.Close()
	if len(ovOut.Clients) == 0 {
		t.Fatalf("expected clients in overview")
	}
	for i := 1; i < len(ovOut.Clients); i++ {
		if ovOut.Clients[i-1].RiskScore < ovOut.Clients[i].RiskScore {
			t.Fatalf("overview not sorted by risk_score DESC: %d < %d", ovOut.Clients[i-1].RiskScore, ovOut.Clients[i].RiskScore)
		}
	}

	// 3. Inspect Finding Detail & React Flow Dependency Graph (GSTR_1 -> GSTR_3B -> GSTR_9 -> GSTR_9C)
	var gstr1FindingID uuid.UUID
	for _, f := range recSum.OpenFindings {
		if f.MatchPair == "books_vs_gstr1" {
			gstr1FindingID = f.ID
		}
	}
	fdRes := call(caTok, http.MethodGet, "/api/v1/findings/"+gstr1FindingID.String(), nil)
	var fd review.FindingDetail
	_ = json.NewDecoder(fdRes.Body).Decode(&fd)
	_ = fdRes.Body.Close()
	if len(fd.AffectedGraph.Nodes) < 3 || len(fd.AffectedGraph.Edges) < 2 || len(fd.SourceVouchers) == 0 {
		t.Fatalf("expected populated React Flow graph & source vouchers, got nodes=%d edges=%d vouchers=%d",
			len(fd.AffectedGraph.Nodes), len(fd.AffectedGraph.Edges), len(fd.SourceVouchers))
	}

	// 4. Load review queue items for this company
	getQueue := func() []review.QueueItem {
		r := call(caTok, http.MethodGet, "/api/v1/review/queue?fy=2026-27&company_id="+comp.ID.String(), nil)
		var out struct{ Items []review.QueueItem `json:"items"` }
		_ = json.NewDecoder(r.Body).Decode(&out)
		_ = r.Body.Close()
		return out.Items
	}
	items := getQueue()
	var g1ItemID, g3bItemID, findingItemID uuid.UUID
	for _, it := range items {
		if it.ItemType == "prepared_form" && it.ReferenceID == pfG1.ID {
			g1ItemID = it.ID
		}
		if it.ItemType == "prepared_form" && it.ReferenceID == pfG3B.ID {
			g3bItemID = it.ID
		}
		if it.ItemType == "reconciliation_finding" && it.ReferenceID == gstr1FindingID {
			findingItemID = it.ID
		}
	}

	// 5. RBAC Enforcement: Manager & Trainee MUST get 403 on approve / accept_difference; Manager allowed on ask_client
	if res := call(mgrTok, http.MethodPost, "/api/v1/review/items/"+g3bItemID.String()+"/action", review.ActionRequest{Action: "approve"}); res.StatusCode != http.StatusForbidden {
		t.Fatalf("expected manager approve to return 403, got %d", res.StatusCode)
	}
	if res := call(traineeTok, http.MethodPost, "/api/v1/review/items/"+findingItemID.String()+"/action", review.ActionRequest{Action: "accept_difference", Reason: "ok"}); res.StatusCode != http.StatusForbidden {
		t.Fatalf("expected trainee accept_difference to return 403, got %d", res.StatusCode)
	}
	// Manager asks client -> succeeds and keeps item open as client_queried!
	askRes := call(mgrTok, http.MethodPost, "/api/v1/review/items/"+findingItemID.String()+"/action", review.ActionRequest{Action: "ask_client", Reason: "Please confirm credit note CN-01 timing"})
	if askRes.StatusCode != http.StatusOK {
		t.Fatalf("expected manager ask_client 200, got %d", askRes.StatusCode)
	}
	_ = askRes.Body.Close()

	// 6. Forward Propagation & Status Regression Test:
	// First CA approves GSTR-3B -> status = 'approved'
	app3B := call(caTok, http.MethodPost, "/api/v1/review/items/"+g3bItemID.String()+"/action", review.ActionRequest{Action: "approve"})
	if app3B.StatusCode != http.StatusOK {
		t.Fatalf("CA approve GSTR-3B failed: %d", app3B.StatusCode)
	}
	_ = app3B.Body.Close()

	// Next CA runs Edit & Approve on GSTR-1 changing B2B taxable from ₹1,00,000 -> ₹1,25,000
	editRes := call(caTok, http.MethodPost, "/api/v1/review/items/"+g1ItemID.String()+"/action", review.ActionRequest{
		Action: "edit_and_approve",
		Reason: "Included missed export invoice",
		EditedFields: []review.EditedField{
			{FieldKey: "GSTR1.4A.b2b_taxable", ValuePaise: 12_500_000},
		},
	})
	if editRes.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(editRes.Body)
		t.Fatalf("edit_and_approve GSTR-1 failed (%d): %s", editRes.StatusCode, raw)
	}
	var editOut review.ActionResult
	_ = json.NewDecoder(editRes.Body).Decode(&editOut)
	_ = editRes.Body.Close()

	// Verify downstream GSTR-3B automatically reverted from 'approved' -> 'under_review' AND its Table 3.1(a) updated to 12,500,000 paise!
	g3bAfterRes := call(caTok, http.MethodGet, "/api/v1/forms/"+pfG3B.ID.String(), nil)
	var g3bAfter forms.PreparedFormDetail
	_ = json.NewDecoder(g3bAfterRes.Body).Decode(&g3bAfter)
	_ = g3bAfterRes.Body.Close()
	if g3bAfter.Status != "under_review" || !g3bAfter.IsImpacted {
		t.Fatalf("expected approved GSTR-3B to revert to under_review + is_impacted after GSTR-1 edit, got status=%s impacted=%v", g3bAfter.Status, g3bAfter.IsImpacted)
	}
	updatedTaxable := int64(0)
	for _, f := range g3bAfter.Fields {
		if f.FieldKey == "GSTR3B.3_1_a.taxable" {
			updatedTaxable = f.ValuePaise
		}
	}
	if updatedTaxable != 12_500_000 {
		t.Fatalf("expected GSTR-3B Table 3.1(a) taxable recalculated to 12500000 paise, got %d", updatedTaxable)
	}

	// 7. End-to-End Queue Clear: CA resolves every remaining open item for this client
	for _, it := range getQueue() {
		act := review.ActionRequest{Action: "approve", Reason: "Verified by Partner CA"}
		if it.ItemType == "reconciliation_finding" {
			act = review.ActionRequest{Action: "accept_difference", Reason: "Timing difference confirmed by client"}
		}
		r := call(caTok, http.MethodPost, "/api/v1/review/items/"+it.ID.String()+"/action", act)
		if r.StatusCode != http.StatusOK {
			raw, _ := io.ReadAll(r.Body)
			t.Fatalf("clear queue item %s (%s) failed (%d): %s", it.ID, it.ItemType, r.StatusCode, raw)
		}
		_ = r.Body.Close()
	}
	if remaining := getQueue(); len(remaining) != 0 {
		t.Fatalf("expected CA review queue to be completely clear (0 items), got %d", len(remaining))
	}
}
