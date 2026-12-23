package tally

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/audit"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/auth"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/llm"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/onboarding"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/sse"
)

type ConnectionConfig struct {
	CompanyID        uuid.UUID `json:"company_id"`
	Mode             string    `json:"mode"` // direct_lan, cloud_connector, file_export
	TallyHostURL     string    `json:"tally_host_url"`
	TallyCompanyName string    `json:"tally_company_name"`
	LastMaxAlterID   int64     `json:"last_max_alter_id"`
	LastSyncAt       *time.Time `json:"last_sync_at,omitempty"`
	ConnectorToken   string    `json:"connector_token,omitempty"` // Returned once when issuing web-mode token
}

type SyncSummary struct {
	SyncRunID        uuid.UUID `json:"sync_run_id"`
	CompanyID        uuid.UUID `json:"company_id"`
	FinancialYear    string    `json:"financial_year"`
	SyncType         string    `json:"sync_type"`
	LedgersSynced    int       `json:"ledgers_synced"`
	VouchersUpserted int       `json:"vouchers_upserted"`
	FromAlterID      int64     `json:"from_alter_id"`
	ToAlterID        int64     `json:"to_alter_id"`
	Status           string    `json:"status"`
}

// PostPushHook lets Spec 2 reconciliation run automatically after a verified Tally push.
type PostPushHook func(ctx context.Context, companyID uuid.UUID, fy string) error

// DeferredLLMTask carries a masked ledger label classification request queued when offline.
type DeferredLLMTask struct {
	CompanyID   uuid.UUID
	LedgerID    uuid.UUID
	FY          string
	CompanyName string
	LedgerName  string
	ParentGroup string
}

// DeferredLLMHook enqueues a River job when the cloud LLM is temporarily unreachable (offline mode).
type DeferredLLMHook func(ctx context.Context, task DeferredLLMTask) error

type Service struct {
	pool         *pgxpool.Pool
	transport    Transport
	llmGW        *llm.SafeGateway
	audit        *audit.Logger
	sse          *sse.Broker
	postPushHook PostPushHook
	deferredLLM  DeferredLLMHook
}

func NewService(pool *pgxpool.Pool, transport Transport, llmGW *llm.SafeGateway, auditLogger *audit.Logger, broker *sse.Broker) *Service {
	if transport == nil {
		transport = NewRouterTransport(pool, NewDirectHTTPTransport())
	} else if _, ok := transport.(*RouterTransport); !ok && pool != nil {
		transport = NewRouterTransport(pool, transport)
	}
	return &Service{
		pool:      pool,
		transport: transport,
		llmGW:     llmGW,
		audit:     auditLogger,
		sse:       broker,
	}
}

func resolveTargetURL(conn ConnectionConfig, jobType string) string {
	if conn.Mode == "cloud_connector" {
		return ConnectorTargetURI(conn.CompanyID, jobType)
	}
	return conn.TallyHostURL
}

func (s *Service) SetPostPushHook(fn PostPushHook) {
	s.postPushHook = fn
}

func (s *Service) SetDeferredLLMHook(fn DeferredLLMHook) {
	s.deferredLLM = fn
}

func (s *Service) ConfigureConnection(ctx context.Context, cfg ConnectionConfig) (ConnectionConfig, error) {
	if cfg.Mode == "" {
		cfg.Mode = "direct_lan"
	}
	if cfg.TallyHostURL == "" && cfg.Mode == "direct_lan" {
		cfg.TallyHostURL = "http://127.0.0.1:9000"
	}
	if strings.TrimSpace(cfg.TallyCompanyName) == "" {
		return cfg, errors.New("tally_company_name is required")
	}

	var tokenHash []byte
	if cfg.Mode == "cloud_connector" {
		raw := make([]byte, 24)
		_, _ = rand.Read(raw)
		plain := "conn_" + base64.RawURLEncoding.EncodeToString(raw)
		sum := sha256.Sum256([]byte(plain))
		tokenHash = sum[:]
		cfg.ConnectorToken = plain
	}

	_, err := s.pool.Exec(ctx, `
		INSERT INTO tally_connections (company_id, mode, tally_host_url, tally_company_name, connector_token_sha256, is_active)
		VALUES ($1, $2, NULLIF($3,''), $4, $5, TRUE)
		ON CONFLICT (company_id)
		DO UPDATE SET
			mode = EXCLUDED.mode,
			tally_host_url = EXCLUDED.tally_host_url,
			tally_company_name = EXCLUDED.tally_company_name,
			connector_token_sha256 = COALESCE(EXCLUDED.connector_token_sha256, tally_connections.connector_token_sha256),
			is_active = TRUE
	`, cfg.CompanyID, cfg.Mode, cfg.TallyHostURL, cfg.TallyCompanyName, tokenHash)
	return cfg, err
}

func (s *Service) GetConnection(ctx context.Context, companyID uuid.UUID) (ConnectionConfig, error) {
	var cfg ConnectionConfig
	cfg.CompanyID = companyID
	err := s.pool.QueryRow(ctx, `
		SELECT mode, COALESCE(tally_host_url,''), tally_company_name, last_max_alter_id, last_sync_at
		FROM tally_connections
		WHERE company_id = $1 AND is_active = TRUE
	`, companyID).Scan(&cfg.Mode, &cfg.TallyHostURL, &cfg.TallyCompanyName, &cfg.LastMaxAlterID, &cfg.LastSyncAt)
	return cfg, err
}

// SyncCompany pulls masters & vouchers from TallyPrime (full or incremental via ALTERID watermark),
// resolves unknown custom ledger names through alias -> pg_trgm -> masked LLM, and computes a Trial Balance snapshot.
func (s *Service) SyncCompany(ctx context.Context, actor *auth.Principal, companyID uuid.UUID, fy, syncType string) (SyncSummary, error) {
	if syncType == "" {
		syncType = "incremental"
	}
	conn, err := s.GetConnection(ctx, companyID)
	if err != nil {
		return SyncSummary{}, fmt.Errorf("tally connection not configured: %w", err)
	}
	startYear, err := onboarding.ParseFYStartYear(fy)
	if err != nil {
		return SyncSummary{}, err
	}
	fromDate := fmt.Sprintf("%04d-04-01", startYear)
	toDate := fmt.Sprintf("%04d-03-31", startYear+1)

	fromAlterID := conn.LastMaxAlterID
	if syncType == "full" {
		fromAlterID = 0
	}

	var triggeredBy any
	if actor != nil {
		triggeredBy = actor.UserID
	}

	var runID uuid.UUID
	if err := s.pool.QueryRow(ctx, `
		INSERT INTO tally_sync_runs (company_id, financial_year, sync_type, status, from_alter_id, triggered_by)
		VALUES ($1,$2,$3,'running',$4,$5)
		RETURNING id
	`, companyID, fy, syncType, fromAlterID, triggeredBy).Scan(&runID); err != nil {
		return SyncSummary{}, err
	}

	// 1. Pull Ledgers (on full sync or first sync)
	ledgersSynced := 0
	if syncType == "full" || conn.LastMaxAlterID == 0 {
		_, lBody, err := s.transport.SendXML(ctx, resolveTargetURL(conn, "pull_ledgers"), BuildLedgersPullXML(conn.TallyCompanyName))
		if err != nil {
			s.markSyncFailed(ctx, runID, err.Error())
			return SyncSummary{}, err
		}
		ledgers, err := ParseLedgersXML(lBody)
		if err != nil {
			s.markSyncFailed(ctx, runID, err.Error())
			return SyncSummary{}, err
		}
		if err := s.upsertLedgers(ctx, companyID, fy, conn.TallyCompanyName, ledgers); err != nil {
			s.markSyncFailed(ctx, runID, err.Error())
			return SyncSummary{}, err
		}
		ledgersSynced = len(ledgers)
	}

	// 2. Pull Vouchers (filtered by ALTERID > fromAlterID on incremental sync)
	jobType := "pull_incremental"
	if syncType == "full" {
		jobType = "pull_full"
	}
	_, vBody, err := s.transport.SendXML(ctx, resolveTargetURL(conn, jobType), BuildVouchersPullXML(conn.TallyCompanyName, fromDate, toDate, fromAlterID))
	if err != nil {
		s.markSyncFailed(ctx, runID, err.Error())
		return SyncSummary{}, err
	}
	vouchers, err := ParseVouchersXML(vBody)
	if err != nil {
		s.markSyncFailed(ctx, runID, err.Error())
		return SyncSummary{}, err
	}

	maxAlterID, upserted, err := s.upsertVouchers(ctx, companyID, fy, fromAlterID, vouchers)
	if err != nil {
		s.markSyncFailed(ctx, runID, err.Error())
		return SyncSummary{}, err
	}

	// 3. Recompute & persist Trial Balance & Balance Sheet snapshots for the FY
	if err := s.refreshTrialBalanceSnapshot(ctx, companyID, fy); err != nil {
		s.markSyncFailed(ctx, runID, err.Error())
		return SyncSummary{}, err
	}

	// 4. Best-effort pull of Stock Items and Outstanding Bills (MSME-1 >45-day aging) on direct LAN full sync
	if syncType == "full" && conn.Mode == "direct_lan" {
		if _, sBody, err := s.transport.SendXML(ctx, conn.TallyHostURL, BuildStockItemsPullXML(conn.TallyCompanyName)); err == nil {
			if items, pErr := ParseStockItemsXML(sBody); pErr == nil && len(items) > 0 {
				raw, _ := json.Marshal(items)
				_, _ = s.pool.Exec(ctx, `
					INSERT INTO tally_financial_snapshots (company_id, financial_year, period_key, snapshot_type, lines_jsonb)
					VALUES ($1,$2,$3,'stock_summary',$4)
					ON CONFLICT (company_id, financial_year, period_key, snapshot_type)
					DO UPDATE SET lines_jsonb = EXCLUDED.lines_jsonb, captured_at = NOW()
				`, companyID, fy, "FY"+fy, raw)
			}
		}
		if _, bBody, err := s.transport.SendXML(ctx, conn.TallyHostURL, BuildOutstandingBillsPullXML(conn.TallyCompanyName)); err == nil {
			if bills, pErr := ParseOutstandingBillsXML(bBody, time.Now().UTC()); pErr == nil && len(bills) > 0 {
				raw, _ := json.Marshal(bills)
				_, _ = s.pool.Exec(ctx, `
					INSERT INTO tally_financial_snapshots (company_id, financial_year, period_key, snapshot_type, lines_jsonb)
					VALUES ($1,$2,$3,'outstanding_bills',$4)
					ON CONFLICT (company_id, financial_year, period_key, snapshot_type)
					DO UPDATE SET lines_jsonb = EXCLUDED.lines_jsonb, captured_at = NOW()
				`, companyID, fy, "FY"+fy, raw)
			}
		}
	}

	_, _ = s.pool.Exec(ctx, `
		UPDATE tally_connections SET last_sync_at = NOW(), last_max_alter_id = GREATEST(last_max_alter_id, $1)
		WHERE company_id = $2
	`, maxAlterID, companyID)

	_, _ = s.pool.Exec(ctx, `
		UPDATE tally_sync_runs SET status = 'completed', to_alter_id = $1, vouchers_upserted = $2, finished_at = NOW()
		WHERE id = $3
	`, maxAlterID, upserted, runID)

	if s.sse != nil {
		s.sse.Publish(sse.Event{
			Type:      "tally_sync.completed",
			CompanyID: companyID.String(),
			EntityID:  runID.String(),
		})
	}

	return SyncSummary{
		SyncRunID:        runID,
		CompanyID:        companyID,
		FinancialYear:    fy,
		SyncType:         syncType,
		LedgersSynced:    ledgersSynced,
		VouchersUpserted: upserted,
		FromAlterID:      fromAlterID,
		ToAlterID:        maxAlterID,
		Status:           "completed",
	}, nil
}

func (s *Service) upsertLedgers(ctx context.Context, companyID uuid.UUID, fy, companyName string, ledgers []ParsedLedger) error {
	for _, l := range ledgers {
		tag, needsConfirm, llmDeferred := s.resolveLedgerCanonicalTag(ctx, companyID, companyName, l.Name, l.ParentGroup)
		var ledgerID uuid.UUID
		err := s.pool.QueryRow(ctx, `
			INSERT INTO tally_ledgers (company_id, tally_guid, name, parent_group, canonical_tag, gstin, pan, tax_type, opening_bal_paise, updated_at)
			VALUES ($1,$2,$3,$4,NULLIF($5,''),NULLIF($6,''),NULLIF($7,''),NULLIF($8,''),$9,NOW())
			ON CONFLICT (company_id, tally_guid)
			DO UPDATE SET name = EXCLUDED.name, parent_group = EXCLUDED.parent_group,
				canonical_tag = COALESCE(EXCLUDED.canonical_tag, tally_ledgers.canonical_tag),
				gstin = COALESCE(EXCLUDED.gstin, tally_ledgers.gstin),
				pan = COALESCE(EXCLUDED.pan, tally_ledgers.pan),
				opening_bal_paise = EXCLUDED.opening_bal_paise,
				updated_at = NOW()
			RETURNING id
		`, companyID, l.GUID, l.Name, l.ParentGroup, tag, l.GSTIN, l.PAN, l.TaxType, l.OpeningBalPaise).Scan(&ledgerID)
		if err != nil {
			return fmt.Errorf("upsert ledger %s: %w", l.Name, err)
		}
		if llmDeferred && s.deferredLLM != nil {
			_ = s.deferredLLM(ctx, DeferredLLMTask{
				CompanyID:   companyID,
				LedgerID:    ledgerID,
				FY:          fy,
				CompanyName: companyName,
				LedgerName:  l.Name,
				ParentGroup: l.ParentGroup,
			})
		}
		if needsConfirm {
			_, _ = s.pool.Exec(ctx, `
				INSERT INTO review_queue_items (company_id, financial_year, item_type, reference_id, severity, title, status)
				VALUES ($1,$2,'label_mapping_confirmation',$3,'medium',$4,'open')
			`, companyID, fy, ledgerID, fmt.Sprintf("Confirm Tally ledger mapping: %s -> %s", l.Name, tag))
		}
	}
	return nil
}

// resolveLedgerCanonicalTag follows Spec 2.2:
// 1. Exact alias lookup (company-specific, then global)
// 2. Fuzzy PostgreSQL pg_trgm similarity >= 0.75
// 3. Masked LLM classification via SafeGateway (confidence < 0.85 flags human confirmation;
//    if offline / unreachable, returns llmDeferred=true so River queues it without blocking sync).
func (s *Service) resolveLedgerCanonicalTag(ctx context.Context, companyID uuid.UUID, companyName, ledgerName, parentGroup string) (string, bool, bool) {
	// 1. Exact alias
	var canonical string
	err := s.pool.QueryRow(ctx, `
		SELECT canonical_field FROM label_aliases
		WHERE (company_id = $1 OR company_id IS NULL) AND lower(raw_label) = lower($2)
		ORDER BY company_id NULLS LAST LIMIT 1
	`, companyID, ledgerName).Scan(&canonical)
	if err == nil && canonical != "" {
		return canonical, false, false
	}

	// 2. PostgreSQL pg_trgm fuzzy match
	err = s.pool.QueryRow(ctx, `
		SELECT canonical_field FROM label_aliases
		WHERE (company_id = $1 OR company_id IS NULL) AND similarity(raw_label, $2) >= 0.75
		ORDER BY similarity(raw_label, $2) DESC LIMIT 1
	`, companyID, ledgerName).Scan(&canonical)
	if err == nil && canonical != "" {
		return canonical, false, false
	}

	// 3. Masked LLM classification (never leaks company/party/PAN/GSTIN/amounts)
	if s.llmGW == nil {
		return "", false, false
	}
	resp, _, err := s.llmGW.CompleteMaskedJSON(
		ctx,
		"Map this Tally ledger name and group to a canonical Indian accounting tag in JSON: {canonical_field, confidence}",
		fmt.Sprintf("Ledger: %s | Parent Group: %s", ledgerName, parentGroup),
		llm.EntityDictionary{CompanyNames: []string{companyName}},
	)
	if err != nil {
		return "", false, true
	}
	var parsed struct {
		CanonicalField string  `json:"canonical_field"`
		Confidence     float64 `json:"confidence"`
	}
	if err := json.Unmarshal(resp.RawJSON, &parsed); err != nil || parsed.CanonicalField == "" {
		return "", false, false
	}
	return parsed.CanonicalField, parsed.Confidence < 0.85, false
}

func (s *Service) upsertVouchers(ctx context.Context, companyID uuid.UUID, fy string, prevMaxAlter int64, vouchers []ParsedVoucher) (int64, int, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return prevMaxAlter, 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Build ledger name -> UUID lookup
	ledgerIDs := make(map[string]uuid.UUID)
	lRows, err := tx.Query(ctx, `SELECT id, name FROM tally_ledgers WHERE company_id = $1`, companyID)
	if err == nil {
		for lRows.Next() {
			var id uuid.UUID
			var name string
			if err := lRows.Scan(&id, &name); err == nil {
				ledgerIDs[strings.ToLower(name)] = id
			}
		}
		lRows.Close()
	}

	maxAlter := prevMaxAlter
	count := 0
	for _, v := range vouchers {
		if prevMaxAlter > 0 && v.AlterID <= prevMaxAlter {
			continue
		}
		if v.AlterID > maxAlter {
			maxAlter = v.AlterID
		}
		var partyID any
		if id, ok := ledgerIDs[strings.ToLower(v.PartyLedgerName)]; ok {
			partyID = id
		}

		var vID uuid.UUID
		err := tx.QueryRow(ctx, `
			INSERT INTO tally_vouchers (
				company_id, financial_year, tally_guid, alter_id, voucher_number, voucher_type,
				voucher_date, party_ledger_id, party_gstin, party_pan, invoice_number, invoice_date,
				total_amount_paise, narration, caapp_push_tag, is_cancelled, is_optional, synced_at
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,NULLIF($9,''),NULLIF($10,''),NULLIF($11,''),$12,$13,NULLIF($14,''),NULLIF($15,''),$16,$17,NOW())
			ON CONFLICT (company_id, financial_year, tally_guid)
			DO UPDATE SET
				alter_id = EXCLUDED.alter_id,
				voucher_number = EXCLUDED.voucher_number,
				voucher_type = EXCLUDED.voucher_type,
				voucher_date = EXCLUDED.voucher_date,
				party_gstin = EXCLUDED.party_gstin,
				party_pan = EXCLUDED.party_pan,
				invoice_number = EXCLUDED.invoice_number,
				invoice_date = EXCLUDED.invoice_date,
				total_amount_paise = EXCLUDED.total_amount_paise,
				narration = EXCLUDED.narration,
				caapp_push_tag = COALESCE(EXCLUDED.caapp_push_tag, tally_vouchers.caapp_push_tag),
				is_cancelled = EXCLUDED.is_cancelled,
				is_optional = EXCLUDED.is_optional,
				synced_at = NOW()
			RETURNING id
		`,
			companyID, fy, v.GUID, v.AlterID, v.VoucherNumber, v.VoucherType,
			v.VoucherDate, partyID, v.PartyGSTIN, v.PartyPAN, v.InvoiceNumber, v.InvoiceDate,
			v.TotalAmountPaise, v.Narration, v.CAAppPushTag, v.IsCancelled, v.IsOptional,
		).Scan(&vID)
		if err != nil {
			return prevMaxAlter, 0, fmt.Errorf("upsert voucher %s: %w", v.GUID, err)
		}

		// Replace voucher line items deterministically
		if _, err := tx.Exec(ctx, `DELETE FROM tally_voucher_entries WHERE voucher_id = $1 AND financial_year = $2`, vID, fy); err != nil {
			return prevMaxAlter, 0, err
		}
		for _, e := range v.Entries {
			var eLedgerID any
			if id, ok := ledgerIDs[strings.ToLower(e.LedgerName)]; ok {
				eLedgerID = id
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO tally_voucher_entries (company_id, financial_year, voucher_id, ledger_id, ledger_name, amount_paise, is_debit, hsn_code, gst_rate_bps, tds_section)
				VALUES ($1,$2,$3,$4,$5,$6,$7,NULLIF($8,''),NULLIF($9,0),NULLIF($10,''))
			`, companyID, fy, vID, eLedgerID, e.LedgerName, e.AmountPaise, e.IsDebit, e.HSNCode, e.GSTRateBps, e.TDSSection); err != nil {
				return prevMaxAlter, 0, fmt.Errorf("insert entry %s: %w", e.LedgerName, err)
			}
		}
		count++
	}

	if err := tx.Commit(ctx); err != nil {
		return prevMaxAlter, 0, err
	}
	return maxAlter, count, nil
}

func (s *Service) refreshTrialBalanceSnapshot(ctx context.Context, companyID uuid.UUID, fy string) error {
	rows, err := s.pool.Query(ctx, `
		SELECT
			e.ledger_name,
			COALESCE(MAX(l.parent_group), '') AS parent_group,
			COALESCE(SUM(e.amount_paise) FILTER (WHERE e.is_debit), 0)::BIGINT AS dr_paise,
			COALESCE(SUM(e.amount_paise) FILTER (WHERE NOT e.is_debit), 0)::BIGINT AS cr_paise
		FROM tally_voucher_entries e
		JOIN tally_vouchers v ON v.id = e.voucher_id AND v.financial_year = e.financial_year
		LEFT JOIN tally_ledgers l ON l.company_id = e.company_id AND lower(l.name) = lower(e.ledger_name)
		WHERE e.company_id = $1 AND e.financial_year = $2 AND v.is_cancelled = FALSE AND v.is_optional = FALSE
		GROUP BY e.ledger_name
		ORDER BY e.ledger_name
	`, companyID, fy)
	if err != nil {
		return err
	}
	defer rows.Close()

	type tbLine struct {
		Ledger       string `json:"ledger"`
		ParentGroup  string `json:"parent_group,omitempty"`
		DebitPaise   int64  `json:"debit_paise"`
		CreditPaise  int64  `json:"credit_paise"`
		ClosingPaise int64  `json:"closing_paise"`
	}
	var lines []tbLine
	var debtors, creditors, cashBank, currentAssets, currentLiabilities, fixedAssets, equity, revenue, expenses int64
	for rows.Next() {
		var l tbLine
		if err := rows.Scan(&l.Ledger, &l.ParentGroup, &l.DebitPaise, &l.CreditPaise); err != nil {
			return err
		}
		l.ClosingPaise = l.DebitPaise - l.CreditPaise
		lines = append(lines, l)

		grp := strings.ToLower(l.ParentGroup)
		name := strings.ToLower(l.Ledger)
		switch {
		case strings.Contains(grp, "debtor") || strings.Contains(name, "debtor") || strings.Contains(name, "receivable"):
			if l.ClosingPaise > 0 {
				debtors += l.ClosingPaise
				currentAssets += l.ClosingPaise
			}
		case strings.Contains(grp, "creditor") || strings.Contains(name, "creditor") || strings.Contains(name, "payable"):
			if l.ClosingPaise < 0 {
				creditors += -l.ClosingPaise
				currentLiabilities += -l.ClosingPaise
			}
		case strings.Contains(grp, "bank") || strings.Contains(grp, "cash") || strings.Contains(name, "bank") || strings.Contains(name, "cash"):
			if l.ClosingPaise > 0 {
				cashBank += l.ClosingPaise
				currentAssets += l.ClosingPaise
			}
		case strings.Contains(grp, "current asset") || strings.Contains(name, "input "):
			if l.ClosingPaise > 0 {
				currentAssets += l.ClosingPaise
			}
		case strings.Contains(grp, "duties") || strings.Contains(grp, "current liabilit") || strings.Contains(name, "output ") || strings.Contains(name, "tds"):
			if l.ClosingPaise < 0 {
				currentLiabilities += -l.ClosingPaise
			}
		case strings.Contains(grp, "fixed asset"):
			if l.ClosingPaise > 0 {
				fixedAssets += l.ClosingPaise
			}
		case strings.Contains(grp, "capital") || strings.Contains(grp, "reserve"):
			if l.ClosingPaise < 0 {
				equity += -l.ClosingPaise
			}
		case strings.Contains(grp, "sales") || strings.Contains(name, "sales") || strings.Contains(name, "revenue"):
			if l.ClosingPaise < 0 {
				revenue += -l.ClosingPaise
			}
		case strings.Contains(grp, "purchase") || strings.Contains(grp, "expense") || strings.Contains(name, "purchase") || strings.Contains(name, "expense") || strings.Contains(name, "salary"):
			if l.ClosingPaise > 0 {
				expenses += l.ClosingPaise
			}
		}
	}
	rawJSON, _ := json.Marshal(lines)
	if _, err := s.pool.Exec(ctx, `
		INSERT INTO tally_financial_snapshots (company_id, financial_year, period_key, snapshot_type, lines_jsonb, captured_at)
		VALUES ($1,$2,$3,'trial_balance',$4,NOW())
		ON CONFLICT (company_id, financial_year, period_key, snapshot_type)
		DO UPDATE SET lines_jsonb = EXCLUDED.lines_jsonb, captured_at = NOW()
	`, companyID, fy, "FY"+fy, rawJSON); err != nil {
		return err
	}

	bsSummary := map[string]any{
		"debtors_paise":             debtors,
		"creditors_paise":           creditors,
		"cash_and_bank_paise":       cashBank,
		"current_assets_paise":      currentAssets,
		"current_liabilities_paise": currentLiabilities,
		"fixed_assets_paise":        fixedAssets,
		"equity_and_reserves_paise": equity,
		"revenue_paise":             revenue,
		"expenses_paise":            expenses,
		"net_profit_paise":          revenue - expenses,
	}
	bsJSON, _ := json.Marshal(bsSummary)
	_, err = s.pool.Exec(ctx, `
		INSERT INTO tally_financial_snapshots (company_id, financial_year, period_key, snapshot_type, lines_jsonb, captured_at)
		VALUES ($1,$2,$3,'balance_sheet',$4,NOW())
		ON CONFLICT (company_id, financial_year, period_key, snapshot_type)
		DO UPDATE SET lines_jsonb = EXCLUDED.lines_jsonb, captured_at = NOW()
	`, companyID, fy, "FY"+fy, bsJSON)
	return err
}

// ImportBackupFile ingests an offline TallyPrime XML (<ENVELOPE>) or JSON export file without requiring a live :9000 port.
func (s *Service) ImportBackupFile(ctx context.Context, actor *auth.Principal, companyID uuid.UUID, fy string, raw []byte) (SyncSummary, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return SyncSummary{}, errors.New("empty Tally backup file")
	}

	var companyName string
	_ = s.pool.QueryRow(ctx, `SELECT legal_name FROM companies WHERE id = $1`, companyID).Scan(&companyName)

	var triggeredBy any
	if actor != nil {
		triggeredBy = actor.UserID
	}
	var runID uuid.UUID
	if err := s.pool.QueryRow(ctx, `
		INSERT INTO tally_sync_runs (company_id, financial_year, sync_type, status, from_alter_id, triggered_by)
		VALUES ($1,$2,'file_export','running',0,$3)
		RETURNING id
	`, companyID, fy, triggeredBy).Scan(&runID); err != nil {
		return SyncSummary{}, err
	}

	var ledgers []ParsedLedger
	var vouchers []ParsedVoucher
	var err error

	if strings.HasPrefix(trimmed, "<") {
		ledgers, err = ParseLedgersXML(raw)
		if err != nil {
			s.markSyncFailed(ctx, runID, err.Error())
			return SyncSummary{}, err
		}
		vouchers, err = ParseVouchersXML(raw)
		if err != nil {
			s.markSyncFailed(ctx, runID, err.Error())
			return SyncSummary{}, err
		}
	} else if strings.HasPrefix(trimmed, "{") {
		var payload struct {
			Ledgers  []ParsedLedger  `json:"ledgers"`
			Vouchers []ParsedVoucher `json:"vouchers"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			s.markSyncFailed(ctx, runID, err.Error())
			return SyncSummary{}, fmt.Errorf("parse tally json backup: %w", err)
		}
		ledgers = payload.Ledgers
		vouchers = payload.Vouchers
	} else {
		err = errors.New("unsupported Tally backup format: expected XML (<ENVELOPE>) or JSON object")
		s.markSyncFailed(ctx, runID, err.Error())
		return SyncSummary{}, err
	}

	if len(ledgers) > 0 {
		if err := s.upsertLedgers(ctx, companyID, fy, companyName, ledgers); err != nil {
			s.markSyncFailed(ctx, runID, err.Error())
			return SyncSummary{}, err
		}
	}
	maxAlterID, upserted, err := s.upsertVouchers(ctx, companyID, fy, 0, vouchers)
	if err != nil {
		s.markSyncFailed(ctx, runID, err.Error())
		return SyncSummary{}, err
	}
	if err := s.refreshTrialBalanceSnapshot(ctx, companyID, fy); err != nil {
		s.markSyncFailed(ctx, runID, err.Error())
		return SyncSummary{}, err
	}

	_, _ = s.pool.Exec(ctx, `
		UPDATE tally_sync_runs SET status = 'completed', to_alter_id = $1, vouchers_upserted = $2, finished_at = NOW()
		WHERE id = $3
	`, maxAlterID, upserted, runID)

	if s.sse != nil {
		s.sse.Publish(sse.Event{
			Type:      "tally_sync.completed",
			CompanyID: companyID.String(),
			EntityID:  runID.String(),
		})
	}

	return SyncSummary{
		SyncRunID:        runID,
		CompanyID:        companyID,
		FinancialYear:    fy,
		SyncType:         "file_export",
		LedgersSynced:    len(ledgers),
		VouchersUpserted: upserted,
		FromAlterID:      0,
		ToAlterID:        maxAlterID,
		Status:           "completed",
	}, nil
}

func (s *Service) markSyncFailed(ctx context.Context, runID uuid.UUID, errMsg string) {
	_, _ = s.pool.Exec(ctx, `UPDATE tally_sync_runs SET status = 'failed', error_message = $1, finished_at = NOW() WHERE id = $2`, errMsg, runID)
}

// --- Web-Mode Tally Connector Relay ---

func (s *Service) AuthenticateConnector(ctx context.Context, token string) (uuid.UUID, error) {
	if strings.TrimSpace(token) == "" {
		return uuid.Nil, pgx.ErrNoRows
	}
	sum := sha256.Sum256([]byte(token))
	var companyID uuid.UUID
	err := s.pool.QueryRow(ctx, `SELECT company_id FROM tally_connections WHERE connector_token_sha256 = $1 AND is_active = TRUE`, sum[:]).Scan(&companyID)
	return companyID, err
}

func (s *Service) RecordConnectorHeartbeat(ctx context.Context, companyID uuid.UUID) error {
	_, err := s.pool.Exec(ctx, `UPDATE tally_connections SET last_heartbeat_at = NOW() WHERE company_id = $1`, companyID)
	return err
}

type ConnectorJob struct {
	ID         uuid.UUID `json:"id"`
	JobType    string    `json:"job_type"`
	RequestXML string    `json:"request_xml"`
}

func (s *Service) LeaseNextConnectorJob(ctx context.Context, companyID uuid.UUID) (*ConnectorJob, error) {
	var job ConnectorJob
	err := s.pool.QueryRow(ctx, `
		UPDATE tally_connector_jobs
		SET status = 'leased', leased_at = NOW()
		WHERE id = (
			SELECT id FROM tally_connector_jobs
			WHERE company_id = $1 AND status = 'queued'
			ORDER BY created_at ASC LIMIT 1
			FOR UPDATE SKIP LOCKED
		)
		RETURNING id, job_type, request_xml
	`, companyID).Scan(&job.ID, &job.JobType, &job.RequestXML)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &job, nil
}

func (s *Service) CompleteConnectorJob(ctx context.Context, companyID, jobID uuid.UUID, responseXML, errMsg string) error {
	status := "completed"
	if errMsg != "" {
		status = "failed"
	}
	_, err := s.pool.Exec(ctx, `
		UPDATE tally_connector_jobs
		SET status = $1, response_xml = NULLIF($2,''), error_message = NULLIF($3,''), completed_at = NOW()
		WHERE id = $4 AND company_id = $5
	`, status, responseXML, errMsg, jobID, companyID)
	return err
}
