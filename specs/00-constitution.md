# Spec 00-A: Engineering Constitution & Architectural Invariants

This constitution defines the **non-negotiable principles** that govern every specification, schema, API, UI screen, background job, and test in the **CA Compliance and Reconciliation App**. Any implementation that violates an invariant below is considered defective and must be rejected during review.

---

## 1. Single Codebase, Dual Deployment Modes

One repository produces two supported runtime modes without code forks:

| Mode | Runtime Topology | Data Residency |
| --- | --- | --- |
| **Offline Windows App** | Tauri 2 desktop app on the CA's PC; embedded Go server (`chi`) runs locally (via `kardianos/service` or Tauri sidecar) and optionally serves staff browsers over the office LAN. | Local PostgreSQL 17 on the CA's PC. |
| **Cloud Web App** | Go server + PostgreSQL 17 behind Caddy HTTPS reverse proxy on Google Cloud (Mumbai region, `asia-south1`). A lightweight Windows service (`tally-connector`, built from the same Go codebase) runs on the Tally PC and communicates with the cloud server over HTTPS. | Encrypted PostgreSQL 17 + encrypted object storage in Mumbai. |

**Invariant:** Every HTTP API route, business rule, River job, and React screen MUST behave identically in both modes. Environment-specific differences are isolated strictly behind Go interfaces (`FileStore`, `Notifier`, `TallyTransport`, `LLMTransport`).

---

## 2. Data Privacy, Masking & Offline Resilience

1. **Offline Data Boundary:** In Offline mode, client financial records MUST NEVER leave the office LAN. The sole permitted outbound network call is a **masked text snippet** sent to the configured LLM endpoint (e.g., an unrecognized Tally ledger name and surrounding context words).
2. **Mandatory Redaction Before LLM Calls:** Every outbound LLM prompt MUST pass through the deterministic `internal/llm/masker` pipeline, which strips or replaces:
   - PAN (`[A-Z]{5}[0-9]{4}[A-Z]`), TAN (`[A-Z]{4}[0-9]{5}[A-Z]`), GSTIN (`[0-9]{2}[A-Z]{5}[0-9]{4}[A-Z][1-9A-Z]Z[0-9A-Z]`), CIN, DIN, Aadhaar, Udyam, bank account/IFSC numbers, phone numbers, emails.
   - Known company legal/trade names, director names, and party/vendor names (dictionary replacement using placeholders like `[PARTY_1]`, `[COMPANY]`).
   - Monetary amounts and invoice numbers (replaced with `[AMOUNT]`, `[INV_REF]`).
3. **Offline Queue Resilience:** If internet connectivity is unavailable, LLM-dependent tasks MUST enqueue in PostgreSQL via River (`llm_queue`) and pause gracefully without blocking onboarding, Tally sync, deterministic form preparation, reconciliation, CA review, or reporting.
4. **Zero Client Data in Logs:** Structured logging (`log/slog`) MUST log only entity UUIDs, status codes, durations, and error classes—NEVER PAN, GSTIN, party names, ledger narrations, amounts, or file contents.

---

## 3. Deterministic Computation & Financial Precision

1. **Code Computes, LLM Only Classifies/Proposes:**
   - **LLM is ONLY permitted for:** matching unknown labels (Tally ledger names, form fields, PDF headings) to canonical concepts; proposing initial field mappings for new forms (requiring one-time CA approval); extracting candidate figures from unstructured narrative PDFs (requiring verification).
   - **LLM is NEVER permitted for:** calculating tax liabilities, totals, interest, depreciation, late fees, comparing values, or deciding reconciliation findings/risk scores.
2. **Integer Money Representation:** All monetary amounts are stored as **whole paise in `int64` (`BIGINT` in PostgreSQL)**, or `shopspring/decimal` for intermediate rate/percentage arithmetic (e.g., GST rates, TDS rates, interest per day) before deterministic banker's/statutory rounding back to `int64` paise. Floating-point (`float32`/`float64`) is strictly forbidden for money.
3. **Reproducibility:** Given identical inputs (Tally snapshot + uploaded portal files + rule version), form preparation and reconciliation MUST produce bit-for-bit identical outputs on every run.
4. **Neutral Findings Language:** Reconciliation findings MUST NEVER label a value "wrong" or "error". Findings always present: *Source A value*, *Source B value*, *Difference (`differs by ₹X`)*, *Source entries / document page*, and *Affected downstream forms*.

---

## 4. Data-Driven Tax Law & Dual Form Numbering

1. **Thresholds & Deadlines as Data:** Statutory thresholds (e.g., turnover ≥ ₹2 Cr, ₹5 Cr, ₹50 Cr, ₹100 Cr; paid-up capital ≥ ₹5 Cr, ₹10 Cr; employee counts 10 / 20; ESIC wage ceiling ₹21,000), due dates, and government extensions MUST live in versioned PostgreSQL tables (`applicability_rules`, `form_definitions`, `due_date_rules`, `due_date_extensions`), NEVER hard-coded in Go or TypeScript.
2. **Dual Income Tax Form Numbering:** Both legacy Income-tax Act, 1961 form numbers (mandatory for FY 2025-26) and new Income-tax Act, 2025 form numbers (FY 2026-27 onward) MUST be modeled natively in `form_definitions` and resolved automatically per financial year (e.g., `24Q` ↔ `Form 138`, `26Q` ↔ `Form 140`, `27Q` ↔ `Form 144`, `27EQ` ↔ `Form 143`, `16` ↔ `Form 130`, `16A` ↔ `Form 131`, `3CA/3CB/3CD` ↔ `Form 26`, `3CEB` ↔ `Form 48`, `29B` ↔ `Form 66`, `61A` ↔ `Form 165`, `26AS` ↔ `Form 168`, `15CA/CB` ↔ `Form 145/146`).
3. **CA Sign-Off & Paired Testing:** Every applicability rule and reconciliation rule requires:
   - At least one **passing** and one **failing** unit test in `go test` (table-driven tests).
   - CA verification metadata (`ca_verified_by`, `ca_verified_at`) before go-live activation.

---

## 5. Governance, Approvals & Tally Write Safeguards

1. **Strict RBAC:** Four built-in roles: `admin`, `ca`, `manager`, `trainee`.
   - **Only `ca`** can approve prepared forms, approve edits to forms, accept/override risk flags, and authorize Tally push entries.
   - `manager` can review, annotate, assign tasks, and escalate.
   - `trainee` can onboard companies, upload documents, trigger Tally pulls, and prepare drafts.
   - `admin` manages users, roles, system configuration, and rule extensions (cannot approve CA filings unless also granted CA role authority—modeled cleanly via role permissions).
2. **Five-Step Tally Push Safeguard:** No write to TallyPrime may bypass:
   1. Explicit CA approval in Spec 3.
   2. Exact XML/voucher preview shown to the CA prior to approval.
   3. Deterministic reference tag in voucher narration/type (`[CAAPP:<push_id>]`) enabling search & reversal.
   4. Full push execution log (user, timestamp, XML payload hash, Tally response) with visible failure reporting and retry—never silent.
   5. Automatic post-push pull of affected Tally vouchers and reconciliation re-run to confirm the entry landed accurately.
3. **Append-Only Audit Log:** Every state-changing action (rule change, form status transition, review decision, value edit, Tally push, role change) MUST append an immutable record to `audit_logs` capturing actor, timestamp, entity, action, old JSONB snapshot, and new JSONB snapshot. Database triggers/permissions prevent `UPDATE`/`DELETE` on `audit_logs`.

---

## 6. Pluggable OpenAI-Compatible LLM Strategy

1. The LLM client targets the **OpenAI Chat Completions API** wire format (`POST /v1/chat/completions` with JSON schema / structured output support).
2. Configuration selects the provider via environment variables:
   - `LLM_PROVIDER=mock` — deterministic offline test stub (default in unit tests and CI).
   - `LLM_PROVIDER=openai` — OpenAI API (`OPENAI_API_KEY`) for rapid development/validation.
   - `LLM_PROVIDER=vllm` — self-hosted **vLLM** serving **Gemma 4 31B** (or **Gemma 4 26B MoE**) on Google Cloud `g2-standard-8` (1× NVIDIA L4 24 GB, Mumbai) for production.
3. Switching providers requires zero code changes—only `LLM_PROVIDER`, `LLM_BASE_URL`, `LLM_MODEL`, and `LLM_API_KEY`.

---

## 7. Spec-Driven Development Workflow

1. **Specs are the Source of Truth:** All implementation follows `specs/00-constitution.md` → `specs/00-shared-foundation.md` → `specs/01..04-*.md` + `specs/contracts/schema.sql` + `specs/contracts/openapi.yaml`.
2. **Contract-First Development:** Schema changes go through `goose` migrations + `sqlc generate`; API changes update `openapi.yaml` and regenerate/align TypeScript types.
3. **Definition of Done per Spec:** Code compiles cleanly, `go test -race ./...` passes with pass/fail tests per rule, Playwright E2E flows pass, and all spec-specific "Done when" benchmarks are verified.
