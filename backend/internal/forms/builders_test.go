package forms

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/xuri/excelize/v2"
)

func TestBuildGSTR1FullTablesAndTallyCompare(t *testing.T) {
	sales := []VoucherFact{
		{
			VoucherID:     uuid.New(),
			VoucherNumber: "INV-001",
			VoucherType:   "Sales",
			VoucherDate:   time.Date(2026, 4, 10, 0, 0, 0, 0, time.UTC),
			PartyGSTIN:    "27AAACA1234A1Z5",
			InvoiceNumber: "INV-001",
			TaxablePaise:  10_000_000, // ₹1,00,000
			CGSTPaise:     900_000,
			SGSTPaise:     900_000,
			HSNCode:       "84713010",
			GSTRateBps:    1800,
		},
		{
			VoucherID:     uuid.New(),
			VoucherNumber: "CN-001",
			VoucherType:   "Credit Note",
			VoucherDate:   time.Date(2026, 4, 15, 0, 0, 0, 0, time.UTC),
			PartyGSTIN:    "27AAACA1234A1Z5",
			InvoiceNumber: "CN-001",
			TaxablePaise:  -1_000_000,
			CGSTPaise:     -90_000,
			SGSTPaise:     -90_000,
			HSNCode:       "84713010",
			GSTRateBps:    1800,
		},
		{
			VoucherID:     uuid.New(),
			VoucherNumber: "EXP-001",
			VoucherType:   "Sales",
			VoucherDate:   time.Date(2026, 4, 20, 0, 0, 0, 0, time.UTC),
			InvoiceNumber: "EXP-001",
			TaxablePaise:  5_000_000,
			HSNCode:       "998314",
			GSTRateBps:    0,
			IsExport:      true,
		},
	}

	out, err := BuildGSTR1("27AABCU9603R1ZM", "2026-04", sales)
	if err != nil {
		t.Fatalf("BuildGSTR1 failed: %v", err)
	}

	var doc map[string]any
	if err := json.Unmarshal(out.ArtifactBytes, &doc); err != nil {
		t.Fatalf("unmarshal GSTR-1 JSON: %v", err)
	}
	for _, key := range []string{"b2b", "b2cs", "cdnr", "cdnur", "exp", "hsn", "doc_issue"} {
		if _, ok := doc[key]; !ok {
			t.Errorf("expected key %q in GSTR-1 portal JSON", key)
		}
	}

	// Self-compare against identical Tally export JSON must match
	cmp, err := CompareWithTallyGSTR1(out.ArtifactBytes, out.ArtifactBytes)
	if err != nil {
		t.Fatalf("CompareWithTallyGSTR1 failed: %v", err)
	}
	if !cmp.Matches || cmp.TaxableDiffPaise != 0 {
		t.Fatalf("expected zero diff comparing identical GSTR-1 exports, got %+v", cmp)
	}
}

func TestBuildGSTR3BSupplementalTables(t *testing.T) {
	sales := []VoucherFact{
		{
			VoucherID:    uuid.New(),
			VoucherType:  "Sales",
			TaxablePaise: 10_000_000,
			IGSTPaise:    1_800_000,
		},
		{
			VoucherID:    uuid.New(),
			VoucherType:  "Sales",
			TaxablePaise: 2_000_000,
			IsExempt:     true,
		},
	}
	supp := GSTR3BSupplemental{
		RCMTaxablePaise:   1_000_000,
		RCMTaxPaise:       180_000,
		BlockedITCPaise:   100_000,
		ExemptInwardPaise: 500_000,
	}
	out, err := BuildGSTR3B("27AABCU9603R1ZM", "2026-04", sales, 1_000_000, 50_000, supp)
	if err != nil {
		t.Fatalf("BuildGSTR3B failed: %v", err)
	}

	// Net ITC = 1,000,000 - 100,000 = 900,000
	// Net outward after ITC = 1,800,000 - 900,000 = 900,000
	// Net cash payable = 900,000 + 180,000 (RCM) + 50,000 (prior shortfall) = 1,130,000
	fieldMap := map[string]int64{}
	for _, f := range out.Fields {
		fieldMap[f.FieldKey] = f.ValuePaise
	}
	if fieldMap["GSTR3B.4_C.net_itc"] != 900_000 {
		t.Fatalf("expected net_itc 900000, got %d", fieldMap["GSTR3B.4_C.net_itc"])
	}
	if fieldMap["GSTR3B.6.net_cash_payable"] != 1_130_000 {
		t.Fatalf("expected net_cash_payable 1130000, got %d", fieldMap["GSTR3B.6.net_cash_payable"])
	}
	if fieldMap["GSTR3B.3_1_c.exempt"] != 2_000_000 {
		t.Fatalf("expected exempt outward 2000000, got %d", fieldMap["GSTR3B.3_1_c.exempt"])
	}
}

func TestBuildESICExcel(t *testing.T) {
	rows := []SalaryRow{
		{UAN: "1001001", ESICIPNumber: "3112345678", EmployeeName: "Ramesh Kumar", GrossWagePaise: 1_800_000, DaysWorked: 30}, // ₹18,000 -> covered
		{UAN: "1001002", ESICIPNumber: "3112345679", EmployeeName: "Senior Mgr", GrossWagePaise: 4_500_000, DaysWorked: 30},  // ₹45,000 -> excluded (> ₹21,000)
	}
	out, err := BuildESICExcel("2026-04", rows)
	if err != nil {
		t.Fatalf("BuildESICExcel failed: %v", err)
	}

	wb, err := excelize.OpenReader(bytes.NewReader(out.ArtifactBytes))
	if err != nil {
		t.Fatalf("open generated ESIC excel: %v", err)
	}
	defer wb.Close()
	sheetRows, err := wb.GetRows("ESIC_Contribution")
	if err != nil {
		t.Fatalf("read ESIC sheet: %v", err)
	}
	if len(sheetRows) != 2 { // header + 1 covered employee
		t.Fatalf("expected 2 rows in ESIC Excel (header + 1 covered employee), got %d", len(sheetRows))
	}
	// EE 0.75% of 18,000 = 135; ER 3.25% of 18,000 = 585; Total = 720 rupees = 72,000 paise
	fieldMap := map[string]int64{}
	for _, f := range out.Fields {
		fieldMap[f.FieldKey] = f.ValuePaise
	}
	if fieldMap["ESIC.total_challan"] != 72_000 {
		t.Fatalf("expected ESIC total challan 72000 paise, got %d", fieldMap["ESIC.total_challan"])
	}
}

func TestParseAnnualReturnDocumentJSON(t *testing.T) {
	raw := []byte(`{"turnover": 2500000.00, "net_profit": 450000.00, "tax_payable": 112500.00, "page": 14}`)
	recs, err := ParseAnnualReturnDocument(context.Background(), raw, "form_26_3cd", "FY2026-27")
	if err != nil {
		t.Fatalf("ParseAnnualReturnDocument failed: %v", err)
	}
	if len(recs) != 1 || recs[0].TaxableValuePaise != 250_000_000 || recs[0].SourcePageNumber != 14 {
		t.Fatalf("unexpected annual record: %+v", recs)
	}
}

func TestParseSalaryRegisterExcelToEPFAndESIC(t *testing.T) {
	f := excelize.NewFile()
	defer f.Close()
	sheet := f.GetSheetName(0)
	_ = f.SetSheetRow(sheet, "A1", &[]any{"UAN", "Employee Name", "Gross Wage", "EPF Wage", "NCP Days", "ESIC IP"})
	_ = f.SetSheetRow(sheet, "A2", &[]any{"100999001234", "Asha Verma", "18000.00", "15000.00", "0", "3112345678"})
	_ = f.SetSheetRow(sheet, "A3", &[]any{"100999005678", "Vikram Rao", "45000.00", "15000.00", "1", ""})

	buf, err := f.WriteToBuffer()
	if err != nil {
		t.Fatalf("write xlsx buffer: %v", err)
	}

	rows, err := ParseSalaryRegisterExcel(buf.Bytes())
	if err != nil {
		t.Fatalf("ParseSalaryRegisterExcel failed: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("expected 2 salary rows, got %d", len(rows))
	}
	if rows[0].GrossWagePaise != 1_800_000 || rows[0].EPFWagePaise != 1_500_000 {
		t.Fatalf("unexpected row 0: %+v", rows[0])
	}

	ecr, err := BuildEPFECR("2026-04", rows)
	if err != nil || len(ecr.ArtifactBytes) == 0 {
		t.Fatalf("BuildEPFECR from parsed excel failed: %v", err)
	}
	esic, err := BuildESICExcel("2026-04", rows)
	if err != nil || len(esic.ArtifactBytes) == 0 {
		t.Fatalf("BuildESICExcel from parsed excel failed: %v", err)
	}
}

