package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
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
)

func main() {
	ctx := context.Background()
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("load config: %v", err)
	}

	caEmail := envOr("DEMO_CA_EMAIL", "ca@demo.cacompliance.in")
	caPassword := envOr("DEMO_CA_PASSWORD", "DemoCA@2026!")
	traineeEmail := envOr("DEMO_TRAINEE_EMAIL", "trainee@demo.cacompliance.in")
	traineePassword := envOr("DEMO_TRAINEE_PASSWORD", "DemoTrainee@2026!")

	pool, err := db.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("connect postgres: %v", err)
	}
	defer pool.Close()

	if err := db.MigrateUp(ctx, pool); err != nil {
		log.Fatalf("migrate up: %v", err)
	}

	queries := sqlcgen.New(pool)
	auditLogger := audit.NewLogger(queries)
	broker := sse.NewBroker()
	store, err := storage.NewLocalEncryptedStore(cfg.StorageLocalDir, cfg.StorageEncKey)
	if err != nil {
		log.Fatalf("init local encrypted store: %v", err)
	}
	llmProv, err := llm.NewProvider(llm.ClientConfig{Provider: cfg.LLMProvider})
	if err != nil {
		log.Fatalf("init llm provider: %v", err)
	}
	llmGW := llm.NewSafeGateway(llmProv)

	onboardingSvc := onboarding.NewService(onboarding.NewRepository(pool), store, auditLogger, broker)
	tallySvc := tally.NewService(pool, tally.NewDirectHTTPTransport(), llmGW, auditLogger, broker)
	formsSvc := forms.NewService(pool, store, auditLogger, broker, cfg.JavaBin, cfg.FVUJarPath)
	reconcileSvc := reconcile.NewService(pool, broker)
	reportingSvc := reporting.NewService(pool, auditLogger)

	// 1. Upsert exactly 1 Partner CA login and 1 Trainee login for the demo,
	//    and deactivate unused local-dev accounts so only these 2 demo logins are active.
	caUser, err := upsertDemoUser(ctx, pool, caEmail, "Demo Partner CA", caPassword, auth.RoleCA)
	if err != nil {
		log.Fatalf("upsert demo CA: %v", err)
	}
	traineeUser, err := upsertDemoUser(ctx, pool, traineeEmail, "Demo Article Trainee", traineePassword, auth.RoleTrainee)
	if err != nil {
		log.Fatalf("upsert demo Trainee: %v", err)
	}
	_, _ = pool.Exec(ctx, `
		UPDATE users SET is_active = FALSE
		WHERE lower(email) NOT IN (lower($1), lower($2))
	`, caEmail, traineeEmail)

	// 2. Seed 3 synthetic Indian demo companies (idempotent by PAN)
	fy := "2026-27"
	apexID, apexCreated := ensureDemoCompany(ctx, pool, onboardingSvc, caUser, onboarding.CompanyProfile{
		LegalName:           "Apex CloudTech Solutions Pvt Ltd (Demo)",
		TradeName:           "Apex CloudTech",
		EntityType:          "pvt_ltd",
		CIN:                 "U72900MH2021PTC901001",
		DateOfIncorporation: "2021-04-12",
		PAN:                 "AAACA1001A",
		TAN:                 "MUMA10011B",
		RegisteredAddress:   map[string]any{"city": "Mumbai", "state": "Maharashtra"},
		RegisteredStateCode: "27",
		Email:               "finance@apexcloud-demo.example",
		Phone:               "9820001001",
		UdyamNumber:         "UDYAM-MH-01-0001001",
		AccountingSoftware:  "tally",
		BooksMaintainedUpto: "2026-09-15",
		OnboardingDate:      "2026-09-15",
		AssignedTraineeID:   traineeUser.UserID,
		AssignedManagerID:   caUser.UserID,
		AssignedCAID:        caUser.UserID,
		GSTINs: []onboarding.GSTINInput{
			{
				GSTIN:            "27AAACA1001A1Z5",
				StateCode:        "27",
				RegistrationType: "regular",
				FilingFrequency:  "monthly",
				QRMPDueDay:       22,
				EffectiveFrom:    "2021-04-15",
			},
		},
		LabourRegistrations: []onboarding.LabourRegInput{
			{RegistrationType: "pf", StateCode: "27", RegistrationNumber: "MH/BAN/0091001", EffectiveFrom: "2022-04-01"},
		},
		Directors: []onboarding.DirectorInput{
			{FullName: "Rohan Deshmukh", DIN: "08910001", PAN: "ABCPD1001K", Designation: "Managing Director", Email: "rohan@apexcloud-demo.example", Mobile: "9820001001", IsAuthorisedSignatory: true, HasDSC: true},
		},
		Auditors: []onboarding.AuditorInput{
			{FirmName: "Kulkarni & Associates LLP", FRN: "105432W", PartnerName: "CA Siddharth Kulkarni", MembershipNumber: "145210", AppointmentFY: "2025-26", TenureYears: 5},
		},
	}, onboarding.Answers{
		IsSmallCompany:            true,
		Sector:                    "it_services",
		SupplyNature:              "services",
		PrevFYTurnoverPaise:       380_000_000, // ₹3.8 Cr
		ExpectedFYTurnoverPaise:   460_000_000, // ₹4.6 Cr
		PaidUpCapitalPaise:        50_000_000,
		TotalEmployees:            24,
		EmployeesEarningUpto21000: 3,
		GSTRegistered:             true,
		HasExports:                true,
		TaxRegime:                 "115baa",
		DeductsTDS:                true,
		TDSPaymentTypes:           []string{"salary", "professionals", "rent"},
		AdvanceTaxPayable:         true,
		PFRegistered:              true,
		PTStates:                  []string{"MH"},
		PreviousCA:                "Mehta & Co Chartered Accountants",
		PreviousSoftware:          "TallyPrime 4.1",
	}, fy)

	if apexCreated {
		seedApexBooksAndReconciliation(ctx, pool, tallySvc, formsSvc, reconcileSvc, caUser, apexID, fy)
	}

	bharatID, bharatCreated := ensureDemoCompany(ctx, pool, onboardingSvc, caUser, onboarding.CompanyProfile{
		LegalName:           "Bharat Precision Engineering Pvt Ltd (Demo)",
		TradeName:           "Bharat Precision",
		EntityType:          "pvt_ltd",
		CIN:                 "U28900MH2018PTC902002",
		DateOfIncorporation: "2018-07-01",
		PAN:                 "AAACB2002B",
		TAN:                 "MUMB20022C",
		RegisteredAddress:   map[string]any{"city": "Pune", "state": "Maharashtra"},
		RegisteredStateCode: "27",
		Email:               "accounts@bharatprecision-demo.example",
		Phone:               "9820002002",
		UdyamNumber:         "UDYAM-MH-26-0002002",
		IECCode:             "AAACB2002B",
		AccountingSoftware:  "tally",
		BooksMaintainedUpto: "2026-09-15",
		OnboardingDate:      "2026-06-15",
		AssignedTraineeID:   traineeUser.UserID,
		AssignedManagerID:   caUser.UserID,
		AssignedCAID:        caUser.UserID,
		GSTINs: []onboarding.GSTINInput{
			{GSTIN: "27AAACB2002B1Z3", StateCode: "27", RegistrationType: "regular", FilingFrequency: "monthly", QRMPDueDay: 22, EffectiveFrom: "2018-07-01"},
			{GSTIN: "29AAACB2002B1Z9", StateCode: "29", RegistrationType: "regular", FilingFrequency: "monthly", QRMPDueDay: 22, EffectiveFrom: "2020-04-01"},
		},
		LabourRegistrations: []onboarding.LabourRegInput{
			{RegistrationType: "pf", StateCode: "27", RegistrationNumber: "MH/PUN/0092002", EffectiveFrom: "2019-01-01"},
			{RegistrationType: "esic", StateCode: "27", RegistrationNumber: "3300092002", EffectiveFrom: "2019-01-01"},
		},
		Directors: []onboarding.DirectorInput{
			{FullName: "Ananya Joshi", DIN: "08920002", PAN: "ABCPJ2002M", Designation: "Director", Email: "ananya@bharatprecision-demo.example", Mobile: "9820002002", IsAuthorisedSignatory: true, HasDSC: true},
		},
	}, onboarding.Answers{
		Sector:                    "manufacturing",
		SupplyNature:              "goods",
		HoldsStock:                true,
		DoesJobWork:               true,
		PrevFYTurnoverPaise:       1_450_000_000, // ₹14.5 Cr
		ExpectedFYTurnoverPaise:   1_650_000_000,
		PaidUpCapitalPaise:        200_000_000,
		TotalEmployees:            48,
		EmployeesEarningUpto21000: 14,
		UsesContractLabour:        true,
		GSTRegistered:             true,
		GSTTurnoverAbove5Cr:       true,
		HasExports:                true,
		CommonCostsAcrossGSTINs:   true,
		TaxRegime:                 "115baa",
		AboveTaxAuditLimit:        true,
		DeductsTDS:                true,
		TDSPaymentTypes:           []string{"salary", "contractors", "professionals", "rent"},
		AdvanceTaxPayable:         true,
		HasMSEDuesBeyond45d:       true,
		PFRegistered:              true,
		ESICRegistered:            true,
		PTStates:                  []string{"MH", "KA"},
		LWFStates:                 []string{"MH"},
	}, fy)

	if bharatCreated {
		_, _ = tallySvc.ConfigureConnection(ctx, tally.ConnectionConfig{
			CompanyID:        bharatID,
			Mode:             "file_export",
			TallyCompanyName: "Bharat Precision Engineering Pvt Ltd (Demo)",
		})
	}

	sahyadriID, _ := ensureDemoCompany(ctx, pool, onboardingSvc, caUser, onboarding.CompanyProfile{
		LegalName:           "Sahyadri Diagnostics & Healthcare Pvt Ltd (Demo)",
		TradeName:           "Sahyadri Diagnostics",
		EntityType:          "pvt_ltd",
		CIN:                 "U85100MH2023PTC903003",
		DateOfIncorporation: "2023-01-10",
		PAN:                 "AAACS3003C",
		TAN:                 "MUMS30033D",
		RegisteredAddress:   map[string]any{"city": "Thane", "state": "Maharashtra"},
		RegisteredStateCode: "27",
		Email:               "finance@sahyadri-demo.example",
		Phone:               "9820003003",
		AccountingSoftware:  "other",
		BooksMaintainedUpto: "2026-08-31",
		OnboardingDate:      "2026-08-01",
		AssignedTraineeID:   traineeUser.UserID,
		AssignedManagerID:   caUser.UserID,
		AssignedCAID:        caUser.UserID,
		GSTINs: []onboarding.GSTINInput{
			{GSTIN: "27AAACS3003C1Z1", StateCode: "27", RegistrationType: "regular", FilingFrequency: "qrmp", QRMPDueDay: 22, EffectiveFrom: "2023-02-01"},
		},
		Directors: []onboarding.DirectorInput{
			{FullName: "Dr. Meera Nair", DIN: "08930003", PAN: "ABCPN3003R", Designation: "Director", Email: "meera@sahyadri-demo.example", Mobile: "9820003003", IsAuthorisedSignatory: true, HasDSC: true},
		},
	}, onboarding.Answers{
		IsSmallCompany:            true,
		Sector:                    "healthcare",
		SupplyNature:              "both",
		PrevFYTurnoverPaise:       185_000_000, // ₹1.85 Cr
		ExpectedFYTurnoverPaise:   220_000_000,
		PaidUpCapitalPaise:        25_000_000,
		TotalEmployees:            16,
		EmployeesEarningUpto21000: 6,
		GSTRegistered:             true,
		TaxRegime:                 "115baa",
		DeductsTDS:                true,
		TDSPaymentTypes:           []string{"salary", "professionals"},
		AdvanceTaxPayable:         true,
		ESICRegistered:            true,
		PTStates:                  []string{"MH"},
	}, fy)

	// Recompute risk scores & Spec 4 materialized views so dashboards load immediately with live demo numbers
	for _, cid := range []uuid.UUID{apexID, bharatID, sahyadriID} {
		if cid != uuid.Nil {
			_, _ = review.RecalculateCompanyRiskScore(ctx, pool, cid, fy)
		}
	}
	if err := reportingSvc.RefreshMaterializedViews(ctx); err != nil {
		log.Printf("warn: refresh materialized views: %v", err)
	}

	fmt.Printf("Synthetic demo seed complete: CA=%s, Trainee=%s, Companies=3 (FY %s)\n", caEmail, traineeEmail, fy)
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func upsertDemoUser(ctx context.Context, pool *pgxpool.Pool, email, fullName, password string, role auth.Role) (auth.Principal, error) {
	hash, err := auth.HashPassword(password)
	if err != nil {
		return auth.Principal{}, err
	}
	var id uuid.UUID
	err = pool.QueryRow(ctx, `
		INSERT INTO users (email, full_name, password_hash, role, is_active)
		VALUES (lower($1), $2, $3, $4::user_role, TRUE)
		ON CONFLICT (email)
		DO UPDATE SET full_name = EXCLUDED.full_name, password_hash = EXCLUDED.password_hash, role = EXCLUDED.role, is_active = TRUE, updated_at = NOW()
		RETURNING id
	`, strings.TrimSpace(email), fullName, hash, string(role)).Scan(&id)
	if err != nil {
		return auth.Principal{}, err
	}
	return auth.Principal{UserID: id, Email: strings.ToLower(strings.TrimSpace(email)), FullName: fullName, Role: role}, nil
}

func ensureDemoCompany(
	ctx context.Context,
	pool *pgxpool.Pool,
	svc *onboarding.Service,
	actor auth.Principal,
	profile onboarding.CompanyProfile,
	answers onboarding.Answers,
	fy string,
) (uuid.UUID, bool) {
	var existingID uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT id FROM companies WHERE pan = $1`, profile.PAN).Scan(&existingID); err == nil {
		// Ensure assigned users point to the current demo CA & Trainee
		_, _ = pool.Exec(ctx, `
			UPDATE companies
			SET assigned_trainee_id = $1, assigned_manager_id = $2, assigned_ca_id = $3, is_active = TRUE
			WHERE id = $4
		`, profile.AssignedTraineeID, profile.AssignedManagerID, profile.AssignedCAID, existingID)
		return existingID, false
	}

	created, err := svc.CreateCompany(ctx, actor, profile, "demo-seed")
	if err != nil {
		log.Fatalf("create demo company %s: %v", profile.LegalName, err)
	}
	if _, err := svc.EvaluateAndSaveOnboarding(ctx, actor, created.ID, fy, answers, "demo-seed"); err != nil {
		log.Fatalf("evaluate onboarding %s: %v", profile.LegalName, err)
	}
	return created.ID, true
}

func seedApexBooksAndReconciliation(
	ctx context.Context,
	pool *pgxpool.Pool,
	tallySvc *tally.Service,
	formsSvc *forms.Service,
	reconcileSvc *reconcile.Service,
	caUser auth.Principal,
	companyID uuid.UUID,
	fy string,
) {
	_, _ = tallySvc.ConfigureConnection(ctx, tally.ConnectionConfig{
		CompanyID:        companyID,
		Mode:             "file_export",
		TallyCompanyName: "Apex CloudTech Solutions Pvt Ltd (Demo)",
	})

	// Synthetic Tally backup XML: Sales (₹12,00,000 + 18% GST), Purchases (₹4,00,000 + ₹72,000 ITC),
	// Professional fee with 194J TDS (₹2,00,000 -> ₹20,000 TDS), and partial GST challan payment (₹1,10,000).
	backupXML := []byte(`<ENVELOPE><BODY><DATA><COLLECTION>
		<LEDGER NAME="Sales - Cloud Services"><GUID>DEMO-L-1</GUID><PARENT>Sales Accounts</PARENT><OPENINGBALANCE>0</OPENINGBALANCE></LEDGER>
		<LEDGER NAME="Output CGST @ 9%"><GUID>DEMO-L-2</GUID><PARENT>Duties &amp; Taxes</PARENT><OPENINGBALANCE>0</OPENINGBALANCE></LEDGER>
		<LEDGER NAME="Output SGST @ 9%"><GUID>DEMO-L-3</GUID><PARENT>Duties &amp; Taxes</PARENT><OPENINGBALANCE>0</OPENINGBALANCE></LEDGER>
		<LEDGER NAME="Input CGST @ 9%"><GUID>DEMO-L-4</GUID><PARENT>Duties &amp; Taxes</PARENT><OPENINGBALANCE>0</OPENINGBALANCE></LEDGER>
		<LEDGER NAME="Input SGST @ 9%"><GUID>DEMO-L-5</GUID><PARENT>Duties &amp; Taxes</PARENT><OPENINGBALANCE>0</OPENINGBALANCE></LEDGER>
		<LEDGER NAME="Cloud Infra Purchases"><GUID>DEMO-L-6</GUID><PARENT>Purchase Accounts</PARENT><OPENINGBALANCE>0</OPENINGBALANCE></LEDGER>
		<LEDGER NAME="Legal &amp; Professional Fees"><GUID>DEMO-L-7</GUID><PARENT>Indirect Expenses</PARENT><OPENINGBALANCE>0</OPENINGBALANCE></LEDGER>
		<LEDGER NAME="TDS Payable 194J"><GUID>DEMO-L-8</GUID><PARENT>Duties &amp; Taxes</PARENT><OPENINGBALANCE>0</OPENINGBALANCE></LEDGER>
		<LEDGER NAME="Nimbus Enterprise Client"><GUID>DEMO-L-9</GUID><PARENT>Sundry Debtors</PARENT><PARTYGSTIN>27AAACN5555N1Z2</PARTYGSTIN><OPENINGBALANCE>-450000.00</OPENINGBALANCE></LEDGER>
		<LEDGER NAME="DataCenter India Vendor"><GUID>DEMO-L-10</GUID><PARENT>Sundry Creditors</PARENT><PARTYGSTIN>27AAACD6666D1Z8</PARTYGSTIN><OPENINGBALANCE>120000.00</OPENINGBALANCE></LEDGER>
		<LEDGER NAME="HDFC Bank Current A/c"><GUID>DEMO-L-11</GUID><PARENT>Bank Accounts</PARENT><OPENINGBALANCE>-1850000.00</OPENINGBALANCE></LEDGER>

		<VOUCHER>
			<GUID>DEMO-V-1</GUID><ALTERID>101</ALTERID><VOUCHERNUMBER>INV/26-27/001</VOUCHERNUMBER>
			<VOUCHERTYPENAME>Sales</VOUCHERTYPENAME><DATE>20260412</DATE>
			<PARTYLEDGERNAME>Nimbus Enterprise Client</PARTYLEDGERNAME><PARTYGSTIN>27AAACN5555N1Z2</PARTYGSTIN>
			<REFERENCE>INV/26-27/001</REFERENCE><REFERENCEDATE>20260412</REFERENCEDATE>
			<NARRATION>Cloud platform subscription April 2026 (synthetic demo)</NARRATION>
			<ALLLEDGERENTRIES.LIST><LEDGERNAME>Nimbus Enterprise Client</LEDGERNAME><ISDEEMEDPOSITIVE>Yes</ISDEEMEDPOSITIVE><AMOUNT>-1416000.00</AMOUNT></ALLLEDGERENTRIES.LIST>
			<ALLLEDGERENTRIES.LIST><LEDGERNAME>Sales - Cloud Services</LEDGERNAME><ISDEEMEDPOSITIVE>No</ISDEEMEDPOSITIVE><AMOUNT>1200000.00</AMOUNT><HSNCODE>998314</HSNCODE><GSTRATE>18</GSTRATE></ALLLEDGERENTRIES.LIST>
			<ALLLEDGERENTRIES.LIST><LEDGERNAME>Output CGST @ 9%</LEDGERNAME><ISDEEMEDPOSITIVE>No</ISDEEMEDPOSITIVE><AMOUNT>108000.00</AMOUNT></ALLLEDGERENTRIES.LIST>
			<ALLLEDGERENTRIES.LIST><LEDGERNAME>Output SGST @ 9%</LEDGERNAME><ISDEEMEDPOSITIVE>No</ISDEEMEDPOSITIVE><AMOUNT>108000.00</AMOUNT></ALLLEDGERENTRIES.LIST>
		</VOUCHER>

		<VOUCHER>
			<GUID>DEMO-V-2</GUID><ALTERID>102</ALTERID><VOUCHERNUMBER>PUR/26-27/014</VOUCHERNUMBER>
			<VOUCHERTYPENAME>Purchase</VOUCHERTYPENAME><DATE>20260415</DATE>
			<PARTYLEDGERNAME>DataCenter India Vendor</PARTYLEDGERNAME><PARTYGSTIN>27AAACD6666D1Z8</PARTYGSTIN>
			<REFERENCE>DC-INV-901</REFERENCE><REFERENCEDATE>20260415</REFERENCEDATE>
			<NARRATION>Server hosting invoice April 2026 (synthetic demo)</NARRATION>
			<ALLLEDGERENTRIES.LIST><LEDGERNAME>Cloud Infra Purchases</LEDGERNAME><ISDEEMEDPOSITIVE>Yes</ISDEEMEDPOSITIVE><AMOUNT>-400000.00</AMOUNT><HSNCODE>998315</HSNCODE><GSTRATE>18</GSTRATE></ALLLEDGERENTRIES.LIST>
			<ALLLEDGERENTRIES.LIST><LEDGERNAME>Input CGST @ 9%</LEDGERNAME><ISDEEMEDPOSITIVE>Yes</ISDEEMEDPOSITIVE><AMOUNT>-36000.00</AMOUNT></ALLLEDGERENTRIES.LIST>
			<ALLLEDGERENTRIES.LIST><LEDGERNAME>Input SGST @ 9%</LEDGERNAME><ISDEEMEDPOSITIVE>Yes</ISDEEMEDPOSITIVE><AMOUNT>-36000.00</AMOUNT></ALLLEDGERENTRIES.LIST>
			<ALLLEDGERENTRIES.LIST><LEDGERNAME>DataCenter India Vendor</LEDGERNAME><ISDEEMEDPOSITIVE>No</ISDEEMEDPOSITIVE><AMOUNT>472000.00</AMOUNT></ALLLEDGERENTRIES.LIST>
		</VOUCHER>

		<VOUCHER>
			<GUID>DEMO-V-3</GUID><ALTERID>103</ALTERID><VOUCHERNUMBER>JV/26-27/005</VOUCHERNUMBER>
			<VOUCHERTYPENAME>Journal</VOUCHERTYPENAME><DATE>20260420</DATE>
			<PARTYLEDGERNAME>DataCenter India Vendor</PARTYLEDGERNAME><PARTYPAN>AAACD6666D</PARTYPAN>
			<NARRATION>Legal &amp; advisory fee with Sec 194J TDS (synthetic demo)</NARRATION>
			<ALLLEDGERENTRIES.LIST><LEDGERNAME>Legal &amp; Professional Fees</LEDGERNAME><ISDEEMEDPOSITIVE>Yes</ISDEEMEDPOSITIVE><AMOUNT>-200000.00</AMOUNT><TDSSECTION>194J</TDSSECTION></ALLLEDGERENTRIES.LIST>
			<ALLLEDGERENTRIES.LIST><LEDGERNAME>TDS Payable 194J</LEDGERNAME><ISDEEMEDPOSITIVE>No</ISDEEMEDPOSITIVE><AMOUNT>20000.00</AMOUNT><TDSSECTION>194J</TDSSECTION></ALLLEDGERENTRIES.LIST>
			<ALLLEDGERENTRIES.LIST><LEDGERNAME>DataCenter India Vendor</LEDGERNAME><ISDEEMEDPOSITIVE>No</ISDEEMEDPOSITIVE><AMOUNT>180000.00</AMOUNT></ALLLEDGERENTRIES.LIST>
		</VOUCHER>

		<VOUCHER>
			<GUID>DEMO-V-4</GUID><ALTERID>104</ALTERID><VOUCHERNUMBER>PAY/26-27/009</VOUCHERNUMBER>
			<VOUCHERTYPENAME>Payment</VOUCHERTYPENAME><DATE>20260518</DATE>
			<NARRATION>GST Challan PMT-06 partial deposit April 2026 (synthetic demo)</NARRATION>
			<ALLLEDGERENTRIES.LIST><LEDGERNAME>Output CGST @ 9%</LEDGERNAME><ISDEEMEDPOSITIVE>Yes</ISDEEMEDPOSITIVE><AMOUNT>-55000.00</AMOUNT></ALLLEDGERENTRIES.LIST>
			<ALLLEDGERENTRIES.LIST><LEDGERNAME>Output SGST @ 9%</LEDGERNAME><ISDEEMEDPOSITIVE>Yes</ISDEEMEDPOSITIVE><AMOUNT>-55000.00</AMOUNT></ALLLEDGERENTRIES.LIST>
			<ALLLEDGERENTRIES.LIST><LEDGERNAME>HDFC Bank Current A/c</LEDGERNAME><ISDEEMEDPOSITIVE>No</ISDEEMEDPOSITIVE><AMOUNT>110000.00</AMOUNT></ALLLEDGERENTRIES.LIST>
		</VOUCHER>
	</COLLECTION></DATA></BODY></ENVELOPE>`)

	if _, err := tallySvc.ImportBackupFile(ctx, &caUser, companyID, fy, backupXML); err != nil {
		log.Printf("warn: import demo Tally backup: %v", err)
	}

	// Ingest synthetic GSTR-2B JSON with ₹54,000 ITC (vs ₹72,000 in Books -> creates a realistic ₹18,000 ITC finding!)
	gstr2bJSON := []byte(`{
		"data": {
			"gstin": "27AAACA1001A1Z5",
			"rtnprd": "042026",
			"docdata": {
				"b2b": [{
					"ctin": "27AAACD6666D1Z8",
					"trdnm": "DataCenter India Vendor",
					"inv": [{
						"inum": "DC-INV-901",
						"dt": "15-04-2026",
						"txval": 300000.00,
						"igst": 0,
						"cgst": 27000.00,
						"sgst": 27000.00,
						"cess": 0,
						"itcavl": "Y"
					}]
				}]
			}
		}
	}`)
	_, _ = formsSvc.IngestExternalRecords(ctx, companyID, fy, "gstr2b", "2026-04", "27AAACA1001A1Z5", gstr2bJSON, nil)

	// Prepare April 2026 GSTR-1 and GSTR-3B so Review Queue & Form Detail screens have rich data
	for _, code := range []string{"GSTR_1", "GSTR_3B"} {
		var obID uuid.UUID
		if err := pool.QueryRow(ctx, `
			SELECT id FROM compliance_obligations
			WHERE company_id = $1 AND financial_year = $2 AND form_code = $3 AND period_key = '2026-04'
			LIMIT 1
		`, companyID, fy, code).Scan(&obID); err == nil {
			_, _ = formsSvc.PrepareForm(ctx, caUser, obID, nil)
		}
	}

	// Run deterministic reconciliation to generate findings + rolling liability ledger
	runSum, err := reconcileSvc.Run(ctx, companyID, fy, "demo_seed")
	if err != nil {
		log.Printf("warn: demo reconciliation: %v", err)
	}

	// Create 1 CA-reviewable Tally adjustment push preview for the ITC mismatch
	var findingID *uuid.UUID
	if len(runSum.OpenFindings) > 0 {
		id := runSum.OpenFindings[0].ID
		findingID = &id
	}
	_, _ = tallySvc.CreatePushPreview(ctx, caUser, companyID, fy, findingID, "adjustment_journal", tally.PushPreview{
		VoucherType: "Journal",
		VoucherDate: "2026-04-30",
		Narration:   "Reversal of excess ITC not reflected in April 2026 GSTR-2B (Demo)",
		Lines: []tally.PushLine{
			{LedgerName: "Cloud Infra Purchases", AmountPaise: 1_800_000, IsDebit: true},
			{LedgerName: "Input CGST @ 9%", AmountPaise: 900_000, IsDebit: false},
			{LedgerName: "Input SGST @ 9%", AmountPaise: 900_000, IsDebit: false},
		},
	})
}
