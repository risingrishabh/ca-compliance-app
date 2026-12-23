package tally

import (
	"encoding/xml"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

// ParseAmountToPaise converts a Tally decimal amount string (e.g. "-125000.50") to exact int64 paise.
func ParseAmountToPaise(raw string) (int64, error) {
	cleaned := strings.TrimSpace(strings.ReplaceAll(raw, ",", ""))
	if cleaned == "" {
		return 0, nil
	}
	d, err := decimal.NewFromString(cleaned)
	if err != nil {
		return 0, fmt.Errorf("parse amount %q: %w", raw, err)
	}
	return d.Mul(decimal.NewFromInt(100)).Round(0).IntPart(), nil
}

// FormatPaiseToTally formats int64 paise into a Tally-compatible 2-decimal string (e.g. 125050 -> "1250.50").
func FormatPaiseToTally(paise int64) string {
	return decimal.NewFromInt(paise).Div(decimal.NewFromInt(100)).StringFixed(2)
}

func BuildLedgersPullXML(tallyCompanyName string) []byte {
	return []byte(fmt.Sprintf(`<ENVELOPE>
  <HEADER><VERSION>1</VERSION><TALLYREQUEST>Export</TALLYREQUEST><TYPE>Collection</TYPE><ID>List of Ledgers</ID></HEADER>
  <BODY>
    <DESC>
      <STATICVARIABLES>
        <SVCURRENTCOMPANY>%s</SVCURRENTCOMPANY>
        <SVEXPORTFORMAT>$$SysName:XML</SVEXPORTFORMAT>
      </STATICVARIABLES>
    </DESC>
  </BODY>
</ENVELOPE>`, escapeXML(tallyCompanyName)))
}

func BuildVouchersPullXML(tallyCompanyName string, fromDate, toDate string, minAlterID int64) []byte {
	filter := ""
	if minAlterID > 0 {
		filter = fmt.Sprintf("<ALTERIDFILTER>%d</ALTERIDFILTER>", minAlterID)
	}
	return []byte(fmt.Sprintf(`<ENVELOPE>
  <HEADER><VERSION>1</VERSION><TALLYREQUEST>Export</TALLYREQUEST><TYPE>Collection</TYPE><ID>CAAppVouchers</ID></HEADER>
  <BODY>
    <DESC>
      <STATICVARIABLES>
        <SVCURRENTCOMPANY>%s</SVCURRENTCOMPANY>
        <SVFROMDATE>%s</SVFROMDATE>
        <SVTODATE>%s</SVTODATE>
        <SVEXPORTFORMAT>$$SysName:XML</SVEXPORTFORMAT>
      </STATICVARIABLES>
      %s
    </DESC>
  </BODY>
</ENVELOPE>`, escapeXML(tallyCompanyName), strings.ReplaceAll(fromDate, "-", ""), strings.ReplaceAll(toDate, "-", ""), filter))
}

// PushLine represents one side of a balanced double-entry voucher pushed to TallyPrime.
type PushLine struct {
	LedgerName  string `json:"ledger_name"`
	AmountPaise int64  `json:"amount_paise"` // Always positive
	IsDebit     bool   `json:"is_debit"`
}

// PushPreview is frozen and displayed to the CA before approval.
type PushPreview struct {
	VoucherType string     `json:"voucher_type"` // Journal, Purchase, etc.
	VoucherDate string     `json:"voucher_date"` // YYYY-MM-DD
	Narration   string     `json:"narration"`
	Tag         string     `json:"caapp_reference_tag"`
	Lines       []PushLine `json:"lines"`
	TotalDebit  int64      `json:"total_debit_paise"`
	TotalCredit int64      `json:"total_credit_paise"`
}

// ValidateBalanced enforces double-entry accounting integrity: sum(Dr) == sum(Cr) > 0.
func (p *PushPreview) ValidateBalanced() error {
	if len(p.Lines) < 2 {
		return errors.New("voucher must have at least 2 ledger lines")
	}
	var dr, cr int64
	for _, l := range p.Lines {
		if strings.TrimSpace(l.LedgerName) == "" {
			return errors.New("ledger_name is required on every line")
		}
		if l.AmountPaise <= 0 {
			return fmt.Errorf("amount_paise for %s must be > 0", l.LedgerName)
		}
		if l.IsDebit {
			dr += l.AmountPaise
		} else {
			cr += l.AmountPaise
		}
	}
	if dr != cr || dr == 0 {
		return fmt.Errorf("unbalanced voucher: debit=%d paise != credit=%d paise", dr, cr)
	}
	p.TotalDebit = dr
	p.TotalCredit = cr
	return nil
}

// BuildVoucherPushXML generates the frozen TallyPrime Import XML carrying the mandatory [CAAPP:<id>] tag.
func BuildVoucherPushXML(tallyCompanyName string, preview PushPreview) (string, error) {
	if err := preview.ValidateBalanced(); err != nil {
		return "", err
	}
	vDate := strings.ReplaceAll(preview.VoucherDate, "-", "")
	vType := preview.VoucherType
	if vType == "" {
		vType = "Journal"
	}
	narration := strings.TrimSpace(preview.Narration)
	if !strings.Contains(narration, preview.Tag) {
		narration = strings.TrimSpace(narration + " " + preview.Tag)
	}

	var entries strings.Builder
	for _, l := range preview.Lines {
		// Tally XML convention: Debit is negative with ISDEEMEDPOSITIVE=Yes; Credit is positive with ISDEEMEDPOSITIVE=No.
		isDeemed := "No"
		amtStr := FormatPaiseToTally(l.AmountPaise)
		if l.IsDebit {
			isDeemed = "Yes"
			amtStr = "-" + amtStr
		}
		entries.WriteString(fmt.Sprintf(`
          <ALLLEDGERENTRIES.LIST>
            <LEDGERNAME>%s</LEDGERNAME>
            <ISDEEMEDPOSITIVE>%s</ISDEEMEDPOSITIVE>
            <AMOUNT>%s</AMOUNT>
          </ALLLEDGERENTRIES.LIST>`, escapeXML(l.LedgerName), isDeemed, amtStr))
	}

	return fmt.Sprintf(`<ENVELOPE>
  <HEADER><TALLYREQUEST>Import Data</TALLYREQUEST></HEADER>
  <BODY>
    <IMPORTDATA>
      <REQUESTDESC>
        <REPORTNAME>Vouchers</REPORTNAME>
        <STATICVARIABLES><SVCURRENTCOMPANY>%s</SVCURRENTCOMPANY></STATICVARIABLES>
      </REQUESTDESC>
      <REQUESTDATA>
        <TALLYMESSAGE>
          <VOUCHER VCHTYPE="%s" ACTION="Create">
            <DATE>%s</DATE>
            <VOUCHERTYPENAME>%s</VOUCHERTYPENAME>
            <NARRATION>%s</NARRATION>%s
          </VOUCHER>
        </TALLYMESSAGE>
      </REQUESTDATA>
    </IMPORTDATA>
  </BODY>
</ENVELOPE>`, escapeXML(tallyCompanyName), escapeXML(vType), vDate, escapeXML(vType), escapeXML(narration), entries.String()), nil
}

type ParsedLedger struct {
	GUID            string
	Name            string
	ParentGroup     string
	GSTIN           string
	PAN             string
	TaxType         string
	OpeningBalPaise int64
}

type ParsedVoucherEntry struct {
	LedgerName  string
	AmountPaise int64
	IsDebit     bool
	HSNCode     string
	GSTRateBps  int
	TDSSection  string
}

type ParsedVoucher struct {
	GUID             string
	AlterID          int64
	VoucherNumber    string
	VoucherType      string
	VoucherDate      time.Time
	PartyLedgerName  string
	PartyGSTIN       string
	PartyPAN         string
	InvoiceNumber    string
	InvoiceDate      *time.Time
	TotalAmountPaise int64
	Narration        string
	CAAppPushTag     string
	IsCancelled      bool
	IsOptional       bool
	Entries          []ParsedVoucherEntry
}

type xmlEnvelope struct {
	Ledgers  []xmlLedger  `xml:"BODY>DATA>COLLECTION>LEDGER"`
	Vouchers []xmlVoucher `xml:"BODY>DATA>COLLECTION>VOUCHER"`
}

type xmlLedger struct {
	Name       string `xml:"NAME,attr"`
	GUID       string `xml:"GUID"`
	Parent     string `xml:"PARENT"`
	GSTIN      string `xml:"PARTYGSTIN"`
	PAN        string `xml:"INCOMETAXNUMBER"`
	TaxType    string `xml:"TAXTYPE"`
	OpeningBal string `xml:"OPENINGBALANCE"`
}

type xmlVoucher struct {
	GUID          string           `xml:"GUID"`
	AlterID       int64            `xml:"ALTERID"`
	VoucherNumber string           `xml:"VOUCHERNUMBER"`
	VoucherType   string           `xml:"VOUCHERTYPENAME"`
	Date          string           `xml:"DATE"`
	PartyName     string           `xml:"PARTYLEDGERNAME"`
	PartyGSTIN    string           `xml:"PARTYGSTIN"`
	PartyPAN      string           `xml:"PARTYPAN"`
	InvoiceNumber string           `xml:"REFERENCE"`
	InvoiceDate   string           `xml:"REFERENCEDATE"`
	Narration     string           `xml:"NARRATION"`
	IsCancelled   string           `xml:"ISCANCELLED"`
	IsOptional    string           `xml:"ISOPTIONAL"`
	Entries       []xmlLedgerEntry `xml:"ALLLEDGERENTRIES.LIST"`
}

type xmlLedgerEntry struct {
	LedgerName       string `xml:"LEDGERNAME"`
	IsDeemedPositive string `xml:"ISDEEMEDPOSITIVE"`
	Amount           string `xml:"AMOUNT"`
	HSNCode          string `xml:"HSNCODE"`
	GSTRate          string `xml:"GSTRATE"`
	TDSSection       string `xml:"TDSSECTION"`
}

func ParseLedgersXML(raw []byte) ([]ParsedLedger, error) {
	var env xmlEnvelope
	if err := xml.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("parse ledgers xml: %w", err)
	}
	out := make([]ParsedLedger, 0, len(env.Ledgers))
	for _, l := range env.Ledgers {
		bal, err := ParseAmountToPaise(l.OpeningBal)
		if err != nil {
			return nil, err
		}
		guid := strings.TrimSpace(l.GUID)
		if guid == "" {
			guid = "LEDGER:" + strings.TrimSpace(l.Name)
		}
		out = append(out, ParsedLedger{
			GUID:            guid,
			Name:            strings.TrimSpace(l.Name),
			ParentGroup:     strings.TrimSpace(l.Parent),
			GSTIN:           strings.ToUpper(strings.TrimSpace(l.GSTIN)),
			PAN:             strings.ToUpper(strings.TrimSpace(l.PAN)),
			TaxType:         strings.TrimSpace(l.TaxType),
			OpeningBalPaise: bal,
		})
	}
	return out, nil
}

func ParseVouchersXML(raw []byte) ([]ParsedVoucher, error) {
	var env xmlEnvelope
	if err := xml.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("parse vouchers xml: %w", err)
	}
	out := make([]ParsedVoucher, 0, len(env.Vouchers))
	for _, v := range env.Vouchers {
		vDate, err := parseTallyDate(v.Date)
		if err != nil {
			return nil, fmt.Errorf("voucher %s date %q: %w", v.VoucherNumber, v.Date, err)
		}
		var invDate *time.Time
		if strings.TrimSpace(v.InvoiceDate) != "" {
			if d, err := parseTallyDate(v.InvoiceDate); err == nil {
				invDate = &d
			}
		}

		var entries []ParsedVoucherEntry
		var debitSum int64
		for _, e := range v.Entries {
			signedPaise, err := ParseAmountToPaise(e.Amount)
			if err != nil {
				return nil, err
			}
			isDebit := strings.EqualFold(strings.TrimSpace(e.IsDeemedPositive), "Yes") || signedPaise < 0
			absPaise := int64(math.Abs(float64(signedPaise)))
			if signedPaise < 0 {
				absPaise = -signedPaise
			} else {
				absPaise = signedPaise
			}
			if isDebit {
				debitSum += absPaise
			}
			gstBps := 0
			if strings.TrimSpace(e.GSTRate) != "" {
				if d, err := decimal.NewFromString(strings.TrimSpace(e.GSTRate)); err == nil {
					gstBps = int(d.Mul(decimal.NewFromInt(100)).Round(0).IntPart())
				}
			}
			entries = append(entries, ParsedVoucherEntry{
				LedgerName:  strings.TrimSpace(e.LedgerName),
				AmountPaise: absPaise,
				IsDebit:     isDebit,
				HSNCode:     strings.TrimSpace(e.HSNCode),
				GSTRateBps:  gstBps,
				TDSSection:  strings.TrimSpace(e.TDSSection),
			})
		}

		narration := strings.TrimSpace(v.Narration)
		tag := extractCAAppTag(narration)
		invNo := strings.TrimSpace(v.InvoiceNumber)
		if invNo == "" {
			invNo = strings.TrimSpace(v.VoucherNumber)
		}

		out = append(out, ParsedVoucher{
			GUID:             strings.TrimSpace(v.GUID),
			AlterID:          v.AlterID,
			VoucherNumber:    strings.TrimSpace(v.VoucherNumber),
			VoucherType:      strings.TrimSpace(v.VoucherType),
			VoucherDate:      vDate,
			PartyLedgerName:  strings.TrimSpace(v.PartyName),
			PartyGSTIN:       strings.ToUpper(strings.TrimSpace(v.PartyGSTIN)),
			PartyPAN:         strings.ToUpper(strings.TrimSpace(v.PartyPAN)),
			InvoiceNumber:    invNo,
			InvoiceDate:      invDate,
			TotalAmountPaise: debitSum,
			Narration:        narration,
			CAAppPushTag:     tag,
			IsCancelled:      strings.EqualFold(strings.TrimSpace(v.IsCancelled), "Yes"),
			IsOptional:       strings.EqualFold(strings.TrimSpace(v.IsOptional), "Yes"),
			Entries:          entries,
		})
	}
	return out, nil
}

type PushResponse struct {
	Created     int
	Altered     int
	Errors      int
	LineError   string
	CreatedGUID string
}

type xmlPushResp struct {
	Created   string `xml:"CREATED"`
	Altered   string `xml:"ALTERED"`
	Errors    string `xml:"ERRORS"`
	LineError string `xml:"LINEERROR"`
	LastVchID string `xml:"LASTVCHID"`
	GUID      string `xml:"GUID"`
}

func ParsePushResponseXML(raw []byte) (PushResponse, error) {
	var r xmlPushResp
	if err := xml.Unmarshal(raw, &r); err != nil {
		return PushResponse{}, fmt.Errorf("parse tally push response: %w", err)
	}
	created, _ := strconv.Atoi(strings.TrimSpace(r.Created))
	altered, _ := strconv.Atoi(strings.TrimSpace(r.Altered))
	errCnt, _ := strconv.Atoi(strings.TrimSpace(r.Errors))
	guid := strings.TrimSpace(r.GUID)
	if guid == "" {
		guid = strings.TrimSpace(r.LastVchID)
	}
	return PushResponse{
		Created:     created,
		Altered:     altered,
		Errors:      errCnt,
		LineError:   strings.TrimSpace(r.LineError),
		CreatedGUID: guid,
	}, nil
}

func parseTallyDate(raw string) (time.Time, error) {
	s := strings.TrimSpace(raw)
	if len(s) == 8 {
		return time.Parse("20060102", s)
	}
	return time.Parse("2006-01-02", s)
}

func extractCAAppTag(narration string) string {
	start := strings.Index(narration, "[CAAPP:")
	if start < 0 {
		return ""
	}
	end := strings.Index(narration[start:], "]")
	if end < 0 {
		return ""
	}
	return narration[start : start+end+1]
}

func escapeXML(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

// ParsedStockItem captures TallyPrime stock master summary (Spec 2.2).
type ParsedStockItem struct {
	Name              string `json:"name"`
	ParentGroup       string `json:"parent_group"`
	HSNCode           string `json:"hsn_code,omitempty"`
	BaseUnit          string `json:"base_unit,omitempty"`
	ClosingQty        string `json:"closing_qty,omitempty"`
	ClosingValuePaise int64  `json:"closing_value_paise"`
}

// ParsedOutstandingBill captures TallyPrime bills receivable/payable aging (Spec 2.2 & MSME-1 45-day check).
type ParsedOutstandingBill struct {
	BillName            string `json:"bill_name"`
	PartyName           string `json:"party_name"`
	BillDate            string `json:"bill_date"`
	DueDate             string `json:"due_date,omitempty"`
	PendingPaise        int64  `json:"pending_paise"`
	IsPayable           bool   `json:"is_payable"`
	AgeDays             int    `json:"age_days"`
	OverdueBeyond45Days bool   `json:"overdue_beyond_45_days"`
}

func BuildStockItemsPullXML(tallyCompanyName string) []byte {
	return []byte(fmt.Sprintf(`<ENVELOPE>
  <HEADER><VERSION>1</VERSION><TALLYREQUEST>Export</TALLYREQUEST><TYPE>Collection</TYPE><ID>List of Stock Items</ID></HEADER>
  <BODY>
    <DESC>
      <STATICVARIABLES>
        <SVCURRENTCOMPANY>%s</SVCURRENTCOMPANY>
        <SVEXPORTFORMAT>$$SysName:XML</SVEXPORTFORMAT>
      </STATICVARIABLES>
    </DESC>
  </BODY>
</ENVELOPE>`, escapeXML(tallyCompanyName)))
}

func BuildOutstandingBillsPullXML(tallyCompanyName string) []byte {
	return []byte(fmt.Sprintf(`<ENVELOPE>
  <HEADER><VERSION>1</VERSION><TALLYREQUEST>Export</TALLYREQUEST><TYPE>Data</TYPE><ID>Bills Payable</ID></HEADER>
  <BODY>
    <DESC>
      <STATICVARIABLES>
        <SVCURRENTCOMPANY>%s</SVCURRENTCOMPANY>
        <SVEXPORTFORMAT>$$SysName:XML</SVEXPORTFORMAT>
      </STATICVARIABLES>
    </DESC>
  </BODY>
</ENVELOPE>`, escapeXML(tallyCompanyName)))
}

type xmlStockEnvelope struct {
	Items []struct {
		Name         string `xml:"NAME,attr"`
		Parent       string `xml:"PARENT"`
		HSNCode      string `xml:"HSNCODE"`
		BaseUnits    string `xml:"BASEUNITS"`
		ClosingQty   string `xml:"CLOSINGBALANCE"`
		ClosingValue string `xml:"CLOSINGVALUE"`
	} `xml:"BODY>DATA>COLLECTION>STOCKITEM"`
}

func ParseStockItemsXML(raw []byte) ([]ParsedStockItem, error) {
	var env xmlStockEnvelope
	if err := xml.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("parse stock items xml: %w", err)
	}
	out := make([]ParsedStockItem, 0, len(env.Items))
	for _, it := range env.Items {
		valPaise, _ := ParseAmountToPaise(it.ClosingValue)
		if valPaise < 0 {
			valPaise = -valPaise
		}
		out = append(out, ParsedStockItem{
			Name:              strings.TrimSpace(it.Name),
			ParentGroup:       strings.TrimSpace(it.Parent),
			HSNCode:           strings.TrimSpace(it.HSNCode),
			BaseUnit:          strings.TrimSpace(it.BaseUnits),
			ClosingQty:        strings.TrimSpace(it.ClosingQty),
			ClosingValuePaise: valPaise,
		})
	}
	return out, nil
}

type xmlBillsEnvelope struct {
	Bills []struct {
		BillRef   string `xml:"BILLREF"`
		PartyName string `xml:"BILLPARTY"`
		BillDate  string `xml:"BILLDATE"`
		DueDate   string `xml:"BILLDUE"`
		Closing   string `xml:"BILLCL"`
	} `xml:"BODY>DATA>COLLECTION>BILL"`
	FlatRefs   []string `xml:"BILLFIXED>BILLREF"`
	FlatParty  []string `xml:"BILLFIXED>BILLPARTY"`
	FlatDates  []string `xml:"BILLFIXED>BILLDATE"`
	FlatDues   []string `xml:"BILLDUE"`
	FlatClosed []string `xml:"BILLCL"`
}

func ParseOutstandingBillsXML(raw []byte, asOf time.Time) ([]ParsedOutstandingBill, error) {
	if asOf.IsZero() {
		asOf = time.Now().UTC()
	}
	var env xmlBillsEnvelope
	if err := xml.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("parse outstanding bills xml: %w", err)
	}
	appendBill := func(out *[]ParsedOutstandingBill, ref, party, dtStr, dueStr, amtStr string) {
		paise, _ := ParseAmountToPaise(amtStr)
		isPayable := paise >= 0
		if paise < 0 {
			paise = -paise
		}
		ageDays := 0
		if dt, err := parseTallyDate(dtStr); err == nil {
			ageDays = int(asOf.Sub(dt).Hours() / 24)
			if ageDays < 0 {
				ageDays = 0
			}
		}
		*out = append(*out, ParsedOutstandingBill{
			BillName:            strings.TrimSpace(ref),
			PartyName:           strings.TrimSpace(party),
			BillDate:            strings.TrimSpace(dtStr),
			DueDate:             strings.TrimSpace(dueStr),
			PendingPaise:        paise,
			IsPayable:           isPayable,
			AgeDays:             ageDays,
			OverdueBeyond45Days: isPayable && ageDays > 45 && paise > 0,
		})
	}

	var out []ParsedOutstandingBill
	for _, b := range env.Bills {
		appendBill(&out, b.BillRef, b.PartyName, b.BillDate, b.DueDate, b.Closing)
	}
	for i := range env.FlatRefs {
		party, dtStr, dueStr, amtStr := "", "", "", ""
		if i < len(env.FlatParty) {
			party = env.FlatParty[i]
		}
		if i < len(env.FlatDates) {
			dtStr = env.FlatDates[i]
		}
		if i < len(env.FlatDues) {
			dueStr = env.FlatDues[i]
		}
		if i < len(env.FlatClosed) {
			amtStr = env.FlatClosed[i]
		}
		appendBill(&out, env.FlatRefs[i], party, dtStr, dueStr, amtStr)
	}
	return out, nil
}

