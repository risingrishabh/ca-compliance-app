package onboarding

import (
	"time"

	"github.com/google/uuid"
)

type GSTINInput struct {
	GSTIN            string `json:"gstin"`
	StateCode        string `json:"state_code"`
	RegistrationType string `json:"registration_type"` // regular, composition, isd, sez
	FilingFrequency  string `json:"filing_frequency"`  // monthly, qrmp
	QRMPDueDay       int16  `json:"qrmp_due_day"`      // 22 or 24
	EffectiveFrom    string `json:"effective_from"`    // YYYY-MM-DD
}

type LabourRegInput struct {
	RegistrationType   string `json:"registration_type"` // pf, esic, pt, lwf
	StateCode          string `json:"state_code"`
	RegistrationNumber string `json:"registration_number"`
	EffectiveFrom      string `json:"effective_from"`
}

type DirectorInput struct {
	FullName              string `json:"full_name"`
	DIN                   string `json:"din"`
	PAN                   string `json:"pan"`
	Designation           string `json:"designation"`
	Email                 string `json:"email"`
	Mobile                string `json:"mobile"`
	IsAuthorisedSignatory bool   `json:"is_authorised_signatory"`
	HasDSC                bool   `json:"has_dsc"`
	DSCExpiryDate         string `json:"dsc_expiry_date"`
}

type AuditorInput struct {
	FirmName         string `json:"firm_name"`
	FRN              string `json:"frn"`
	PartnerName      string `json:"partner_name"`
	MembershipNumber string `json:"membership_number"`
	AppointmentFY    string `json:"appointment_fy"`
	TenureYears      int16  `json:"tenure_years"`
}

type CompanyProfile struct {
	ID                  uuid.UUID        `json:"id"`
	LegalName           string           `json:"legal_name"`
	TradeName           string           `json:"trade_name"`
	EntityType          string           `json:"entity_type"`
	CIN                 string           `json:"cin,omitempty"`
	DateOfIncorporation string           `json:"date_of_incorporation"`
	PAN                 string           `json:"pan"`
	TAN                 string           `json:"tan,omitempty"`
	RegisteredAddress   map[string]any   `json:"registered_address"`
	RegisteredStateCode string           `json:"registered_state_code"`
	Email               string           `json:"email"`
	Phone               string           `json:"phone"`
	UdyamNumber         string           `json:"udyam_number,omitempty"`
	IECCode             string           `json:"iec_code,omitempty"`
	DPIITNumber         string           `json:"dpiit_number,omitempty"`
	AccountingSoftware  string           `json:"accounting_software"` // tally, other, none
	BooksMaintainedUpto string           `json:"books_maintained_upto"`
	OnboardingDate      string           `json:"onboarding_date"`
	AssignedTraineeID   uuid.UUID        `json:"assigned_trainee_id"`
	AssignedManagerID   uuid.UUID        `json:"assigned_manager_id"`
	AssignedCAID        uuid.UUID        `json:"assigned_ca_id"`
	GSTINs              []GSTINInput     `json:"gstins"`
	LabourRegistrations []LabourRegInput `json:"labour_registrations"`
	Directors           []DirectorInput  `json:"directors"`
	Auditors            []AuditorInput   `json:"auditors"`
}

// FiledFormHistory represents a form already filed in the current FY before onboarding (Section H).
type FiledFormHistory struct {
	FormCode              string `json:"form_code"`
	ScopeKey              string `json:"scope_key,omitempty"`
	PeriodKey             string `json:"period_key"`
	FiledDate             string `json:"filed_date"`
	AcknowledgementNumber string `json:"acknowledgement_number"`
}

// Answers holds structured responses to Sections A-H of the branching questionnaire.
// All monetary values are integer paise (₹1 = 100 paise).
type Answers struct {
	// Section A — Type & Age
	IsSubsidiary   bool   `json:"is_subsidiary"`
	HasSubsidiaries bool  `json:"has_subsidiaries"`
	IsSmallCompany bool   `json:"is_small_company"`
	IsDPIITStartup bool   `json:"is_dpiit_startup"`
	MSMECategory   string `json:"msme_category"`

	// Section B — Sector & Business
	Sector              string `json:"sector"`
	SupplyNature        string `json:"supply_nature"`
	SellsOnMarketplaces bool   `json:"sells_on_marketplaces"`
	HoldsStock          bool   `json:"holds_stock"`
	DoesJobWork         bool   `json:"does_job_work"`

	// Section C — Size
	PrevFYTurnoverPaise      int64          `json:"prev_fy_turnover_paise"`
	ExpectedFYTurnoverPaise  int64          `json:"expected_fy_turnover_paise"`
	PaidUpCapitalPaise       int64          `json:"paid_up_capital_paise"`
	NetWorthPaise            int64          `json:"net_worth_paise"`
	NetProfitPaise           int64          `json:"net_profit_paise"`
	TotalEmployees           int            `json:"total_employees"`
	EmployeesByState         map[string]int `json:"employees_by_state,omitempty"`
	EmployeesEarningUpto21000 int           `json:"employees_earning_upto_21000"`
	UsesContractLabour       bool           `json:"uses_contract_labour"`
	StatesWithOffices        []string       `json:"states_with_offices,omitempty"`

	// Section D — GST
	GSTRegistered           bool `json:"gst_registered"`
	GSTTurnoverAbove5Cr     bool `json:"gst_turnover_above_5cr"`
	HasExports              bool `json:"has_exports"`
	HasLUT                  bool `json:"has_lut"`
	CommonCostsAcrossGSTINs bool `json:"common_costs_across_gstins"`
	HasRCMServices          bool `json:"has_rcm_services"`

	// Section E — Income Tax & TDS
	TaxRegime          string   `json:"tax_regime"`
	AboveTaxAuditLimit bool     `json:"above_tax_audit_limit"`
	CashAbove5Pct      bool     `json:"cash_above_5pct"`
	DeductsTDS         bool     `json:"deducts_tds"`
	TDSPaymentTypes    []string `json:"tds_payment_types"`
	CollectsTCS        bool     `json:"collects_tcs"`
	HasForeignGroupTxns bool    `json:"has_foreign_group_txns"`
	PaysMAT            bool     `json:"pays_mat"`
	AdvanceTaxPayable  bool     `json:"advance_tax_payable"`
	HasSFTTxns         bool     `json:"has_sft_txns"`
	ForeignTaxPaid     bool     `json:"foreign_tax_paid"`

	// Section F — Company Law
	LastAGMDate          string `json:"last_agm_date,omitempty"` // YYYY-MM-DD
	HasLoansOrDeposits   bool   `json:"has_loans_or_deposits"`
	HasMSEDuesBeyond45d  bool   `json:"has_mse_dues_beyond_45d"`
	MeetsCSRThresholds   bool   `json:"meets_csr_thresholds"`
	InCostAuditSector    bool   `json:"in_cost_audit_sector"`
	HasForeignInvestment bool   `json:"has_foreign_investment"`

	// Section G — Labour
	PFRegistered   bool     `json:"pf_registered"`
	ESICRegistered bool     `json:"esic_registered"`
	PTStates       []string `json:"pt_states"`
	LWFStates      []string `json:"lwf_states"`

	// Section H — History
	FiledForms       []FiledFormHistory `json:"filed_forms,omitempty"`
	PreviousCA       string             `json:"previous_ca,omitempty"`
	PreviousSoftware string             `json:"previous_software,omitempty"`
	OpenNotices      bool               `json:"open_notices"`
	KnownUnpaidDues  bool               `json:"known_unpaid_dues"`
}

type FormDefinition struct {
	FormCode        string `json:"form_code"`
	TaxDomain       string `json:"tax_domain"`
	LabelFY2025_26  string `json:"label_fy_2025_26"`
	LabelFY2026_27  string `json:"label_fy_2026_27"`
	Scope           string `json:"scope"`
	Frequency       string `json:"frequency"`
	PreparableByApp bool   `json:"preparable_by_app"`
	Description     string `json:"description"`
}

func (f FormDefinition) LabelForFY(fy string) string {
	if fy == "2025-26" {
		return f.LabelFY2025_26
	}
	return f.LabelFY2026_27
}

type ApplicabilityRule struct {
	ID             uuid.UUID  `json:"id"`
	RuleCode       string     `json:"rule_code"`
	FormCode       string     `json:"form_code"`
	Version        int        `json:"version"`
	ExprCondition  string     `json:"expr_condition"`
	SupersedesForm string     `json:"supersedes_form,omitempty"`
	ReasonTemplate string     `json:"reason_template"`
	IsActive       bool       `json:"is_active"`
	CAVerifiedBy   *uuid.UUID `json:"ca_verified_by,omitempty"`
	CAVerifiedAt   *time.Time `json:"ca_verified_at,omitempty"`
}

type ApplicableForm struct {
	FormCode      string    `json:"form_code"`
	FormLabel     string    `json:"form_label"`
	TaxDomain     string    `json:"tax_domain"`
	ScopeKey      string    `json:"scope_key"`
	MatchedRuleID uuid.UUID `json:"matched_rule_id,omitempty"`
	RuleCode      string    `json:"rule_code,omitempty"`
	Source        string    `json:"source"`
	Reason        string    `json:"reason"`
}

type DueDateExtension struct {
	FormCode        string    `json:"form_code"`
	FinancialYear   string    `json:"financial_year"`
	PeriodKey       string    `json:"period_key"`
	StateCode       string    `json:"state_code,omitempty"`
	ExtendedDueDate time.Time `json:"extended_due_date"`
	NotificationRef string    `json:"notification_ref"`
}

type Obligation struct {
	ID                    uuid.UUID `json:"id,omitempty"`
	FormCode              string    `json:"form_code"`
	FormLabel             string    `json:"form_label"`
	TaxDomain             string    `json:"tax_domain"`
	ScopeKey              string    `json:"scope_key"`
	PeriodKey             string    `json:"period_key"`
	PeriodStart           time.Time `json:"period_start"`
	PeriodEnd             time.Time `json:"period_end"`
	StatutoryDueDate      time.Time `json:"statutory_due_date"`
	EffectiveDueDate      time.Time `json:"effective_due_date"`
	EstimatedDueDate      bool      `json:"estimated_due_date"`
	IsBacklog             bool      `json:"is_backlog"`
	Status                string    `json:"status"`
	FiledDate             *time.Time `json:"filed_date,omitempty"`
	AcknowledgementNumber string    `json:"acknowledgement_number,omitempty"`
}

type DocumentRequirement struct {
	ID               uuid.UUID  `json:"id,omitempty"`
	Cadence          string     `json:"cadence"` // once, monthly, yearly, large_extra
	DocumentCode     string     `json:"document_code"`
	DocumentLabel    string     `json:"document_label"`
	RequiredForTally bool       `json:"required_for_tally"`
	PeriodKey        string     `json:"period_key"`
	Status           string     `json:"status"`
	UploadedDocID    *uuid.UUID `json:"uploaded_document_id,omitempty"`
}
