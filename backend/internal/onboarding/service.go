package onboarding

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/audit"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/auth"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/sse"
	"github.com/risingrishabh/ca-compliance-app/backend/internal/storage"
)

var (
	rePAN   = regexp.MustCompile(`^[A-Z]{5}[0-9]{4}[A-Z]$`)
	reTAN   = regexp.MustCompile(`^[A-Z]{4}[0-9]{5}[A-Z]$`)
	reGSTIN = regexp.MustCompile(`^[0-9]{2}[A-Z]{5}[0-9]{4}[A-Z][1-9A-Z]Z[0-9A-Z]$`)
)

type Service struct {
	repo  *Repository
	store storage.FileStore
	audit *audit.Logger
	sse   *sse.Broker
}

func NewService(repo *Repository, store storage.FileStore, auditLogger *audit.Logger, broker *sse.Broker) *Service {
	return &Service{
		repo:  repo,
		store: store,
		audit: auditLogger,
		sse:   broker,
	}
}

func (s *Service) GetActiveQuestionTree(ctx context.Context) (int, json.RawMessage, error) {
	return s.repo.GetActiveQuestionTree(ctx)
}

func (s *Service) GetRuleCatalog(ctx context.Context, fy string) (RuleCatalog, error) {
	return s.repo.LoadRuleCatalog(ctx, fy)
}

func (s *Service) CreateCompany(ctx context.Context, actor auth.Principal, req CompanyProfile, requestID string) (CompanyProfile, error) {
	if strings.TrimSpace(req.LegalName) == "" {
		return CompanyProfile{}, errors.New("legal_name is required")
	}
	req.PAN = strings.ToUpper(strings.TrimSpace(req.PAN))
	if !rePAN.MatchString(req.PAN) {
		return CompanyProfile{}, fmt.Errorf("invalid PAN format %q", req.PAN)
	}
	if req.TAN != "" {
		req.TAN = strings.ToUpper(strings.TrimSpace(req.TAN))
		if !reTAN.MatchString(req.TAN) {
			return CompanyProfile{}, fmt.Errorf("invalid TAN format %q", req.TAN)
		}
	}
	for i := range req.GSTINs {
		req.GSTINs[i].GSTIN = strings.ToUpper(strings.TrimSpace(req.GSTINs[i].GSTIN))
		if !reGSTIN.MatchString(req.GSTINs[i].GSTIN) {
			return CompanyProfile{}, fmt.Errorf("invalid GSTIN format %q", req.GSTINs[i].GSTIN)
		}
		if req.GSTINs[i].StateCode == "" {
			req.GSTINs[i].StateCode = req.GSTINs[i].GSTIN[:2]
		}
	}
	if req.RegisteredAddress == nil {
		req.RegisteredAddress = map[string]any{}
	}
	if req.AssignedTraineeID == uuid.Nil {
		req.AssignedTraineeID = actor.UserID
	}
	if req.AssignedManagerID == uuid.Nil {
		req.AssignedManagerID = actor.UserID
	}
	if req.AssignedCAID == uuid.Nil {
		req.AssignedCAID = actor.UserID
	}
	if req.BooksMaintainedUpto == "" {
		req.BooksMaintainedUpto = time.Now().UTC().Format("2006-01-02")
	}

	created, err := s.repo.CreateCompany(ctx, req)
	if err != nil {
		return CompanyProfile{}, err
	}

	_, _ = s.audit.Append(ctx, audit.Entry{
		ActorUserID: auth.UUIDPtr(actor.UserID),
		ActorRole:   string(actor.Role),
		CompanyID:   auth.UUIDPtr(created.ID),
		EntityType:  "company",
		EntityID:    auth.UUIDPtr(created.ID),
		Action:      "company.created",
		NewValues:   map[string]any{"entity_type": created.EntityType, "accounting_software": created.AccountingSoftware},
		RequestID:   requestID,
	})
	return created, nil
}

func (s *Service) GetCompany(ctx context.Context, id uuid.UUID) (CompanyProfile, error) {
	return s.repo.GetCompany(ctx, id)
}

func (s *Service) UpdateCompany(ctx context.Context, actor auth.Principal, id uuid.UUID, req CompanyProfile, requestID string) (CompanyProfile, error) {
	existing, err := s.repo.GetCompany(ctx, id)
	if err != nil {
		return CompanyProfile{}, err
	}
	req.ID = id
	if strings.TrimSpace(req.LegalName) == "" {
		req.LegalName = existing.LegalName
	}
	if strings.TrimSpace(req.TradeName) == "" {
		req.TradeName = existing.TradeName
	}
	if strings.TrimSpace(req.EntityType) == "" {
		req.EntityType = existing.EntityType
	}
	if strings.TrimSpace(req.DateOfIncorporation) == "" {
		req.DateOfIncorporation = existing.DateOfIncorporation
	}
	if strings.TrimSpace(req.PAN) == "" {
		req.PAN = existing.PAN
	} else {
		req.PAN = strings.ToUpper(strings.TrimSpace(req.PAN))
		if !rePAN.MatchString(req.PAN) {
			return CompanyProfile{}, fmt.Errorf("invalid PAN format %q", req.PAN)
		}
	}
	if strings.TrimSpace(req.TAN) != "" {
		req.TAN = strings.ToUpper(strings.TrimSpace(req.TAN))
		if !reTAN.MatchString(req.TAN) {
			return CompanyProfile{}, fmt.Errorf("invalid TAN format %q", req.TAN)
		}
	} else if req.TAN == "" {
		req.TAN = existing.TAN
	}
	if req.RegisteredAddress == nil {
		req.RegisteredAddress = existing.RegisteredAddress
	}
	if strings.TrimSpace(req.RegisteredStateCode) == "" {
		req.RegisteredStateCode = existing.RegisteredStateCode
	}
	if strings.TrimSpace(req.Email) == "" {
		req.Email = existing.Email
	}
	if strings.TrimSpace(req.Phone) == "" {
		req.Phone = existing.Phone
	}
	if strings.TrimSpace(req.CIN) == "" {
		req.CIN = existing.CIN
	}
	if strings.TrimSpace(req.UdyamNumber) == "" {
		req.UdyamNumber = existing.UdyamNumber
	}
	if strings.TrimSpace(req.IECCode) == "" {
		req.IECCode = existing.IECCode
	}
	if strings.TrimSpace(req.DPIITNumber) == "" {
		req.DPIITNumber = existing.DPIITNumber
	}
	if strings.TrimSpace(req.AccountingSoftware) == "" {
		req.AccountingSoftware = existing.AccountingSoftware
	}
	if strings.TrimSpace(req.BooksMaintainedUpto) == "" {
		req.BooksMaintainedUpto = existing.BooksMaintainedUpto
	}
	if req.AssignedTraineeID == uuid.Nil {
		req.AssignedTraineeID = existing.AssignedTraineeID
	}
	if req.AssignedManagerID == uuid.Nil {
		req.AssignedManagerID = existing.AssignedManagerID
	}
	if req.AssignedCAID == uuid.Nil {
		req.AssignedCAID = existing.AssignedCAID
	}
	if req.GSTINs == nil {
		req.GSTINs = existing.GSTINs
	} else {
		for i := range req.GSTINs {
			req.GSTINs[i].GSTIN = strings.ToUpper(strings.TrimSpace(req.GSTINs[i].GSTIN))
			if !reGSTIN.MatchString(req.GSTINs[i].GSTIN) {
				return CompanyProfile{}, fmt.Errorf("invalid GSTIN format %q", req.GSTINs[i].GSTIN)
			}
			if req.GSTINs[i].StateCode == "" {
				req.GSTINs[i].StateCode = req.GSTINs[i].GSTIN[:2]
			}
		}
	}
	if req.LabourRegistrations == nil {
		req.LabourRegistrations = existing.LabourRegistrations
	}
	if req.Directors == nil {
		req.Directors = existing.Directors
	}
	if req.Auditors == nil {
		req.Auditors = existing.Auditors
	}

	updated, err := s.repo.UpdateCompany(ctx, req)
	if err != nil {
		return CompanyProfile{}, err
	}
	_, _ = s.audit.Append(ctx, audit.Entry{
		ActorUserID: auth.UUIDPtr(actor.UserID),
		ActorRole:   string(actor.Role),
		CompanyID:   auth.UUIDPtr(id),
		EntityType:  "company",
		EntityID:    auth.UUIDPtr(id),
		Action:      "company.updated",
		NewValues:   map[string]any{"legal_name": updated.LegalName, "gstin_count": len(updated.GSTINs), "director_count": len(updated.Directors)},
		RequestID:   requestID,
	})
	return updated, nil
}

func (s *Service) VerifyApplicabilityRule(ctx context.Context, actor auth.Principal, ruleID uuid.UUID, requestID string) (ApplicabilityRule, error) {
	if !actor.Role.CanApproveForm() {
		return ApplicabilityRule{}, errors.New("forbidden: only CA role may verify applicability rules")
	}
	rule, err := s.repo.VerifyApplicabilityRule(ctx, ruleID, actor.UserID)
	if err != nil {
		return ApplicabilityRule{}, err
	}
	_, _ = s.audit.Append(ctx, audit.Entry{
		ActorUserID: auth.UUIDPtr(actor.UserID),
		ActorRole:   string(actor.Role),
		EntityType:  "applicability_rule",
		EntityID:    auth.UUIDPtr(rule.ID),
		Action:      "rules.verified",
		NewValues:   map[string]any{"rule_code": rule.RuleCode, "form_code": rule.FormCode},
		RequestID:   requestID,
	})
	return rule, nil
}

func (s *Service) UpsertStatutoryThreshold(ctx context.Context, actor auth.Principal, fy, key string, value int64, unit, ref, requestID string) error {
	if strings.TrimSpace(fy) == "" || strings.TrimSpace(key) == "" {
		return errors.New("financial_year and threshold_key are required")
	}
	if err := s.repo.UpsertStatutoryThreshold(ctx, fy, key, value, unit, ref, actor.UserID); err != nil {
		return err
	}
	_, _ = s.audit.Append(ctx, audit.Entry{
		ActorUserID: auth.UUIDPtr(actor.UserID),
		ActorRole:   string(actor.Role),
		EntityType:  "statutory_threshold",
		Action:      "rules.threshold_updated",
		NewValues:   map[string]any{"effective_fy": fy, "threshold_key": key, "value_int64": value, "statutory_ref": ref},
		RequestID:   requestID,
	})
	return nil
}

func (s *Service) ListCompanies(ctx context.Context, fy string, actor auth.Principal) ([]CompanyListItem, error) {
	var traineeFilter *uuid.UUID
	if actor.Role == auth.RoleTrainee {
		traineeFilter = auth.UUIDPtr(actor.UserID)
	}
	return s.repo.ListCompanies(ctx, fy, traineeFilter)
}

type EvaluationSummary struct {
	CompanyID          uuid.UUID             `json:"company_id"`
	FinancialYear      string                `json:"financial_year"`
	ApplicableForms    []ApplicableForm      `json:"applicable_forms"`
	Obligations        []Obligation          `json:"obligations"`
	BacklogCount       int                   `json:"backlog_count"`
	DocumentChecklist  []DocumentRequirement `json:"document_checklist"`
}

func (s *Service) EvaluateAndSaveOnboarding(
	ctx context.Context,
	actor auth.Principal,
	companyID uuid.UUID,
	fy string,
	ans Answers,
	requestID string,
) (EvaluationSummary, error) {
	company, err := s.repo.GetCompany(ctx, companyID)
	if err != nil {
		return EvaluationSummary{}, fmt.Errorf("load company: %w", err)
	}
	cat, err := s.repo.LoadRuleCatalog(ctx, fy)
	if err != nil {
		return EvaluationSummary{}, err
	}
	treeVer, _, err := s.repo.GetActiveQuestionTree(ctx)
	if err != nil {
		treeVer = 1
	}

	applicable, err := EvaluateApplicability(fy, company, ans, cat.Thresholds, cat.Forms, cat.Rules, "onboarding")
	if err != nil {
		return EvaluationSummary{}, err
	}
	obligations, err := GenerateCalendar(fy, company, ans, applicable, cat.Extensions, time.Now().UTC())
	if err != nil {
		return EvaluationSummary{}, err
	}
	docs := GenerateDocumentChecklist(fy, company, ans, applicable)

	if err := s.repo.SaveEvaluationResult(ctx, companyID, fy, treeVer, ans, actor.UserID, applicable, obligations, docs); err != nil {
		return EvaluationSummary{}, err
	}

	backlogCount := 0
	for _, ob := range obligations {
		if ob.IsBacklog {
			backlogCount++
		}
	}

	_, _ = s.audit.Append(ctx, audit.Entry{
		ActorUserID: auth.UUIDPtr(actor.UserID),
		ActorRole:   string(actor.Role),
		CompanyID:   auth.UUIDPtr(companyID),
		EntityType:  "company_onboarding",
		EntityID:    auth.UUIDPtr(companyID),
		Action:      "onboarding.evaluated",
		NewValues: map[string]any{
			"financial_year":   fy,
			"applicable_count": len(applicable),
			"obligation_count": len(obligations),
			"backlog_count":    backlogCount,
		},
		RequestID: requestID,
	})

	// Reload persisted rows (with DB UUIDs)
	savedObs, err := s.repo.GetCalendar(ctx, companyID, fy, false)
	if err != nil {
		savedObs = obligations
	}
	savedDocs, err := s.repo.GetDocumentChecklist(ctx, companyID, fy)
	if err != nil {
		savedDocs = docs
	}
	return EvaluationSummary{
		CompanyID:         companyID,
		FinancialYear:     fy,
		ApplicableForms:   applicable,
		Obligations:       savedObs,
		BacklogCount:      backlogCount,
		DocumentChecklist: savedDocs,
	}, nil
}

func (s *Service) GetCalendar(ctx context.Context, companyID uuid.UUID, fy string, backlogOnly bool) ([]Obligation, error) {
	return s.repo.GetCalendar(ctx, companyID, fy, backlogOnly)
}

func (s *Service) GetApplicableForms(ctx context.Context, companyID uuid.UUID, fy string) ([]ApplicableForm, error) {
	return s.repo.GetApplicableForms(ctx, companyID, fy)
}

func (s *Service) GetDocumentChecklist(ctx context.Context, companyID uuid.UUID, fy string) ([]DocumentRequirement, error) {
	return s.repo.GetDocumentChecklist(ctx, companyID, fy)
}

func (s *Service) UploadDocument(
	ctx context.Context,
	actor auth.Principal,
	companyID uuid.UUID,
	fy, periodKey, category, filename, mimeType string,
	r io.Reader,
	requirementID *uuid.UUID,
	requestID string,
) (uuid.UUID, storage.PutResult, error) {
	if s.store == nil {
		return uuid.Nil, storage.PutResult{}, errors.New("file store not configured")
	}
	storageKey := fmt.Sprintf("companies/%s/%s/%s-%s", companyID.String(), fy, uuid.New().String(), sanitizeFilename(filename))
	putRes, err := s.store.Put(ctx, storageKey, r)
	if err != nil {
		return uuid.Nil, storage.PutResult{}, err
	}

	docID, err := s.repo.RecordUploadedDocument(
		ctx, companyID, fy, periodKey, category, filename, mimeType,
		putRes.SizeBytes, putRes.SHA256Hex, putRes.StorageKey, actor.UserID, requirementID,
	)
	if err != nil {
		_ = s.store.Delete(ctx, storageKey)
		return uuid.Nil, storage.PutResult{}, err
	}

	_, _ = s.audit.Append(ctx, audit.Entry{
		ActorUserID: auth.UUIDPtr(actor.UserID),
		ActorRole:   string(actor.Role),
		CompanyID:   auth.UUIDPtr(companyID),
		EntityType:  "uploaded_document",
		EntityID:    auth.UUIDPtr(docID),
		Action:      "document.uploaded",
		NewValues:   map[string]any{"category": category, "sha256": putRes.SHA256Hex, "size_bytes": putRes.SizeBytes},
		RequestID:   requestID,
	})
	return docID, putRes, nil
}

func (s *Service) CreateDueDateExtension(ctx context.Context, actor auth.Principal, ext DueDateExtension, requestID string) (int64, error) {
	affected, err := s.repo.CreateDueDateExtension(ctx, ext, actor.UserID)
	if err != nil {
		return 0, err
	}
	_, _ = s.audit.Append(ctx, audit.Entry{
		ActorUserID: auth.UUIDPtr(actor.UserID),
		ActorRole:   string(actor.Role),
		EntityType:  "due_date_extension",
		Action:      "rules.extension_created",
		NewValues: map[string]any{
			"form_code":          ext.FormCode,
			"period_key":         ext.PeriodKey,
			"extended_due_date":  ext.ExtendedDueDate.Format("2006-01-02"),
			"notification_ref":   ext.NotificationRef,
			"obligations_updated": affected,
		},
		RequestID: requestID,
	})
	return affected, nil
}

// MonthlyFactsDelta represents newly observed monthly metrics (from Tally/payroll/sales).
type MonthlyFactsDelta struct {
	YTDTurnoverPaise          int64
	CurrentTotalEmployees     int
	EmployeesEarningUpto21000 int
	HasForeignClients         bool
	NewPTStates               []string
}

// RunMonthlyThresholdRecheck re-evaluates applicability rules with fresh monthly facts,
// adds any newly triggered forms + obligations, creates Spec 3 CA review alerts, and emits SSE.
func (s *Service) RunMonthlyThresholdRecheck(ctx context.Context, companyID uuid.UUID, fy string, delta MonthlyFactsDelta) ([]ApplicableForm, error) {
	company, err := s.repo.GetCompany(ctx, companyID)
	if err != nil {
		return nil, err
	}
	ans, _, err := s.repo.GetSavedAnswers(ctx, companyID, fy)
	if err != nil {
		return nil, err
	}
	if delta.YTDTurnoverPaise > ans.ExpectedFYTurnoverPaise {
		ans.ExpectedFYTurnoverPaise = delta.YTDTurnoverPaise
	}
	if delta.CurrentTotalEmployees > ans.TotalEmployees {
		ans.TotalEmployees = delta.CurrentTotalEmployees
	}
	if delta.EmployeesEarningUpto21000 > ans.EmployeesEarningUpto21000 {
		ans.EmployeesEarningUpto21000 = delta.EmployeesEarningUpto21000
	}
	if delta.HasForeignClients {
		ans.HasExports = true
	}
	if len(delta.NewPTStates) > 0 {
		ans.PTStates = append(ans.PTStates, delta.NewPTStates...)
	}

	cat, err := s.repo.LoadRuleCatalog(ctx, fy)
	if err != nil {
		return nil, err
	}
	existing, err := s.repo.GetApplicableForms(ctx, companyID, fy)
	if err != nil {
		return nil, err
	}
	existingKey := make(map[string]struct{}, len(existing))
	for _, e := range existing {
		existingKey[e.FormCode+"|"+e.ScopeKey] = struct{}{}
	}

	recomputed, err := EvaluateApplicability(fy, company, ans, cat.Thresholds, cat.Forms, cat.Rules, "monthly_recheck")
	if err != nil {
		return nil, err
	}

	var newlyApplicable []ApplicableForm
	for _, candidate := range recomputed {
		if _, seen := existingKey[candidate.FormCode+"|"+candidate.ScopeKey]; seen {
			continue
		}
		obs, err := GenerateCalendar(fy, company, ans, []ApplicableForm{candidate}, cat.Extensions, time.Now().UTC())
		if err != nil {
			return nil, err
		}
		queueID, err := s.repo.AddNewFormAlert(ctx, companyID, fy, candidate, obs)
		if err != nil {
			return nil, err
		}
		newlyApplicable = append(newlyApplicable, candidate)
		if s.sse != nil {
			s.sse.Publish(sse.Event{
				Type:      "alert.new_form_applicable",
				CompanyID: companyID.String(),
				EntityID:  queueID.String(),
			})
		}
		_, _ = s.audit.Append(ctx, audit.Entry{
			CompanyID:  auth.UUIDPtr(companyID),
			EntityType: "company_applicable_form",
			EntityID:   auth.UUIDPtr(queueID),
			Action:     "onboarding.monthly_recheck_new_form",
			NewValues:  map[string]any{"form_code": candidate.FormCode, "scope_key": candidate.ScopeKey, "reason": candidate.Reason},
		})
	}
	return newlyApplicable, nil
}

func sanitizeFilename(name string) string {
	clean := strings.ReplaceAll(name, "/", "_")
	clean = strings.ReplaceAll(clean, "\\", "_")
	clean = strings.ReplaceAll(clean, "..", "_")
	if len(clean) > 80 {
		clean = clean[len(clean)-80:]
	}
	if clean == "" {
		return "upload.bin"
	}
	return clean
}
