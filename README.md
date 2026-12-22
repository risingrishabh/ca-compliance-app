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

- [x] **Spec-Driven Design Suite Complete** (`specs/` + SQL & OpenAPI contracts) — awaiting review & sign-off.
- [ ] **Phase 0: Shared Foundation** — ready to scaffold upon spec approval.
