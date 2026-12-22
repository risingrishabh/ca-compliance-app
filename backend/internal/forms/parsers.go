package forms

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/ledongthuc/pdf"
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
	ESICIPNumber   string `json:"esic_ip_number,omitempty"`
	EmployeeName   string `json:"employee_name"`
	GrossWagePaise int64  `json:"gross_wage_paise"`
	EPFWagePaise   int64  `json:"epf_wage_paise"`
	DaysWorked     int    `json:"days_worked,omitempty"`
	NCPDays        int    `json:"ncp_days"`
}

// ParseSalaryRegisterExcel reads an uploaded Excel salary sheet (columns: UAN, Name, Gross, EPF Wage, NCP Days, ESIC IP).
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
		ncp := 0
		if len(r) >= 5 && strings.TrimSpace(r[4]) != "" {
			if d, err := decimal.NewFromString(strings.TrimSpace(r[4])); err == nil {
				ncp = int(d.IntPart())
			}
		}
		esicIP := ""
		if len(r) >= 6 {
			esicIP = strings.TrimSpace(r[5])
		}
		grossPaise := grossDec.Mul(decimal.NewFromInt(100)).Round(0).IntPart()
		epfPaise := epfDec.Mul(decimal.NewFromInt(100)).Round(0).IntPart()
		daysWorked := 30 - ncp
		if daysWorked < 0 {
			daysWorked = 0
		}
		out = append(out, SalaryRow{
			UAN:            strings.TrimSpace(r[0]),
			ESICIPNumber:   esicIP,
			EmployeeName:   strings.TrimSpace(r[1]),
			GrossWagePaise: grossPaise,
			EPFWagePaise:   epfPaise,
			DaysWorked:     daysWorked,
			NCPDays:        ncp,
		})
	}
	return out, nil
}

type PDFPage struct {
	Number int
	Text   string
	ViaOCR bool
}

// ExtractPDFPages extracts text page-by-page from a PDF byte slice using pure-Go ledongthuc/pdf,
// falling back to pdftotext and tesseract OCR (via pdftoppm) when the PDF is a scanned image.
func ExtractPDFPages(ctx context.Context, raw []byte) ([]PDFPage, error) {
	if !bytes.HasPrefix(bytes.TrimSpace(raw), []byte("%PDF-")) {
		return nil, fmt.Errorf("input is not a valid PDF document")
	}

	var pages []PDFPage
	if reader, err := pdf.NewReader(bytes.NewReader(raw), int64(len(raw))); err == nil {
		numPages := reader.NumPage()
		for i := 1; i <= numPages; i++ {
			p := reader.Page(i)
			if p.V.IsNull() {
				continue
			}
			txt, err := p.GetPlainText(nil)
			if err != nil {
				txt = ""
			}
			pages = append(pages, PDFPage{Number: i, Text: strings.TrimSpace(txt)})
		}
	}

	hasText := false
	for _, p := range pages {
		if len(strings.TrimSpace(p.Text)) > 10 {
			hasText = true
			break
		}
	}
	if hasText {
		return pages, nil
	}

	// Fallback 1: pdftotext CLI if installed on host
	if pdftotextPath, err := exec.LookPath("pdftotext"); err == nil {
		tmpDir, mkErr := os.MkdirTemp("", "caapp-pdf-*")
		if mkErr == nil {
			defer os.RemoveAll(tmpDir)
			pdfFile := filepath.Join(tmpDir, "doc.pdf")
			if writeErr := os.WriteFile(pdfFile, raw, 0o600); writeErr == nil {
				if out, runErr := exec.CommandContext(ctx, pdftotextPath, pdfFile, "-").Output(); runErr == nil {
					chunks := strings.Split(string(out), "\f")
					pages = nil
					for idx, c := range chunks {
						if trimmed := strings.TrimSpace(c); trimmed != "" {
							pages = append(pages, PDFPage{Number: idx + 1, Text: trimmed})
							hasText = true
						}
					}
					if hasText {
						return pages, nil
					}
				}
			}
		}
	}

	// Fallback 2: Tesseract OCR on rendered PDF pages (pdftoppm + tesseract) for scanned PDFs
	if tessPath, err := exec.LookPath("tesseract"); err == nil {
		if ppmPath, err2 := exec.LookPath("pdftoppm"); err2 == nil {
			tmpDir, mkErr := os.MkdirTemp("", "caapp-ocr-*")
			if mkErr == nil {
				defer os.RemoveAll(tmpDir)
				pdfFile := filepath.Join(tmpDir, "scan.pdf")
				if writeErr := os.WriteFile(pdfFile, raw, 0o600); writeErr == nil {
					prefix := filepath.Join(tmpDir, "page")
					if err := exec.CommandContext(ctx, ppmPath, "-png", "-r", "200", pdfFile, prefix).Run(); err == nil {
						matches, _ := filepath.Glob(prefix + "-*.png")
						pages = nil
						for idx, img := range matches {
							if out, runErr := exec.CommandContext(ctx, tessPath, img, "stdout", "--psm", "6").Output(); runErr == nil {
								pages = append(pages, PDFPage{
									Number: idx + 1,
									Text:   strings.TrimSpace(string(out)),
									ViaOCR: true,
								})
							}
						}
						if len(pages) > 0 {
							return pages, nil
						}
					}
				}
			}
		}
	}

	if len(pages) > 0 {
		return pages, nil
	}
	return nil, fmt.Errorf("could not extract text from PDF (scanned image without OCR binary installed)")
}

var (
	rePDFPANLine     = regexp.MustCompile(`([A-Z]{5}[0-9]{4}[A-Z])\s+(?:Sec(?:tion)?\.?\s*)?(19[2-9][A-Z]?|206C)\s+(?:₹|Rs\.?|INR)?\s*([0-9,]+(?:\.[0-9]{1,2})?)\s+(?:₹|Rs\.?|INR)?\s*([0-9,]+(?:\.[0-9]{1,2})?)`)
	reAnnualTurnover = regexp.MustCompile(`(?i)(?:total\s+turnover|gross\s+turnover|revenue\s+from\s+operations|gross\s+receipts)[^0-9]{0,30}([0-9,]+(?:\.[0-9]{1,2})?)`)
	reAnnualProfit   = regexp.MustCompile(`(?i)(?:net\s+profit|book\s+profit|total\s+income)[^0-9]{0,30}([0-9,]+(?:\.[0-9]{1,2})?)`)
	reAnnualTax      = regexp.MustCompile(`(?i)(?:total\s+tax\s+payable|tax\s+payable|mat\s+liability)[^0-9]{0,30}([0-9,]+(?:\.[0-9]{1,2})?)`)
)

func parseCurrencyPaise(raw string) int64 {
	cleaned := strings.ReplaceAll(strings.TrimSpace(raw), ",", "")
	d, err := decimal.NewFromString(cleaned)
	if err != nil {
		return 0
	}
	return d.Mul(decimal.NewFromInt(100)).Round(0).IntPart()
}

// ParseForm168PDF parses Form 168 (old 26AS), AIS, or Filed TDS PDFs into ExternalRecords with page citations.
func ParseForm168PDF(ctx context.Context, raw []byte, sourceType, periodKey string) ([]ExternalRecord, error) {
	pages, err := ExtractPDFPages(ctx, raw)
	if err != nil {
		return nil, fmt.Errorf("parse %s PDF: %w", sourceType, err)
	}
	var out []ExternalRecord
	for _, p := range pages {
		matches := rePDFPANLine.FindAllStringSubmatch(p.Text, -1)
		for _, m := range matches {
			out = append(out, ExternalRecord{
				SourceType:        sourceType,
				PeriodKey:         periodKey,
				ScopeKey:          "COMPANY",
				CounterpartyPAN:   m[1],
				TaxableValuePaise: parseCurrencyPaise(m[3]),
				TaxAmountPaise:    parseCurrencyPaise(m[4]),
				SourcePageNumber:  p.Number,
				Payload: map[string]any{
					"tds_section": m[2],
					"via_ocr":     p.ViaOCR,
				},
			})
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no structured PAN/section/amount rows found in %s PDF", sourceType)
	}
	return out, nil
}

// ParseAnnualReturnDocument parses uploaded Form 26/3CD, Form 66/29B, or ITR-6 (JSON or PDF) for TB-vs-Annual reconciliation.
func ParseAnnualReturnDocument(ctx context.Context, raw []byte, sourceType, periodKey string) ([]ExternalRecord, error) {
	trimmed := bytes.TrimSpace(raw)
	if bytes.HasPrefix(trimmed, []byte("{")) {
		dec := json.NewDecoder(bytes.NewReader(trimmed))
		dec.UseNumber()
		var doc struct {
			Turnover    json.Number `json:"turnover"`
			NetProfit   json.Number `json:"net_profit"`
			BookProfit  json.Number `json:"book_profit"`
			TaxPayable  json.Number `json:"tax_payable"`
			Page        int         `json:"page"`
			Description string      `json:"description"`
		}
		if err := dec.Decode(&doc); err != nil {
			return nil, fmt.Errorf("parse %s JSON: %w", sourceType, err)
		}
		profit := rupeesToPaise(doc.NetProfit)
		if profit == 0 {
			profit = rupeesToPaise(doc.BookProfit)
		}
		page := doc.Page
		if page == 0 {
			page = 1
		}
		return []ExternalRecord{{
			SourceType:        sourceType,
			PeriodKey:         periodKey,
			ScopeKey:          "COMPANY",
			TaxableValuePaise: rupeesToPaise(doc.Turnover),
			TaxAmountPaise:    rupeesToPaise(doc.TaxPayable),
			SourcePageNumber:  page,
			Payload: map[string]any{
				"net_profit_paise": profit,
				"description":      doc.Description,
			},
		}}, nil
	}

	pages, err := ExtractPDFPages(ctx, raw)
	if err != nil {
		return nil, fmt.Errorf("parse %s PDF: %w", sourceType, err)
	}
	var turnover, profit, tax int64
	sourcePage := 1
	for _, p := range pages {
		if m := reAnnualTurnover.FindStringSubmatch(p.Text); len(m) == 2 && turnover == 0 {
			turnover = parseCurrencyPaise(m[1])
			sourcePage = p.Number
		}
		if m := reAnnualProfit.FindStringSubmatch(p.Text); len(m) == 2 && profit == 0 {
			profit = parseCurrencyPaise(m[1])
		}
		if m := reAnnualTax.FindStringSubmatch(p.Text); len(m) == 2 && tax == 0 {
			tax = parseCurrencyPaise(m[1])
		}
	}
	if turnover == 0 && profit == 0 && tax == 0 {
		return nil, fmt.Errorf("could not locate turnover, profit, or tax figures in %s PDF", sourceType)
	}
	return []ExternalRecord{{
		SourceType:        sourceType,
		PeriodKey:         periodKey,
		ScopeKey:          "COMPANY",
		TaxableValuePaise: turnover,
		TaxAmountPaise:    tax,
		SourcePageNumber:  sourcePage,
		Payload: map[string]any{
			"net_profit_paise": profit,
			"extracted_from":   "pdf",
		},
	}}, nil
}
