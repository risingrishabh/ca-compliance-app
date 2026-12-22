# Spec-Driven Implementation Tasks (`TASKS.md`)

This task list tracks implementation strictly against `specs/00-constitution.md` through `specs/04-reporting-dashboards.md` and `specs/contracts/*`. **Phase 0 (Shared Foundation)** is the immediate next build milestone once you approve this spec suite.

---

## Phase 0 — Shared Foundation (Week 1 — Ready Next After Spec Approval)
- [ ] **F0.1 Monorepo & Local Infrastructure:** `deploy/docker-compose.yml` (PostgreSQL 17), `Makefile`, `.env.example`, `backend/go.mod`, `backend/sqlc.yaml`, `deploy/Caddyfile`, `.github/workflows/ci.yml` & `release-windows.yml`.
- [ ] **F0.2 Database Migrations & `sqlc`:** Convert `specs/contracts/schema.sql` into `goose` migrations (`0001_foundation.sql`, `0002_domain_schema.sql`), integrate `rivermigrate`, generate `internal/db/sqlcgen`, and verify PostgreSQL 17 startup + append-only `audit_logs` trigger test.
- [ ] **F0.3 Go Server Core (`chi` + `slog` + `kardianos/service`):** Typed config (`offline` vs `web` mode), `/healthz`, `/readyz`, RFC 7807 error middleware, PII-free structured logging, graceful shutdown, and Windows service wrapper entrypoints (`cmd/server`, `cmd/connector`).
- [ ] **F0.4 Auth, Sessions & RBAC (`internal/auth`):** Argon2id password hashing, opaque SHA-256 session tokens, cookie/bearer middleware, role permission matrix (`admin`, `ca`, `manager`, `trainee`), seed bootstrap CLI, and table-driven RBAC tests.
- [ ] **F0.5 Pluggable LLM Gateway & PII Masker (`internal/llm`):** OpenAI-compatible HTTP client supporting `mock`, `openai`, and `vllm` (Gemma 4 31B/26B MoE); deterministic PAN/GSTIN/TAN/CIN/amount/party masker with safety assertion; River `llm_queue` offline deferral + unit tests.
- [ ] **F0.6 Storage, River Jobs & SSE Broker:** Encrypted local `FileStore` (AES-256-GCM) + GCS driver stub; River queue registration (`default`, `tally_sync`, `reconcile`, `llm_queue`, `notifications`); authenticated `/api/v1/events/stream` SSE broker.
- [ ] **F0.7 React + TypeScript + Vite + shadcn/ui Shell (`frontend/`):** Tailwind + shadcn/ui setup, TanStack Query + TanStack Table + React Hook Form + Zod, Indian INR paise formatter (`₹12,34,567.89`), Login screen, Role-aware AppShell (Sidebar, FY switcher, Mode/Connectivity indicator, SSE hook), and Playwright smoke test.
- [ ] **F0.8 Tauri 2 Desktop Shell (`desktop/src-tauri`):** `tauri.conf.json`, `Cargo.toml`, Go sidecar lifecycle hooks, LAN sharing toggle, and desktop notification plugin setup.

---

## Phase 1 — Spec 1: Company Onboarding and Form Decision (Praveen Sharma, Weeks 1–3)
- [ ] **S1.1** Company CRUD + GSTIN, labour registration, director/DSC, and auditor child tables & Zod-validated React forms.
- [ ] **S1.2** Versioned branching questionnaire (`question_trees` JSONB) + dynamic frontend renderer & backend validator.
- [ ] **S1.3** Data-driven applicability engine (`expr-lang/expr`), statutory threshold seed data, dual FY form definitions (`FY 2025-26` old vs `FY 2026-27+` new), and paired pass/fail `go test` table tests for all 30+ rules.
- [ ] **S1.4** Calendar engine, government due-date extensions, AGM-relative dates, and mid-year onboarding backlog generator.
- [ ] **S1.5** Tailored document checklist (Tally vs non-Tally) + encrypted upload endpoint.
- [ ] **S1.6** Monthly River threshold re-check job + new-form alerts (Spec 3 queue + Tauri/SMTP notifier).
- [ ] **S1.7** End-to-end verification across all 5 canonical test company profiles (including September onboarding backlog).

---

## Phase 2 — Spec 2: Tally Integration, Form Preparation & Reconciliation (Durganshu Mishra, Weeks 1–5)
- [ ] **S2.1** TallyPrime HTTP XML/JSON client (`DirectHTTPTransport`), mock Tally test harness, and full/incremental (`ALTERID`) sync workers.
- [ ] **S2.2** Web-mode `cmd/connector` Windows service + HTTPS relay protocol (`/api/v1/connector/*`).
- [ ] **S2.3** Label alias resolver (`label_aliases` → `pg_trgm` → masked LLM → human confirmation).
- [ ] **S2.4** File readers for GST Portal JSON, Excel (`excelize`), digital PDF (`go-pdfium`), and scanned PDF (`gosseract` Tesseract OCR).
- [ ] **S2.5** Deterministic form builders with cell-level provenance (`GSTR-1`, `GSTR-3B`, `PMT-06`, `Form 138/140/144/143` + government FVU `.jar` validation, `EPF ECR`, `ESIC`).
- [ ] **S2.6** Reconciliation engine: 4 match pairs, backward provenance check, forward `form_dependencies` DAG propagation, rolling `tax_liability_ledger` with shortfall carry-forward & interest, and deterministic re-run lifecycle.
- [ ] **S2.7** Push-to-Tally 5-step safeguard state machine (CA-only approval, frozen XML preview, `[CAAPP:<id>]` tag, attempt logging, post-push pull & re-reconcile).

---

## Phase 3 — Spec 3: CA Review Dashboard and Risk Flags (Ganesh Soni / Ayan Mallick Choudhury, Weeks 1–4)
- [ ] **S3.1** Risk scoring engine (`company_risk_scores`, monthly history snapshots) + Client Overview (`TanStack Table`, sorted by risk).
- [ ] **S3.2** Unified live Review Queue screen with SSE updates and filters.
- [ ] **S3.3** Risk Flag detail window with side-by-side neutral diff card, source evidence panel, and **React Flow** affected-forms dependency graph.
- [ ] **S3.4** Interactive Form View with cell provenance popover, changed/missing highlights, and CA inline *Edit & Approve* recalculation preview.
- [ ] **S3.5** Transactional review actions (`approve`, `edit_and_approve`, `reject`, `ask_client`, `accept_difference`), form status regression on edit, RBAC enforcement, audit log viewer, and Playwright end-to-end queue-clear tests.

---

## Phase 4 — Spec 4: Reporting Dashboards (Praveen Sharma + Ayan Discovery, Weeks 1–5)
- [ ] **S4.1** CA & finance head discovery interviews + signed-off `specs/research/spec4-report-research.md`.
- [ ] **S4.2** Real-time SQL views + concurrent-refresh materialized views + River refresh triggers.
- [ ] **S4.3** Interactive Apache ECharts + TanStack Table dashboards for all approved reports.
- [ ] **S4.4** Server-side Excel (`excelize`) and PDF (`maroto`) export streaming + hand-calculated accuracy test suite.

---

## Phase 5 — Integration, CA Verification & Packaging (Week 6)
- [ ] **P5.1** Full end-to-end QA with tester across Offline Windows installer (Tauri 2 + local PostgreSQL 17 + LAN access) and Cloud Web mode (GCP Mumbai + Tally Connector).
- [ ] **P5.2** Formal CA review & verification sign-off on all statutory thresholds, applicability rules, form mappings, and sample outputs.
