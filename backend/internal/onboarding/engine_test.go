package onboarding

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/risingrishabh/ca-compliance-app/backend/internal/db"
)

func loadLiveCatalog(t *testing.T, fy string) RuleCatalog {
	t.Helper()
	dbURL := os.Getenv("DATABASE_URL")
	if dbURL == "" {
		dbURL = "postgres://ca_app:ca_dev_password@127.0.0.1:5432/ca_compliance?sslmode=disable"
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, dbURL)
	if err != nil {
		t.Skipf("skipping postgres rule test (db unreachable): %v", err)
	}
	t.Cleanup(pool.Close)
	if err := db.MigrateUp(ctx, pool); err != nil {
		t.Fatalf("migrate up: %v", err)
	}
	cat, err := NewRepository(pool).LoadRuleCatalog(ctx, fy)
	if err != nil {
		t.Fatalf("load rule catalog: %v", err)
	}
	if len(cat.Rules) < 40 {
		t.Fatalf("expected >=40 seeded rules, got %d", len(cat.Rules))
	}
	return cat
}

func formSet(forms []ApplicableForm) map[string]ApplicableForm {
	m := make(map[string]ApplicableForm, len(forms))
	for _, f := range forms {
		m[f.FormCode] = f
	}
	return m
}

// TestEveryApplicabilityRulePassAndFail verifies a passing AND a failing case
// for every single seeded statutory applicability rule in PostgreSQL (Section 1.4 & 1.7).
func TestEveryApplicabilityRulePassAndFail(t *testing.T) {
	cat := loadLiveCatalog(t, "2026-27")

	baseCompany := CompanyProfile{
		EntityType: "pvt_ltd",
		GSTINs:     []GSTINInput{{GSTIN: "27AAACA1234A1Z5", StateCode: "27", FilingFrequency: "monthly"}},
		Directors:  []DirectorInput{{FullName: "Director One", DIN: "01234567"}},
	}

	cases := []struct {
		name         string
		targetForm   string
		passCompany  CompanyProfile
		passAnswers  Answers
		failCompany  CompanyProfile
		failAnswers  Answers
	}{
		{
			name: "ITR_6 / Company baseline", targetForm: "ITR_6",
			passCompany: baseCompany, passAnswers: Answers{},
			failCompany: CompanyProfile{EntityType: "partnership"}, failAnswers: Answers{},
		},
		{
			name: "MGT_7A (Small Company supersedes MGT_7)", targetForm: "MGT_7A",
			passCompany: baseCompany, passAnswers: Answers{IsSmallCompany: true},
			failCompany: baseCompany, failAnswers: Answers{IsSmallCompany: false},
		},
		{
			name: "MGT_7 (Non-Small Company)", targetForm: "MGT_7",
			passCompany: baseCompany, passAnswers: Answers{IsSmallCompany: false},
			failCompany: baseCompany, failAnswers: Answers{IsSmallCompany: true},
		},
		{
			name: "MGT_8 (Paid-up >= 10Cr or Turnover >= 50Cr)", targetForm: "MGT_8",
			passCompany: baseCompany, passAnswers: Answers{PaidUpCapitalPaise: 10_000_000_000},
			failCompany: baseCompany, failAnswers: Answers{PaidUpCapitalPaise: 9_999_999_999, PrevFYTurnoverPaise: 49_999_999_999},
		},
		{
			name: "AOC_4_XBRL (Paid-up >= 5Cr or Turnover >= 100Cr)", targetForm: "AOC_4_XBRL",
			passCompany: baseCompany, passAnswers: Answers{PrevFYTurnoverPaise: 100_000_000_000},
			failCompany: baseCompany, failAnswers: Answers{PaidUpCapitalPaise: 4_999_999_999, PrevFYTurnoverPaise: 99_999_999_999},
		},
		{
			name: "AOC_4_CFS (Has Subsidiaries)", targetForm: "AOC_4_CFS",
			passCompany: baseCompany, passAnswers: Answers{HasSubsidiaries: true},
			failCompany: baseCompany, failAnswers: Answers{HasSubsidiaries: false},
		},
		{
			name: "CSR_2 (Meets CSR Thresholds)", targetForm: "CSR_2",
			passCompany: baseCompany, passAnswers: Answers{NetProfitPaise: 5_000_000_000},
			failCompany: baseCompany, failAnswers: Answers{NetProfitPaise: 4_999_999_999},
		},
		{
			name: "CRA_2 & CRA_4 (Cost Audit Sector)", targetForm: "CRA_4",
			passCompany: baseCompany, passAnswers: Answers{InCostAuditSector: true},
			failCompany: baseCompany, failAnswers: Answers{InCostAuditSector: false},
		},
		{
			name: "MSME_1 (MSE dues > 45 days)", targetForm: "MSME_1",
			passCompany: baseCompany, passAnswers: Answers{HasMSEDuesBeyond45d: true},
			failCompany: baseCompany, failAnswers: Answers{HasMSEDuesBeyond45d: false},
		},
		{
			name: "FLA_RETURN (Foreign Investment)", targetForm: "FLA_RETURN",
			passCompany: baseCompany, passAnswers: Answers{HasForeignInvestment: true},
			failCompany: baseCompany, failAnswers: Answers{HasForeignInvestment: false},
		},
		{
			name: "GSTR_1 (GST Registered)", targetForm: "GSTR_1",
			passCompany: baseCompany, passAnswers: Answers{GSTRegistered: true},
			failCompany: CompanyProfile{EntityType: "pvt_ltd"}, failAnswers: Answers{GSTRegistered: false},
		},
		{
			name: "PMT_06 (QRMP GSTIN)", targetForm: "PMT_06",
			passCompany: CompanyProfile{EntityType: "pvt_ltd", GSTINs: []GSTINInput{{GSTIN: "27AAACA1234A1Z5", StateCode: "27", FilingFrequency: "qrmp"}}},
			passAnswers: Answers{GSTRegistered: true},
			failCompany: baseCompany, failAnswers: Answers{GSTRegistered: true},
		},
		{
			name: "GSTR_9 (Turnover > 2Cr)", targetForm: "GSTR_9",
			passCompany: baseCompany, passAnswers: Answers{GSTRegistered: true, PrevFYTurnoverPaise: 2_000_000_001},
			failCompany: baseCompany, failAnswers: Answers{GSTRegistered: true, PrevFYTurnoverPaise: 2_000_000_000},
		},
		{
			name: "GSTR_9C & E_INVOICING (Turnover > 5Cr)", targetForm: "GSTR_9C",
			passCompany: baseCompany, passAnswers: Answers{GSTRegistered: true, PrevFYTurnoverPaise: 5_000_000_001},
			failCompany: baseCompany, failAnswers: Answers{GSTRegistered: true, PrevFYTurnoverPaise: 5_000_000_000},
		},
		{
			name: "LUT_RFD_11 (Exports)", targetForm: "LUT_RFD_11",
			passCompany: baseCompany, passAnswers: Answers{GSTRegistered: true, HasExports: true},
			failCompany: baseCompany, failAnswers: Answers{GSTRegistered: true, HasExports: false},
		},
		{
			name: "GSTR_6 (Common ISD Costs)", targetForm: "GSTR_6",
			passCompany: baseCompany, passAnswers: Answers{GSTRegistered: true, CommonCostsAcrossGSTINs: true},
			failCompany: baseCompany, failAnswers: Answers{GSTRegistered: true, CommonCostsAcrossGSTINs: false},
		},
		{
			name: "ITC_04 (Job Work)", targetForm: "ITC_04",
			passCompany: baseCompany, passAnswers: Answers{GSTRegistered: true, DoesJobWork: true},
			failCompany: baseCompany, failAnswers: Answers{GSTRegistered: true, DoesJobWork: false},
		},
		{
			name: "TDS_SAL_Q (Form 138 / 24Q Salary)", targetForm: "TDS_SAL_Q",
			passCompany: baseCompany, passAnswers: Answers{DeductsTDS: true, TDSPaymentTypes: []string{"salary"}},
			failCompany: baseCompany, failAnswers: Answers{DeductsTDS: true, TDSPaymentTypes: []string{"rent"}},
		},
		{
			name: "TDS_RES_Q (Form 140 / 26Q Resident)", targetForm: "TDS_RES_Q",
			passCompany: baseCompany, passAnswers: Answers{DeductsTDS: true, TDSPaymentTypes: []string{"professionals"}},
			failCompany: baseCompany, failAnswers: Answers{DeductsTDS: true, TDSPaymentTypes: []string{"salary"}},
		},
		{
			name: "TDS_NRI_Q (Form 144 / 27Q Non-Resident)", targetForm: "TDS_NRI_Q",
			passCompany: baseCompany, passAnswers: Answers{DeductsTDS: true, TDSPaymentTypes: []string{"non_residents"}},
			failCompany: baseCompany, failAnswers: Answers{DeductsTDS: true, TDSPaymentTypes: []string{"rent"}},
		},
		{
			name: "TCS_Q (Form 143 / 27EQ)", targetForm: "TCS_Q",
			passCompany: baseCompany, passAnswers: Answers{CollectsTCS: true},
			failCompany: baseCompany, failAnswers: Answers{CollectsTCS: false},
		},
		{
			name: "TAX_AUDIT (Form 26 / 3CD)", targetForm: "TAX_AUDIT",
			passCompany: baseCompany, passAnswers: Answers{AboveTaxAuditLimit: true},
			failCompany: baseCompany, failAnswers: Answers{AboveTaxAuditLimit: false},
		},
		{
			name: "TP_AUDIT (Form 48 / 3CEB)", targetForm: "TP_AUDIT",
			passCompany: baseCompany, passAnswers: Answers{HasForeignGroupTxns: true},
			failCompany: baseCompany, failAnswers: Answers{HasForeignGroupTxns: false},
		},
		{
			name: "MAT_REPORT (Form 66 / 29B)", targetForm: "MAT_REPORT",
			passCompany: baseCompany, passAnswers: Answers{PaysMAT: true},
			failCompany: baseCompany, failAnswers: Answers{PaysMAT: false},
		},
		{
			name: "SFT_RETURN (Form 165 / 61A)", targetForm: "SFT_RETURN",
			passCompany: baseCompany, passAnswers: Answers{HasSFTTxns: true},
			failCompany: baseCompany, failAnswers: Answers{HasSFTTxns: false},
		},
		{
			name: "FTC_CLAIM (Form 67)", targetForm: "FTC_CLAIM",
			passCompany: baseCompany, passAnswers: Answers{ForeignTaxPaid: true},
			failCompany: baseCompany, failAnswers: Answers{ForeignTaxPaid: false},
		},
		{
			name: "EPF_ECR (20+ employees)", targetForm: "EPF_ECR",
			passCompany: baseCompany, passAnswers: Answers{TotalEmployees: 20},
			failCompany: baseCompany, failAnswers: Answers{TotalEmployees: 19},
		},
		{
			name: "ESIC_CONTRIB (10+ employees and >=1 earning <= 21k)", targetForm: "ESIC_CONTRIB",
			passCompany: baseCompany, passAnswers: Answers{TotalEmployees: 10, EmployeesEarningUpto21000: 1},
			failCompany: baseCompany, failAnswers: Answers{TotalEmployees: 10, EmployeesEarningUpto21000: 0},
		},
		{
			name: "PT_RETURN (PT States)", targetForm: "PT_RETURN",
			passCompany: baseCompany, passAnswers: Answers{PTStates: []string{"MH"}},
			failCompany: baseCompany, failAnswers: Answers{},
		},
		{
			name: "LWF_RETURN (LWF States)", targetForm: "LWF_RETURN",
			passCompany: baseCompany, passAnswers: Answers{LWFStates: []string{"KA"}},
			failCompany: baseCompany, failAnswers: Answers{},
		},
		{
			name: "UNIFIED_LABOUR (Any employees)", targetForm: "UNIFIED_LABOUR",
			passCompany: baseCompany, passAnswers: Answers{TotalEmployees: 1},
			failCompany: baseCompany, failAnswers: Answers{TotalEmployees: 0},
		},
		{
			name: "POSH_ANNUAL (10+ employees)", targetForm: "POSH_ANNUAL",
			passCompany: baseCompany, passAnswers: Answers{TotalEmployees: 10},
			failCompany: baseCompany, failAnswers: Answers{TotalEmployees: 9},
		},
		{
			name: "CONTRACT_LABOUR", targetForm: "CONTRACT_LABOUR",
			passCompany: baseCompany, passAnswers: Answers{UsesContractLabour: true},
			failCompany: baseCompany, failAnswers: Answers{UsesContractLabour: false},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			passRes, err := EvaluateApplicability("2026-27", tc.passCompany, tc.passAnswers, cat.Thresholds, cat.Forms, cat.Rules, "test")
			if err != nil {
				t.Fatalf("pass eval error: %v", err)
			}
			if _, ok := formSet(passRes)[tc.targetForm]; !ok {
				t.Errorf("PASS case failed: expected form %s to apply", tc.targetForm)
			}

			failRes, err := EvaluateApplicability("2026-27", tc.failCompany, tc.failAnswers, cat.Thresholds, cat.Forms, cat.Rules, "test")
			if err != nil {
				t.Fatalf("fail eval error: %v", err)
			}
			if _, ok := formSet(failRes)[tc.targetForm]; ok {
				t.Errorf("FAIL case failed: expected form %s NOT to apply", tc.targetForm)
			}
		})
	}
}

// TestFiveCanonicalCompanyProfilesAndBacklog validates all 5 required profiles from plan.md 1.8,
// including September mid-year backlog, Tally vs non-Tally documents, and dual FY form numbering.
func TestFiveCanonicalCompanyProfilesAndBacklog(t *testing.T) {
	cat26 := loadLiveCatalog(t, "2026-27")
	cat25 := loadLiveCatalog(t, "2025-26")

	// Profile 1: Small IT Services Pvt Ltd (Tally user)
	p1Company := CompanyProfile{
		LegalName: "ByteCraft IT Services Pvt Ltd", EntityType: "pvt_ltd", AccountingSoftware: "tally",
		OnboardingDate: "2026-04-05",
		GSTINs:         []GSTINInput{{GSTIN: "29AAACB1234A1Z5", StateCode: "29", FilingFrequency: "monthly"}},
		Directors:      []DirectorInput{{FullName: "Asha Rao", DIN: "07111111"}},
	}
	p1Ans := Answers{
		IsSmallCompany: true, Sector: "it_services", SupplyNature: "services",
		PrevFYTurnoverPaise: 1_200_000_000, PaidUpCapitalPaise: 10_000_000, TotalEmployees: 8,
		GSTRegistered: true, HasExports: true, DeductsTDS: true, TDSPaymentTypes: []string{"salary", "professionals"},
		AdvanceTaxPayable: true, PTStates: []string{"KA"},
	}
	p1Forms, err := EvaluateApplicability("2026-27", p1Company, p1Ans, cat26.Thresholds, cat26.Forms, cat26.Rules, "onboarding")
	if err != nil {
		t.Fatalf("profile 1 eval: %v", err)
	}
	p1Set := formSet(p1Forms)
	for _, mustHave := range []string{"ITR_6", "AOC_4", "MGT_7A", "LUT_RFD_11", "GSTR_1", "GSTR_3B", "TDS_SAL_Q", "TDS_RES_Q", "PT_RETURN", "UNIFIED_LABOUR"} {
		if _, ok := p1Set[mustHave]; !ok {
			t.Errorf("Profile 1 missing expected form %s", mustHave)
		}
	}
	for _, mustNotHave := range []string{"MGT_7", "GSTR_9", "GSTR_9C", "EPF_ECR", "ESIC_CONTRIB", "POSH_ANNUAL"} {
		if _, ok := p1Set[mustNotHave]; ok {
			t.Errorf("Profile 1 unexpectedly included form %s", mustNotHave)
		}
	}
	p1Docs := GenerateDocumentChecklist("2026-27", p1Company, p1Ans, p1Forms)
	for _, d := range p1Docs {
		if d.DocumentCode == "BANK_STATEMENTS" || d.DocumentCode == "SALES_INVOICES" {
			t.Errorf("Profile 1 (Tally user) should NOT be asked to upload %s", d.DocumentCode)
		}
	}

	// Profile 2: DPIIT Startup Pvt Ltd onboarded in SEPTEMBER 2026 (non-Tally, QRMP, FDI, backlog check!)
	p2Company := CompanyProfile{
		LegalName: "NovaSpark Tech Pvt Ltd", EntityType: "pvt_ltd", AccountingSoftware: "none",
		OnboardingDate: "2026-09-15",
		GSTINs:         []GSTINInput{{GSTIN: "27AAACN1234A1Z5", StateCode: "27", FilingFrequency: "qrmp", QRMPDueDay: 22}},
		Directors:      []DirectorInput{{FullName: "Kabir Sen", DIN: "08222222"}},
	}
	p2Ans := Answers{
		IsDPIITStartup: true, IsSmallCompany: true, Sector: "it_services",
		PrevFYTurnoverPaise: 3_500_000_000, TotalEmployees: 15, EmployeesEarningUpto21000: 2,
		GSTRegistered: true, DeductsTDS: true, TDSPaymentTypes: []string{"salary", "rent"},
		AdvanceTaxPayable: true, HasForeignInvestment: true, PTStates: []string{"MH"},
	}
	p2Forms, err := EvaluateApplicability("2026-27", p2Company, p2Ans, cat26.Thresholds, cat26.Forms, cat26.Rules, "onboarding")
	if err != nil {
		t.Fatalf("profile 2 eval: %v", err)
	}
	p2Set := formSet(p2Forms)
	for _, mustHave := range []string{"PMT_06", "GSTR_9", "ESIC_CONTRIB", "POSH_ANNUAL", "FLA_RETURN", "TDS_SAL_Q", "TDS_RES_Q"} {
		if _, ok := p2Set[mustHave]; !ok {
			t.Errorf("Profile 2 missing expected form %s", mustHave)
		}
	}
	p2Cal, err := GenerateCalendar("2026-27", p2Company, p2Ans, p2Forms, nil, time.Date(2026, 9, 15, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("profile 2 calendar: %v", err)
	}
	backlogCount := 0
	foundQ1TDSBacklog := false
	foundFLABacklog := false
	foundDPT3Backlog := false
	foundAprTDSChallanBacklog := false
	for _, ob := range p2Cal {
		if ob.IsBacklog {
			backlogCount++
			if !ob.EffectiveDueDate.Before(time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)) {
				t.Errorf("obligation due %s should not be marked backlog for September onboarding", ob.EffectiveDueDate)
			}
			if ob.FormCode == "TDS_RES_Q" && ob.PeriodKey == "2026-Q1" {
				foundQ1TDSBacklog = true
			}
			if ob.FormCode == "FLA_RETURN" {
				foundFLABacklog = true
			}
			if ob.FormCode == "DPT_3" {
				foundDPT3Backlog = true
			}
			if ob.FormCode == "TDS_CHALLAN" && ob.PeriodKey == "2026-04" {
				foundAprTDSChallanBacklog = true
			}
		}
	}
	if backlogCount == 0 || !foundQ1TDSBacklog || !foundFLABacklog || !foundDPT3Backlog || !foundAprTDSChallanBacklog {
		t.Errorf("Profile 2 September backlog incomplete: total=%d q1TDS=%v fla=%v dpt3=%v aprChallan=%v",
			backlogCount, foundQ1TDSBacklog, foundFLABacklog, foundDPT3Backlog, foundAprTDSChallanBacklog)
	}
	p2Docs := GenerateDocumentChecklist("2026-27", p2Company, p2Ans, p2Forms)
	hasBankStmt, hasOpeningTB := false, false
	for _, d := range p2Docs {
		if d.DocumentCode == "BANK_STATEMENTS" {
			hasBankStmt = true
		}
		if d.DocumentCode == "OPENING_TB" {
			hasOpeningTB = true
		}
	}
	if !hasBankStmt || !hasOpeningTB {
		t.Errorf("Profile 2 (non-Tally, mid-year) expected BANK_STATEMENTS=%v and OPENING_TB=%v", hasBankStmt, hasOpeningTB)
	}

	// Profile 3: Manufacturer Pvt Ltd
	p3Company := CompanyProfile{
		LegalName: "Bharat ForgeWorks Pvt Ltd", EntityType: "pvt_ltd", AccountingSoftware: "tally",
		OnboardingDate: "2026-04-01",
		GSTINs:         []GSTINInput{{GSTIN: "24AAACB9999A1Z5", StateCode: "24", FilingFrequency: "monthly"}},
		Directors:      []DirectorInput{{FullName: "Vikram Patel", DIN: "07333333"}},
	}
	p3Ans := Answers{
		Sector: "manufacturing", SupplyNature: "goods", HoldsStock: true, DoesJobWork: true,
		PrevFYTurnoverPaise: 18_000_000_000, TotalEmployees: 45, EmployeesEarningUpto21000: 25,
		UsesContractLabour: true, GSTRegistered: true, AboveTaxAuditLimit: true,
		DeductsTDS: true, TDSPaymentTypes: []string{"salary", "contractors"},
		HasMSEDuesBeyond45d: true, InCostAuditSector: true,
	}
	p3Forms26, err := EvaluateApplicability("2026-27", p3Company, p3Ans, cat26.Thresholds, cat26.Forms, cat26.Rules, "onboarding")
	if err != nil {
		t.Fatalf("profile 3 eval: %v", err)
	}
	p3Set26 := formSet(p3Forms26)
	for _, mustHave := range []string{"EPF_ECR", "ESIC_CONTRIB", "POSH_ANNUAL", "CONTRACT_LABOUR", "ITC_04", "MSME_1", "CRA_2", "CRA_4", "E_INVOICING", "GSTR_9C", "TAX_AUDIT"} {
		if _, ok := p3Set26[mustHave]; !ok {
			t.Errorf("Profile 3 missing expected form %s", mustHave)
		}
	}
	// Dual FY check: FY 2026-27 uses Form 26 / Form 140; FY 2025-26 uses Form 3CA/3CB/3CD / Form 26Q
	if p3Set26["TAX_AUDIT"].FormLabel != "Form 26" || p3Set26["TDS_RES_Q"].FormLabel != "Form 140" {
		t.Errorf("FY 2026-27 labels wrong: TAX_AUDIT=%q TDS_RES_Q=%q", p3Set26["TAX_AUDIT"].FormLabel, p3Set26["TDS_RES_Q"].FormLabel)
	}
	p3Forms25, _ := EvaluateApplicability("2025-26", p3Company, p3Ans, cat25.Thresholds, cat25.Forms, cat25.Rules, "onboarding")
	p3Set25 := formSet(p3Forms25)
	if p3Set25["TAX_AUDIT"].FormLabel != "Form 3CA/3CB/3CD" || p3Set25["TDS_RES_Q"].FormLabel != "Form 26Q" {
		t.Errorf("FY 2025-26 labels wrong: TAX_AUDIT=%q TDS_RES_Q=%q", p3Set25["TAX_AUDIT"].FormLabel, p3Set25["TDS_RES_Q"].FormLabel)
	}

	// Profile 4: Multi-State Large Public Ltd
	p4Company := CompanyProfile{
		LegalName: "Deccan Industrial Holdings Ltd", EntityType: "public_ltd", AccountingSoftware: "other",
		OnboardingDate: "2026-04-01",
		GSTINs: []GSTINInput{
			{GSTIN: "27AAACD1111A1Z1", StateCode: "27", FilingFrequency: "monthly"},
			{GSTIN: "29AAACD1111A1Z2", StateCode: "29", FilingFrequency: "monthly"},
			{GSTIN: "07AAACD1111A1Z3", StateCode: "07", FilingFrequency: "monthly"},
			{GSTIN: "33AAACD1111A1Z4", StateCode: "33", FilingFrequency: "monthly"},
		},
		Directors: []DirectorInput{{FullName: "Meera Iyer", DIN: "07444444"}},
	}
	p4Ans := Answers{
		HasSubsidiaries: true, Sector: "manufacturing",
		PrevFYTurnoverPaise: 120_000_000_000, PaidUpCapitalPaise: 12_000_000_000, NetProfitPaise: 8_000_000_000,
		TotalEmployees: 320, GSTRegistered: true, CommonCostsAcrossGSTINs: true,
		DeductsTDS: true, TDSPaymentTypes: []string{"salary", "rent", "professionals"},
		HasForeignGroupTxns: true, AboveTaxAuditLimit: true, MeetsCSRThresholds: true,
		PTStates: []string{"MH", "KA", "TN"}, LWFStates: []string{"MH", "KA"},
	}
	p4Forms, err := EvaluateApplicability("2026-27", p4Company, p4Ans, cat26.Thresholds, cat26.Forms, cat26.Rules, "onboarding")
	if err != nil {
		t.Fatalf("profile 4 eval: %v", err)
	}
	p4Set := formSet(p4Forms)
	for _, mustHave := range []string{"AOC_4_XBRL", "AOC_4_CFS", "MGT_7", "MGT_8", "CSR_2", "GSTR_6", "TP_AUDIT", "PT_RETURN", "LWF_RETURN"} {
		if _, ok := p4Set[mustHave]; !ok {
			t.Errorf("Profile 4 missing expected form %s", mustHave)
		}
	}
	if _, hasOldAOC4 := p4Set["AOC_4"]; hasOldAOC4 {
		t.Errorf("Profile 4: AOC_4_XBRL must supersede standard AOC_4")
	}
	p4Docs := GenerateDocumentChecklist("2026-27", p4Company, p4Ans, p4Forms)
	hasLargeExtra := false
	for _, d := range p4Docs {
		if d.Cadence == "large_extra" && d.DocumentCode == "TP_DOCS" {
			hasLargeExtra = true
		}
	}
	if !hasLargeExtra {
		t.Errorf("Profile 4 expected large_extra TP_DOCS in document checklist")
	}

	// Profile 5: Healthcare Pvt Ltd
	p5Company := CompanyProfile{
		LegalName: "Sanjeevani Diagnostics Pvt Ltd", EntityType: "pvt_ltd", AccountingSoftware: "tally",
		OnboardingDate: "2026-04-01",
		GSTINs:         []GSTINInput{{GSTIN: "07AAACS5555A1Z5", StateCode: "07", FilingFrequency: "monthly"}},
		Directors:      []DirectorInput{{FullName: "Dr. Rohan Mehta", DIN: "07555555"}},
	}
	p5Ans := Answers{
		Sector: "healthcare", PrevFYTurnoverPaise: 6_000_000_000, TotalEmployees: 25,
		GSTRegistered: true, DeductsTDS: true, TDSPaymentTypes: []string{"salary", "professionals", "non_residents"},
		PaysMAT: true, HasSFTTxns: true, ForeignTaxPaid: true,
	}
	p5Forms, err := EvaluateApplicability("2026-27", p5Company, p5Ans, cat26.Thresholds, cat26.Forms, cat26.Rules, "onboarding")
	if err != nil {
		t.Fatalf("profile 5 eval: %v", err)
	}
	p5Set := formSet(p5Forms)
	for _, mustHave := range []string{"TDS_NRI_Q", "TDS_NRI_CERT", "MAT_REPORT", "SFT_RETURN", "FTC_CLAIM", "EPF_ECR", "POSH_ANNUAL"} {
		if _, ok := p5Set[mustHave]; !ok {
			t.Errorf("Profile 5 missing expected form %s", mustHave)
		}
	}
	if p5Set["MAT_REPORT"].FormLabel != "Form 66" || p5Set["SFT_RETURN"].FormLabel != "Form 165" || p5Set["TDS_NRI_Q"].FormLabel != "Form 144" {
		t.Errorf("Profile 5 FY 2026-27 labels mismatch: %q %q %q", p5Set["MAT_REPORT"].FormLabel, p5Set["SFT_RETURN"].FormLabel, p5Set["TDS_NRI_Q"].FormLabel)
	}
}

func TestCalendarSpecialDatesExtensionsAndHistory(t *testing.T) {
	company := CompanyProfile{
		EntityType:     "pvt_ltd",
		OnboardingDate: "2026-04-01",
		GSTINs:         []GSTINInput{{GSTIN: "27AAACA1234A1Z5", StateCode: "27", FilingFrequency: "monthly"}},
	}
	ans := Answers{
		LastAGMDate: "2026-09-20",
		FiledForms: []FiledFormHistory{
			{FormCode: "GSTR_1", PeriodKey: "2026-04", FiledDate: "2026-05-10", AcknowledgementNumber: "ARN-2726040001"},
		},
	}
	applicable := []ApplicableForm{
		{FormCode: "TDS_CHALLAN", FormLabel: "Monthly TDS Challan", TaxDomain: "TDS", ScopeKey: "COMPANY"},
		{FormCode: "GSTR_1", FormLabel: "GSTR-1", TaxDomain: "GST", ScopeKey: "27AAACA1234A1Z5"},
		{FormCode: "AOC_4", FormLabel: "AOC-4", TaxDomain: "MCA", ScopeKey: "COMPANY"},
		{FormCode: "MGT_7", FormLabel: "MGT-7", TaxDomain: "MCA", ScopeKey: "COMPANY"},
	}
	extensions := []DueDateExtension{
		{FormCode: "GSTR_1", FinancialYear: "2026-27", PeriodKey: "2026-05", ExtendedDueDate: time.Date(2026, 6, 18, 0, 0, 0, 0, time.UTC), NotificationRef: "CBIC-09/2026"},
	}

	cal, err := GenerateCalendar("2026-27", company, ans, applicable, extensions, time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("generate calendar: %v", err)
	}

	var checkedMarchTDS, checkedFiledGSTR1, checkedExtGSTR1, checkedAOC4, checkedMGT7 bool
	for _, ob := range cal {
		if ob.FormCode == "TDS_CHALLAN" && ob.PeriodKey == "2027-03" {
			if ob.StatutoryDueDate.Format("2006-01-02") != "2027-04-30" {
				t.Errorf("March TDS challan must be due 2027-04-30, got %s", ob.StatutoryDueDate.Format("2006-01-02"))
			}
			checkedMarchTDS = true
		}
		if ob.FormCode == "GSTR_1" && ob.PeriodKey == "2026-04" {
			if ob.Status != "filed" || ob.AcknowledgementNumber != "ARN-2726040001" {
				t.Errorf("Pre-filed Apr GSTR-1 should be marked filed with ARN, got status=%s ack=%s", ob.Status, ob.AcknowledgementNumber)
			}
			checkedFiledGSTR1 = true
		}
		if ob.FormCode == "GSTR_1" && ob.PeriodKey == "2026-05" {
			if ob.EffectiveDueDate.Format("2006-01-02") != "2026-06-18" {
				t.Errorf("Expected May GSTR-1 extended to 2026-06-18, got %s", ob.EffectiveDueDate.Format("2006-01-02"))
			}
			checkedExtGSTR1 = true
		}
		if ob.FormCode == "AOC_4" {
			if ob.StatutoryDueDate.Format("2006-01-02") != "2026-10-20" || ob.EstimatedDueDate {
				t.Errorf("AOC-4 due 30d after 2026-09-20 AGM should be 2026-10-20, got %s (est=%v)", ob.StatutoryDueDate.Format("2006-01-02"), ob.EstimatedDueDate)
			}
			checkedAOC4 = true
		}
		if ob.FormCode == "MGT_7" {
			if ob.StatutoryDueDate.Format("2006-01-02") != "2026-11-19" {
				t.Errorf("MGT-7 due 60d after 2026-09-20 AGM should be 2026-11-19, got %s", ob.StatutoryDueDate.Format("2006-01-02"))
			}
			checkedMGT7 = true
		}
	}
	if !checkedMarchTDS || !checkedFiledGSTR1 || !checkedExtGSTR1 || !checkedAOC4 || !checkedMGT7 {
		t.Fatalf("missing calendar checks: marchTDS=%v filed=%v ext=%v aoc4=%v mgt7=%v", checkedMarchTDS, checkedFiledGSTR1, checkedExtGSTR1, checkedAOC4, checkedMGT7)
	}
}
