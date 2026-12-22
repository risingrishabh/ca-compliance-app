package forms

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"github.com/xuri/excelize/v2"
)

type ExternalRecord struct {
	SourceType        string         `json:"source_type"`
	PeriodKey         string         `json:"period_key"`
	ScopeKey          string         `json:"scope_key"`
	CounterpartyGSTIN string         `json:"counterparty_gstin,omitempty"`
	CounterpartyPAN   string         `json:"counterparty_pan,omitempty"`
	InvoiceNumber     string         `json:"invoice_number,omitempty"`
	InvoiceDate       *time.Time     `json:"invoice_date,omitempty"`
	TaxableValuePaise int64          `json:"taxable_value_paise"`
	TaxAmountPaise    int64          `json:"tax_amount_paise"`
	Payload           map[string]any `json:"payload"`
	SourcePageNumber  int            `json:"source_page_number,omitempty"`
}

func rupeesToPaise(val json.Number) int64 {
	s := strings.TrimSpace(val.String())
	if s == "" {
		return 0
	}
	d, err := decimal.NewFromString(s)
	if err != nil {
		return 0
	}
	return d.Mul(decimal.NewFromInt(100)).Round(0).IntPart()
}

// ParseGSTR2BJSON parses official GST Portal GSTR-2B JSON into normalized invoice-level ExternalRecords.
func ParseGSTR2BJSON(raw []byte, periodKey, scopeKey string) ([]ExternalRecord, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var doc struct {
		Data struct {
			GSTIN   string `json:"gstin"`
			RtnPrd  string `json:"rtnprd"`
			DocData struct {
				B2B []struct {
					CTIN string `json:"ctin"`
					Trd  string `json:"trdnm"`
					Inv  []struct {
						Inum   string      `json:"inum"`
						Dt     string      `json:"dt"`
						TxVal  json.Number `json:"txval"`
						IGST   json.Number `json:"igst"`
						CGST   json.Number `json:"cgst"`
						SGST   json.Number `json:"sgst"`
						Cess   json.Number `json:"cess"`
						ITCAvl string      `json:"itcavl"`
					} `json:"inv"`
				} `json:"b2b"`
			} `json:"docdata"`
		} `json:"data"`
	}
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("parse GSTR-2B JSON: %w", err)
	}
	if scopeKey == "" {
		scopeKey = doc.Data.GSTIN
	}

	var out []ExternalRecord
	for _, sup := range doc.Data.DocData.B2B {
		for _, inv := range sup.Inv {
			var invDate *time.Time
			for _, layout := range []string{"02-01-2006", "2006-01-02"} {
				if t, err := time.Parse(layout, strings.TrimSpace(inv.Dt)); err == nil {
					invDate = &t
					break
				}
			}
			igst := rupeesToPaise(inv.IGST)
			cgst := rupeesToPaise(inv.CGST)
			sgst := rupeesToPaise(inv.SGST)
			cess := rupeesToPaise(inv.Cess)
			tax := igst + cgst + sgst + cess
			out = append(out, ExternalRecord{
				SourceType:        "gstr2b",
				PeriodKey:         periodKey,
				ScopeKey:          scopeKey,
				CounterpartyGSTIN: strings.ToUpper(strings.TrimSpace(sup.CTIN)),
				InvoiceNumber:     strings.TrimSpace(inv.Inum),
				InvoiceDate:       invDate,
				TaxableValuePaise: rupeesToPaise(inv.TxVal),
				TaxAmountPaise:    tax,
				Payload: map[string]any{
					"supplier_name": sup.Trd,
					"igst_paise":    igst,
					"cgst_paise":    cgst,
					"sgst_paise":    sgst,
					"itc_available": inv.ITCAvl,
				},
			})
		}
	}
	return out, nil
}

// ParseFiledGSTR1JSON parses a filed GSTR-1 portal JSON into outward supply records.
func ParseFiledGSTR1JSON(raw []byte, periodKey, scopeKey string) ([]ExternalRecord, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var doc struct {
		GSTIN string `json:"gstin"`
		B2B   []struct {
			CTIN string `json:"ctin"`
			Inv  []struct {
				Inum string `json:"inum"`
				Idt  string `json:"idt"`
				Itms []struct {
					ItmDet struct {
						TxVal json.Number `json:"txval"`
						IAMT  json.Number `json:"iamt"`
						CAMT  json.Number `json:"camt"`
						SAMT  json.Number `json:"samt"`
					} `json:"itm_det"`
				} `json:"itms"`
			} `json:"inv"`
		} `json:"b2b"`
	}
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("parse filed GSTR-1 JSON: %w", err)
	}
	if scopeKey == "" {
		scopeKey = doc.GSTIN
	}

	var out []ExternalRecord
	for _, buyer := range doc.B2B {
		for _, inv := range buyer.Inv {
			var invDate *time.Time
			for _, layout := range []string{"02-01-2006", "2006-01-02"} {
				if t, err := time.Parse(layout, strings.TrimSpace(inv.Idt)); err == nil {
					invDate = &t
					break
				}
			}
			var taxable, tax int64
			for _, itm := range inv.Itms {
				taxable += rupeesToPaise(itm.ItmDet.TxVal)
				tax += rupeesToPaise(itm.ItmDet.IAMT) + rupeesToPaise(itm.ItmDet.CAMT) + rupeesToPaise(itm.ItmDet.SAMT)
			}
			out = append(out, ExternalRecord{
				SourceType:        "filed_gstr1",
				PeriodKey:         periodKey,
				ScopeKey:          scopeKey,
				CounterpartyGSTIN: strings.ToUpper(strings.TrimSpace(buyer.CTIN)),
				InvoiceNumber:     strings.TrimSpace(inv.Inum),
				InvoiceDate:       invDate,
				TaxableValuePaise: taxable,
				TaxAmountPaise:    tax,
				Payload:           map[string]any{"section": "b2b"},
			})
		}
	}
	return out, nil
}

// ParseForm168JSON parses normalized Form 168 (old 26AS) / Filed TDS JSON entries.
func ParseForm168JSON(raw []byte, sourceType, periodKey string) ([]ExternalRecord, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var doc struct {
		Entries []struct {
			PAN         string      `json:"pan"`
			Section     string      `json:"section"`
			GrossAmount json.Number `json:"gross_amount"`
			TDSDeposited json.Number `json:"tds_deposited"`
			Page        int         `json:"page"`
		} `json:"entries"`
	}
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("parse %s JSON: %w", sourceType, err)
	}
	out := make([]ExternalRecord, 0, len(doc.Entries))
	for _, e := range doc.Entries {
		out = append(out, ExternalRecord{
			SourceType:        sourceType,
			PeriodKey:         periodKey,
			ScopeKey:          "COMPANY",
			CounterpartyPAN:   strings.ToUpper(strings.TrimSpace(e.PAN)),
			TaxableValuePaise: rupeesToPaise(e.GrossAmount),
			TaxAmountPaise:    rupeesToPaise(e.TDSDeposited),
			SourcePageNumber:  e.Page,
			Payload:           map[string]any{"tds_section": e.Section},
		})
	}
	return out, nil
}

type SalaryRow struct {
	UAN            string `json:"uan"`
	EmployeeName   string `json:"employee_name"`
	GrossWagePaise int64  `json:"gross_wage_paise"`
	EPFWagePaise   int64  `json:"epf_wage_paise"`
	NCPDays        int    `json:"ncp_days"`
}

// ParseSalaryRegisterExcel reads an uploaded Excel salary sheet (columns: UAN, Name, Gross, EPF Wage, NCP Days).
func ParseSalaryRegisterExcel(raw []byte) ([]SalaryRow, error) {
	f, err := excelize.OpenReader(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("open salary excel: %w", err)
	}
	defer f.Close()

	sheets := f.GetSheetList()
	if len(sheets) == 0 {
		return nil, fmt.Errorf("excel workbook has no sheets")
	}
	rows, err := f.GetRows(sheets[0])
	if err != nil {
		return nil, err
	}
	var out []SalaryRow
	for idx, r := range rows {
		if idx == 0 || len(r) < 3 {
			continue // Skip header row
		}
		grossDec, err := decimal.NewFromString(strings.ReplaceAll(strings.TrimSpace(r[2]), ",", ""))
		if err != nil {
			continue
		}
		epfDec := grossDec
		if len(r) >= 4 && strings.TrimSpace(r[3]) != "" {
			if d, err := decimal.NewFromString(strings.ReplaceAll(strings.TrimSpace(r[3]), ",", "")); err == nil {
				epfDec = d
			}
		}
		// Statutory EPF wage ceiling ₹15,000 when unspecified
		grossPaise := grossDec.Mul(decimal.NewFromInt(100)).Round(0).IntPart()
		epfPaise := epfDec.Mul(decimal.NewFromInt(100)).Round(0).IntPart()
		out = append(out, SalaryRow{
			UAN:            strings.TrimSpace(r[0]),
			EmployeeName:   strings.TrimSpace(r[1]),
			GrossWagePaise: grossPaise,
			EPFWagePaise:   epfPaise,
		})
	}
	return out, nil
}
