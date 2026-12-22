# CA Compliance and Reconciliation App

Spec-driven monorepo for the **CA Compliance and Reconciliation App** — a single codebase running in both **Offline Windows (Tauri 2 + Office LAN)** and **Cloud Web (GCP Mumbai + Tally Windows Connector)** modes.

## Tech Stack

- **Backend:** Go (`chi`, `pgx/v5`, `sqlc`, `goose`, `River`, `expr-lang/expr`, `excelize`, `maroto`, `kardianos/service`, `slog`)
- **Database:** PostgreSQL 17 (`pg_trgm`, FY-partitioned voucher/match tables, money in `BIGINT` whole paise)
- **Frontend:** React + TypeScript + Vite + Tailwind CSS + `shadcn/ui` + TanStack Query/Table + React Hook Form/Zod + React Flow + Apache ECharts
- **Desktop:** Tauri 2 (WebView2 on Windows 10/11)
- **LLM (Label Matching & Mapping Proposals Only):** OpenAI-compatible client (`mock` / `openai` in dev; self-hosted `vLLM` + **Gemma 4 31B / 26B MoE** in prod) with mandatory PII/amount masking.

## Specification Suite (`specs/`)

| Document | Scope | Owner |
| --- | --- | --- |
| [`plan.md`](./plan.md) | Original high-level project plan & 6-week timeline | All |
| [`specs/00-constitution.md`](./specs/00-constitution.md) | Non-negotiable architectural, privacy, determinism & governance invariants | Shared |
| [`specs/00-shared-foundation.md`](./specs/00-shared-foundation.md) | Monorepo layout, Go/PostgreSQL/River/Auth/LLM/React/Tauri architecture | Shared (Week 1) |
| [`specs/01-company-onboarding.md`](./specs/01-company-onboarding.md) | Spec 1 — Company Onboarding, Branching Questions, Rules Engine, Calendar & Backlog | Praveen Sharma |
| [`specs/02-tally-reconciliation.md`](./specs/02-tally-reconciliation.md) | Spec 2 — Tally Pull/Push Safeguards, Form Preparation, FVU & Reconciliation | Durganshu Mishra |
| [`specs/03-ca-review-dashboard.md`](./specs/03-ca-review-dashboard.md) | Spec 3 — CA Review Queue, Risk Flags, React Flow Graph, Actions & Audit Log | Ganesh Soni / Ayan Mallick Choudhury |
| [`specs/04-reporting-dashboards.md`](./specs/04-reporting-dashboards.md) | Spec 4 — Discovery Research, SQL/Materialized Views, ECharts & Excel/PDF Exports | Praveen Sharma |
| [`specs/contracts/schema.sql`](./specs/contracts/schema.sql) | Canonical PostgreSQL 17 DDL contract | Shared |
| [`specs/contracts/openapi.yaml`](./specs/contracts/openapi.yaml) | Canonical OpenAPI 3.1 REST + SSE contract | Shared |
| [`specs/TASKS.md`](./specs/TASKS.md) | Phased implementation task breakdown | All |

## Current Status

- [x] **Spec-Driven Design Suite Complete** (`specs/` + SQL & OpenAPI contracts).
- [x] **Phase 0: Shared Foundation Complete** — Go backend, PostgreSQL 17 + `goose`/`River`, `sqlc`, Argon2id RBAC, append-only `audit_logs`, PII masker + pluggable LLM (`mock`/`openai`/`vllm`), AES-256-GCM `FileStore`, SSE broker, React/Vite/Tailwind/`shadcn/ui` shell, Tauri 2 desktop shell, and CI workflows.
- [x] **Phase 1: Spec 1 — Company Onboarding & Form Decision Complete** — 46 dual-FY form definitions, statutory thresholds, 45 `expr` applicability rules (paired pass/fail tests), compliance calendar with extensions & September backlog, tailored Tally vs non-Tally checklist + encrypted uploads, monthly threshold re-check alerting, 5 canonical company profile tests, and React Onboarding UI.
- [x] **Phase 2: Spec 2 — Tally Integration, Form Preparation & Reconciliation Complete** — TallyPrime XML client + full/`ALTERID` sync, alias/`pg_trgm`/masked-LLM label resolver, Web connector relay, GST/TDS/EPF form builders with FVU validation & provenance, 4-pair reconciliation + backward/forward DAG propagation + rolling liability shortfall ledger, 5-step CA-approved Tally push, and React Tally & Forms UI.
- [x] **Phase 3: Spec 3 — CA Review Dashboard & Risk Flags Complete** — Deterministic client risk scoring & history, risk-ranked Client Overview, live SSE Review Queue, Risk Flag forensic detail + interactive React Flow affected-forms dependency graph, cell-provenance Form View with CA inline Edit & Approve + downstream status regression, RBAC-gated review actions, and immutable Audit Log viewer.
- [x] **Phase 4: Spec 4 — Reporting Dashboards & Excel/PDF Exports Complete** — Real-time SQL views + 6 concurrent-refresh materialized views, all 10 role-scoped reports with Apache ECharts dashboards, `excelize` `.xlsx` & `maroto/v2` `.pdf` streaming exports, hand-calculated paise parity tests, and CA discovery sign-off template.
- [ ] **Phase 5: Integration QA, CA Rules Sign-Off & Windows Packaging** — ready for team QA & CA verification.

## Local Quickstart

```bash
cp .env.example .env
make db-up            # Start PostgreSQL 17 via Docker Compose
make test-backend     # Run migrations + race-checked unit & integration tests
make dev-backend      # Start Go server on :8080 (auto-migrates & seeds dev roles)
make dev-frontend     # Start React/Vite dev server on :5173
```
