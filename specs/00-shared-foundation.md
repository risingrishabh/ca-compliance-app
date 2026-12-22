# Spec 00-B: Shared Foundation Architecture

**Owner:** Shared Platform (Week 1 — Foundation for Specs 1–4)  
**Target Milestone:** End of Week 1 (Repo, Go server, PostgreSQL 17, River queue, Auth/RBAC, React/Vite/shadcn shell, Tauri 2 shell, CI)

---

## 1. Purpose & Scope

The Shared Foundation establishes the monorepo structure, runtime infrastructure, database layer, authentication/RBAC, background job orchestration, pluggable LLM gateway, frontend application shell, and desktop/service wrappers required by Specs 1, 2, 3, and 4 so all four tracks can develop in parallel without merge friction.

---

## 2. Monorepo Directory Layout

```text
ca-compliance-app/
├── plan.md                          # Original project plan (reference)
├── specs/                           # Spec-Driven Development source of truth
│   ├── 00-constitution.md
│   ├── 00-shared-foundation.md
│   ├── 01-company-onboarding.md
│   ├── 02-tally-reconciliation.md
│   ├── 03-ca-review-dashboard.md
│   ├── 04-reporting-dashboards.md
│   ├── TASKS.md
│   └── contracts/
│       ├── schema.sql               # Canonical PostgreSQL 17 DDL reference
│       └── openapi.yaml             # Canonical REST + SSE API specification
├── backend/                         # Single Go module (go 1.24+)
│   ├── cmd/
│   │   ├── server/main.go           # Main HTTP API + River worker + Windows service mode
│   │   ├── connector/main.go        # Web-mode Tally Windows service connector
│   │   └── migrate/main.go          # Goose migration CLI helper
│   ├── internal/
│   │   ├── config/                  # Typed env/YAML config (offline vs web mode)
│   │   ├── db/
│   │   │   ├── migrations/          # Goose SQL migrations (0001_init.sql, ...)
│   │   │   ├── queries/             # sqlc SQL queries by domain
│   │   │   └── sqlcgen/             # Generated type-safe Go code
│   │   ├── auth/                    # Argon2id hashing, opaque session tokens, RBAC middleware
│   │   ├── audit/                   # Append-only audit logger helper
│   │   ├── llm/                     # OpenAI-compatible client (mock/openai/vllm) + PII masker
│   │   ├── jobs/                    # River client, worker registry, periodic schedules
│   │   ├── storage/                 # FileStore interface (encrypted local dir / GCS bucket)
│   │   ├── notify/                  # Notifier interface (SSE/Tauri local / go-mail SMTP)
│   │   ├── sse/                     # Server-Sent Events broker (review queue, sync progress)
│   │   ├── onboarding/              # Spec 1 domain services & HTTP handlers
│   │   ├── tally/                   # Spec 2 Tally XML/JSON client, sync, push safeguards
│   │   ├── forms/                   # Spec 2 form preparation, mappings, FVU runner
│   │   ├── reconcile/               # Spec 2 matching, backward/forward checks, liability ledger
│   │   ├── review/                  # Spec 3 review queue, risk flags, approval workflow
│   │   └── reporting/               # Spec 4 views, queries, Excel (excelize) & PDF (maroto)
│   ├── sqlc.yaml
│   └── go.mod
├── frontend/                        # React + TypeScript + Vite + Tailwind + shadcn/ui
│   ├── src/
│   │   ├── api/                     # Typed fetch client, TanStack Query hooks, SSE hooks
│   │   ├── components/
│   │   │   ├── ui/                  # shadcn/ui primitives
│   │   │   └── layout/              # AppShell, Sidebar, Topbar, RoleGuard, ModeBadge
│   │   ├── features/
│   │   │   ├── auth/                # Login, session context, user management (admin)
│   │   │   ├── onboarding/          # Spec 1 screens
│   │   │   ├── tally/               # Spec 2 sync, uploads, form drafts, push previews
│   │   │   ├── review/              # Spec 3 overview, queue, risk modal, React Flow, form view
│   │   │   └── reporting/           # Spec 4 ECharts dashboards & export controls
│   │   └── lib/                     # INR paise formatter (₹1,23,456.78), FY date utils
│   ├── e2e/                         # Playwright E2E tests
│   └── package.json
├── desktop/                         # Tauri 2 Windows shell (wraps frontend + Go sidecar)
│   └── src-tauri/
│       ├── tauri.conf.json
│       ├── Cargo.toml
│       └── src/main.rs              # Launches Go sidecar, tray icon, LAN bind settings, notifications
├── deploy/
│   ├── docker-compose.yml           # Local dev (PostgreSQL 17 + optional Mailpit)
│   ├── docker-compose.prod.yml      # Cloud Mumbai (Go server + PostgreSQL 17 + Caddy)
│   ├── Caddyfile                    # Automatic HTTPS reverse proxy
│   └── vllm/                        # GCP g2-standard-8 startup script for Gemma 4 31B/26B
└── .github/workflows/
    ├── ci.yml                       # Go tests, sqlc check, Vite build, Playwright E2E
    └── release-windows.yml          # Windows Tauri installer + connector.exe packaging
```

---

## 3. Deployment Topology

```mermaid
flowchart LR
  subgraph Offline["Offline Windows Mode (Office LAN)"]
    Tauri["Tauri 2 Desktop App (CA PC)"] --> GoLocal["Go Server (:8080, kardianos/service)"]
    LanBrowser["Staff Browser (Office LAN)"] --> GoLocal
    GoLocal --> PgLocal["PostgreSQL 17 (Local PC)"]
    GoLocal --> TallyLocal["TallyPrime HTTP (:9000)"]
    GoLocal -. "Masked text only (queued if offline)" .-> LLM["Cloud vLLM / OpenAI API"]
  end

  subgraph Web["Cloud Web Mode (GCP Mumbai)"]
    UserBrowser["CA / Staff Browser"] -->|"HTTPS"| Caddy["Caddy Reverse Proxy"]
    Caddy --> GoCloud["Go Server (Docker)"]
    GoCloud --> PgCloud["PostgreSQL 17 (Encrypted, Mumbai)"]
    GoCloud --> LLM
    TallyPC["TallyPrime HTTP (:9000)"] <--> Connector["Go Tally Connector (Windows Service)"]
    Connector <-->|"HTTPS + mTLS/API Token"| Caddy
  end
```

---

## 4. Backend Architecture Specifications

### 4.1 Configuration (`internal/config`)
All settings load from environment variables (with optional `config.yaml` for Windows service deployments):

| Variable | Default | Description |
| --- | --- | --- |
| `APP_MODE` | `offline` | `offline` or `web` |
| `HTTP_ADDR` | `127.0.0.1:8080` | Bind address (`0.0.0.0:8080` when LAN sharing enabled or `web` mode) |
| `DATABASE_URL` | required | PostgreSQL 17 connection string (`pgxpool`) |
| `STORAGE_DRIVER` | `local_encrypted` | `local_encrypted` (AES-256-GCM at rest) or `gcs` |
| `STORAGE_LOCAL_DIR` | `./data/files` | Local encrypted vault path in offline mode |
| `STORAGE_ENC_KEY_B64` | required in offline | 32-byte base64 key (generated & stored securely on first run) |
| `SESSION_TTL_HOURS` | `24` | Sliding session duration |
| `LLM_PROVIDER` | `mock` | `mock`, `openai`, or `vllm` |
| `LLM_BASE_URL` | `https://api.openai.com/v1` | OpenAI-compatible base URL |
| `LLM_MODEL` | `gemma-4-31b-it` | Model name sent to OpenAI-compatible server |
| `LLM_API_KEY` | empty for mock | Secret key (never logged) |
| `TALLY_DEFAULT_URL` | `http://127.0.0.1:9000` | Default local TallyPrime HTTP endpoint |
| `FVU_JAR_PATH` | optional | Path to government FVU utility `.jar` + `JAVA_BIN` |
| `SMTP_HOST` / `SMTP_PORT` / `SMTP_USER` / `SMTP_PASS` | optional | `go-mail` SMTP config (web mode alerts) |

### 4.2 HTTP Server & Conventions (`chi`)
- Base path: `/api/v1/...` plus `/healthz` (liveness) and `/readyz` (PostgreSQL + River readiness).
- Standard middlewares in strict order:
  1. `RequestID` + `RealIP`
  2. `StructuredLogger` (`slog`, logs method, path, status, latency, request_id, user_id — **zero request/response bodies or query PII**)
  3. `Recoverer` (returns RFC 7807 JSON error)
  4. `CORS` (restricted to configured origins / Tauri `tauri://localhost` & `http://localhost:5173`)
  5. `SessionAuth` (validates `HttpOnly; SameSite=Lax` cookie or `Authorization: Bearer <token>`)
  6. `RequireRole(...)` per route group
- Standard error envelope (RFC 7807 Problem Details):
  ```json
  {
    "type": "https://ca-app.local/errors/forbidden",
    "title": "Insufficient Role",
    "status": 403,
    "detail": "Only users with the 'ca' role may approve prepared forms.",
    "request_id": "req_01J..."
  }
  ```
- Money JSON contract: every monetary field is serialized as integer paise with explicit `_paise` suffix (e.g., `"taxable_value_paise": 15000000` = ₹1,50,000.00).

### 4.3 Authentication & RBAC (`internal/auth`)
- **Password hashing:** Argon2id (`time=3, memory=64MB, threads=4, keyLen=32, saltLen=16`).
- **Session management:** 32-byte cryptographically random token; only `SHA-256(token)` is stored in `user_sessions`. Supports immediate revocation (`POST /api/v1/auth/logout`, password reset, user deactivation).
- **Roles & Permission Matrix:**

| Capability | `admin` | `ca` | `manager` | `trainee` |
| --- | :---: | :---: | :---: | :---: |
| Manage users, roles, system settings | Yes | No | No | No |
| Edit rules / due-date extensions | Yes (draft) | Yes (verify & activate) | No | No |
| Onboard company & edit answers | Yes | Yes | Yes | Yes (assigned) |
| Upload documents & trigger Tally pull | Yes | Yes | Yes | Yes (assigned) |
| Prepare draft forms & run reconciliation | No | Yes | Yes | Yes (assigned) |
| Review / comment / ask client / assign | No | Yes | Yes | No |
| **Approve / Edit & Approve / Reject form** | No | **Yes** | No | No |
| **Accept risk difference / Approve Tally push** | No | **Yes** | No | No |
| Mark form Filed (record ack number) | No | Yes | Yes | Yes (assigned) |
| View & export reports (Spec 4) | Yes | Yes | Yes | Assigned only |

- **Future SSO Readiness:** Auth interface isolates credential verification so Keycloak OIDC can be enabled via `AUTH_PROVIDER=oidc` without altering domain handlers or session middleware.

### 4.4 Database & Partitioning (`PostgreSQL 17` + `pgx` + `sqlc` + `goose`)
- Extensions enabled in initial migration: `pgcrypto`, `pg_trgm`.
- **Partitioning Strategy:** High-volume transactional tables (`tally_vouchers`, `tally_voucher_entries`, `reconciliation_matches`) are declaratively partitioned by `financial_year` (LIST partition per FY, e.g., `2025-26`, `2026-27`, `2027-28`) with composite indexes leading on `(company_id, ...)`. This keeps queries fast up to 250 GB and enables instant archival/pruning per FY.
- **Migrations:** `goose` runs automatically on startup (configurable via `AUTO_MIGRATE=true`) and via `cmd/migrate`. River's own schema migrations run via `rivermigrate`.
- **Queries:** Every SQL query is written in `backend/internal/db/queries/*.sql` and compiled via `sqlc` to eliminate runtime SQL typos and reflection overhead.

### 4.5 Background Jobs (`River`)
Queue definitions in PostgreSQL (no Redis):
- `default`: onboarding calendar recalculation, document indexing, report materialized view refreshes.
- `tally_sync`: full sync, incremental sync, post-push verification pull.
- `reconcile`: form preparation, reconciliation engine runs, forward/backward propagation.
- `llm_queue`: masked label matching & form mapping proposals (backoff retry when offline).
- `notifications`: due-date reminders, monthly re-check alerts, new-form alerts.

Periodic River schedules:
- Monthly (1st of month, 06:00 IST): Spec 1 threshold re-check across all active companies.
- Daily (07:00 IST): Overdue form scan + risk score recalculation + due-date reminders.
- Nightly (02:00 IST): Refresh Spec 4 materialized reporting views.

### 4.6 Pluggable LLM Gateway & Masker (`internal/llm`)
```go
type Provider interface {
    Name() string
    CompleteJSON(ctx context.Context, req JSONRequest) (JSONResponse, error)
}
```
- **Masking Pipeline (`Masker.Redact`):**
  1. Accepts raw snippet + company-specific entity dictionary (company name, trade name, director names, party names).
  2. Replaces dictionary matches with deterministic tokens (`[PARTY_1]`, `[COMPANY]`) and preserves a local in-memory reverse map (never persisted to logs or sent over network).
  3. Applies regex scrubbers for PAN, GSTIN, TAN, CIN, DIN, Aadhaar, IFSC, account numbers, phone numbers, email addresses, and currency/decimal amounts.
  4. Runs a **post-mask safety assertion**: if any PAN/GSTIN/TAN pattern or digit sequence ≥ 6 digits remains, the call is aborted with `ErrMaskingAssertionFailed` and never transmitted.
- **Offline Behavior:** If `HTTP` connection fails with network error, callers receive `ErrOfflineDeferred` and schedule a River job on `llm_queue` with exponential backoff.

### 4.7 Server-Sent Events (`internal/sse`)
- Endpoint: `GET /api/v1/events/stream` (authenticated).
- Broadcasts lightweight event envelopes (IDs + event type only, no sensitive payloads):
  - `review_queue.updated`
  - `tally_sync.progress` / `tally_sync.completed`
  - `reconciliation.completed`
  - `tally_push.status`
  - `alert.new_form_applicable`
- Frontend invalidates corresponding TanStack Query cache keys on receipt.

---

## 5. Frontend Shell Specifications (`React + TypeScript + Vite`)

- **Core Packages:** React 19, TypeScript (strict), Vite, Tailwind CSS, shadcn/ui, TanStack Query v5, TanStack Table v8, React Router v7, React Hook Form + Zod, Lucide icons, React Flow (Spec 3), Apache ECharts (`echarts-for-react`, Spec 4).
- **Formatting Utilities (`src/lib/format.ts`):**
  - Indian numbering system formatter (`formatINR(paise: number)` → `₹12,34,567.89`, negative as `-₹12,34,567.89`).
  - Indian Financial Year helpers (`FY 2025-26` = `2025-04-01` to `2026-03-31`; quarters Q1 Apr–Jun, Q2 Jul–Sep, Q3 Oct–Dec, Q4 Jan–Mar).
- **Navigation Shell:**
  - Persistent left sidebar with sections: **Overview** (Spec 3), **Review Queue** (Spec 3, live badge count), **Companies & Onboarding** (Spec 1), **Tally & Forms** (Spec 2), **Reports** (Spec 4), **Rules & Admin** (CA/Admin).
  - Top bar: Active Financial Year selector, Offline/Web + Connectivity indicator, user role badge, logout.

---

## 6. Windows Desktop Shell (`Tauri 2`) & Service Wrappers

- **Tauri 2 (`desktop/src-tauri`):**
  - Embeds compiled Vite assets and spawns the Go `server.exe` binary as a managed sidecar (or connects to the local `kardianos/service` Windows service).
  - Uses native WebView2 on Windows 10/11 (no bundled Chromium).
  - System tray menu: *Open App*, *LAN Sharing URL (e.g., `http://192.168.1.15:8080`)*, *Service Status*, *Quit*.
  - Integrates `tauri-plugin-notification` for offline desktop alerts (new applicable form, Tally push failure, overdue forms).
- **Windows Service (`kardianos/service`):**
  - `server.exe --service install|start|stop|uninstall` runs the Go server continuously on the CA PC so LAN staff can access it even when the Tauri window is closed.
  - `connector.exe --service install|start|stop|uninstall` runs on the client's Tally PC in Web mode, polling/pushing over HTTPS with a scoped connector API token.

---

## 7. Shared Foundation Acceptance Criteria ("Done When")

1. `docker compose up -d` starts PostgreSQL 17, runs all `goose` + River migrations cleanly, and `/readyz` returns `200 OK`.
2. `sqlc generate` succeeds with zero warnings; `go test -race ./...` passes including Argon2id auth, RBAC enforcement matrix, append-only audit trigger test, and PII masker unit tests (proving PAN/GSTIN/amounts/names are never leaked).
3. LLM provider switches cleanly via env var between `mock`, `openai`, and `vllm` with unit tests verifying offline deferral.
4. Frontend builds cleanly (`npm run build`), displays Login → Role-aware AppShell, connects to `/api/v1/events/stream`, and passes initial Playwright smoke test (login, role guard, FY switcher).
5. Tauri 2 project configuration (`tauri.conf.json`, `Cargo.toml`, sidecar hooks) and GitHub Actions CI workflows (`ci.yml`, `release-windows.yml`) are validated and ready for Windows packaging.
