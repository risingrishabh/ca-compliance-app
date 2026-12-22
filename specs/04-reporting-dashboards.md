# Spec 04: Reporting Dashboards

**Owner:** Praveen Sharma (after Spec 1; discovery interviews started in Week 1 by Ayan Mallick Choudhury)  
**Timeline:** Weeks 1–5 (Research Weeks 1–3; Build & Exports Weeks 4–5, finishing 29 Jan 2027)  
**Goal:** Validate which management and compliance reports CAs and company finance heads actually rely on, then build fast, read-only, filterable interactive dashboards with one-click Excel and PDF exports backed exclusively by Spec 1–3 data.

---

## 1. Phase 1 — Discovery & Validation Research (Section 4.1)

Before locking the final v1 report set (target end of Week 3 / start of Week 4):
1. **Interviews:** Conduct structured interviews with **5–10 practicing CAs** and **3–5 company finance heads / CFOs**.
2. **Interview Guide Deliverables:**
   - Current reports produced manually today (frequency, audience, time spent per cycle, pain points).
   - Collection of anonymized sample Excel/PDF reports used in practice.
   - Prioritization matrix ranking each report by *Frequency × Time Saved × Decision Value*.
3. **Research Sign-Off Artifact:** Written report (`specs/research/spec4-report-research.md`) signed off by the CA team locking the final v1 report list and column layouts.

---

## 2. Core Data Principles (Section 4.3)

- **Zero Separate Data Entry:** Every report reads strictly from PostgreSQL tables populated by Spec 1 (companies, obligations, filings), Spec 2 (Tally snapshots, vouchers, GSTR-2B/Form 168 matches, liability ledger), and Spec 3 (findings, risk scores, review queue, audit logs).
- **Consistent Filters Across All Reports:**
  - `company_id` (single client, multiple clients, or all accessible clients)
  - `financial_year` (e.g., `2025-26`, `2026-27`) + optional `from_date` / `to_date` or `period_key`
  - `form_type` / `tax_domain` (`GST`, `TDS`, `Income Tax`, `MCA`, `Labour`)
  - `assignee_id` (for CA firm workload & oversight reports)
- **Role-Scoped Visibility:** Trainees see only their assigned clients; Managers/CAs/Admins see firm-wide data.
- **Exact Money Precision:** All aggregations sum `BIGINT` paise in PostgreSQL views and format cleanly to Indian currency (`₹12,34,567.89`) on display and export.

---

## 3. Starting Report Catalog (Section 4.2 — To Be Confirmed via Research)

| # | Report Key | Audience | Primary Data Source (Views) | Visuals & Key Columns |
| :-: | --- | --- | --- | --- |
| 1 | `compliance_status` | CA, Company | `vw_report_compliance_status` (Spec 1 + 3) | Stacked status bar chart (Filed / Approved / Under Review / Overdue) + table: Form (FY-correct label), Period, Due Date (with extension note), Status, Filed Date, Ack Number |
| 2 | `due_date_calendar` | CA | `vw_report_due_calendar` (Spec 1) | Weekly/Monthly calendar heat strip + Overdue list with deterministic statutory late-fee estimate (e.g., GST Sec 47 ₹50/day or ₹20/day nil; TDS Sec 234E ₹200/day capped at TDS amount) |
| 3 | `tax_due_vs_paid` | CA, Company | `mv_report_tax_due_vs_paid` (Spec 2) | Grouped ECharts bar+line chart by month (GST, TDS, PF, ESIC): Opening Shortfall, Current Due, Paid, Closing Outstanding, Accrued Interest |
| 4 | `reconciliation_summary` | CA | `mv_report_reconciliation_summary` (Spec 2 + 3) | Breakdown by match pair & severity: Open vs Closed count, Total Difference Value (₹), Average Time-to-Close |
| 5 | `gst_itc_report` | CA, Company | `mv_report_gst_itc` (Spec 2) | Books vs GSTR-2B by month & supplier: Matched ITC, Missing in GSTR-2B (at risk), Excess in GSTR-2B (unbooked), Invoice-level drilldown |
| 6 | `tds_credit_report` | CA, Company | `mv_report_tds_credit` (Spec 2) | Books TDS Receivable/Deducted vs Form 168 (26AS): Matched, Missing, Short-credit by deductor/deductee PAN |
| 7 | `client_risk_trend` | CA | `mv_report_client_risk_trend` (Spec 3) | Multi-series ECharts line chart plotting `company_risk_score_history` over months per client with high-risk threshold band |
| 8 | `team_workload` | CA | `vw_report_team_workload` (Spec 1 + 3) | Horizontal bar chart + table per trainee/manager: Assigned Clients, Open Review Tasks, Forms Due This Week, Overdue Items |
| 9 | `monthly_mis` | Company | `mv_report_monthly_mis` (Spec 2) | Monthly P&L waterfall/trend, Balance Sheet summary, and key ratios from Tally snapshots (Gross Margin %, EBITDA %, Current Ratio, Debtor/Creditor Days) |
| 10 | `filing_history` | CA, Company | `vw_report_filing_history` (Spec 1 + 3) | Complete multi-year compliance ledger with Form, FY, Period, Filed Date, Acknowledgement Number, and linked filed artifact download |

---

## 4. Database Views & Refresh Strategy

- **Real-time Views (`vw_report_*`):** Used for lightweight operational reports (`compliance_status`, `due_date_calendar`, `team_workload`, `filing_history`) where instant freshness after a CA action is expected.
- **Materialized Views (`mv_report_*`):** Used for heavy multi-period aggregations (`tax_due_vs_paid`, `reconciliation_summary`, `gst_itc`, `tds_credit`, `client_risk_trend`, `monthly_mis`).
  - Created with `UNIQUE INDEX` so PostgreSQL executes `REFRESH MATERIALIZED VIEW CONCURRENTLY` without blocking readers.
  - Refreshed automatically by a **River** job:
    - Nightly at 02:00 IST, AND
    - Debounced (e.g., 30s coalesce) immediately after any Tally sync, reconciliation run, or CA approval completes.
  - Every report response includes `data_as_of` timestamp so users always know freshness.

---

## 5. Interactive Frontend & Export Engine

### 5.1 Frontend (`Apache ECharts` + `TanStack Table`)
- Each report page renders a consistent layout:
  1. Filter bar (Client, FY, Period/Date Range, Form/Domain) + `Export Excel (.xlsx)` & `Export PDF (.pdf)` buttons.
  2. KPI summary cards (3–4 headline figures in INR / counts).
  3. **Apache ECharts (`echarts-for-react`)** responsive chart with INR tooltip formatting.
  4. **TanStack Table** supporting sorting, column pinning, pagination/virtualization for large GST/TDS tables, and click-through drilldown into Spec 2/3 records.

### 5.2 Server-Side Exports (Go)
- **Excel Export (`github.com/xuri/excelize/v2`):**
  - Endpoint: `GET /api/v1/reports/{report_key}/export?format=xlsx&...filters`
  - Styled workbook: Cover/Summary sheet with firm header, client PAN/GSTIN, FY, applied filters, and generation timestamp; Data sheet with Indian number format (`₹#,##,##0.00`), frozen header row, auto-width columns, and Excel `SUM` totals row.
- **PDF Export (`github.com/johnfercher/maroto/v2`):**
  - Endpoint: `GET /api/v1/reports/{report_key}/export?format=pdf&...filters`
  - Print-ready A4 (portrait or landscape based on column count) with firm/client header, KPI box, clean paginated tables, page numbers (`Page X of Y`), and `Generated by CA Compliance App on <IST timestamp>` footer.
- Exports stream directly with `Content-Disposition: attachment` and log only metadata (`report_key`, `format`, `row_count`, `actor_user_id`) to `audit_logs`—no client figures in server logs.

---

## 6. Test Suite & Acceptance Criteria ("Done When")

1. **Research Approval:** `specs/research/spec4-report-research.md` is completed from CA/finance-head interviews and explicitly approved by the CA team.
2. **Numerical Accuracy Tests (`go test`):** Every approved report's SQL view and Go aggregator is tested against a seeded multi-month test dataset and verified to match **hand-calculated expected totals to the exact paise** (zero rounding drift).
3. **Export Integrity Tests:**
   - Automated `go test` reads back generated `.xlsx` files via `excelize` and asserts sheet names, cell totals, and row counts match the JSON API response.
   - Automated `go test` verifies generated `.pdf` files via `maroto` render cleanly with non-zero pages and valid PDF header.
4. **Performance & RBAC Tests:**
   - Trainee user requesting another trainee's client report receives `403 Forbidden` (or filtered strictly to assigned clients).
   - Materialized view concurrent refresh completes cleanly while read queries execute.
