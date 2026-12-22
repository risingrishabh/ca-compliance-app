# Spec 02: Tally Integration, Form Preparation and Reconciliation

**Owner:** Durganshu Mishra  
**Timeline:** Weeks 1–5 (28 Dec 2026 – 29 Jan 2027)  
**Goal:** Read accounting books from TallyPrime (directly on LAN in offline mode or via Windows service connector in web mode), prepare statutory forms deterministically with full field-level provenance, reconcile books against portal/software filings (backward & forward checks + rolling liability ledger), and safely push CA-approved entries back into Tally.

---

## 1. TallyPrime Connectivity & Transport Modes (Section 2.1)

### 1.1 Protocol
- Talks to TallyPrime's built-in HTTP XML/JSON server (default `http://localhost:9000`, enabled once via `F1 → Settings → Advanced Configuration → Enable HTTP Server`).
- Company must be loaded in Tally during sync; pre-flight check issues a lightweight `<ENVELOPE>` ping verifying Tally reachability and active company name match (`company.tally_company_name`).

### 1.2 Transport Abstraction (`internal/tally/transport.go`)
```go
type Transport interface {
    Ping(ctx context.Context, cfg ConnectionConfig) (TallyStatus, error)
    SendXML(ctx context.Context, cfg ConnectionConfig, reqXML []byte) ([]byte, error)
}
```
- **Offline Mode (`DirectHTTPTransport`):** Go server calls Tally HTTP endpoint directly on `127.0.0.1:9000` or office LAN IP; data never leaves the office.
- **Web Mode (`ConnectorRelayTransport`):** Lightweight Go Windows service (`cmd/connector`, wrapped with `kardianos/service`) installed on the client PC with Tally:
  - Registers via scoped `connector_token` over HTTPS (`POST /api/v1/connector/heartbeat`).
  - Long-polls / receives queued sync and approved push commands from cloud server (`GET /api/v1/connector/jobs/next`).
  - Executes against local `127.0.0.1:9000`, streams compressed/encrypted payloads back over HTTPS (`POST /api/v1/connector/jobs/{id}/result`).
- **Fallback Modes:**
  - Tally XML/JSON export file upload (parsed through the identical parser pipeline).
  - Non-Tally companies: uploaded Excel/PDF/JSON documents from Spec 1 feed directly into file readers & reconciliation.

---

## 2. Data Pull & Incremental Sync (Section 2.2)

### 2.1 Entities Pulled
1. **Masters:** Company metadata, Ledger Groups, Ledgers (with GSTIN, PAN, parent group, tax type, opening balance), Stock Items (HSN/SAC, GST rate).
2. **Vouchers (partitioned by `financial_year`):** Sales, Purchase, Payment, Receipt, Journal, Credit Note, Debit Note, Contra, Payroll — storing `tally_guid`, `alter_id` (`ALTERID`), `voucher_number`, `voucher_date`, `voucher_type`, `party_ledger_id`, `invoice_number`, `narration`, `is_cancelled`, `is_optional`, and line items (`tally_voucher_entries` with `amount_paise`, `is_debit`, `gst_rate_bps`, `hsn_code`, `tds_section`).
3. **Financial Snapshots:** Monthly and annual Trial Balance, P&L, and Balance Sheet snapshots (`tally_financial_snapshots`).
4. **Tally-Generated Returns & Reports:** Tally's own GSTR-1/GSTR-3B summary exports (for cross-check against our prepared forms), TDS deduction registers, Payroll registers, Outstanding Bills (for MSME-1 45-day aging and receivables/payables).

### 2.2 Full vs Incremental Sync
- **Full Sync (at onboarding or manual reset):** Fetches all masters + all vouchers for the selected FY; records `max_alter_id` watermark per `(company_id, financial_year)`.
- **Incremental Sync (on-demand or scheduled River job):** Queries Tally with `FILTER: ALTERID > last_max_alter_id` plus deleted/cancelled voucher detection. Upserts by `(company_id, financial_year, tally_guid)` inside a PostgreSQL transaction.
- **Custom Ledger/Field Label Resolution:**
  1. Exact match in `label_aliases` table (company-specific, then global).
  2. Fuzzy match via PostgreSQL `pg_trgm` (`similarity >= 0.75`).
  3. Unmatched label → passes through `internal/llm/masker` → sent to pluggable LLM (Gemma 4 / OpenAI / mock) to suggest canonical field + confidence score.
  4. Confidence `< 0.85` (or first-time mapping) → queued for one-time human confirmation; once confirmed, saved permanently in `label_aliases`.

---

## 3. Deterministic Form Preparation Engine (Section 2.3)

### 3.1 Supported Forms in This Version
| Form Group | Sources | Deterministic Output Artifact |
| --- | --- | --- |
| **GSTR-1** (per GSTIN) | Tally sales/credit-debit notes + HSN summary + party GSTIN classification (B2B, B2CL, B2CS, EXP, CDNR, CDNUR, HSN) | Official GST Portal JSON schema (also diffed against Tally's built-in GSTR-1 if present) |
| **GSTR-3B** (per GSTIN) | Tally outward tax + RCM + GSTR-2B eligible ITC + blocked ITC (`17(5)`) + prior liability carry-forward | Official GST Portal JSON schema |
| **PMT-06** (QRMP GSTINs) | Monthly 35% fixed-sum or self-assessment computation from Tally + GSTR-2B | Challan JSON / summary |
| **TDS Challan & Returns (`Form 138/24Q`, `Form 140/26Q`, `Form 144/27Q`, `Form 143/27EQ`)** | Tally TDS/TCS deduction vouchers + paid challan BSR/CIN details + deductee PANs | NSDL/Protean FVU-formatted pipe-delimited `.txt` file + automated validation via **government FVU `.jar` (OpenJDK)** returning FVU status & error report |
| **EPF ECR & ESIC** | Tally payroll vouchers OR uploaded salary register | EPFO `#~#` ECR text file / ESIC Excel upload template |
| **Annual Forms (`ITR-6`, `Form 26/3CD`, `Form 66/29B`, `Form 67`, `AOC-4`, `MGT-7`)** | Uploaded from CA's tax software (JSON/PDF/Excel) and cross-checked against Tally Trial Balance & ledgers | Reconciliation findings only (no filing JSON generated in v1) |

### 3.2 Field Mapping & Provenance Pipeline
1. **Versioned Form Mapping (`form_field_mappings`):** Maps each form cell (e.g., `GSTR3B.3_1_a.taxable_value`) to a deterministic Go calculation expression/aggregation over canonical ledger/voucher tags.
2. **New Form Proposal:** For newly onboarded forms, LLM proposes the initial mapping from masked schema + ledger categories; CA reviews and approves once (`status = 'approved'`).
3. **Deterministic Fill:** Pure Go code computes every field in `int64` paise. Missing/unmapped inputs leave the cell `NULL` with `is_missing = true` and highlight it for review.
4. **Cell-Level Provenance (`prepared_form_fields`):** Every field stores:
   - `field_key`, `label`, `value_paise` (or `value_text`)
   - `formula_description` (human-readable expression, e.g., `SUM(Sales B2B Taxable) - SUM(Credit Notes Taxable)`)
   - `source_voucher_ids` (`uuid[]`) and/or `source_document_refs` (JSONB `{document_id, page_number, row_ref}`)
   - `previous_value_paise` (for highlight diffs on re-run/edits)
5. **Handoff to Spec 3:** Generated draft enters `prepared_forms` with status `draft` → transitions to `under_review` and creates a `review_queue_items` task.

---

## 4. Uploaded Portal & External File Readers (Section 2.5)

Stored via `FileStore`, parsed asynchronously via River workers into normalized `external_filing_records`:
- **GST Portal JSON (`encoding/json`):** Filed GSTR-1, Filed GSTR-3B, GSTR-2B (invoice-level ITC table with supplier GSTIN, invoice number, date, taxable value, IGST/CGST/SGST, ITC availability).
- **Excel/CSV (`excelize`):** Salary registers, custom ERP exports, ESIC sheets, TDS computation sheets.
- **Digital PDFs (`go-pdfium`):** Form 168 (26AS), AIS, Form 26 (3CD), Form 66 (29B), Form 67, ITR-6 acknowledgements, challan receipts.
- **Scanned PDFs (`gosseract` / Tesseract OCR):** Automatic fallback when PDF text density `< 50 chars/page`; page images OCR'd locally (offline safe), and only masked narrative headings/unstructured paragraphs go to LLM if structured regex parsers fail.

---

## 5. Reconciliation Engine (Section 2.6)

All comparisons execute strictly in deterministic Go code with `int64` paise arithmetic and configurable rounding tolerance (default `₹1.00 = 100 paise` → `low` severity).

### 5.1 Four Mandatory Match Pairs
1. **GST Output & Summary:** Tally Books & Our Prepared GSTR-1/3B ↔ Filed GSTR-1 / GSTR-3B (taxable turnover, IGST, CGST, SGST, cess, RCM, credit notes).
2. **GST Input (Invoice-by-Invoice):** Tally Purchase Register ↔ GSTR-2B:
   - Pass 1 (Exact): `(supplier_gstin, normalized_invoice_no, invoice_date, total_tax_paise)`.
   - Pass 2 (Fuzzy via PostgreSQL `pg_trgm`): Same `supplier_gstin`, invoice number similarity ≥ 0.80 or suffix match (e.g., `INV/26-27/0042` vs `0042`), date within ±7 days, amount diff within tolerance.
   - Classifications: `matched`, `matched_with_diff`, `in_books_not_in_2b` (ITC risk), `in_2b_not_in_books` (candidate missing voucher for Tally push).
3. **TDS Reconciliation:** Tally TDS Deductions & Challans ↔ Filed TDS Returns (138/140/144) & Form 168 (26AS) (deductee PAN, section, gross amount, TDS deducted, challan deposited).
4. **Annual Books vs Filings:** Tally Trial Balance / P&L / Balance Sheet ↔ Audited Financials, Form 26 (3CD), Form 66 (29B), and ITR-6.

### 5.2 Backward Check (Provenance Verification)
- For any figure in a prepared or filed form, traverses `prepared_form_fields.source_voucher_ids`, recomputes the aggregate from current live `tally_vouchers`, and verifies exact equality. Any drift (e.g., voucher modified in Tally after form draft) opens a finding immediately.

### 5.3 Forward Dependency Propagation (`form_dependencies`)
- Directed Acyclic Graph (DAG) of statutory dependencies stored in PostgreSQL:
  - `GSTR_1` → `GSTR_3B` → `GSTR_9` → `GSTR_9C`
  - `GSTR_2B` → `GSTR_3B` → `GSTR_9`
  - `TALLY_TB` → `GSTR_9`, `TAX_AUDIT` (Form 26), `MAT_REPORT` (Form 66), `ITR_6`, `AOC_4`
  - `TDS_CHALLAN` → `TDS_SAL_Q` / `TDS_RES_Q` / `TDS_NRI_Q` → `TDS_SAL_CERT` / `TDS_RES_CERT` & `TAX_AUDIT`
- When any upstream node changes or has an open difference, BFS traversal marks every downstream form instance `is_impacted = true` with explicit `impact_reason` (e.g., `"GSTR-1 Apr-2026 taxable turnover differs by ₹1,25,000.00; GSTR-3B and GSTR-9 are affected"`).

### 5.4 Rolling Liability Ledger (`tax_liability_ledger`)
- Tracked per `(company_id, financial_year, tax_head, sub_key [gstin/tan/state], period_key)`:
  - `opening_shortfall_paise` (carried forward automatically from previous period's `closing_outstanding_paise`)
  - `current_period_due_paise` (computed from Tally)
  - `total_expected_paise = opening_shortfall_paise + current_period_due_paise`
  - `paid_paise` (from matched tax challans / electronic credit+cash ledger)
  - `closing_outstanding_paise = max(0, total_expected_paise - paid_paise)`
  - `interest_paise` (statutory rate per tax head computed in `shopspring/decimal`, rounded to whole paise — e.g., GST Sec 50 @ 18% p.a. on net cash shortfall, TDS Sec 201(1A) @ 1% / 1.5% per month or part of month).
- Example invariant: Period 1 due `10000` paise (₹100), paid `8000` paise (₹80) → outstanding `2000` paise (₹20). Period 2 due `10000` paise → `total_expected_paise = 12000` paise (₹120).

### 5.5 Findings Lifecycle & Re-Run
- Each finding stores `left_source`, `left_value_paise`, `right_source`, `right_value_paise`, `difference_paise`, `severity` (`high`, `medium`, `low`), neutral summary (`"Books turnover differs from Filed GSTR-1 by ₹X"`), source voucher IDs/document page refs, affected downstream form IDs, and a suggested correction payload (e.g., adjustment journal blueprint).
- **Re-Run Determinism:** Each finding has a deterministic `fingerprint_hash`. On re-run:
  - Previously open finding whose difference drops to `0` → automatically transitions to `closed_fixed`.
  - Previously closed finding whose difference reappears → transitions to `reopened`.

---

## 6. Push to Tally with 5-Step Safeguards (Section 2.4)

### 6.1 Supported Push Types
- `adjustment_journal`: Journal voucher correcting a CA-approved reconciliation difference.
- `tax_liability_entry`: GST/TDS shortfall liability carry-forward journal.
- `missing_voucher`: Purchase voucher present in GSTR-2B but missing in Tally books.
- `master_creation`: New ledger or party master required before a voucher push succeeds.

### 6.2 Mandatory Safeguard State Machine (`tally_push_requests`)
`draft_preview` → `awaiting_ca_approval` → `approved_queued` → `pushing` → `pushed_unverified` → `verified_closed` (or `failed_retryable`).

1. **CA-Only Approval:** Only a user with role `ca` can transition `awaiting_ca_approval → approved_queued` via Spec 3.
2. **Exact Preview:** Before approval, server generates and freezes the exact Tally XML + human-readable double-entry preview (Debit/Credit lines, ledger names, balanced sum check `sum(dr) == sum(cr)`).
3. **Reversible Tagging:** Every pushed voucher injects `[CAAPP:<push_uuid_short>]` into `NARRATION` and stores the tag on `tally_push_requests` so staff can filter/reverse it in Tally.
4. **Logged Execution & No Silent Failures:** `tally_push_attempts` logs `attempted_by`, `attempted_at`, `request_xml_sha256`, `tally_response_xml`, `tally_created_guid`, `http_status`, and `error_message`. Any `<LINEERROR>` or `CREATED=0` response from Tally marks the push `failed_retryable` and raises a high-visibility alert in Spec 3.
5. **Post-Push Pull & Re-Reconcile:** Immediately upon `CREATED=1`, River enqueues an incremental Tally pull for that voucher's period followed by a reconciliation re-run; only when the pushed voucher is confirmed back in `tally_vouchers` and the target finding closes does the push reach `verified_closed`.

---

## 7. Test Suite & Acceptance Criteria ("Done When")

1. **Automated Sync Test:** Mock Tally HTTP server (plus real TallyPrime test company fixture) completes full sync and incremental sync detecting a modified voucher via `ALTERID`.
2. **Form Generation Parity:** GSTR-1 JSON, GSTR-3B JSON, Form 140 (26Q) `.txt`, and EPF ECR generated for a test month match golden hand-prepared files byte-for-byte (or canonical JSON equality); Form 140 passes the official government **FVU utility** with zero errors.
3. **Planted Differences & Zero False Positives:**
   - Clean dataset produces **0 findings**.
   - Dataset with 4 planted differences (GSTR-1 turnover mismatch, missing GSTR-2B purchase invoice, TDS deduction vs Form 168 gap, ₹20 GST shortfall carried into next month) produces all 4 findings with accurate paise differences, forward impact chains, and liability carry-forward (`₹120` expected next month).
4. **End-to-End Push Safeguard Test:** Non-CA approval attempt returns `403 Forbidden`; CA approval executes tagged XML push, triggers automatic post-push pull + reconciliation re-run, and closes the finding (`closed_fixed`).
