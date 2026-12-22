package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/google/uuid"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/auth"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/forms"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/tally"
)

func registerSpec2Routes(priv chi.Router, api chi.Router, d ServerDeps) {
	if d.Tally == nil || d.Forms == nil || d.Reconcile == nil {
		return
	}

	// Tally Connection & Sync
	priv.Put("/companies/{companyId}/tally/connection", func(w http.ResponseWriter, r *http.Request) {
		cid, err := uuid.Parse(chi.URLParam(r, "companyId"))
		if err != nil {
			WriteProblem(w, r, http.StatusBadRequest, "invalid_id", "Invalid Company ID", err.Error())
			return
		}
		var body tally.ConnectionConfig
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			WriteProblem(w, r, http.StatusBadRequest, "invalid_json", "Invalid Connection Config", err.Error())
			return
		}
		body.CompanyID = cid
		saved, err := d.Tally.ConfigureConnection(r.Context(), body)
		if err != nil {
			WriteProblem(w, r, http.StatusBadRequest, "tally_config_failed", "Failed to Configure Tally", err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, saved)
	})

	priv.Get("/companies/{companyId}/tally/connection", func(w http.ResponseWriter, r *http.Request) {
		cid, err := uuid.Parse(chi.URLParam(r, "companyId"))
		if err != nil {
			WriteProblem(w, r, http.StatusBadRequest, "invalid_id", "Invalid Company ID", err.Error())
			return
		}
		cfg, err := d.Tally.GetConnection(r.Context(), cid)
		if err != nil {
			WriteProblem(w, r, http.StatusNotFound, "not_found", "Tally Not Configured", "No active Tally connection for this company.")
			return
		}
		WriteJSON(w, http.StatusOK, cfg)
	})

	priv.Post("/companies/{companyId}/tally/sync", func(w http.ResponseWriter, r *http.Request) {
		cid, err := uuid.Parse(chi.URLParam(r, "companyId"))
		if err != nil {
			WriteProblem(w, r, http.StatusBadRequest, "invalid_id", "Invalid Company ID", err.Error())
			return
		}
		var body struct {
			FinancialYear string `json:"financial_year"`
			SyncType      string `json:"sync_type"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.FinancialYear == "" {
			body.FinancialYear = "2026-27"
		}
		if body.SyncType == "" {
			body.SyncType = "incremental"
		}
		actor, _ := auth.PrincipalFromContext(r.Context())
		summary, err := d.Tally.SyncCompany(r.Context(), &actor, cid, body.FinancialYear, body.SyncType)
		if err != nil {
			WriteProblem(w, r, http.StatusBadGateway, "tally_sync_failed", "Tally Sync Failed", err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, summary)
	})

	// Portal / External Filing Ingestion (GSTR-2B, Filed GSTR-1, Form 168 / Filed TDS)
	priv.Post("/companies/{companyId}/external-filings", func(w http.ResponseWriter, r *http.Request) {
		cid, err := uuid.Parse(chi.URLParam(r, "companyId"))
		if err != nil {
			WriteProblem(w, r, http.StatusBadRequest, "invalid_id", "Invalid Company ID", err.Error())
			return
		}
		fy := r.URL.Query().Get("fy")
		if fy == "" {
			fy = "2026-27"
		}
		sourceType := r.URL.Query().Get("source_type")
		periodKey := r.URL.Query().Get("period_key")
		scopeKey := r.URL.Query().Get("scope_key")
		raw, err := io.ReadAll(io.LimitReader(r.Body, 32<<20))
		if err != nil {
			WriteProblem(w, r, http.StatusBadRequest, "read_error", "Failed to Read Body", err.Error())
			return
		}
		cnt, err := d.Forms.IngestExternalRecords(r.Context(), cid, fy, sourceType, periodKey, scopeKey, raw, nil)
		if err != nil {
			WriteProblem(w, r, http.StatusBadRequest, "parse_error", "Failed to Ingest Portal Data", err.Error())
			return
		}
		WriteJSON(w, http.StatusCreated, map[string]any{"ingested_records": cnt, "source_type": sourceType, "period_key": periodKey})
	})

	// Form Preparation, Inspection, Artifact Download & Mark Filed
	priv.Post("/companies/{companyId}/forms/prepare", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ObligationID uuid.UUID         `json:"obligation_id"`
			PayrollRows  []forms.SalaryRow `json:"payroll_rows,omitempty"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			WriteProblem(w, r, http.StatusBadRequest, "invalid_json", "Invalid Prepare Payload", err.Error())
			return
		}
		actor, _ := auth.PrincipalFromContext(r.Context())
		pf, err := d.Forms.PrepareForm(r.Context(), actor, body.ObligationID, body.PayrollRows)
		if err != nil {
			WriteProblem(w, r, http.StatusBadRequest, "prepare_failed", "Form Preparation Failed", err.Error())
			return
		}
		WriteJSON(w, http.StatusCreated, pf)
	})

	priv.Get("/companies/{companyId}/forms", func(w http.ResponseWriter, r *http.Request) {
		cid, err := uuid.Parse(chi.URLParam(r, "companyId"))
		if err != nil {
			WriteProblem(w, r, http.StatusBadRequest, "invalid_id", "Invalid Company ID", err.Error())
			return
		}
		fy := r.URL.Query().Get("fy")
		if fy == "" {
			fy = "2026-27"
		}
		list, err := d.Forms.ListPreparedForms(r.Context(), cid, fy)
		if err != nil {
			WriteProblem(w, r, http.StatusInternalServerError, "list_forms_failed", "Failed to List Forms", err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{"forms": list})
	})

	priv.Get("/forms/{preparedFormId}", func(w http.ResponseWriter, r *http.Request) {
		id, err := uuid.Parse(chi.URLParam(r, "preparedFormId"))
		if err != nil {
			WriteProblem(w, r, http.StatusBadRequest, "invalid_id", "Invalid Form ID", err.Error())
			return
		}
		pf, err := d.Forms.GetPreparedForm(r.Context(), id)
		if err != nil {
			WriteProblem(w, r, http.StatusNotFound, "not_found", "Prepared Form Not Found", err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, pf)
	})

	priv.Get("/forms/{preparedFormId}/artifact", func(w http.ResponseWriter, r *http.Request) {
		id, err := uuid.Parse(chi.URLParam(r, "preparedFormId"))
		if err != nil {
			WriteProblem(w, r, http.StatusBadRequest, "invalid_id", "Invalid Form ID", err.Error())
			return
		}
		raw, name, err := d.Forms.DownloadArtifact(r.Context(), id)
		if err != nil {
			WriteProblem(w, r, http.StatusNotFound, "artifact_not_found", "Artifact Not Available", err.Error())
			return
		}
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(raw)
	})

	priv.Post("/forms/{preparedFormId}/compare-tally-export", func(w http.ResponseWriter, r *http.Request) {
		id, err := uuid.Parse(chi.URLParam(r, "preparedFormId"))
		if err != nil {
			WriteProblem(w, r, http.StatusBadRequest, "invalid_id", "Invalid Form ID", err.Error())
			return
		}
		raw, err := io.ReadAll(io.LimitReader(r.Body, 32<<20))
		if err != nil {
			WriteProblem(w, r, http.StatusBadRequest, "read_error", "Failed to Read Tally Export", err.Error())
			return
		}
		res, err := d.Forms.ComparePreparedGSTR1WithTallyExport(r.Context(), id, raw)
		if err != nil {
			WriteProblem(w, r, http.StatusBadRequest, "compare_failed", "Comparison Failed", err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, res)
	})

	priv.Post("/companies/{companyId}/tally/import-backup", func(w http.ResponseWriter, r *http.Request) {
		cid, err := uuid.Parse(chi.URLParam(r, "companyId"))
		if err != nil {
			WriteProblem(w, r, http.StatusBadRequest, "invalid_id", "Invalid Company ID", err.Error())
			return
		}
		fy := r.URL.Query().Get("fy")
		if fy == "" {
			fy = "2026-27"
		}
		raw, err := io.ReadAll(io.LimitReader(r.Body, 64<<20))
		if err != nil {
			WriteProblem(w, r, http.StatusBadRequest, "read_error", "Failed to Read Backup File", err.Error())
			return
		}
		actor, _ := auth.PrincipalFromContext(r.Context())
		summary, err := d.Tally.ImportBackupFile(r.Context(), &actor, cid, fy, raw)
		if err != nil {
			WriteProblem(w, r, http.StatusBadRequest, "import_backup_failed", "Tally Backup Import Failed", err.Error())
			return
		}
		WriteJSON(w, http.StatusCreated, summary)
	})

	// Form Field Mappings (LLM Proposal + CA Approval)
	priv.Get("/form-mappings", func(w http.ResponseWriter, r *http.Request) {
		list, err := d.Forms.ListFieldMappings(r.Context(), r.URL.Query().Get("form_code"))
		if err != nil {
			WriteProblem(w, r, http.StatusInternalServerError, "list_mappings_failed", "Failed to List Mappings", err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{"mappings": list})
	})

	priv.Post("/form-mappings/propose", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			FormCode    string         `json:"form_code"`
			SchemaNotes string         `json:"schema_notes"`
			MappingSpec map[string]any `json:"mapping_spec,omitempty"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			WriteProblem(w, r, http.StatusBadRequest, "invalid_json", "Invalid Proposal Body", err.Error())
			return
		}
		actor, _ := auth.PrincipalFromContext(r.Context())
		m, err := d.Forms.ProposeFieldMapping(r.Context(), actor, d.LLM, body.FormCode, body.SchemaNotes, body.MappingSpec)
		if err != nil {
			WriteProblem(w, r, http.StatusBadRequest, "propose_failed", "Mapping Proposal Failed", err.Error())
			return
		}
		WriteJSON(w, http.StatusCreated, m)
	})

	priv.With(auth.RequireRoles(auth.RoleCA)).Post("/form-mappings/{mappingId}/approve", func(w http.ResponseWriter, r *http.Request) {
		mid, err := uuid.Parse(chi.URLParam(r, "mappingId"))
		if err != nil {
			WriteProblem(w, r, http.StatusBadRequest, "invalid_id", "Invalid Mapping ID", err.Error())
			return
		}
		actor, _ := auth.PrincipalFromContext(r.Context())
		m, err := d.Forms.ApproveFieldMapping(r.Context(), actor, mid, middleware.GetReqID(r.Context()))
		if err != nil {
			WriteProblem(w, r, http.StatusBadRequest, "approve_failed", "Failed to Approve Mapping", err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, m)
	})

	priv.Post("/forms/{preparedFormId}/mark-filed", func(w http.ResponseWriter, r *http.Request) {
		id, err := uuid.Parse(chi.URLParam(r, "preparedFormId"))
		if err != nil {
			WriteProblem(w, r, http.StatusBadRequest, "invalid_id", "Invalid Form ID", err.Error())
			return
		}
		var body struct {
			FiledDate             string `json:"filed_date"`
			AcknowledgementNumber string `json:"acknowledgement_number"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			WriteProblem(w, r, http.StatusBadRequest, "invalid_json", "Invalid Payload", err.Error())
			return
		}
		actor, _ := auth.PrincipalFromContext(r.Context())
		pf, err := d.Forms.MarkFiled(r.Context(), actor, id, body.FiledDate, body.AcknowledgementNumber, middleware.GetReqID(r.Context()))
		if err != nil {
			WriteProblem(w, r, http.StatusBadRequest, "mark_filed_failed", "Could Not Mark Filed", err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, pf)
	})

	// Reconciliation Engine & Rolling Liability Ledger
	priv.Post("/companies/{companyId}/reconciliations/run", func(w http.ResponseWriter, r *http.Request) {
		cid, err := uuid.Parse(chi.URLParam(r, "companyId"))
		if err != nil {
			WriteProblem(w, r, http.StatusBadRequest, "invalid_id", "Invalid Company ID", err.Error())
			return
		}
		var body struct {
			FinancialYear string `json:"financial_year"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.FinancialYear == "" {
			body.FinancialYear = "2026-27"
		}
		summary, err := d.Reconcile.Run(r.Context(), cid, body.FinancialYear, "manual")
		if err != nil {
			WriteProblem(w, r, http.StatusInternalServerError, "reconcile_failed", "Reconciliation Failed", err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, summary)
	})

	priv.Get("/companies/{companyId}/findings", func(w http.ResponseWriter, r *http.Request) {
		cid, err := uuid.Parse(chi.URLParam(r, "companyId"))
		if err != nil {
			WriteProblem(w, r, http.StatusBadRequest, "invalid_id", "Invalid Company ID", err.Error())
			return
		}
		fy := r.URL.Query().Get("fy")
		if fy == "" {
			fy = "2026-27"
		}
		openOnly := !strings.EqualFold(r.URL.Query().Get("include_closed"), "true")
		list, err := d.Reconcile.ListFindings(r.Context(), cid, fy, openOnly)
		if err != nil {
			WriteProblem(w, r, http.StatusInternalServerError, "findings_error", "Failed to List Findings", err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{"findings": list})
	})

	priv.Get("/companies/{companyId}/liability-ledger", func(w http.ResponseWriter, r *http.Request) {
		cid, err := uuid.Parse(chi.URLParam(r, "companyId"))
		if err != nil {
			WriteProblem(w, r, http.StatusBadRequest, "invalid_id", "Invalid Company ID", err.Error())
			return
		}
		fy := r.URL.Query().Get("fy")
		if fy == "" {
			fy = "2026-27"
		}
		rows, err := d.Reconcile.GetLiabilityLedger(r.Context(), cid, fy)
		if err != nil {
			WriteProblem(w, r, http.StatusInternalServerError, "ledger_error", "Failed to Load Liability Ledger", err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{"ledger": rows})
	})

	// 5-Step Safeguarded Push to Tally
	priv.Post("/companies/{companyId}/tally-pushes", func(w http.ResponseWriter, r *http.Request) {
		cid, err := uuid.Parse(chi.URLParam(r, "companyId"))
		if err != nil {
			WriteProblem(w, r, http.StatusBadRequest, "invalid_id", "Invalid Company ID", err.Error())
			return
		}
		var body struct {
			FinancialYear string            `json:"financial_year"`
			FindingID     *uuid.UUID        `json:"finding_id,omitempty"`
			PushType      string            `json:"push_type"`
			Preview       tally.PushPreview `json:"preview"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			WriteProblem(w, r, http.StatusBadRequest, "invalid_json", "Invalid Push Preview", err.Error())
			return
		}
		if body.FinancialYear == "" {
			body.FinancialYear = "2026-27"
		}
		actor, _ := auth.PrincipalFromContext(r.Context())
		pr, err := d.Tally.CreatePushPreview(r.Context(), actor, cid, body.FinancialYear, body.FindingID, body.PushType, body.Preview)
		if err != nil {
			WriteProblem(w, r, http.StatusBadRequest, "push_preview_failed", "Invalid Tally Push Preview", err.Error())
			return
		}
		WriteJSON(w, http.StatusCreated, pr)
	})

	priv.Get("/companies/{companyId}/tally-pushes", func(w http.ResponseWriter, r *http.Request) {
		cid, err := uuid.Parse(chi.URLParam(r, "companyId"))
		if err != nil {
			WriteProblem(w, r, http.StatusBadRequest, "invalid_id", "Invalid Company ID", err.Error())
			return
		}
		fy := r.URL.Query().Get("fy")
		if fy == "" {
			fy = "2026-27"
		}
		list, err := d.Tally.ListPushRequests(r.Context(), cid, fy)
		if err != nil {
			WriteProblem(w, r, http.StatusInternalServerError, "list_pushes_failed", "Failed to List Pushes", err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, map[string]any{"pushes": list})
	})

	priv.Get("/tally-pushes/{pushId}/preview", func(w http.ResponseWriter, r *http.Request) {
		id, err := uuid.Parse(chi.URLParam(r, "pushId"))
		if err != nil {
			WriteProblem(w, r, http.StatusBadRequest, "invalid_id", "Invalid Push ID", err.Error())
			return
		}
		pr, err := d.Tally.GetPushRequest(r.Context(), id)
		if err != nil {
			WriteProblem(w, r, http.StatusNotFound, "not_found", "Push Preview Not Found", err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, pr)
	})

	// CA-ONLY Safeguard 1: Only CA role may approve & execute push to Tally
	priv.With(auth.RequireRoles(auth.RoleCA)).Post("/tally-pushes/{pushId}/approve-and-push", func(w http.ResponseWriter, r *http.Request) {
		id, err := uuid.Parse(chi.URLParam(r, "pushId"))
		if err != nil {
			WriteProblem(w, r, http.StatusBadRequest, "invalid_id", "Invalid Push ID", err.Error())
			return
		}
		actor, _ := auth.PrincipalFromContext(r.Context())
		pr, err := d.Tally.ApproveAndExecutePush(r.Context(), actor, id, middleware.GetReqID(r.Context()))
		if err != nil {
			WriteProblem(w, r, http.StatusBadGateway, "push_execution_failed", "Tally Push Failed", err.Error())
			return
		}
		WriteJSON(w, http.StatusOK, pr)
	})

	// Web-Mode Windows Tally Connector Endpoints (scoped connector bearer token auth)
	api.Route("/connector", func(cr chi.Router) {
		cr.Post("/heartbeat", func(w http.ResponseWriter, r *http.Request) {
			cid, err := d.Tally.AuthenticateConnector(r.Context(), auth.ExtractToken(r))
			if err != nil {
				WriteProblem(w, r, http.StatusUnauthorized, "unauthorized", "Invalid Connector Token", "Authenticate with a valid connector token.")
				return
			}
			_ = d.Tally.RecordConnectorHeartbeat(r.Context(), cid)
			WriteJSON(w, http.StatusOK, map[string]any{"status": "ok", "company_id": cid})
		})

		cr.Get("/jobs/next", func(w http.ResponseWriter, r *http.Request) {
			cid, err := d.Tally.AuthenticateConnector(r.Context(), auth.ExtractToken(r))
			if err != nil {
				WriteProblem(w, r, http.StatusUnauthorized, "unauthorized", "Invalid Connector Token", "Authenticate with a valid connector token.")
				return
			}
			job, err := d.Tally.LeaseNextConnectorJob(r.Context(), cid)
			if err != nil {
				WriteProblem(w, r, http.StatusInternalServerError, "lease_failed", "Failed to Lease Job", err.Error())
				return
			}
			if job == nil {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			WriteJSON(w, http.StatusOK, job)
		})

		cr.Post("/jobs/{jobId}/result", func(w http.ResponseWriter, r *http.Request) {
			cid, err := d.Tally.AuthenticateConnector(r.Context(), auth.ExtractToken(r))
			if err != nil {
				WriteProblem(w, r, http.StatusUnauthorized, "unauthorized", "Invalid Connector Token", "Authenticate with a valid connector token.")
				return
			}
			jobID, err := uuid.Parse(chi.URLParam(r, "jobId"))
			if err != nil {
				WriteProblem(w, r, http.StatusBadRequest, "invalid_id", "Invalid Job ID", err.Error())
				return
			}
			var body struct {
				ResponseXML  string `json:"response_xml"`
				ErrorMessage string `json:"error_message"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if err := d.Tally.CompleteConnectorJob(r.Context(), cid, jobID, body.ResponseXML, body.ErrorMessage); err != nil {
				WriteProblem(w, r, http.StatusInternalServerError, "complete_failed", "Failed to Record Job Result", err.Error())
				return
			}
			WriteJSON(w, http.StatusOK, map[string]string{"status": "recorded"})
		})
	})
}
