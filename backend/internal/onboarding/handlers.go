package onboarding

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/google/uuid"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/auth"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/httpx"
)

type Handlers struct {
	svc *Service
}

func NewHandlers(svc *Service) *Handlers {
	return &Handlers{svc: svc}
}

func (h *Handlers) RegisterRoutes(r chi.Router) {
	r.Get("/onboarding/question-tree", h.handleGetQuestionTree)

	r.Get("/companies", h.handleListCompanies)
	r.Post("/companies", h.handleCreateCompany)
	r.Get("/companies/{companyId}", h.handleGetCompany)
	r.Patch("/companies/{companyId}", h.handleUpdateCompany)
	r.Put("/companies/{companyId}/onboarding-answers", h.handleSaveOnboardingAnswers)
	r.Get("/companies/{companyId}/applicable-forms", h.handleGetApplicableForms)
	r.Get("/companies/{companyId}/calendar", h.handleGetCalendar)
	r.Get("/companies/{companyId}/documents", h.handleGetDocuments)
	r.Post("/companies/{companyId}/documents", h.handleUploadDocument)
	r.Post("/companies/{companyId}/recheck-thresholds", h.handleMonthlyRecheck)

	r.Get("/rules/applicability", h.handleGetRuleCatalog)
	r.With(auth.RequireRoles(auth.RoleCA)).Post("/rules/applicability/{ruleId}/verify", h.handleVerifyRule)
	r.With(auth.RequireRoles(auth.RoleAdmin, auth.RoleCA)).Put("/rules/thresholds", h.handleUpsertThreshold)
	r.With(auth.RequireRoles(auth.RoleAdmin, auth.RoleCA)).Post("/rules/extensions", h.handleCreateExtension)
}

func (h *Handlers) handleGetQuestionTree(w http.ResponseWriter, r *http.Request) {
	ver, schema, err := h.svc.GetActiveQuestionTree(r.Context())
	if err != nil {
		httpx.WriteProblem(w, r, http.StatusInternalServerError, "question_tree_error", "Failed to Load Question Tree", err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"version": ver,
		"schema":  schema,
	})
}

func (h *Handlers) handleListCompanies(w http.ResponseWriter, r *http.Request) {
	fy := r.URL.Query().Get("fy")
	if fy == "" {
		fy = "2026-27"
	}
	actor, _ := auth.PrincipalFromContext(r.Context())
	items, err := h.svc.ListCompanies(r.Context(), fy, actor)
	if err != nil {
		httpx.WriteProblem(w, r, http.StatusInternalServerError, "list_companies_error", "Failed to List Companies", err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"companies": items, "financial_year": fy})
}

func (h *Handlers) handleCreateCompany(w http.ResponseWriter, r *http.Request) {
	var body CompanyProfile
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		httpx.WriteProblem(w, r, http.StatusBadRequest, "invalid_json", "Invalid Company Payload", err.Error())
		return
	}
	actor, _ := auth.PrincipalFromContext(r.Context())
	created, err := h.svc.CreateCompany(r.Context(), actor, body, middleware.GetReqID(r.Context()))
	if err != nil {
		httpx.WriteProblem(w, r, http.StatusBadRequest, "company_create_failed", "Could Not Create Company", err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, created)
}

func (h *Handlers) handleGetCompany(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "companyId"))
	if err != nil {
		httpx.WriteProblem(w, r, http.StatusBadRequest, "invalid_id", "Invalid Company ID", "companyId must be a valid UUID.")
		return
	}
	c, err := h.svc.GetCompany(r.Context(), id)
	if err != nil {
		httpx.WriteProblem(w, r, http.StatusNotFound, "not_found", "Company Not Found", err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusOK, c)
}

func (h *Handlers) handleSaveOnboardingAnswers(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "companyId"))
	if err != nil {
		httpx.WriteProblem(w, r, http.StatusBadRequest, "invalid_id", "Invalid Company ID", "companyId must be a valid UUID.")
		return
	}
	var body struct {
		FinancialYear string  `json:"financial_year"`
		Answers       Answers `json:"answers"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		httpx.WriteProblem(w, r, http.StatusBadRequest, "invalid_json", "Invalid Onboarding Answers", err.Error())
		return
	}
	if body.FinancialYear == "" {
		body.FinancialYear = "2026-27"
	}
	actor, _ := auth.PrincipalFromContext(r.Context())
	summary, err := h.svc.EvaluateAndSaveOnboarding(r.Context(), actor, id, body.FinancialYear, body.Answers, middleware.GetReqID(r.Context()))
	if err != nil {
		httpx.WriteProblem(w, r, http.StatusBadRequest, "evaluation_failed", "Onboarding Evaluation Failed", err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusOK, summary)
}

func (h *Handlers) handleGetApplicableForms(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "companyId"))
	if err != nil {
		httpx.WriteProblem(w, r, http.StatusBadRequest, "invalid_id", "Invalid Company ID", "companyId must be a valid UUID.")
		return
	}
	fy := r.URL.Query().Get("fy")
	if fy == "" {
		fy = "2026-27"
	}
	forms, err := h.svc.GetApplicableForms(r.Context(), id, fy)
	if err != nil {
		httpx.WriteProblem(w, r, http.StatusInternalServerError, "applicable_forms_error", "Failed to Load Forms", err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"applicable_forms": forms, "financial_year": fy})
}

func (h *Handlers) handleGetCalendar(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "companyId"))
	if err != nil {
		httpx.WriteProblem(w, r, http.StatusBadRequest, "invalid_id", "Invalid Company ID", "companyId must be a valid UUID.")
		return
	}
	fy := r.URL.Query().Get("fy")
	if fy == "" {
		fy = "2026-27"
	}
	backlogOnly := strings.EqualFold(r.URL.Query().Get("backlog_only"), "true")
	obs, err := h.svc.GetCalendar(r.Context(), id, fy, backlogOnly)
	if err != nil {
		httpx.WriteProblem(w, r, http.StatusInternalServerError, "calendar_error", "Failed to Load Calendar", err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"obligations": obs, "financial_year": fy})
}

func (h *Handlers) handleGetDocuments(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "companyId"))
	if err != nil {
		httpx.WriteProblem(w, r, http.StatusBadRequest, "invalid_id", "Invalid Company ID", "companyId must be a valid UUID.")
		return
	}
	fy := r.URL.Query().Get("fy")
	if fy == "" {
		fy = "2026-27"
	}
	docs, err := h.svc.GetDocumentChecklist(r.Context(), id, fy)
	if err != nil {
		httpx.WriteProblem(w, r, http.StatusInternalServerError, "documents_error", "Failed to Load Checklist", err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"documents": docs, "financial_year": fy})
}

func (h *Handlers) handleUploadDocument(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "companyId"))
	if err != nil {
		httpx.WriteProblem(w, r, http.StatusBadRequest, "invalid_id", "Invalid Company ID", "companyId must be a valid UUID.")
		return
	}
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		httpx.WriteProblem(w, r, http.StatusBadRequest, "invalid_multipart", "Invalid Upload", "Expected multipart/form-data with 'file' field.")
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		httpx.WriteProblem(w, r, http.StatusBadRequest, "missing_file", "File Required", "Multipart field 'file' is required.")
		return
	}
	defer file.Close()

	fy := r.FormValue("financial_year")
	if fy == "" {
		fy = "2026-27"
	}
	category := r.FormValue("category")
	if category == "" {
		category = "supporting_document"
	}
	periodKey := r.FormValue("period_key")
	var reqID *uuid.UUID
	if rawReq := r.FormValue("requirement_id"); rawReq != "" {
		if parsed, err := uuid.Parse(rawReq); err == nil {
			reqID = &parsed
		}
	}
	mimeType := header.Header.Get("Content-Type")
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}

	actor, _ := auth.PrincipalFromContext(r.Context())
	docID, putRes, err := h.svc.UploadDocument(r.Context(), actor, id, fy, periodKey, category, header.Filename, mimeType, file, reqID, middleware.GetReqID(r.Context()))
	if err != nil {
		httpx.WriteProblem(w, r, http.StatusInternalServerError, "upload_failed", "Document Upload Failed", err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, map[string]any{
		"document_id": docID,
		"size_bytes":  putRes.SizeBytes,
		"sha256_hex":  putRes.SHA256Hex,
		"status":      "uploaded",
	})
}

func (h *Handlers) handleMonthlyRecheck(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "companyId"))
	if err != nil {
		httpx.WriteProblem(w, r, http.StatusBadRequest, "invalid_id", "Invalid Company ID", "companyId must be a valid UUID.")
		return
	}
	var body struct {
		FinancialYear             string   `json:"financial_year"`
		YTDTurnoverPaise          int64    `json:"ytd_turnover_paise"`
		CurrentTotalEmployees     int      `json:"current_total_employees"`
		EmployeesEarningUpto21000 int      `json:"employees_earning_upto_21000"`
		HasForeignClients         bool     `json:"has_foreign_clients"`
		NewPTStates               []string `json:"new_pt_states"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		httpx.WriteProblem(w, r, http.StatusBadRequest, "invalid_json", "Invalid Recheck Payload", err.Error())
		return
	}
	if body.FinancialYear == "" {
		body.FinancialYear = "2026-27"
	}
	added, err := h.svc.RunMonthlyThresholdRecheck(r.Context(), id, body.FinancialYear, MonthlyFactsDelta{
		YTDTurnoverPaise:          body.YTDTurnoverPaise,
		CurrentTotalEmployees:     body.CurrentTotalEmployees,
		EmployeesEarningUpto21000: body.EmployeesEarningUpto21000,
		HasForeignClients:         body.HasForeignClients,
		NewPTStates:               body.NewPTStates,
	})
	if err != nil {
		httpx.WriteProblem(w, r, http.StatusInternalServerError, "recheck_failed", "Threshold Recheck Failed", err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"newly_applicable_forms": added,
		"alerts_raised":          len(added),
	})
}

func (h *Handlers) handleGetRuleCatalog(w http.ResponseWriter, r *http.Request) {
	fy := r.URL.Query().Get("fy")
	if fy == "" {
		fy = "2026-27"
	}
	cat, err := h.svc.GetRuleCatalog(r.Context(), fy)
	if err != nil {
		httpx.WriteProblem(w, r, http.StatusInternalServerError, "rules_error", "Failed to Load Rules", err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{
		"financial_year": fy,
		"thresholds":     cat.Thresholds,
		"rules":          cat.Rules,
		"extensions":     cat.Extensions,
	})
}

func (h *Handlers) handleCreateExtension(w http.ResponseWriter, r *http.Request) {
	var body struct {
		FormCode        string `json:"form_code"`
		FinancialYear   string `json:"financial_year"`
		PeriodKey       string `json:"period_key"`
		StateCode       string `json:"state_code"`
		ExtendedDueDate string `json:"extended_due_date"`
		NotificationRef string `json:"notification_ref"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		httpx.WriteProblem(w, r, http.StatusBadRequest, "invalid_json", "Invalid Extension Payload", err.Error())
		return
	}
	due, err := time.Parse("2006-01-02", body.ExtendedDueDate)
	if err != nil {
		httpx.WriteProblem(w, r, http.StatusBadRequest, "invalid_date", "Invalid Due Date", "extended_due_date must be YYYY-MM-DD.")
		return
	}
	actor, _ := auth.PrincipalFromContext(r.Context())
	affected, err := h.svc.CreateDueDateExtension(r.Context(), actor, DueDateExtension{
		FormCode:        body.FormCode,
		FinancialYear:   body.FinancialYear,
		PeriodKey:       body.PeriodKey,
		StateCode:       body.StateCode,
		ExtendedDueDate: due,
		NotificationRef: body.NotificationRef,
	}, middleware.GetReqID(r.Context()))
	if err != nil {
		httpx.WriteProblem(w, r, http.StatusBadRequest, "extension_failed", "Failed to Save Extension", err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, map[string]any{
		"obligations_updated": affected,
		"notification_ref":    body.NotificationRef,
	})
}

func (h *Handlers) handleUpdateCompany(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "companyId"))
	if err != nil {
		httpx.WriteProblem(w, r, http.StatusBadRequest, "invalid_id", "Invalid Company ID", "companyId must be a valid UUID.")
		return
	}
	var body CompanyProfile
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		httpx.WriteProblem(w, r, http.StatusBadRequest, "invalid_json", "Invalid Company Update Payload", err.Error())
		return
	}
	actor, _ := auth.PrincipalFromContext(r.Context())
	updated, err := h.svc.UpdateCompany(r.Context(), actor, id, body, middleware.GetReqID(r.Context()))
	if err != nil {
		httpx.WriteProblem(w, r, http.StatusBadRequest, "company_update_failed", "Could Not Update Company", err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusOK, updated)
}

func (h *Handlers) handleVerifyRule(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "ruleId"))
	if err != nil {
		httpx.WriteProblem(w, r, http.StatusBadRequest, "invalid_id", "Invalid Rule ID", err.Error())
		return
	}
	actor, _ := auth.PrincipalFromContext(r.Context())
	rule, err := h.svc.VerifyApplicabilityRule(r.Context(), actor, id, middleware.GetReqID(r.Context()))
	if err != nil {
		httpx.WriteProblem(w, r, http.StatusBadRequest, "verify_rule_failed", "Could Not Verify Rule", err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusOK, rule)
}

func (h *Handlers) handleUpsertThreshold(w http.ResponseWriter, r *http.Request) {
	var body struct {
		FinancialYear string `json:"financial_year"`
		ThresholdKey  string `json:"threshold_key"`
		ValueInt64    int64  `json:"value_int64"`
		Unit          string `json:"unit"`
		StatutoryRef  string `json:"statutory_ref"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		httpx.WriteProblem(w, r, http.StatusBadRequest, "invalid_json", "Invalid Threshold Payload", err.Error())
		return
	}
	if body.FinancialYear == "" {
		body.FinancialYear = "2026-27"
	}
	actor, _ := auth.PrincipalFromContext(r.Context())
	if err := h.svc.UpsertStatutoryThreshold(r.Context(), actor, body.FinancialYear, body.ThresholdKey, body.ValueInt64, body.Unit, body.StatutoryRef, middleware.GetReqID(r.Context())); err != nil {
		httpx.WriteProblem(w, r, http.StatusBadRequest, "threshold_update_failed", "Could Not Update Threshold", err.Error())
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"status": "updated", "threshold_key": body.ThresholdKey, "value_int64": body.ValueInt64})
}

