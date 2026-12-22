# Spec 03: CA Review Dashboard and Risk Flags

**Owner:** Ganesh Soni / Ayan Mallick Choudhury  
**Timeline:** Weeks 1–4 (28 Dec 2026 – 22 Jan 2027)  
**Goal:** Give the CA a single high-signal command center to oversee all client companies ranked by risk, inspect findings with source provenance and affected-form dependency graphs, review and edit prepared forms cell-by-cell, execute controlled review actions with automatic forward recalculation and Tally push queueing, and maintain a tamper-proof audit log.

---

## 1. Screens & UX Specification (Section 3.1)

### 1.1 Screen 1 — Client Overview (`/overview`)
- High-density **TanStack Table** listing all client companies accessible to the logged-in user, **default sorted by `risk_score DESC`**.
- Columns:
  - Company Name & Entity Type (with GSTIN count badge)
  - **Risk Score** (numeric + High/Medium/Low visual indicator)
  - Open Findings (`H / M / L` pill counts + total ₹ exposure in Indian numbering)
  - Forms Due Soon (next 15 days)
  - Overdue Forms (count, red badge if `> 0`)
  - Assigned Trainee & Manager
  - Last Tally Sync timestamp + status
- Quick filters: Risk tier, Assigned Trainee, Overdue only, FY selector, Search by name/PAN/GSTIN.
- Clicking a row opens the client's scoped Review Queue & Compliance Calendar.

### 1.2 Screen 2 — Review Task Queue (`/review-queue`)
- Unified inbox of every actionable item awaiting CA or Manager attention, updated live via **Server-Sent Events (`GET /api/v1/events/stream`)**:
  1. `prepared_form` — Draft/Under-review forms from Spec 2 (GSTR-1, GSTR-3B, Form 138/140/144/143, EPF ECR, ESIC).
  2. `reconciliation_finding` — Open High/Medium/Low differences from Spec 2.
  3. `tally_push_preview` — Proposed adjustment journals / missing vouchers / tax liability entries awaiting CA authorization.
  4. `new_form_alert` — Mid-year threshold crossings detected by Spec 1's monthly re-check.
  5. `label_mapping_confirmation` — Low-confidence LLM ledger/field mapping proposals needing one-time confirmation.
- Filterable by `item_type`, `severity`, `company_id`, `assignee`, `status` (`open`, `client_queried`, `resolved`).
- Supports keyboard-friendly triage and live toast/badge increments without page reload.

### 1.3 Screen 3 — Risk Flag Detail Window (`/findings/{finding_id}` or Slide-Over Drawer)
Displays complete forensic context for a single reconciliation finding:
1. **Comparison Card (Neutral Language):** Side-by-side display of *Source A* (e.g., Tally Books), *Source B* (e.g., Filed GSTR-1 / GSTR-2B / Form 168), and **Difference (`Differs by ₹X`)** — never labels either side "wrong".
2. **Source Evidence Panel:** Expandable list of underlying Tally vouchers (voucher no, date, party, narration, amount) or uploaded PDF/JSON page & row references with direct document viewer download.
3. **Affected-Forms Chain View (`React Flow`):** Interactive directed dependency graph highlighting:
   - Origin node (red/amber border)
   - Downstream affected forms (e.g., `GSTR-1 (Apr)` → `GSTR-3B (Apr)` → `GSTR-9 (FY 26-27)` → `GSTR-9C (FY 26-27)`) with edge labels stating the propagation reason and current status of each downstream form.
   - Clicking any node navigates straight to that form's Form View.
4. **Suggested Correction & Preview:** If an adjustment journal or missing voucher resolves the difference, displays the exact double-entry Tally preview (Dr/Cr balanced table + `[CAAPP:<id>]` tag) before approval.
5. **Action Bar (Role-Gated):** Approve Correction, Edit & Approve, Reject (reason required), Ask Client (adds to client query list), Accept Difference (reason required).

### 1.4 Screen 4 — Interactive Form View (`/forms/{prepared_form_id}`)
- Renders the prepared statutory form section-by-section (e.g., GSTR-3B Tables 3.1, 3.2, 4, 5, 6; GSTR-1 B2B/B2CS/CDNR/HSN; Form 140 Challan & Deductee Annexures).
- Every cell shows:
  - Current value (formatted in INR)
  - Visual highlight if changed since prior revision (`previous_value_paise != value_paise`) or if missing/unmapped (`is_missing = true`) or if upstream-impacted (`is_impacted = true`).
  - **Provenance Popover / Side Inspector:** Clicking any cell reveals its exact `formula_description`, contributing Tally vouchers, and linked external document references.
- **Inline CA Edit Mode:** When a CA selects *Edit & Approve*, editable cells accept integer/decimal INR input (converted safely to paise), immediately display a server-computed recalculation preview (updating totals and listing all downstream forms that will recalculate), and apply atomically on confirmation.

---

## 2. Deterministic Risk Flag Classification & Client Risk Scoring (Section 3.2)

### 2.1 Severity Rules (Data-Driven, Evaluated in Go)
| Severity | Trigger Examples | Default Base Weight |
| --- | --- | :---: |
| **High** | Tax liability shortfall (`closing_outstanding_paise > 0`); any overdue compliance obligation; filed return differs from Tally books beyond tolerance; Tally push failure | `50` pts + exposure factor |
| **Medium** | ITC in books not present in GSTR-2B; TDS in books not reflected in Form 168 (26AS); unconfirmed ledger mapping blocking a form | `20` pts + exposure factor |
| **Low** | Rounding/timing difference within configured tolerance (e.g., ≤ ₹100 or ≤ 0.1% with cap); minor metadata warning | `5` pts |

### 2.2 Client Risk Score Formula (Pure Go, Recomputed on Every Event)
```text
risk_score =
    (count_high_findings   * 50)
  + (count_medium_findings * 20)
  + (count_low_findings    * 5)
  + (count_overdue_forms   * 40)
  + min(200, floor(total_high_and_shortfall_exposure_paise / 10_000_000))  // +1 pt per ₹1,00,000 exposed, capped at 200
```
- Stored on `company_risk_scores` (current snapshot) and appended monthly to `company_risk_score_history` (consumed directly by Spec 4's Client Risk Trend report).
- All weights are configurable in `risk_scoring_config` table (never hard-coded).

---

## 3. Review Actions, Recalculation & Form State Machine (Section 3.3)

### 3.1 Form Status Lifecycle
```mermaid
stateDiagram-v2
    [*] --> draft
    draft --> under_review: Submit for review (Trainee/Manager/CA)
    under_review --> approved: Approve / Edit & Approve (CA only)
    under_review --> draft: Reject with reason (CA/Manager)
    approved --> filed: Record acknowledgement number
    approved --> under_review: Any edit or upstream approved change
    filed --> under_review: Revised return / post-filing mismatch flagged
```
**Invariant:** Modifying any field on an `approved` form—either directly or via upstream forward propagation—MUST automatically revert its status to `under_review` and enqueue a fresh review task so no unreviewed change can ever be filed.

### 3.2 Action Semantics (Transactional in Go)
| Action | Allowed Roles | Atomic Server Behavior |
| --- | --- | --- |
| **Approve** | `ca` only | Transitions form/finding to `approved`; propagates updated values along `form_dependencies` DAG (recalculating dependent forms & reverting any `approved` downstream form to `under_review`); if a Tally correction is attached, transitions `tally_push_requests` to `approved_queued` and enqueues River job on `tally_sync`; appends `audit_logs`; emits SSE `review_queue.updated`. |
| **Edit and Approve** | `ca` only | Validates edited field values (`int64` paise); persists new `prepared_form_fields` values while archiving `previous_value_paise`; invokes Spec 2 recalculation service for dependent cells and downstream forms; applies approval + optional Tally push; logs old & new values in `audit_logs`. |
| **Reject** | `ca`, `manager` | Requires non-empty `reason`; leaves form values unchanged; returns form to `draft` (or keeps finding open assigned to trainee); logs reason in `audit_logs`. |
| **Ask Client** | `ca`, `manager` | Requires `query_message`; creates record in `client_queries` (status `open`); marks review item `client_queried` (stays open in queue and client risk count until resolved); logs in `audit_logs`. |
| **Accept Difference** | `ca` only | Requires `reason` (e.g., `"Timing difference — invoice booked in Apr, reported in May GSTR-2B"`); closes finding with status `closed_accepted`; recalculates client risk score; logs in `audit_logs`. |

---

## 4. Access Control & Append-Only Audit Log (Section 3.4)

- **Middleware Enforcement:** Every mutation endpoint checks role permissions server-side (`RequireRole("ca")` on approve, edit-and-approve, accept-difference, approve-tally-push). Frontend hides/disables unauthorized buttons, but server enforcement is the security boundary.
- **Append-Only `audit_logs` Table:**
  - Columns: `id`, `occurred_at`, `actor_user_id`, `actor_role`, `company_id`, `entity_type`, `entity_id`, `action`, `reason`, `old_values_jsonb`, `new_values_jsonb`, `request_id`.
  - PostgreSQL `BEFORE UPDATE OR DELETE` trigger raises an exception (`audit_logs is append-only`), guaranteeing immutability even against application bugs.

---

## 5. Test Suite & Acceptance Criteria ("Done When")

1. **Go Unit & Integration Tests (`go test`):**
   - RBAC matrix test: verifies `trainee` and `manager` receive `403 Forbidden` on Approve, Edit & Approve, Accept Difference, and Tally Push Approval; `ca` succeeds.
   - Forward propagation test: approving an edited GSTR-1 turnover automatically updates GSTR-3B and GSTR-9 cells, marks previously approved GSTR-3B back to `under_review`, and records old/new values in `audit_logs`.
   - Append-only audit test: attempting SQL `UPDATE` or `DELETE` on `audit_logs` fails with DB trigger error.
   - Risk score test: deterministic verification of score ordering across High/Medium/Low flags and overdue forms.
2. **Playwright E2E Tests:**
   - CA logs in → sees Client Overview sorted by highest risk → opens client Review Queue → inspects a Risk Flag with React Flow affected-forms graph → opens Form View and inspects cell provenance → runs *Edit & Approve* → verifies downstream form highlight, SSE live queue decrement, queued Tally push confirmation, and audit trail entry.
   - End-to-end queue clear: CA clears every item in a test client's review queue (Approve, Accept Difference, Ask Client, Tally Push) and verifies client open-item count drops to zero.
