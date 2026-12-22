package reporting

import (
	"bytes"
	"fmt"
	"time"

	"github.com/johnfercher/maroto/v2"
	"github.com/johnfercher/maroto/v2/pkg/components/col"
	"github.com/johnfercher/maroto/v2/pkg/components/row"
	"github.com/johnfercher/maroto/v2/pkg/components/text"
	"github.com/johnfercher/maroto/v2/pkg/config"
	"github.com/johnfercher/maroto/v2/pkg/consts/align"
	"github.com/johnfercher/maroto/v2/pkg/consts/fontstyle"
	"github.com/johnfercher/maroto/v2/pkg/consts/orientation"
	"github.com/johnfercher/maroto/v2/pkg/consts/pagesize"
	"github.com/johnfercher/maroto/v2/pkg/props"
	"github.com/shopspring/decimal"
	"github.com/xuri/excelize/v2"
)

func formatPaiseINR(paise int64) string {
	return "INR " + decimal.NewFromInt(paise).Div(decimal.NewFromInt(100)).StringFixed(2)
}

func toInt64(v any) (int64, bool) {
	switch n := v.(type) {
	case int64:
		return n, true
	case int:
		return int64(n), true
	case int32:
		return int64(n), true
	default:
		return 0, false
	}
}

// ExportExcel renders a styled two-sheet Excel workbook (Summary + Data) using excelize/v2.
func ExportExcel(ds ReportDataset) ([]byte, error) {
	f := excelize.NewFile()
	defer f.Close()

	// Sheet 1: Summary
	summarySheet := "Summary"
	f.SetSheetName("Sheet1", summarySheet)
	_ = f.SetCellValue(summarySheet, "A1", ds.Title)
	_ = f.SetCellValue(summarySheet, "A2", ds.Description)
	_ = f.SetCellValue(summarySheet, "A3", "Financial Year")
	_ = f.SetCellValue(summarySheet, "B3", ds.FinancialYear)
	_ = f.SetCellValue(summarySheet, "A4", "Generated At (UTC)")
	_ = f.SetCellValue(summarySheet, "B4", ds.DataAsOf.Format(time.RFC3339))

	for i, k := range ds.KPIs {
		r := 6 + i
		_ = f.SetCellValue(summarySheet, fmt.Sprintf("A%d", r), k.Label)
		if k.FormatType == "money_paise" {
			_ = f.SetCellValue(summarySheet, fmt.Sprintf("B%d", r), float64(k.Value)/100.0)
		} else {
			_ = f.SetCellValue(summarySheet, fmt.Sprintf("B%d", r), k.Value)
		}
	}

	if ds.BalanceSheet != nil {
		baseRow := 8 + len(ds.KPIs)
		_ = f.SetCellValue(summarySheet, fmt.Sprintf("A%d", baseRow), "Balance Sheet & Financial Ratios")
		bsRows := [][2]any{
			{"Current Assets (INR)", float64(ds.BalanceSheet.CurrentAssetsPaise) / 100.0},
			{"Current Liabilities (INR)", float64(ds.BalanceSheet.CurrentLiabilitiesPaise) / 100.0},
			{"Trade Debtors (INR)", float64(ds.BalanceSheet.DebtorsPaise) / 100.0},
			{"Trade Creditors (INR)", float64(ds.BalanceSheet.CreditorsPaise) / 100.0},
			{"Cash & Bank (INR)", float64(ds.BalanceSheet.CashAndBankPaise) / 100.0},
			{"Current Ratio", ds.BalanceSheet.CurrentRatio},
			{"Debtor Days", ds.BalanceSheet.DebtorDays},
			{"Creditor Days", ds.BalanceSheet.CreditorDays},
		}
		for idx, pair := range bsRows {
			r := baseRow + 1 + idx
			_ = f.SetCellValue(summarySheet, fmt.Sprintf("A%d", r), pair[0])
			_ = f.SetCellValue(summarySheet, fmt.Sprintf("B%d", r), pair[1])
		}
	}

	// Sheet 2: Data
	dataSheet := "Data"
	_, _ = f.NewSheet(dataSheet)

	headerStyle, _ := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Color: "#FFFFFF"},
		Fill:      excelize.Fill{Type: "pattern", Color: []string{"#312E81"}, Pattern: 1},
		Alignment: &excelize.Alignment{Horizontal: "left"},
	})
	inrStyle, _ := f.NewStyle(&excelize.Style{
		CustomNumFmt: strPtr(`"₹"#,##,##0.00`),
	})

	for colIdx, c := range ds.Columns {
		cell, _ := excelize.CoordinatesToCellName(colIdx+1, 1)
		_ = f.SetCellValue(dataSheet, cell, c.Label)
		_ = f.SetCellStyle(dataSheet, cell, cell, headerStyle)
		colName, _ := excelize.ColumnNumberToName(colIdx + 1)
		_ = f.SetColWidth(dataSheet, colName, colName, 20)
	}

	// Freeze header row
	_ = f.SetPanes(dataSheet, &excelize.Panes{Freeze: true, Split: false, XSplit: 0, YSplit: 1, TopLeftCell: "A2"})

	for rowIdx, r := range ds.Rows {
		excelRow := rowIdx + 2
		for colIdx, c := range ds.Columns {
			cell, _ := excelize.CoordinatesToCellName(colIdx+1, excelRow)
			val := r[c.Key]
			if c.Type == "money_paise" {
				if p, ok := toInt64(val); ok {
					_ = f.SetCellValue(dataSheet, cell, float64(p)/100.0)
					_ = f.SetCellStyle(dataSheet, cell, cell, inrStyle)
					continue
				}
			}
			_ = f.SetCellValue(dataSheet, cell, val)
		}
	}

	var buf bytes.Buffer
	if err := f.Write(&buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ExportPDF renders a print-ready A4 PDF report using maroto/v2 with full row pagination
// and automatic multi-section chunking for wide tables (> 6 columns).
func ExportPDF(ds ReportDataset) ([]byte, error) {
	orient := orientation.Horizontal
	if len(ds.Columns) <= 5 {
		orient = orientation.Vertical
	}
	cfg := config.NewBuilder().
		WithPageSize(pagesize.A4).
		WithOrientation(orient).
		WithLeftMargin(10).
		WithRightMargin(10).
		WithTopMargin(12).
		Build()

	m := maroto.New(cfg)

	// Header
	m.AddRows(
		row.New(10).Add(
			col.New(12).Add(text.New(ds.Title+" — FY "+ds.FinancialYear, props.Text{Size: 13, Style: fontstyle.Bold})),
		),
		row.New(6).Add(
			col.New(12).Add(text.New(ds.Description, props.Text{Size: 8})),
		),
		row.New(6).Add(
			col.New(12).Add(text.New(fmt.Sprintf("Generated by CA Compliance App | %d rows | Data as of %s", len(ds.Rows), ds.DataAsOf.Format("2006-01-02 15:04 UTC")), props.Text{Size: 7})),
		),
	)

	// KPI strip
	if len(ds.KPIs) > 0 {
		span := 12 / len(ds.KPIs)
		if span < 3 {
			span = 3
		}
		kpiRow := row.New(10)
		for idx, k := range ds.KPIs {
			if idx >= 4 {
				break
			}
			valStr := fmt.Sprintf("%d", k.Value)
			if k.FormatType == "money_paise" {
				valStr = formatPaiseINR(k.Value)
			}
			kpiRow.Add(col.New(span).Add(text.New(fmt.Sprintf("%s: %s", k.Label, valStr), props.Text{Size: 8, Style: fontstyle.Bold})))
		}
		m.AddRows(kpiRow)
	}

	// Balance Sheet & Ratios summary block (for Monthly MIS)
	if ds.BalanceSheet != nil {
		m.AddRows(
			row.New(8).Add(
				col.New(4).Add(text.New("Current Ratio: "+ds.BalanceSheet.CurrentRatio, props.Text{Size: 8, Style: fontstyle.Bold})),
				col.New(4).Add(text.New(fmt.Sprintf("Debtor Days: %d", ds.BalanceSheet.DebtorDays), props.Text{Size: 8, Style: fontstyle.Bold})),
				col.New(4).Add(text.New(fmt.Sprintf("Creditor Days: %d", ds.BalanceSheet.CreditorDays), props.Text{Size: 8, Style: fontstyle.Bold})),
			),
			row.New(7).Add(
				col.New(4).Add(text.New("Debtors: "+formatPaiseINR(ds.BalanceSheet.DebtorsPaise), props.Text{Size: 7})),
				col.New(4).Add(text.New("Creditors: "+formatPaiseINR(ds.BalanceSheet.CreditorsPaise), props.Text{Size: 7})),
				col.New(4).Add(text.New("Cash & Bank: "+formatPaiseINR(ds.BalanceSheet.CashAndBankPaise), props.Text{Size: 7})),
			),
		)
	}

	// Multi-section table rendering: chunk columns into groups of up to 6 so wide tables never drop columns,
	// and emit all rows (Maroto automatically paginates across pages).
	const maxColsPerSection = 6
	totalCols := len(ds.Columns)
	for startCol := 0; startCol < totalCols; startCol += maxColsPerSection {
		endCol := startCol + maxColsPerSection
		if endCol > totalCols {
			endCol = totalCols
		}
		sectionCols := ds.Columns[startCol:endCol]
		if totalCols > maxColsPerSection {
			m.AddRows(row.New(7).Add(
				col.New(12).Add(text.New(fmt.Sprintf("Columns %d–%d of %d", startCol+1, endCol, totalCols), props.Text{Size: 8, Style: fontstyle.Bold})),
			))
		}

		colSpan := 12 / len(sectionCols)
		if colSpan < 1 {
			colSpan = 1
		}
		hdr := row.New(8)
		for _, cDef := range sectionCols {
			hdr.Add(col.New(colSpan).Add(text.New(cDef.Label, props.Text{Size: 8, Style: fontstyle.Bold, Align: align.Left})))
		}
		m.AddRows(hdr)

		for _, r := range ds.Rows {
			tr := row.New(7)
			for _, colDef := range sectionCols {
				val := r[colDef.Key]
				cellStr := fmt.Sprintf("%v", val)
				if val == nil {
					cellStr = ""
				}
				if colDef.Type == "money_paise" {
					if p, ok := toInt64(val); ok {
						cellStr = formatPaiseINR(p)
					}
				}
				tr.Add(col.New(colSpan).Add(text.New(cellStr, props.Text{Size: 7, Align: align.Left})))
			}
			m.AddRows(tr)
		}
	}

	doc, err := m.Generate()
	if err != nil {
		return nil, err
	}
	return doc.GetBytes(), nil
}

func strPtr(s string) *string { return &s }
