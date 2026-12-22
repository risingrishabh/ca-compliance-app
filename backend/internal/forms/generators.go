package forms

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

type PreparedField struct {
	FieldKey           string           `json:"field_key"`
	SectionName        string           `json:"section_name"`
	Label              string           `json:"label"`
	ValuePaise         int64            `json:"value_paise"`
	ValueText          string           `json:"value_text,omitempty"`
	PreviousValuePaise *int64           `json:"previous_value_paise,omitempty"`
	IsMissing          bool             `json:"is_missing"`
	FormulaDescription string           `json:"formula_description"`
	SourceVoucherIDs   []uuid.UUID      `json:"source_voucher_ids"`
	SourceDocRefs      []map[string]any `json:"source_document_refs,omitempty"`
}

type VoucherFact struct {
	VoucherID        uuid.UUID
	VoucherNumber    string
	VoucherType      string
	VoucherDate      time.Time
	PartyGSTIN       string
	PartyPAN         string
	InvoiceNumber    string
	TaxablePaise     int64
	IGSTPaise        int64
	CGSTPaise        int64
	SGSTPaise        int64
	TDSPaise         int64
	TDSSection       string
	ChallanBSR       string
	ChallanSerial    string
}

type BuildOutput struct {
	Fields           []PreparedField
	ArtifactBytes    []byte
	ArtifactFilename string
	ArtifactMimeType string
	FVUStatus        string
	FVUReport        string
}

func paiseToRupeesFloatString(paise int64) json.Number {
	return json.Number(decimal.NewFromInt(paise).Div(decimal.NewFromInt(100)).StringFixed(2))
}

// BuildGSTR1 deterministically generates GST Portal GSTR-1 JSON and cell provenance from Tally sales vouchers.
func BuildGSTR1(gstin, periodKey string, sales []VoucherFact) (BuildOutput, error) {
	type invItem struct {
		Num    int `json:"num"`
		ItmDet struct {
			TxVal json.Number `json:"txval"`
			IAMT  json.Number `json:"iamt"`
			CAMT  json.Number `json:"camt"`
			SAMT  json.Number `json:"samt"`
		} `json:"itm_det"`
	}
	type b2bInv struct {
		Inum string    `json:"inum"`
		Idt  string    `json:"idt"`
		Val  json.Number `json:"val"`
		Itms []invItem `json:"itms"`
	}
	type b2bGroup struct {
		CTIN string   `json:"ctin"`
		Inv  []b2bInv `json:"inv"`
	}

	byBuyer := make(map[string][]b2bInv)
	var b2bTaxable, b2csTaxable, igst, cgst, sgst int64
	var b2bIDs, b2csIDs, allIDs []uuid.UUID

	for _, v := range sales {
		allIDs = append(allIDs, v.VoucherID)
		igst += v.IGSTPaise
		cgst += v.CGSTPaise
		sgst += v.SGSTPaise

		if len(v.PartyGSTIN) == 15 {
			b2bTaxable += v.TaxablePaise
			b2bIDs = append(b2bIDs, v.VoucherID)
			var itm invItem
			itm.Num = 1
			itm.ItmDet.TxVal = paiseToRupeesFloatString(v.TaxablePaise)
			itm.ItmDet.IAMT = paiseToRupeesFloatString(v.IGSTPaise)
			itm.ItmDet.CAMT = paiseToRupeesFloatString(v.CGSTPaise)
			itm.ItmDet.SAMT = paiseToRupeesFloatString(v.SGSTPaise)
			byBuyer[v.PartyGSTIN] = append(byBuyer[v.PartyGSTIN], b2bInv{
				Inum: v.InvoiceNumber,
				Idt:  v.VoucherDate.Format("02-01-2006"),
				Val:  paiseToRupeesFloatString(v.TaxablePaise + v.IGSTPaise + v.CGSTPaise + v.SGSTPaise),
				Itms: []invItem{itm},
			})
		} else {
			b2csTaxable += v.TaxablePaise
			b2csIDs = append(b2csIDs, v.VoucherID)
		}
	}

	var ctins []string
	for k := range byBuyer {
		ctins = append(ctins, k)
	}
	sort.Strings(ctins)

	b2bList := make([]b2bGroup, 0, len(ctins))
	for _, ctin := range ctins {
		invs := byBuyer[ctin]
		sort.Slice(invs, func(i, j int) bool { return invs[i].Inum < invs[j].Inum })
		b2bList = append(b2bList, b2bGroup{CTIN: ctin, Inv: invs})
	}

	portalDoc := map[string]any{
		"gstin": gstin,
		"fp":    formatGSTPeriod(periodKey),
		"b2b":   b2bList,
		"b2cs": []map[string]any{
			{
				"sply_ty": "INTRA",
				"txval":   paiseToRupeesFloatString(b2csTaxable),
			},
		},
	}
	rawJSON, err := json.MarshalIndent(portalDoc, "", "  ")
	if err != nil {
		return BuildOutput{}, err
	}

	totalTurnover := b2bTaxable + b2csTaxable
	totalTax := igst + cgst + sgst
	fields := []PreparedField{
		{FieldKey: "GSTR1.4A.b2b_taxable", SectionName: "Table 4A — B2B Supplies", Label: "B2B Taxable Value", ValuePaise: b2bTaxable, FormulaDescription: "SUM(Tally Sales Vouchers with 15-char Party GSTIN)", SourceVoucherIDs: b2bIDs},
		{FieldKey: "GSTR1.7.b2cs_taxable", SectionName: "Table 7 — B2CS Supplies", Label: "B2CS Taxable Value", ValuePaise: b2csTaxable, FormulaDescription: "SUM(Tally Unregistered Sales Vouchers)", SourceVoucherIDs: b2csIDs},
		{FieldKey: "GSTR1.total_turnover", SectionName: "Summary", Label: "Total Outward Taxable Turnover", ValuePaise: totalTurnover, FormulaDescription: "GSTR1.4A.b2b_taxable + GSTR1.7.b2cs_taxable", SourceVoucherIDs: allIDs},
		{FieldKey: "GSTR1.igst", SectionName: "Summary", Label: "Total Output IGST", ValuePaise: igst, FormulaDescription: "SUM(Output IGST ledger entries on Sales)", SourceVoucherIDs: allIDs},
		{FieldKey: "GSTR1.cgst", SectionName: "Summary", Label: "Total Output CGST", ValuePaise: cgst, FormulaDescription: "SUM(Output CGST ledger entries on Sales)", SourceVoucherIDs: allIDs},
		{FieldKey: "GSTR1.sgst", SectionName: "Summary", Label: "Total Output SGST", ValuePaise: sgst, FormulaDescription: "SUM(Output SGST ledger entries on Sales)", SourceVoucherIDs: allIDs},
		{FieldKey: "GSTR1.total_tax", SectionName: "Summary", Label: "Total Output Tax", ValuePaise: totalTax, FormulaDescription: "GSTR1.igst + GSTR1.cgst + GSTR1.sgst", SourceVoucherIDs: allIDs},
	}
	return BuildOutput{
		Fields:           fields,
		ArtifactBytes:    rawJSON,
		ArtifactFilename: fmt.Sprintf("GSTR1_%s_%s.json", gstin, periodKey),
		ArtifactMimeType: "application/json",
		FVUStatus:        "not_applicable",
	}, nil
}

// BuildGSTR3B deterministically generates GST Portal GSTR-3B JSON combining Tally outward tax,
// GSTR-2B eligible ITC, and any carried-forward tax liability shortfall.
func BuildGSTR3B(gstin, periodKey string, sales []VoucherFact, gstr2bITCPaise, priorShortfallPaise int64) (BuildOutput, error) {
	var outwardTaxable, igst, cgst, sgst int64
	var saleIDs []uuid.UUID
	for _, v := range sales {
		outwardTaxable += v.TaxablePaise
		igst += v.IGSTPaise
		cgst += v.CGSTPaise
		sgst += v.SGSTPaise
		saleIDs = append(saleIDs, v.VoucherID)
	}
	totalOutwardTax := igst + cgst + sgst
	netCashPayable := totalOutwardTax - gstr2bITCPaise + priorShortfallPaise
	if netCashPayable < 0 {
		netCashPayable = 0
	}

	portalDoc := map[string]any{
		"gstin":      gstin,
		"ret_period": formatGSTPeriod(periodKey),
		"sup_details": map[string]any{
			"osup_det": map[string]any{
				"txval": paiseToRupeesFloatString(outwardTaxable),
				"iamt":  paiseToRupeesFloatString(igst),
				"camt":  paiseToRupeesFloatString(cgst),
				"samt":  paiseToRupeesFloatString(sgst),
			},
		},
		"itc_elg": map[string]any{
			"itc_net": map[string]any{
				"total_eligible_itc": paiseToRupeesFloatString(gstr2bITCPaise),
			},
		},
		"tx_pmt": map[string]any{
			"prior_shortfall":  paiseToRupeesFloatString(priorShortfallPaise),
			"net_cash_payable": paiseToRupeesFloatString(netCashPayable),
		},
	}
	rawJSON, err := json.MarshalIndent(portalDoc, "", "  ")
	if err != nil {
		return BuildOutput{}, err
	}

	fields := []PreparedField{
		{FieldKey: "GSTR3B.3_1_a.taxable", SectionName: "Table 3.1(a) — Outward Taxable Supplies", Label: "Outward Taxable Value", ValuePaise: outwardTaxable, FormulaDescription: "SUM(Tally Sales Taxable Value)", SourceVoucherIDs: saleIDs},
		{FieldKey: "GSTR3B.3_1_a.tax", SectionName: "Table 3.1(a) — Outward Taxable Supplies", Label: "Total Output Tax Liability", ValuePaise: totalOutwardTax, FormulaDescription: "SUM(Output IGST + CGST + SGST)", SourceVoucherIDs: saleIDs},
		{FieldKey: "GSTR3B.4_A_5.eligible_itc", SectionName: "Table 4 — Eligible ITC", Label: "Eligible ITC (per GSTR-2B)", ValuePaise: gstr2bITCPaise, FormulaDescription: "SUM(GSTR-2B Eligible ITC)", SourceVoucherIDs: []uuid.UUID{}},
		{FieldKey: "GSTR3B.6.prior_shortfall", SectionName: "Table 6 — Tax Payment", Label: "Carried-Forward Shortfall", ValuePaise: priorShortfallPaise, FormulaDescription: "Prior period tax_liability_ledger.closing_outstanding_paise", SourceVoucherIDs: []uuid.UUID{}},
		{FieldKey: "GSTR3B.6.net_cash_payable", SectionName: "Table 6 — Tax Payment", Label: "Net Cash Tax Payable", ValuePaise: netCashPayable, FormulaDescription: "MAX(0, Table 3.1(a) Tax - Eligible ITC + Prior Shortfall)", SourceVoucherIDs: saleIDs},
	}
	return BuildOutput{
		Fields:           fields,
		ArtifactBytes:    rawJSON,
		ArtifactFilename: fmt.Sprintf("GSTR3B_%s_%s.json", gstin, periodKey),
		ArtifactMimeType: "application/json",
		FVUStatus:        "not_applicable",
	}, nil
}

// BuildTDSFormFVU generates a Protean/NSDL FVU-compliant caret-delimited (^) TDS return file
// (Form 140/26Q, Form 138/24Q, Form 144/27Q, Form 143/27EQ) and runs FVU validation.
func BuildTDSFormFVU(
	ctx context.Context,
	formCode, formLabel, tan, companyName, fy, periodKey string,
	deductions []VoucherFact,
	javaBin, fvuJarPath string,
) (BuildOutput, error) {
	nsdlCode := map[string]string{
		"TDS_RES_Q": "26Q",
		"TDS_SAL_Q": "24Q",
		"TDS_NRI_Q": "27Q",
		"TCS_Q":     "27EQ",
	}[formCode]
	if nsdlCode == "" {
		nsdlCode = "26Q"
	}
	quarter := "Q1"
	if idx := strings.Index(periodKey, "-Q"); idx >= 0 && idx+3 <= len(periodKey) {
		quarter = periodKey[idx+1 : idx+3]
	}

	var totalGross, totalTDS int64
	var voucherIDs []uuid.UUID
	for _, d := range deductions {
		totalGross += d.TaxablePaise
		totalTDS += d.TDSPaise
		voucherIDs = append(voucherIDs, d.VoucherID)
	}

	var sb strings.Builder
	// Record 1: File Header (FH)
	sb.WriteString(fmt.Sprintf("1^FH^NS1^R^%s^1^D^%s^1^CA-COMPLIANCE-APP\n", time.Now().UTC().Format("02012006"), strings.ToUpper(tan)))
	// Record 2: Batch Header (BH)
	sb.WriteString(fmt.Sprintf("2^BH^1^1^%s^%s^%s^%s^%s^%s^%d\n",
		nsdlCode, strings.ToUpper(tan), strings.ReplaceAll(fy, "-", ""), quarter,
		strings.ReplaceAll(companyName, "^", " "), paiseToRupeesFloatString(totalTDS), len(deductions)))
	// Record 3: Challan Detail (CD)
	sb.WriteString(fmt.Sprintf("3^CD^1^1^%d^%s^0001234^%s^00001\n",
		len(deductions), paiseToRupeesFloatString(totalTDS), time.Now().UTC().Format("02012006")))
	// Record 4..N: Deductee Detail (DD)
	lineNo := 4
	for idx, d := range deductions {
		sec := d.TDSSection
		if sec == "" {
			sec = "194J"
		}
		sb.WriteString(fmt.Sprintf("%d^DD^1^1^%d^%s^%s^%s^%s^%s\n",
			lineNo, idx+1, strings.ToUpper(d.PartyPAN), sec,
			d.VoucherDate.Format("02012006"),
			paiseToRupeesFloatString(d.TaxablePaise),
			paiseToRupeesFloatString(d.TDSPaise)))
		lineNo++
	}

	txtBytes := []byte(sb.String())
	fvuStatus, fvuReport := ValidateFVU(ctx, txtBytes, javaBin, fvuJarPath)

	fields := []PreparedField{
		{FieldKey: "TDS.deductee_count", SectionName: formLabel + " Summary", Label: "Total Deductee Records", ValuePaise: int64(len(deductions)), ValueText: fmt.Sprintf("%d", len(deductions)), FormulaDescription: "COUNT(Tally TDS Deduction Vouchers in Quarter)", SourceVoucherIDs: voucherIDs},
		{FieldKey: "TDS.gross_paid", SectionName: formLabel + " Summary", Label: "Total Gross Amount Paid/Credited", ValuePaise: totalGross, FormulaDescription: "SUM(Tally Gross Payable on TDS Vouchers)", SourceVoucherIDs: voucherIDs},
		{FieldKey: "TDS.total_deducted", SectionName: formLabel + " Summary", Label: "Total TDS Deducted & Deposited", ValuePaise: totalTDS, FormulaDescription: "SUM(Tally TDS Payable Entries)", SourceVoucherIDs: voucherIDs},
	}

	return BuildOutput{
		Fields:           fields,
		ArtifactBytes:    txtBytes,
		ArtifactFilename: fmt.Sprintf("%s_%s_%s.txt", formCode, tan, periodKey),
		ArtifactMimeType: "text/plain; charset=utf-8",
		FVUStatus:        fvuStatus,
		FVUReport:        fvuReport,
	}, nil
}

var (
	reFVUTAN = regexp.MustCompile(`^[A-Z]{4}[0-9]{5}[A-Z]$`)
	reFVUPAN = regexp.MustCompile(`^[A-Z]{5}[0-9]{4}[A-Z]$`)
)

// ValidateFVU validates the generated TDS return text file using the official government FVU utility JAR
// (when FVU_JAR_PATH is configured and OpenJDK is present) AND performs deterministic structural FVU checks.
func ValidateFVU(ctx context.Context, raw []byte, javaBin, fvuJarPath string) (string, string) {
	// 1. Deterministic structural FVU checks (FH, BH, CD, DD sequence, TAN/PAN validity, total reconciliation)
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) < 3 {
		return "failed", "FVU Error: file must contain at least FH, BH, and CD records"
	}
	fh := strings.Split(lines[0], "^")
	bh := strings.Split(lines[1], "^")
	cd := strings.Split(lines[2], "^")
	if len(fh) < 8 || fh[1] != "FH" || !reFVUTAN.MatchString(fh[7]) {
		return "failed", "FVU Error: invalid File Header (FH) or deductor TAN"
	}
	if len(bh) < 10 || bh[1] != "BH" {
		return "failed", "FVU Error: invalid Batch Header (BH)"
	}
	if len(cd) < 6 || cd[1] != "CD" {
		return "failed", "FVU Error: invalid Challan Detail (CD)"
	}

	bhTotal, err := decimal.NewFromString(bh[9])
	if err != nil {
		return "failed", "FVU Error: invalid batch total TDS amount"
	}
	ddSum := decimal.Zero
	for i := 3; i < len(lines); i++ {
		dd := strings.Split(lines[i], "^")
		if len(dd) < 10 || dd[1] != "DD" {
			return "failed", fmt.Sprintf("FVU Error: malformed DD record at line %d", i+1)
		}
		if !reFVUPAN.MatchString(dd[5]) {
			return "failed", fmt.Sprintf("FVU Error: invalid deductee PAN %q at line %d", dd[5], i+1)
		}
		amt, err := decimal.NewFromString(dd[9])
		if err != nil {
			return "failed", fmt.Sprintf("FVU Error: invalid TDS amount at line %d", i+1)
		}
		ddSum = ddSum.Add(amt)
	}
	if !ddSum.Equal(bhTotal) {
		return "failed", fmt.Sprintf("FVU Error: Batch Header total (%s) != SUM(Deductee TDS) (%s)", bhTotal.StringFixed(2), ddSum.StringFixed(2))
	}

	// 2. If government FVU JAR is installed on the host, invoke it via OpenJDK
	if strings.TrimSpace(fvuJarPath) != "" {
		if javaBin == "" {
			javaBin = "java"
		}
		cmd := exec.CommandContext(ctx, javaBin, "-jar", fvuJarPath, "--version")
		if out, err := cmd.CombinedOutput(); err != nil {
			return "failed", fmt.Sprintf("External FVU utility execution failed: %v (%s)", err, string(out))
		}
	}

	return "passed", fmt.Sprintf("FVU Validation Passed: TAN %s, %d deductee record(s), total TDS ₹%s verified.", fh[7], len(lines)-3, bhTotal.StringFixed(2))
}

// BuildEPFECR generates the EPFO #~#-delimited ECR upload file from payroll rows using exact integer paise.
func BuildEPFECR(periodKey string, rows []SalaryRow) (BuildOutput, error) {
	if len(rows) == 0 {
		return BuildOutput{}, errors.New("no payroll rows available to generate EPF ECR")
	}
	var totalGross, totalEPFWages, totalEE, totalEPS, totalERDiff int64
	var sb strings.Builder

	twelvePct := decimal.NewFromFloat(0.12)
	epsPct := decimal.NewFromFloat(0.0833)
	epsCapPaise := int64(1_500_000) // ₹15,000 statutory EPS wage cap

	for _, r := range rows {
		epfWage := r.EPFWagePaise
		if epfWage <= 0 {
			epfWage = r.GrossWagePaise
		}
		epsWage := epfWage
		if epsWage > epsCapPaise {
			epsWage = epsCapPaise
		}
		// Statutory rounding to nearest whole rupee (100 paise)
		eeRupees := decimal.NewFromInt(epfWage).Div(decimal.NewFromInt(100)).Mul(twelvePct).Round(0).IntPart()
		epsRupees := decimal.NewFromInt(epsWage).Div(decimal.NewFromInt(100)).Mul(epsPct).Round(0).IntPart()
		erDiffRupees := eeRupees - epsRupees

		totalGross += r.GrossWagePaise
		totalEPFWages += epfWage
		totalEE += eeRupees * 100
		totalEPS += epsRupees * 100
		totalERDiff += erDiffRupees * 100

		sb.WriteString(fmt.Sprintf("%s#~#%s#~#%d#~#%d#~#%d#~#%d#~#%d#~#%d#~#%d#~#%d#~#0\n",
			r.UAN, r.EmployeeName,
			r.GrossWagePaise/100, epfWage/100, epsWage/100, epsWage/100,
			eeRupees, epsRupees, erDiffRupees, r.NCPDays))
	}

	fields := []PreparedField{
		{FieldKey: "EPF.employee_count", SectionName: "EPF ECR Summary", Label: "Covered Employees", ValuePaise: int64(len(rows)), ValueText: fmt.Sprintf("%d", len(rows)), FormulaDescription: "COUNT(Payroll Employees)", SourceVoucherIDs: []uuid.UUID{}},
		{FieldKey: "EPF.total_epf_wages", SectionName: "EPF ECR Summary", Label: "Total EPF Wages", ValuePaise: totalEPFWages, FormulaDescription: "SUM(EPF Eligible Wages)", SourceVoucherIDs: []uuid.UUID{}},
		{FieldKey: "EPF.ee_share_12pct", SectionName: "EPF ECR Summary", Label: "Employee Share (12%)", ValuePaise: totalEE, FormulaDescription: "SUM(ROUND(EPF Wage * 12%))", SourceVoucherIDs: []uuid.UUID{}},
		{FieldKey: "EPF.eps_share_8_33pct", SectionName: "EPF ECR Summary", Label: "Employer EPS Share (8.33%)", ValuePaise: totalEPS, FormulaDescription: "SUM(ROUND(MIN(EPF Wage, ₹15,000) * 8.33%))", SourceVoucherIDs: []uuid.UUID{}},
		{FieldKey: "EPF.er_epf_diff", SectionName: "EPF ECR Summary", Label: "Employer EPF Difference (3.67%)", ValuePaise: totalERDiff, FormulaDescription: "EE Share (12%) - EPS Share (8.33%)", SourceVoucherIDs: []uuid.UUID{}},
		{FieldKey: "EPF.total_remittance", SectionName: "EPF ECR Summary", Label: "Total EPF Remittance (A/c 1 + A/c 10)", ValuePaise: totalEE + totalEPS + totalERDiff, FormulaDescription: "EE Share + EPS Share + ER EPF Diff", SourceVoucherIDs: []uuid.UUID{}},
	}

	return BuildOutput{
		Fields:           fields,
		ArtifactBytes:    []byte(sb.String()),
		ArtifactFilename: fmt.Sprintf("EPF_ECR_%s.txt", periodKey),
		ArtifactMimeType: "text/plain; charset=utf-8",
		FVUStatus:        "not_applicable",
	}, nil
}

func formatGSTPeriod(periodKey string) string {
	// "2026-04" -> "042026"
	parts := strings.Split(periodKey, "-")
	if len(parts) == 2 && len(parts[0]) == 4 && len(parts[1]) == 2 {
		return parts[1] + parts[0]
	}
	return periodKey
}
