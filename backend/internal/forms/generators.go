package forms

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/xuri/excelize/v2"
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
	VoucherID       uuid.UUID
	VoucherNumber   string
	VoucherType     string
	VoucherDate     time.Time
	PartyGSTIN      string
	PartyPAN        string
	InvoiceNumber   string
	TaxablePaise    int64
	IGSTPaise       int64
	CGSTPaise       int64
	SGSTPaise       int64
	TDSPaise        int64
	TDSSection      string
	ChallanBSR      string
	ChallanSerial   string
	HSNCode         string
	GSTRateBps      int
	IsExport        bool
	IsExempt        bool
	IsRCM           bool
	BlockedITCPaise int64
}

type GSTR3BSupplemental struct {
	RCMTaxablePaise    int64
	RCMTaxPaise        int64
	BlockedITCPaise    int64
	ExemptOutwardPaise int64
	ExemptInwardPaise  int64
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

// BuildGSTR1 deterministically generates GST Portal GSTR-1 JSON (B2B, B2CS, CDNR, CDNUR, EXP, HSN, Doc Issue)
// and cell-level provenance from Tally sales & credit note vouchers.
func BuildGSTR1(gstin, periodKey string, sales []VoucherFact) (BuildOutput, error) {
	type invItem struct {
		Num    int `json:"num"`
		ItmDet struct {
			Rt    json.Number `json:"rt"`
			TxVal json.Number `json:"txval"`
			IAMT  json.Number `json:"iamt"`
			CAMT  json.Number `json:"camt"`
			SAMT  json.Number `json:"samt"`
		} `json:"itm_det"`
	}
	type b2bInv struct {
		Inum string      `json:"inum"`
		Idt  string      `json:"idt"`
		Val  json.Number `json:"val"`
		Itms []invItem   `json:"itms"`
	}
	type b2bGroup struct {
		CTIN string   `json:"ctin"`
		Inv  []b2bInv `json:"inv"`
	}
	type cdnNote struct {
		NtNum  string      `json:"nt_num"`
		NtDt   string      `json:"nt_dt"`
		NtTy   string      `json:"ntty"`
		Val    json.Number `json:"val"`
		TxVal  json.Number `json:"txval"`
		IAMT   json.Number `json:"iamt"`
		CAMT   json.Number `json:"camt"`
		SAMT   json.Number `json:"samt"`
	}
	type cdnrGroup struct {
		CTIN string    `json:"ctin"`
		Nt   []cdnNote `json:"nt"`
	}
	type expInv struct {
		Inum  string      `json:"inum"`
		Idt   string      `json:"idt"`
		Val   json.Number `json:"val"`
		TxVal json.Number `json:"txval"`
		IAMT  json.Number `json:"iamt"`
	}
	type hsnAgg struct {
		hsn     string
		rateBps int
		taxable int64
		igst    int64
		cgst    int64
		sgst    int64
		count   int
	}

	byBuyer := make(map[string][]b2bInv)
	byCDNR := make(map[string][]cdnNote)
	var cdnurList []cdnNote
	var expList []expInv
	hsnMap := make(map[string]*hsnAgg)

	var b2bTaxable, b2csTaxable, cdnrTaxable, cdnurTaxable, expTaxable, igst, cgst, sgst int64
	var b2bIDs, b2csIDs, cdnIDs, expIDs, allIDs []uuid.UUID
	var invNumbers []string

	for _, v := range sales {
		allIDs = append(allIDs, v.VoucherID)
		igst += v.IGSTPaise
		cgst += v.CGSTPaise
		sgst += v.SGSTPaise
		if v.InvoiceNumber != "" {
			invNumbers = append(invNumbers, v.InvoiceNumber)
		}

		// HSN aggregation
		hsnKey := v.HSNCode
		if hsnKey == "" {
			hsnKey = "998314"
		}
		rateBps := v.GSTRateBps
		if rateBps == 0 && v.TaxablePaise != 0 {
			taxAbs := absInt64(v.IGSTPaise + v.CGSTPaise + v.SGSTPaise)
			txAbs := absInt64(v.TaxablePaise)
			if txAbs > 0 {
				rateBps = int(decimal.NewFromInt(taxAbs).Mul(decimal.NewFromInt(10000)).Div(decimal.NewFromInt(txAbs)).Round(0).IntPart())
			}
		}
		hKey := fmt.Sprintf("%s@%d", hsnKey, rateBps)
		agg, ok := hsnMap[hKey]
		if !ok {
			agg = &hsnAgg{hsn: hsnKey, rateBps: rateBps}
			hsnMap[hKey] = agg
		}
		agg.taxable += v.TaxablePaise
		agg.igst += v.IGSTPaise
		agg.cgst += v.CGSTPaise
		agg.sgst += v.SGSTPaise
		agg.count++

		isCreditNote := strings.EqualFold(v.VoucherType, "Credit Note")
		if isCreditNote {
			cdnIDs = append(cdnIDs, v.VoucherID)
			note := cdnNote{
				NtNum: v.InvoiceNumber,
				NtDt:  v.VoucherDate.Format("02-01-2006"),
				NtTy:  "C",
				Val:   paiseToRupeesFloatString(absInt64(v.TaxablePaise + v.IGSTPaise + v.CGSTPaise + v.SGSTPaise)),
				TxVal: paiseToRupeesFloatString(absInt64(v.TaxablePaise)),
				IAMT:  paiseToRupeesFloatString(absInt64(v.IGSTPaise)),
				CAMT:  paiseToRupeesFloatString(absInt64(v.CGSTPaise)),
				SAMT:  paiseToRupeesFloatString(absInt64(v.SGSTPaise)),
			}
			if len(v.PartyGSTIN) == 15 {
				cdnrTaxable += v.TaxablePaise // negative
				byCDNR[v.PartyGSTIN] = append(byCDNR[v.PartyGSTIN], note)
			} else {
				cdnurTaxable += v.TaxablePaise
				cdnurList = append(cdnurList, note)
			}
			continue
		}

		if v.IsExport {
			expTaxable += v.TaxablePaise
			expIDs = append(expIDs, v.VoucherID)
			expList = append(expList, expInv{
				Inum:  v.InvoiceNumber,
				Idt:   v.VoucherDate.Format("02-01-2006"),
				Val:   paiseToRupeesFloatString(v.TaxablePaise + v.IGSTPaise),
				TxVal: paiseToRupeesFloatString(v.TaxablePaise),
				IAMT:  paiseToRupeesFloatString(v.IGSTPaise),
			})
			continue
		}

		if len(v.PartyGSTIN) == 15 {
			b2bTaxable += v.TaxablePaise
			b2bIDs = append(b2bIDs, v.VoucherID)
			var itm invItem
			itm.Num = 1
			itm.ItmDet.Rt = json.Number(decimal.NewFromInt(int64(rateBps)).Div(decimal.NewFromInt(100)).StringFixed(2))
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

	var cdnrCtins []string
	for k := range byCDNR {
		cdnrCtins = append(cdnrCtins, k)
	}
	sort.Strings(cdnrCtins)
	cdnrList := make([]cdnrGroup, 0, len(cdnrCtins))
	for _, ctin := range cdnrCtins {
		cdnrList = append(cdnrList, cdnrGroup{CTIN: ctin, Nt: byCDNR[ctin]})
	}

	var hsnKeys []string
	for k := range hsnMap {
		hsnKeys = append(hsnKeys, k)
	}
	sort.Strings(hsnKeys)
	hsnData := make([]map[string]any, 0, len(hsnKeys))
	for idx, k := range hsnKeys {
		a := hsnMap[k]
		hsnData = append(hsnData, map[string]any{
			"num":     idx + 1,
			"hsn_sc":  a.hsn,
			"rt":      json.Number(decimal.NewFromInt(int64(a.rateBps)).Div(decimal.NewFromInt(100)).StringFixed(2)),
			"txval":   paiseToRupeesFloatString(a.taxable),
			"iamt":    paiseToRupeesFloatString(a.igst),
			"camt":    paiseToRupeesFloatString(a.cgst),
			"samt":    paiseToRupeesFloatString(a.sgst),
			"qty":     a.count,
		})
	}

	sort.Strings(invNumbers)
	docFrom, docTo := "", ""
	if len(invNumbers) > 0 {
		docFrom = invNumbers[0]
		docTo = invNumbers[len(invNumbers)-1]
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
		"cdnr":  cdnrList,
		"cdnur": cdnurList,
		"exp":   expList,
		"hsn": map[string]any{
			"data": hsnData,
		},
		"doc_issue": map[string]any{
			"doc_det": []map[string]any{
				{
					"doc_num": 1,
					"docs": []map[string]any{
						{
							"num":    1,
							"from":   docFrom,
							"to":     docTo,
							"totnum": len(invNumbers),
							"cancel": 0,
							"net_issue": len(invNumbers),
						},
					},
				},
			},
		},
	}
	rawJSON, err := json.MarshalIndent(portalDoc, "", "  ")
	if err != nil {
		return BuildOutput{}, err
	}

	totalTurnover := b2bTaxable + b2csTaxable + expTaxable + cdnrTaxable + cdnurTaxable
	totalTax := igst + cgst + sgst
	fields := []PreparedField{
		{FieldKey: "GSTR1.4A.b2b_taxable", SectionName: "Table 4A — B2B Supplies", Label: "B2B Taxable Value", ValuePaise: b2bTaxable, FormulaDescription: "SUM(Tally Sales Vouchers with 15-char Party GSTIN)", SourceVoucherIDs: b2bIDs},
		{FieldKey: "GSTR1.6A.exp_taxable", SectionName: "Table 6A — Export Supplies", Label: "Export Supplies Taxable Value", ValuePaise: expTaxable, FormulaDescription: "SUM(Tally Export Sales Vouchers)", SourceVoucherIDs: expIDs},
		{FieldKey: "GSTR1.7.b2cs_taxable", SectionName: "Table 7 — B2CS Supplies", Label: "B2CS Taxable Value", ValuePaise: b2csTaxable, FormulaDescription: "SUM(Tally Unregistered Sales Vouchers)", SourceVoucherIDs: b2csIDs},
		{FieldKey: "GSTR1.9B.cdn_taxable", SectionName: "Table 9B — Credit/Debit Notes", Label: "Net Credit/Debit Notes (CDNR + CDNUR)", ValuePaise: cdnrTaxable + cdnurTaxable, FormulaDescription: "SUM(Tally Credit Notes)", SourceVoucherIDs: cdnIDs},
		{FieldKey: "GSTR1.12.hsn_rows", SectionName: "Table 12 — HSN Summary", Label: "Distinct HSN/Rate Buckets", ValuePaise: int64(len(hsnData)), ValueText: fmt.Sprintf("%d HSN groups", len(hsnData)), FormulaDescription: "GROUP BY (HSN Code, GST Rate)", SourceVoucherIDs: allIDs},
		{FieldKey: "GSTR1.13.doc_issued", SectionName: "Table 13 — Documents Issued", Label: "Total Invoices Issued", ValuePaise: int64(len(invNumbers)), ValueText: fmt.Sprintf("%d (%s to %s)", len(invNumbers), docFrom, docTo), FormulaDescription: "COUNT(Active Sales & Credit Note Vouchers)", SourceVoucherIDs: allIDs},
		{FieldKey: "GSTR1.total_turnover", SectionName: "Summary", Label: "Total Outward Taxable Turnover", ValuePaise: totalTurnover, FormulaDescription: "B2B + B2CS + Exports + Net Credit Notes", SourceVoucherIDs: allIDs},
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

type GSTR1ComparisonResult struct {
	OurTaxablePaise      int64  `json:"our_taxable_paise"`
	TallyTaxablePaise    int64  `json:"tally_taxable_paise"`
	TaxableDiffPaise     int64  `json:"taxable_diff_paise"`
	OurTaxPaise          int64  `json:"our_tax_paise"`
	TallyTaxPaise        int64  `json:"tally_tax_paise"`
	TaxDiffPaise         int64  `json:"tax_diff_paise"`
	Matches              bool   `json:"matches"`
	Summary              string `json:"summary"`
}

// CompareWithTallyGSTR1 compares our generated GSTR-1 JSON against Tally's built-in GSTR-1 JSON export.
func CompareWithTallyGSTR1(ourJSON, tallyJSON []byte) (GSTR1ComparisonResult, error) {
	ourRecs, err := ParseFiledGSTR1JSON(ourJSON, "", "")
	if err != nil {
		return GSTR1ComparisonResult{}, fmt.Errorf("parse our gstr1: %w", err)
	}
	tallyRecs, err := ParseFiledGSTR1JSON(tallyJSON, "", "")
	if err != nil {
		return GSTR1ComparisonResult{}, fmt.Errorf("parse tally gstr1 export: %w", err)
	}
	var res GSTR1ComparisonResult
	for _, r := range ourRecs {
		res.OurTaxablePaise += r.TaxableValuePaise
		res.OurTaxPaise += r.TaxAmountPaise
	}
	for _, r := range tallyRecs {
		res.TallyTaxablePaise += r.TaxableValuePaise
		res.TallyTaxPaise += r.TaxAmountPaise
	}
	res.TaxableDiffPaise = res.OurTaxablePaise - res.TallyTaxablePaise
	res.TaxDiffPaise = res.OurTaxPaise - res.TallyTaxPaise
	res.Matches = absInt64(res.TaxableDiffPaise) <= 100 && absInt64(res.TaxDiffPaise) <= 100
	if res.Matches {
		res.Summary = "App GSTR-1 matches TallyPrime built-in GSTR-1 export within ₹1.00 rounding tolerance."
	} else {
		res.Summary = fmt.Sprintf("App GSTR-1 differs from TallyPrime export by ₹%s taxable and ₹%s tax.",
			paiseToRupeesFloatString(absInt64(res.TaxableDiffPaise)),
			paiseToRupeesFloatString(absInt64(res.TaxDiffPaise)))
	}
	return res, nil
}

// BuildGSTR3B deterministically generates GST Portal GSTR-3B JSON combining Tally outward tax,
// RCM inward supplies (Table 3.1d), GSTR-2B eligible ITC (Table 4A), Section 17(5) blocked ITC (Table 4B),
// exempt supplies (Table 5), and carried-forward tax liability shortfall.
func BuildGSTR3B(gstin, periodKey string, sales []VoucherFact, gstr2bITCPaise, priorShortfallPaise int64, supp ...GSTR3BSupplemental) (BuildOutput, error) {
	var extra GSTR3BSupplemental
	if len(supp) > 0 {
		extra = supp[0]
	}

	var outwardTaxable, exemptOutward, igst, cgst, sgst int64
	var saleIDs []uuid.UUID
	for _, v := range sales {
		if v.IsExempt {
			exemptOutward += v.TaxablePaise
		} else {
			outwardTaxable += v.TaxablePaise
		}
		igst += v.IGSTPaise
		cgst += v.CGSTPaise
		sgst += v.SGSTPaise
		saleIDs = append(saleIDs, v.VoucherID)
	}
	exemptOutward += extra.ExemptOutwardPaise
	totalOutwardTax := igst + cgst + sgst
	netEligibleITC := gstr2bITCPaise - extra.BlockedITCPaise
	if netEligibleITC < 0 {
		netEligibleITC = 0
	}
	// RCM tax is payable in cash under GST law; outward tax is offset by net eligible ITC
	netOutwardAfterITC := totalOutwardTax - netEligibleITC
	if netOutwardAfterITC < 0 {
		netOutwardAfterITC = 0
	}
	netCashPayable := netOutwardAfterITC + extra.RCMTaxPaise + priorShortfallPaise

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
			"osup_nil_exmp": map[string]any{
				"txval": paiseToRupeesFloatString(exemptOutward),
			},
			"isup_rev": map[string]any{
				"txval": paiseToRupeesFloatString(extra.RCMTaxablePaise),
				"iamt":  paiseToRupeesFloatString(extra.RCMTaxPaise),
			},
		},
		"itc_elg": map[string]any{
			"itc_avl": []map[string]any{
				{"ty": "OTH", "total": paiseToRupeesFloatString(gstr2bITCPaise)},
			},
			"itc_rev": []map[string]any{
				{"ty": "RUL", "desc": "Sec 17(5) Blocked / Ineligible ITC", "total": paiseToRupeesFloatString(extra.BlockedITCPaise)},
			},
			"itc_net": map[string]any{
				"total_eligible_itc": paiseToRupeesFloatString(netEligibleITC),
			},
		},
		"inward_sup": map[string]any{
			"isup_details": []map[string]any{
				{"ty": "GST", "intra": paiseToRupeesFloatString(extra.ExemptInwardPaise)},
			},
		},
		"tx_pmt": map[string]any{
			"rcm_cash_payable": paiseToRupeesFloatString(extra.RCMTaxPaise),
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
		{FieldKey: "GSTR3B.3_1_c.exempt", SectionName: "Table 3.1(c) — Nil/Exempt Outward", Label: "Nil Rated & Exempt Outward Supplies", ValuePaise: exemptOutward, FormulaDescription: "SUM(Exempt Sales Vouchers)", SourceVoucherIDs: saleIDs},
		{FieldKey: "GSTR3B.3_1_d.rcm_tax", SectionName: "Table 3.1(d) — Inward RCM", Label: "Reverse Charge (RCM) Tax Liability", ValuePaise: extra.RCMTaxPaise, FormulaDescription: "SUM(Tally RCM Purchase/Journal Tax Entries)", SourceVoucherIDs: []uuid.UUID{}},
		{FieldKey: "GSTR3B.4_A_5.eligible_itc", SectionName: "Table 4(A) — Eligible ITC", Label: "Gross ITC Available (per GSTR-2B)", ValuePaise: gstr2bITCPaise, FormulaDescription: "SUM(GSTR-2B Eligible ITC)", SourceVoucherIDs: []uuid.UUID{}},
		{FieldKey: "GSTR3B.4_B_2.blocked_itc", SectionName: "Table 4(B) — Reversals & Sec 17(5)", Label: "Blocked / Reversed ITC (Sec 17(5))", ValuePaise: extra.BlockedITCPaise, FormulaDescription: "SUM(Ineligible/Blocked ITC entries)", SourceVoucherIDs: []uuid.UUID{}},
		{FieldKey: "GSTR3B.4_C.net_itc", SectionName: "Table 4(C) — Net ITC Available", Label: "Net Eligible ITC (4A - 4B)", ValuePaise: netEligibleITC, FormulaDescription: "MAX(0, Table 4(A) - Table 4(B))", SourceVoucherIDs: []uuid.UUID{}},
		{FieldKey: "GSTR3B.5.exempt_inward", SectionName: "Table 5 — Exempt Inward Supplies", Label: "Exempt / Non-GST Inward Supplies", ValuePaise: extra.ExemptInwardPaise, FormulaDescription: "SUM(Exempt Purchase Vouchers)", SourceVoucherIDs: []uuid.UUID{}},
		{FieldKey: "GSTR3B.6.prior_shortfall", SectionName: "Table 6 — Tax Payment", Label: "Carried-Forward Shortfall", ValuePaise: priorShortfallPaise, FormulaDescription: "Prior period tax_liability_ledger.closing_outstanding_paise", SourceVoucherIDs: []uuid.UUID{}},
		{FieldKey: "GSTR3B.6.net_cash_payable", SectionName: "Table 6 — Tax Payment", Label: "Net Cash Tax Payable", ValuePaise: netCashPayable, FormulaDescription: "MAX(0, Table 3.1(a) Tax - Net ITC) + RCM Tax + Prior Shortfall", SourceVoucherIDs: saleIDs},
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

// ValidateFVU validates the generated TDS return text file using deterministic structural FVU checks
// AND invokes the official Protean/NSDL FVU JAR in headless CLI mode when FVU_JAR_PATH is configured.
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

	// 2. If official government FVU JAR is configured on host, invoke it with Protean CLI arguments:
	// java -jar TDS_FVU_standalone.jar <input.txt> <error.html> <output.fvu> 0 <version>
	if strings.TrimSpace(fvuJarPath) != "" {
		if javaBin == "" {
			javaBin = "java"
		}
		tmpDir, err := os.MkdirTemp("", "caapp-fvu-*")
		if err != nil {
			return "failed", fmt.Sprintf("FVU temp dir creation failed: %v", err)
		}
		defer os.RemoveAll(tmpDir)

		inFile := filepath.Join(tmpDir, "return.txt")
		errFile := filepath.Join(tmpDir, "fvu_err.html")
		outFile := filepath.Join(tmpDir, "return.fvu")
		if err := os.WriteFile(inFile, raw, 0o600); err != nil {
			return "failed", fmt.Sprintf("write FVU input failed: %v", err)
		}

		cmd := exec.CommandContext(ctx, javaBin, "-jar", fvuJarPath, inFile, errFile, outFile, "0", "8.9")
		out, runErr := cmd.CombinedOutput()
		if runErr != nil {
			errBody, _ := os.ReadFile(errFile)
			detail := strings.TrimSpace(string(out))
			if len(errBody) > 0 {
				detail = detail + " | " + string(errBody)
			}
			return "failed", fmt.Sprintf("External FVU utility validation failed: %v (%s)", runErr, detail)
		}
		if errBody, readErr := os.ReadFile(errFile); readErr == nil && len(bytes.TrimSpace(errBody)) > 0 {
			return "failed", fmt.Sprintf("External FVU reported errors: %s", string(errBody))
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

// BuildESICExcel generates the official ESIC Monthly Contribution Excel (.xlsx) upload sheet.
// Statutory rules: covers employees with monthly gross wages <= ₹21,000;
// Employee share = 0.75% (rounded up to next whole rupee); Employer share = 3.25% (rounded up to next whole rupee).
func BuildESICExcel(periodKey string, rows []SalaryRow) (BuildOutput, error) {
	if len(rows) == 0 {
		return BuildOutput{}, errors.New("no payroll rows available to generate ESIC return")
	}

	const esicWageCeilingPaise int64 = 2_100_000 // ₹21,000
	eeRate := decimal.NewFromFloat(0.0075)
	erRate := decimal.NewFromFloat(0.0325)

	wb := excelize.NewFile()
	defer wb.Close()
	sheet := wb.GetSheetName(0)
	_ = wb.SetSheetName(sheet, "ESIC_Contribution")
	sheet = "ESIC_Contribution"

	headers := []string{"IP Number", "IP Name", "No of Days Worked", "Total Monthly Wages (INR)", "Reason Code", "Last Working Day"}
	for idx, h := range headers {
		cell, _ := excelize.CoordinatesToCellName(idx+1, 1)
		_ = wb.SetCellValue(sheet, cell, h)
	}

	var coveredCount int64
	var totalWagesPaise, totalEEPaise, totalERPaise int64
	rowIdx := 2

	for _, r := range rows {
		if r.GrossWagePaise > esicWageCeilingPaise || r.GrossWagePaise <= 0 {
			continue
		}
		coveredCount++
		wagesRupees := decimal.NewFromInt(r.GrossWagePaise).Div(decimal.NewFromInt(100))
		eeRupees := wagesRupees.Mul(eeRate).Ceil().IntPart()
		erRupees := wagesRupees.Mul(erRate).Ceil().IntPart()

		totalWagesPaise += r.GrossWagePaise
		totalEEPaise += eeRupees * 100
		totalERPaise += erRupees * 100

		ipNum := r.ESICIPNumber
		if ipNum == "" {
			ipNum = r.UAN
		}
		daysWorked := r.DaysWorked
		if daysWorked == 0 {
			daysWorked = 30 - r.NCPDays
			if daysWorked < 0 {
				daysWorked = 0
			}
		}

		vals := []any{ipNum, r.EmployeeName, daysWorked, wagesRupees.Round(0).IntPart(), 0, ""}
		for cIdx, v := range vals {
			cell, _ := excelize.CoordinatesToCellName(cIdx+1, rowIdx)
			_ = wb.SetCellValue(sheet, cell, v)
		}
		rowIdx++
	}

	var buf bytes.Buffer
	if err := wb.Write(&buf); err != nil {
		return BuildOutput{}, fmt.Errorf("write ESIC excel: %w", err)
	}

	fields := []PreparedField{
		{FieldKey: "ESIC.covered_employees", SectionName: "ESIC Monthly Return", Label: "ESIC Covered Employees (Gross <= ₹21,000)", ValuePaise: coveredCount, ValueText: fmt.Sprintf("%d", coveredCount), FormulaDescription: "COUNT(Employees with Gross Wages <= ₹21,000)", SourceVoucherIDs: []uuid.UUID{}},
		{FieldKey: "ESIC.total_wages", SectionName: "ESIC Monthly Return", Label: "Total ESIC Covered Wages", ValuePaise: totalWagesPaise, FormulaDescription: "SUM(Covered Monthly Gross Wages)", SourceVoucherIDs: []uuid.UUID{}},
		{FieldKey: "ESIC.ee_share_0_75pct", SectionName: "ESIC Monthly Return", Label: "Employee Contribution (0.75%)", ValuePaise: totalEEPaise, FormulaDescription: "SUM(CEIL(Gross Wage * 0.75%))", SourceVoucherIDs: []uuid.UUID{}},
		{FieldKey: "ESIC.er_share_3_25pct", SectionName: "ESIC Monthly Return", Label: "Employer Contribution (3.25%)", ValuePaise: totalERPaise, FormulaDescription: "SUM(CEIL(Gross Wage * 3.25%))", SourceVoucherIDs: []uuid.UUID{}},
		{FieldKey: "ESIC.total_challan", SectionName: "ESIC Monthly Return", Label: "Total ESIC Challan Payable (4.00%)", ValuePaise: totalEEPaise + totalERPaise, FormulaDescription: "Employee Share (0.75%) + Employer Share (3.25%)", SourceVoucherIDs: []uuid.UUID{}},
	}

	return BuildOutput{
		Fields:           fields,
		ArtifactBytes:    buf.Bytes(),
		ArtifactFilename: fmt.Sprintf("ESIC_Return_%s.xlsx", periodKey),
		ArtifactMimeType: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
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

func absInt64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}
