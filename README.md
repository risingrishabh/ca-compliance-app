# CA Compliance & Reconciliation App

Full-stack Indian Chartered Accountant (CA) compliance, TallyPrime integration, reconciliation, review workflow, and statutory reporting platform built via Spec-Driven Development (`plan.md` + `specs/001`–`004`).

## Key Capabilities

- **Spec 1 — Company Onboarding, Rules Engine & Compliance Calendar**
  - Multi-GSTIN, multi-director, statutory auditor, and pre-filed history onboarding wizard with inline profile editing (`PATCH /api/v1/companies/{companyId}`).
  - Deterministic, data-driven PostgreSQL + `expr` applicability rules for Income Tax Act 2025 (Form 138/140/144/143/168/26/66), GST (GSTR-1/3B/9/9C/PMT-06/CMP-08), MCA, EPF, ESIC, PT, and LWF.
  - Mid-year onboarding backlog detection, statutory due-date extensions, CA rule verification, and scheduled River monthly threshold re-check notifications (SSE + SMTP).
- **Spec 2 — TallyPrime Sync, Form Preparation, Reconciliation & Push**
  - Dual-mode Tally connectivity: Direct LAN HTTP (`direct_lan`), Cloud Connector relay (`cloud_connector` via `cmd/connector`), and offline Tally XML/JSON backup upload (`file_export`).
  - Deterministic form preparation & portal artifact generation: GSTR-1 JSON (`b2b`, `b2cs`, `cdnr`, `cdnur`, `exp`, `hsn`, `doc_issue`) + Tally GSTR-1 export comparator, GSTR-3B JSON (`3.1c`, `3.1d`, `4B` Sec 17(5), `5`), PMT-06, TDS/TCS FVU `.txt` + Protean headless FVU CLI runner, EPF ECR `.txt`, ESIC `.xlsx` (₹21,000 ceiling, 0.75%/3.25%).
  - Portal & Annual Return ingestion (GSTR-2B JSON, AIS/Form 168 PDF with OCR fallback, Form 26/3CD, Form 66/29B, ITR-6) and 4-pair deterministic reconciliation (`GSTR-1 vs 3B vs Books`, `2B vs Books ITC`, `Books TDS vs 26AS/168`, `TB vs Annual Returns`) with rolling monthly liability ledger.
  - Masked LLM field-mapping proposals with mandatory CA approval (`form_field_mappings`) and CA-approved Tally adjustment push (`[CAAPP]` tagged XML).
- **Spec 3 — CA Review Dashboard, Risk Flags & Audit Trail**
  - Risk-ranked client overview, unified CA review queue, interactive React Flow affected-form DAG, dry-run Pre-Commit Recalculation Preview, forward propagation (`GSTR-1 → GSTR-3B → GSTR-9`), Client Queries tracker, and append-only audit log.
  - Strict role-based authorization (`admin`, `ca`, `manager`, `trainee`) with PII-free SSE event updates.
- **Spec 4 — Interactive Reporting Dashboards & Exports**
  - 10 statutory and firm management reports (including Monthly MIS with Balance Sheet ratios: Current Ratio, Debtor Days, Creditor Days), sortable/searchable/paginated tables (`@tanstack/react-table`), and formatted `.xlsx` (`excelize`) & multi-section paginated `.pdf` (`maroto`) exports.

---

## Repository Layout

```text
backend/        Go 1.26 API server (cmd/server), migration runner (cmd/migrate), Windows Tally connector (cmd/connector)
frontend/       React 19 + TypeScript + Vite + Tailwind + TanStack Query/Table + Recharts + React Flow + Playwright E2E
desktop/        Tauri 2 Windows offline wrapper + PostgreSQL 17 bootstrap script
deploy/         Production Dockerfile, Caddyfile, Docker Compose (GCP Mumbai), Windows service installer
specs/          Spec-Driven Development specifications (001–004) and OpenAPI 3.1 contract
```

---

## Local Development Quickstart

### Prerequisites
- Go 1.26+
- Node.js 22+
- Docker (for PostgreSQL 17)

### 1. Start PostgreSQL 17
```bash
docker compose up -d postgres
```

### 2. Configure environment & run the Go backend
```bash
cp .env.example .env
# Uses local_encrypted storage + mock LLM by default
cd backend && go run ./cmd/server
```
On startup (`AUTO_MIGRATE=true`), Goose applies all migrations (`00001`–`00005`), initializes River queue tables, and seeds 4 demo accounts:
- **Admin:** `admin@firm.local` / `Admin@1234`
- **Partner CA:** `ca@firm.local` / `PartnerCA@1234`
- **Audit Manager:** `manager@firm.local` / `Manager@1234`
- **Article Trainee:** `trainee@firm.local` / `Trainee@1234`

### 3. Start the React frontend
```bash
cd frontend
npm ci
npm run dev
```
Open `http://127.0.0.1:5173`.

---

## Deployment Modes

### Offline Windows Desktop + LAN Mode
- Run `desktop/scripts/bootstrap-postgres.ps1` to initialize a local PostgreSQL 17 cluster with a random password and 32-byte `STORAGE_ENC_KEY_B64`.
- Run `deploy/windows/install-services.ps1` to install the Go server as a Windows service (`HTTP_ADDR=0.0.0.0:8080`) with Windows Firewall LAN rules.
- Build the desktop shell via `.github/workflows/release-windows.yml` (`desktop/src-tauri`).

### Cloud Web Mode (GCP Mumbai + GCS + Tally Connector)
- Configure `.env` with `APP_MODE=web`, `STORAGE_DRIVER=gcs`, `STORAGE_GCS_BUCKET=<your-bucket>`, `STORAGE_ENC_KEY_B64=<32-byte-base64-key>`, and `LLM_PROVIDER=vllm` (or `openai`).
- Deploy via `deploy/docker-compose.prod.yml` (PostgreSQL 17 + Go server + Caddy automatic TLS).
- On client Windows PCs running TallyPrime, install and run `cmd/connector` with the one-time `connector_token` issued from **Tally & Forms → Connection**.

---

## Verification & Testing

```bash
# Backend static checks, race tests (unit + PostgreSQL integration), and binary builds
cd backend
go vet ./...
go test -race -count=1 ./...
go build ./cmd/server ./cmd/connector ./cmd/migrate

# Frontend typecheck, Vitest unit tests, and production bundle
cd frontend
npm run typecheck
npm test
npm run build

# Live browser Playwright E2E (requires backend on :8080 and frontend on :5173)
cd frontend
npm run test:e2e
```
