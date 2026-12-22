package onboarding

import (
	"strings"
	"time"
)

// GenerateDocumentChecklist builds the tailored required document list from Section 1.6 of plan.md.
// Tally users automatically skip monthly raw accounting documents that Tally already holds.
func GenerateDocumentChecklist(fy string, company CompanyProfile, ans Answers, applicable []ApplicableForm) []DocumentRequirement {
	isTally := strings.EqualFold(company.AccountingSoftware, "tally")
	isCompany := company.EntityType == "pvt_ltd" || company.EntityType == "public_ltd" || company.EntityType == "opc"

	hasForm := make(map[string]bool, len(applicable))
	for _, a := range applicable {
		hasForm[a.FormCode] = true
	}

	var reqs []DocumentRequirement
	add := func(cadence, code, label string, requiredForTally bool, periodKey string) {
		if isTally && !requiredForTally {
			return
		}
		reqs = append(reqs, DocumentRequirement{
			Cadence:          cadence,
			DocumentCode:     code,
			DocumentLabel:    label,
			RequiredForTally: requiredForTally,
			PeriodKey:        periodKey,
			Status:           "pending",
		})
	}

	// 1. ONCE (Onboarding KYC & Registrations)
	add("once", "PAN_CARD", "Company PAN Card", true, "ONCE")
	if isCompany {
		add("once", "CIN_CERT", "Certificate of Incorporation (CIN)", true, "ONCE")
		add("once", "MOA_AOA", "Memorandum & Articles of Association (MOA/AOA)", true, "ONCE")
		add("once", "DIRECTORS_KYC", "Directors' PAN, DIN & Aadhaar", true, "ONCE")
		add("once", "SHAREHOLDING_LIST", "Shareholding Pattern / Register of Members", true, "ONCE")
	}
	if ans.DeductsTDS || company.TAN != "" {
		add("once", "TAN_LETTER", "TAN Allotment Letter", true, "ONCE")
	}
	if ans.GSTRegistered || len(company.GSTINs) > 0 {
		add("once", "GST_CERT", "GST Registration Certificates (all GSTINs)", true, "ONCE")
	}
	add("once", "BANK_DETAILS", "Bank Account Details & Cancelled Cheque", true, "ONCE")
	add("once", "PREV_AUDITED_FS", "Last Year's Audited Financial Statements, ITR & Tax Audit Report", true, "ONCE")

	// Opening Trial Balance if onboarded mid-year (after April)
	if od, err := time.Parse("2006-01-02", company.OnboardingDate); err == nil && od.Month() != time.April {
		add("once", "OPENING_TB", "Opening Trial Balance (Mid-Year Onboarding)", true, "ONCE")
	}

	if hasForm["EPF_ECR"] || hasForm["ESIC_CONTRIB"] || hasForm["PT_RETURN"] || hasForm["LWF_RETURN"] {
		add("once", "LABOUR_REGS", "PF / ESIC / PT / LWF Registration Certificates", true, "ONCE")
	}
	if ans.MSMECategory != "" && ans.MSMECategory != "none" || company.UdyamNumber != "" {
		add("once", "UDYAM_CERT", "Udyam MSME Registration Certificate", true, "ONCE")
	}
	if hasForm["LUT_RFD_11"] {
		add("once", "LUT_ACK", "GST Letter of Undertaking (RFD-11) Acknowledgement", true, "ONCE")
	}

	// 2. MONTHLY (ONLY IF NOT IN TALLY)
	add("monthly", "BANK_STATEMENTS", "Monthly Bank Statements", false, "MONTHLY")
	add("monthly", "SALES_INVOICES", "Sales Invoices Register & Copies", false, "MONTHLY")
	add("monthly", "PURCHASE_BILLS", "Purchase Bills & Expense Receipts", false, "MONTHLY")
	add("monthly", "SALARY_REGISTER", "Monthly Salary & Payroll Register", false, "MONTHLY")
	add("monthly", "TAX_CHALLANS", "Paid Tax Challans (GST / TDS / PF / ESIC)", false, "MONTHLY")

	// 3. MONTHLY (ALWAYS — Portal downloads not generated inside Tally)
	if ans.GSTRegistered || len(company.GSTINs) > 0 {
		add("monthly", "GSTR_FILED_PORTAL", "GST Portal Downloads: Filed GSTR-1 & GSTR-3B JSON/PDF", true, "MONTHLY")
		add("monthly", "GSTR_2B_PORTAL", "GST Portal Download: GSTR-2B JSON", true, "MONTHLY")
	}

	// 4. YEARLY
	form26ASLabel := "Form 168 (Annual Tax Credit Statement) & AIS"
	if fy == "2025-26" {
		form26ASLabel = "Form 26AS & AIS"
	}
	add("yearly", "FORM_168_AIS", form26ASLabel, true, "FY"+fy)
	add("yearly", "CUSTOMER_TDS_CERTS", "Customer TDS Certificates Received", true, "FY"+fy)
	add("yearly", "FIXED_ASSET_REG", "Fixed Asset Register", true, "FY"+fy)
	if ans.HoldsStock {
		add("yearly", "STOCK_STATEMENT", "Closing Stock / Inventory Statement", true, "FY"+fy)
	}
	add("yearly", "RELATED_PARTY_LIST", "Related Party Disclosure List", true, "FY"+fy)
	if isCompany {
		add("yearly", "BOARD_AGM_MINUTES", "Board & AGM Minutes", true, "FY"+fy)
	}

	// 5. LARGE COMPANIES (EXTRA)
	maxTurn := ans.PrevFYTurnoverPaise
	if ans.ExpectedFYTurnoverPaise > maxTurn {
		maxTurn = ans.ExpectedFYTurnoverPaise
	}
	isLarge := maxTurn >= 50_000_000_000 || len(company.GSTINs) > 1 || ans.HasSubsidiaries || ans.HasForeignGroupTxns || hasForm["CSR_2"]
	if isLarge {
		add("large_extra", "ERP_EXPORTS", "ERP Trial Balance & Sub-Ledger Exports", true, "FY"+fy)
		if len(company.GSTINs) > 1 {
			add("large_extra", "PER_GSTIN_DATA", "Per-GSTIN Branch / ISD Cost Allocation Data", true, "MONTHLY")
		}
		if hasForm["E_INVOICING"] {
			add("large_extra", "EINVOICE_EWAY_REG", "E-Invoice (IRP) & E-Way Bill Registers", true, "MONTHLY")
		}
		if len(ans.PTStates) > 1 || len(ans.LWFStates) > 1 {
			add("large_extra", "STATE_PAYROLL", "State-Wise Payroll & Statutory Deduction Sheets", true, "MONTHLY")
		}
		if ans.UsesContractLabour {
			add("large_extra", "CONTRACTOR_RECORDS", "Contract Labour Muster Rolls & Wage Registers", true, "FY"+fy)
		}
		if ans.HasForeignGroupTxns {
			add("large_extra", "TP_DOCS", "Transfer Pricing Study & Intercompany Agreements", true, "FY"+fy)
		}
		if ans.HasSubsidiaries {
			add("large_extra", "SUBSIDIARY_FS", "Subsidiary Audited Financial Statements (for Consolidation)", true, "FY"+fy)
		}
		if hasForm["CSR_2"] {
			add("large_extra", "CSR_RECORDS", "CSR Committee Policy, Spend Proofs & Implementing Agency Records", true, "FY"+fy)
		}
	}

	return reqs
}
