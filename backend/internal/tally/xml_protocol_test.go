package tally

import (
	"testing"
	"time"
)

func TestParseStockItemsAndOutstandingBillsXML(t *testing.T) {
	stockXML := []byte(`<ENVELOPE><BODY><DATA><COLLECTION>
		<STOCKITEM NAME="Steel Sheet 2mm">
			<PARENT>Raw Materials</PARENT>
			<HSNCODE>7208</HSNCODE>
			<BASEUNITS>Kg</BASEUNITS>
			<CLOSINGBALANCE>250 Kg</CLOSINGBALANCE>
			<CLOSINGVALUE>-125000.50</CLOSINGVALUE>
		</STOCKITEM>
	</COLLECTION></DATA></BODY></ENVELOPE>`)

	items, err := ParseStockItemsXML(stockXML)
	if err != nil {
		t.Fatalf("ParseStockItemsXML failed: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("expected 1 stock item, got %d", len(items))
	}
	if items[0].Name != "Steel Sheet 2mm" || items[0].HSNCode != "7208" || items[0].ClosingValuePaise != 12500050 {
		t.Fatalf("unexpected stock item: %+v", items[0])
	}

	billsXML := []byte(`<ENVELOPE><BODY><DATA><COLLECTION>
		<BILL>
			<BILLREF>MSME-INV-001</BILLREF>
			<BILLPARTY>MicroParts Supplier</BILLPARTY>
			<BILLDATE>20260401</BILLDATE>
			<BILLDUE>20260501</BILLDUE>
			<BILLCL>85000.00</BILLCL>
		</BILL>
		<BILL>
			<BILLREF>RECENT-INV-002</BILLREF>
			<BILLPARTY>FastLogistics Pvt Ltd</BILLPARTY>
			<BILLDATE>20260601</BILLDATE>
			<BILLDUE>20260701</BILLDUE>
			<BILLCL>42000.00</BILLCL>
		</BILL>
	</COLLECTION></DATA></BODY></ENVELOPE>`)

	asOf := time.Date(2026, 6, 15, 0, 0, 0, 0, time.UTC)
	bills, err := ParseOutstandingBillsXML(billsXML, asOf)
	if err != nil {
		t.Fatalf("ParseOutstandingBillsXML failed: %v", err)
	}
	if len(bills) != 2 {
		t.Fatalf("expected 2 bills, got %d", len(bills))
	}
	if !bills[0].OverdueBeyond45Days || bills[0].AgeDays < 70 || bills[0].PendingPaise != 8500000 {
		t.Fatalf("expected first bill overdue beyond 45 days (MSME-1), got %+v", bills[0])
	}
	if bills[1].OverdueBeyond45Days || bills[1].AgeDays != 14 {
		t.Fatalf("expected second bill NOT overdue beyond 45 days, got %+v", bills[1])
	}
}
