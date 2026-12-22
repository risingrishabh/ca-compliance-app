# Spec 01: Company Onboarding and Form Decision

**Owner:** Praveen Sharma  
**Timeline:** Weeks 1–3 (28 Dec 2026 – 15 Jan 2027)  
**Goal:** Onboard a client company, collect structured profile & branching answers, deterministically compute applicable statutory forms via data-driven rules, generate the financial year compliance calendar (including mid-year backlog), produce the tailored document checklist, and automatically detect mid-year threshold crossings via monthly re-checks.

---

## 1. End-to-End Flow

1. **Company Profile Creation:** Trainee/Manager/CA creates company record with statutory identifiers, GSTINs, registrations, directors, signatories/DSCs, auditor, accounting software, and CA firm assignees.
2. **Branching Questionnaire:** User completes Sections A–H. Questions dynamically appear only when prior answers make them relevant (driven by a versioned JSON question tree stored in PostgreSQL).
3. **Deterministic Applicability Evaluation:** Go evaluates all active CA-verified rules (`applicability_rules` JSONB + `expr-lang/expr`) against company details + answers + statutory threshold table to produce `company_applicable_forms`.
4. **Compliance Calendar & Backlog Generation:** For the selected Financial Year (April 1 – March 31), generates all `compliance_obligations` with exact due dates (accounting for GSTIN-level monthly/QRMP cadence, AGM-relative MCA dates, and government extensions). Any period whose due date falls **before the onboarding month** (and is not recorded as already filed in Section H) is flagged `is_backlog = true` and `status = 'overdue'`.
5. **Tailored Required Document Checklist:** Generates `company_document_requirements` (Once, Monthly-if-not-Tally, Monthly-always, Yearly, Large-company extras). Tally users automatically skip monthly raw vouchers/bank/sales/purchase uploads that Tally holds.
6. **Monthly Threshold Re-Check:** River periodic job runs on the 1st of every month against updated Tally/payroll/turnover/state figures. When a previously inapplicable form crosses a threshold, it is added to `company_applicable_forms`, obligations are generated, and an alert is pushed to the CA review queue (Spec 3) + Desktop/Email notifier.

---

## 2. Company Details Data Specification (Section 1.2)

### 2.1 Core Company Fields
| Field | Type / Format | Required | Validation Rule |
| --- | --- | :---: | --- |
| `legal_name` | string | Yes | 2–200 chars |
| `trade_name` | string | Yes | 1–200 chars (defaults to `legal_name` if same) |
| `entity_type` | enum | Yes | `pvt_ltd`, `public_ltd`, `opc`, `llp`, `partnership`, `proprietorship` |
| `cin` | string | Conditional | Required for Company (`[LU][0-9]{5}[A-Z]{2}[0-9]{4}[A-Z]{3}[0-9]{6}`); LLPIN for LLP |
| `date_of_incorporation` | date | Yes | `<= today` |
| `pan` | string | Yes | `^[A-Z]{5}[0-9]{4}[A-Z]$` |
| `tan` | string | If deducts TDS | `^[A-Z]{4}[0-9]{5}[A-Z]$` |
| `registered_address` | jsonb | Yes | `line1, line2, city, state_code, pincode (6 digits)` |
| `registered_state_code` | char(2) | Yes | Valid Indian GST state code (`01`–`38`) |
| `email`, `phone` | string | Yes | Valid RFC email; 10-digit Indian mobile/landline |
| `udyam_number` | string | If MSME | `^UDYAM-[A-Z]{2}-[0-9]{2}-[0-9]{7}$` |
| `iec_code` | string | If exporter/importer | 10-char PAN-based IEC |
| `dpiit_number` | string | If DPIIT startup | `^DIPP[0-9]+$` |
| `accounting_software` | enum | Yes | `tally`, `other`, `none` |
| `books_maintained_upto` | date | Yes | Date up to which books are currently updated |
| `assigned_trainee_id` | uuid | Yes | Active user with role `trainee` |
| `assigned_manager_id` | uuid | Yes | Active user with role `manager` |
| `assigned_ca_id` | uuid | Yes | Active user with role `ca` |

### 2.2 Child Entities
1. **`company_gstins`** (0..N rows): `gstin` (15-char checksum validated), `state_code`, `registration_type` (`regular`, `composition`, `isd`, `sez`), `filing_frequency` (`monthly`, `qrmp`), `qrmp_group` (`group_1_22nd`, `group_2_24th` derived from state code), `effective_from`, `is_active`.
2. **`company_labour_registrations`** (0..N rows): `registration_type` (`pf`, `esic`, `pt`, `lwf`), `state_code`, `registration_number`, `effective_from`.
3. **`company_directors`** (1..N rows): `full_name`, `din` (8-digit, required for companies), `pan`, `designation`, `email`, `mobile`, `is_authorised_signatory`, `has_dsc`, `dsc_expiry_date`.
4. **`company_auditors`** (1..N rows for companies): `firm_name`, `frn`, `partner_name`, `membership_number`, `appointment_fy`, `tenure_years`.

---

## 3. Branching Questionnaire Tree (Section 1.3)

Stored as versioned JSONB in `question_trees (id, version, schema_jsonb, is_active)`. Every question node defines:
```json
{
  "key": "gst.turnover_above_5cr",
  "section": "D",
  "label": "Did aggregate turnover exceed ₹5 crore in any preceding FY since 2017-18?",
  "type": "boolean",
  "visible_when": "answers['gst.registered'] == true",
  "required_when": "answers['gst.registered'] == true"
}
```
Both frontend (React Hook Form + Zod dynamic resolver) and backend (`expr` validation) evaluate `visible_when` identically.

### Question Groups & Branching Triggers
- **A. Type & Age:** `entity_type`, `date_of_incorporation`, `is_subsidiary`, `has_subsidiaries`, `is_small_company` (auto-suggested from Companies Act Sec 2(85) thresholds: paid-up ≤ ₹4 Cr & turnover ≤ ₹40 Cr, non-holding/non-subsidiary), `is_dpiit_startup`, `msme_category` (`none`, `micro`, `small`, `medium`).
- **B. Sector & Business:** `sector` (`it_services`, `manufacturing`, `trading`, `real_estate`, `healthcare`, `insurance`, `nbfc`, `ecommerce`, `other`), `supply_nature` (`goods`, `services`, `both`), `sells_on_marketplaces`, `holds_stock`, `does_job_work`.
- **C. Size (all monetary inputs stored in `int64` paise):** `prev_fy_turnover_paise`, `expected_fy_turnover_paise`, `paid_up_capital_paise`, `net_worth_paise`, `net_profit_paise`, `total_employees`, `employees_by_state` (`map[state_code]int`), `employees_earning_upto_21000` (count), `uses_contract_labour` (bool + count), `states_with_offices` (array of state codes).
- **D. GST:** `gst.registered` → branches to: `gst.gstin_count`, `gst.filing_frequency` (per GSTIN), `gst.turnover_above_2cr`, `gst.turnover_above_5cr`, `gst.has_exports`, `gst.has_lut`, `gst.common_costs_across_gstins` (ISD trigger), `gst.has_rcm_services`.
- **E. Income Tax & TDS:** `it.tax_regime` (`old`, `115baa`, `115bab`, `115bac`), `it.above_tax_audit_limit`, `it.cash_receipts_or_payments_above_5pct`, `tds.deducts_tds` → branches to `tds.payment_types` (`salary`, `rent`, `contractors`, `professionals`, `commission`, `interest`, `non_residents`), `tcs.collects_tcs`, `it.has_foreign_group_txns`, `it.pays_mat`, `it.advance_tax_payable`, `it.has_sft_txns`, `it.foreign_tax_paid`.
- **F. Company Law** *(visible only if `entity_type in ['pvt_ltd', 'public_ltd', 'opc']`)*: `mca.last_agm_date`, `mca.has_loans_or_deposits`, `mca.has_mse_dues_beyond_45d`, `mca.meets_csr_thresholds` (auto-hinted from net worth ≥ ₹500 Cr OR turnover ≥ ₹1,000 Cr OR net profit ≥ ₹5 Cr), `mca.in_cost_audit_sector`, `mca.has_foreign_investment` (FDI/ODI).
- **G. Labour:** `labour.pf_registered`, `labour.esic_registered`, `labour.pt_states`, `labour.lwf_states`, `labour.ten_or_more_employees` (derived/confirmed from `total_employees >= 10`).
- **H. History:** `history.filed_forms` (array of `{form_code, period_key, filed_date, ack_number}`), `history.previous_ca_name`, `history.previous_software`, `history.open_notices_or_demands`, `history.known_unpaid_tax_dues`.

---

## 4. Data-Driven Applicability Rules Engine (Section 1.4)

### 4.1 Statutory Thresholds Table (`statutory_thresholds`)
All numeric thresholds are stored as versioned rows per `effective_fy` so law amendments update data, never Go code:
- `mgt8_paidup_paise` = `10000000000` (₹10 Cr)
- `mgt8_turnover_paise` = `50000000000` (₹50 Cr)
- `aoc4_xbrl_paidup_paise` = `5000000000` (₹5 Cr)
- `aoc4_xbrl_turnover_paise` = `100000000000` (₹100 Cr)
- `gstr9_turnover_paise` = `2000000000` (₹2 Cr)
- `gstr9c_einvoice_turnover_paise` = `5000000000` (₹5 Cr)
- `epf_employee_threshold` = `20`
- `esic_employee_threshold` = `10`
- `esic_wage_ceiling_paise` = `2100000` (₹21,000/month)
- `posh_employee_threshold` = `10`
- `csr_networth_paise` = `500000000000` (₹500 Cr), `csr_turnover_paise` = `1000000000000` (₹1,000 Cr), `csr_netprofit_paise` = `5000000000` (₹5 Cr)

### 4.2 Dual Form Numbering Table (`form_definitions`)
Each form has a stable canonical `form_code` plus FY-resolved display codes:

| Canonical Code | FY 2025-26 Label (1961 Act) | FY 2026-27+ Label (2025 Act) | Domain | Scope |
| --- | --- | --- | --- | --- |
| `ITR_6` | ITR-6 | ITR-6 | Income Tax | Company |
| `TDS_SAL_Q` | Form 24Q | Form 138 | TDS | Company |
| `TDS_SAL_CERT` | Form 16 | Form 130 | TDS | Company |
| `TDS_RES_Q` | Form 26Q | Form 140 | TDS | Company |
| `TDS_RES_CERT` | Form 16A | Form 131 | TDS | Company |
| `TDS_NRI_Q` | Form 27Q | Form 144 | TDS | Company |
| `TDS_NRI_CERT` | Form 15CA/15CB | Form 145/146 | TDS | Company |
| `TCS_Q` | Form 27EQ | Form 143 | TCS | Company |
| `TAX_AUDIT` | Form 3CA/3CB/3CD | Form 26 | Income Tax | Company |
| `TP_AUDIT` | Form 3CEB | Form 48 | Income Tax | Company |
| `MAT_REPORT` | Form 29B | Form 66 | Income Tax | Company |
| `SFT_RETURN` | Form 61A | Form 165 | Income Tax | Company |
| `FTC_CLAIM` | Form 67 | Form 67 | Income Tax | Company |
| `TAX_CREDIT_STMT` | Form 26AS | Form 168 | Income Tax | Reference |
| `TDS_CHALLAN` | Monthly TDS Challan | Monthly TDS Challan | TDS | Company |
| `ADVANCE_TAX` | Advance Tax | Advance Tax | Income Tax | Company |
| `AOC_4` | AOC-4 | AOC-4 | MCA | Company |
| `AOC_4_XBRL` | AOC-4 XBRL | AOC-4 XBRL | MCA | Company |
| `AOC_4_CFS` | AOC-4 CFS | AOC-4 CFS | MCA | Company |
| `MGT_7` | MGT-7 | MGT-7 | MCA | Company |
| `MGT_7A` | MGT-7A | MGT-7A | MCA | Company |
| `MGT_8` | MGT-8 | MGT-8 | MCA | Company |
| `ADT_1` | ADT-1 | ADT-1 | MCA | Company |
| `DIR_3_KYC` | DIR-3 KYC | DIR-3 KYC | MCA | Per Director |
| `DPT_3` | DPT-3 | DPT-3 | MCA | Company |
| `CSR_2` | CSR-2 | CSR-2 | MCA | Company |
| `CRA_2` / `CRA_4` | CRA-2, CRA-4 | CRA-2, CRA-4 | MCA | Company |
| `MSME_1` | MSME-1 | MSME-1 | MCA | Company |
| `FLA_RETURN` | FLA Return | FLA Return | FEMA/RBI | Company |
| `GSTR_1` | GSTR-1 | GSTR-1 | GST | Per GSTIN |
| `GSTR_3B` | GSTR-3B | GSTR-3B | GST | Per GSTIN |
| `PMT_06` | PMT-06 | PMT-06 | GST | Per QRMP GSTIN |
| `GSTR_9` | GSTR-9 | GSTR-9 | GST | Per GSTIN |
| `GSTR_9C` | GSTR-9C | GSTR-9C | GST | Per GSTIN |
| `E_INVOICING` | E-Invoicing Mandate | E-Invoicing Mandate | GST | Per GSTIN |
| `LUT_RFD_11` | LUT (RFD-11) | LUT (RFD-11) | GST | Per GSTIN |
| `GSTR_6` | GSTR-6 (ISD) | GSTR-6 (ISD) | GST | Per ISD GSTIN |
| `ITC_04` | ITC-04 | ITC-04 | GST | Per GSTIN |
| `EPF_ECR` | EPF ECR | EPF ECR | Labour | Company |
| `ESIC_CONTRIB` | ESIC Contribution | ESIC Contribution | Labour | Company |
| `PT_RETURN` | Professional Tax | Professional Tax | Labour | Per PT State |
| `LWF_RETURN` | Labour Welfare Fund | Labour Welfare Fund | Labour | Per LWF State |
| `UNIFIED_LABOUR` | Unified Annual Labour Return | Unified Annual Labour Return | Labour | Company |
| `POSH_ANNUAL` | POSH Annual Report | POSH Annual Report | Labour | Company |
| `CONTRACT_LABOUR` | Contract Labour Returns | Contract Labour Returns | Labour | Company |

### 4.3 Rule Expression Catalog (`expr-lang/expr`)
Every rule in `applicability_rules` compiles once and runs against an immutable `RuleEnv` struct (`Company`, `Answers`, `Thresholds`). All 32 rules from Section 1.4 of `plan.md` are seeded with explicit pass/fail test fixtures:
1. **Company baseline:** `isCompany` → `ITR_6, AOC_4, ADT_1, DIR_3_KYC, DPT_3` (+ `ADVANCE_TAX` when `answers.it.advance_tax_payable == true`; `MGT_7A` if `answers.is_small_company || company.entity_type == 'opc'` else `MGT_7`).
2. **MGT-8:** `isCompany && (answers.paid_up_capital_paise >= thresholds.mgt8_paidup_paise || answers.prev_fy_turnover_paise >= thresholds.mgt8_turnover_paise)`.
3. **AOC-4 XBRL:** `isCompany && (answers.paid_up_capital_paise >= thresholds.aoc4_xbrl_paidup_paise || answers.prev_fy_turnover_paise >= thresholds.aoc4_xbrl_turnover_paise)` (supersedes standard `AOC_4`).
4. **AOC-4 CFS:** `isCompany && answers.has_subsidiaries`.
5. **CSR-2:** `isCompany && (answers.mca.meets_csr_thresholds || answers.net_worth_paise >= thresholds.csr_networth_paise || answers.prev_fy_turnover_paise >= thresholds.csr_turnover_paise || answers.net_profit_paise >= thresholds.csr_netprofit_paise)`.
6. **CRA-2 & CRA-4:** `isCompany && answers.mca.in_cost_audit_sector`.
7. **MSME-1:** `isCompany && answers.mca.has_mse_dues_beyond_45d`.
8. **FLA Return:** `isCompany && answers.mca.has_foreign_investment`.
9. **GST Registered:** `answers.gst.registered` → `GSTR_1`, `GSTR_3B` per active GSTIN; if GSTIN is `qrmp`, cadence switches to quarterly + monthly `PMT_06`.
10. **GSTR-9:** `answers.gst.registered && maxTurnover >= thresholds.gstr9_turnover_paise`.
11. **E-Invoicing & GSTR-9C:** `answers.gst.registered && (answers.gst.turnover_above_5cr || maxTurnover >= thresholds.gstr9c_einvoice_turnover_paise)`.
12. **LUT (RFD-11):** `answers.gst.registered && answers.gst.has_exports`.
13. **GSTR-6:** `answers.gst.registered && answers.gst.common_costs_across_gstins`.
14. **ITC-04:** `answers.gst.registered && answers.does_job_work`.
15. **TDS Monthly Challan:** `answers.tds.deducts_tds`.
16. **Form 138/24Q & Form 130/16:** `answers.tds.deducts_tds && ('salary' in answers.tds.payment_types)`.
17. **Form 140/26Q & Form 131/16A:** `answers.tds.deducts_tds && hasAny(answers.tds.payment_types, ['rent','contractors','professionals','commission','interest'])`.
18. **Form 144/27Q & Form 145/146 (15CA/CB):** `answers.tds.deducts_tds && ('non_residents' in answers.tds.payment_types)`.
19. **Form 143/27EQ:** `answers.tcs.collects_tcs`.
20. **Form 26 (3CA/3CB/3CD):** `answers.it.above_tax_audit_limit`.
21. **Form 48 (3CEB):** `answers.it.has_foreign_group_txns`.
22. **Form 66 (29B):** `answers.it.pays_mat`.
23. **Form 165 (61A):** `answers.it.has_sft_txns`.
24. **Form 67:** `answers.it.foreign_tax_paid`.
25. **EPF ECR:** `answers.labour.pf_registered || answers.total_employees >= thresholds.epf_employee_threshold`.
26. **ESIC:** `answers.labour.esic_registered || (answers.total_employees >= thresholds.esic_employee_threshold && answers.employees_earning_upto_21000 > 0)`.
27. **PT & LWF:** per state listed in `answers.labour.pt_states` / `answers.labour.lwf_states`.
28. **Unified Annual Labour Return:** `answers.total_employees > 0`.
29. **POSH Annual Report:** `answers.total_employees >= thresholds.posh_employee_threshold`.
30. **Contract Labour Returns:** `answers.uses_contract_labour`.

Every evaluation records `matched_rule_id`, `rule_version`, and a human-readable `reason` on `company_applicable_forms`.

---

## 5. Due Dates, Extensions & Backlog Logic (Section 1.5)

- **Calendar Engine (`internal/onboarding/calendar.go`):**
  - Driven by `due_date_rules` (frequency: `monthly`, `quarterly`, `half_yearly`, `annual`, `agm_relative`, `installment`) + `due_date_extensions` (optional override by `form_code`, `financial_year`, `period_key`, `state_code`, with Gazette notification reference).
  - Exact statutory rules encoded as data:
    - `GSTR_1`: 11th of next month (QRMP: 13th of month after quarter).
    - `GSTR_3B`: 20th of next month (QRMP: 22nd or 24th based on GSTIN state group).
    - `PMT_06`: 25th of months 1 and 2 of each quarter (for QRMP GSTINs).
    - `TDS_CHALLAN`: 7th of next month; **30 April for March** (special month-12 rule).
    - `TDS_SAL_Q` (138/24Q), `TDS_RES_Q` (140/26Q), `TDS_NRI_Q` (144/27Q): 31 Jul (Q1), 31 Oct (Q2), 31 Jan (Q3), 31 May (Q4).
    - `TCS_Q` (143/27EQ): 15th of month after quarter (15 Jul, 15 Oct, 15 Jan, 15 May).
    - `EPF_ECR`, `ESIC_CONTRIB`: 15th of next month.
    - `ADVANCE_TAX`: 15 Jun, 15 Sep, 15 Dec, 15 Mar.
    - `TDS_SAL_CERT` (130/16): 15 June (following FY).
    - `DPT_3`: 30 June.
    - `FLA_RETURN`: 15 July.
    - `MSME_1`: 30 April (Oct–Mar half), 31 October (Apr–Sep half).
    - `TAX_AUDIT` (Form 26): 30 September.
    - `ITR_6`, `TP_AUDIT` (Form 48): 31 October (30 November if TP audit applies—stored in due-date override rule).
    - `AOC_4` / `MGT_7(A)`: `agm_date + 30 days` / `agm_date + 60 days` (if `last_agm_date` is pending, provisionally anchor to statutory 30 Sep AGM deadline and mark `estimated_due_date = true`).
    - `GSTR_9` / `GSTR_9C`: 31 December (following FY).
- **Backlog Calculation:**
  - Inputs: `onboarding_date`, `financial_year`, `history.filed_forms`.
  - Any obligation in the FY whose `effective_due_date < first_day_of(onboarding_month)`:
    - If matched in `history.filed_forms` → `status = 'filed'`, `ack_number` recorded, `is_backlog = false`.
    - Otherwise → `status = 'overdue'`, `is_backlog = true`.
  - Example verification: A company onboarded on **15 September 2026** for FY 2026-27 with no prior filings automatically marks April–August monthly GST/TDS/EPF/ESIC, Q1 TDS returns (due 31 Jul), June Advance Tax (due 15 Jun), DPT-3 (30 Jun), and FLA (15 Jul) as **backlog**.

---

## 6. Tailored Document Checklist (Section 1.6)

Generated deterministically into `company_document_requirements`:
- **Once (Onboarding):** PAN, CIN certificate, MOA/AOA, TAN (if TDS), GST certificates (per GSTIN), Directors' PAN/DIN/Aadhaar, Bank details, Shareholding list, Last year's audited financials + ITR + Tax Audit report, Opening Trial Balance (if onboarded after April), PF/ESIC/PT/LWF registrations (only for applicable ones), Udyam (if MSME), LUT (if exporter).
- **Monthly — only if `accounting_software != 'tally'`:** Bank statements, sales invoices, purchase bills & expense receipts, salary register (also requested if payroll is not in Tally), tax challans.
- **Monthly — always:** GST portal downloads (filed GSTR-1, GSTR-3B, GSTR-2B per GSTIN).
- **Yearly:** Form 168 (old 26AS) & AIS, customer TDS certificates, fixed-asset register, stock statement (if `holds_stock`), related-party list, board/AGM minutes (if company).
- **Large company extras** *(if turnover ≥ ₹50 Cr OR multi-GSTIN OR has subsidiaries OR foreign group txns)*: ERP exports, per-GSTIN data, e-invoice/e-way bill registers, state payroll, contractor records, transfer pricing docs, subsidiary financials, CSR records.

Uploads use `FileStore` (AES-256-GCM encrypted local folder in offline mode; GCS in web mode) with SHA-256 checksum deduplication and metadata in `uploaded_documents`.

---

## 7. Monthly Threshold Re-Check Job

- **River Job:** `MonthlyThresholdRecheckWorker` (1st of month, 06:00 IST).
- Reads latest live metrics from Spec 2 tables (`tally_vouchers` YTD turnover, payroll employee headcount, new state GSTINs, foreign currency party vouchers).
- Re-runs applicability rules in shadow mode and diffs against `company_applicable_forms`.
- For any newly applicable form:
  1. Inserts into `company_applicable_forms` (`source = 'monthly_recheck'`).
  2. Generates remaining FY `compliance_obligations`.
  3. Creates a `review_queue_items` entry (`item_type = 'new_form_alert'`) for Spec 3.
  4. Emits SSE `alert.new_form_applicable` + triggers desktop notification (offline) or SMTP email via `go-mail` (web).

---

## 8. Test Suite & Acceptance Criteria ("Done When")

1. **Table-Driven Rule Tests (`go test`):** Every single one of the 30+ applicability rules has an explicit **passing** test case and **failing** test case (including boundary checks like `turnover = ₹1,99,99,999.99` vs `₹2,00,00,000.00`).
2. **5 Canonical Test Company Profiles (End-to-End Fixtures):**
   - **Profile 1 — Small IT Services Pvt Ltd:** 8 employees, ₹1.2 Cr turnover, 1 GSTIN (monthly), exports with LUT, small company, Tally user → verifies MGT-7A (not MGT-7), LUT, GSTR-1/3B, TDS 138/140, NO GSTR-9/EPF/ESIC/POSH, reduced Tally document list.
   - **Profile 2 — DPIIT Startup Pvt Ltd (onboarded in September):** 15 employees (2 earning ≤ ₹21,000), ₹3.5 Cr turnover, foreign VC investment (FDI), QRMP GSTIN, non-Tally → verifies ESIC, POSH, FLA return, GSTR-9, quarterly GSTR-1/3B + monthly PMT-06, **April–August backlog items**, full monthly document checklist.
   - **Profile 3 — Manufacturer Pvt Ltd:** 45 employees, ₹18 Cr turnover, job work, holds stock, contract labour, MSE dues > 45 days, cost-audit sector → verifies EPF, ESIC, POSH, Contract Labour, ITC-04, MSME-1, CRA-2/CRA-4, E-invoicing, GSTR-9C, Form 26 (3CD).
   - **Profile 4 — Multi-State Large Company (Public Ltd):** 320 employees across 4 states (MH, KA, DL, TN), ₹120 Cr turnover, ₹12 Cr paid-up capital, 4 GSTINs with common ISD costs, has subsidiaries, foreign group txns, CSR eligible → verifies AOC-4 XBRL, AOC-4 CFS, MGT-7, MGT-8, CSR-2, GSTR-6, Form 48 (3CEB), PT/LWF per state, Large-company document checklist.
   - **Profile 5 — Healthcare Pvt Ltd:** 25 employees, ₹6 Cr turnover, exempt + taxable supplies, non-resident consultant payments, SFT transactions, MAT payable → verifies Form 144/145/146, Form 165 (61A), Form 66 (29B), EPF, POSH.
3. **Mid-Year Backlog Verification:** Profile 2 onboarded in September shows every unfiled April–August obligation as backlog.
4. **FY Dual-Label Verification:** Same company evaluated for FY 2025-26 renders old form numbers (`24Q`, `26Q`, `3CD`, `26AS`), and for FY 2026-27 renders new form numbers (`Form 138`, `Form 140`, `Form 26`, `Form 168`).
