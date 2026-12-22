package onboarding

import (
	"fmt"
	"sort"
	"strings"

	"github.com/expr-lang/expr"
)

// RuleEnv is the immutable evaluation environment passed into expr-lang/expr.
// All thresholds are injected from PostgreSQL statutory_thresholds — never hard-coded.
type RuleEnv struct {
	EntityType              string
	IsCompany               bool
	IsSubsidiary            bool
	HasSubsidiaries         bool
	IsSmallCompany          bool
	IsDPIITStartup          bool
	DoesJobWork             bool
	PrevFYTurnoverPaise     int64
	ExpectedFYTurnoverPaise int64
	MaxTurnoverPaise        int64
	PaidUpCapitalPaise      int64
	NetWorthPaise           int64
	NetProfitPaise          int64
	TotalEmployees          int
	EmployeesEarningUpto21000 int
	UsesContractLabour      bool
	GSTRegistered           bool
	HasQRMPGSTIN            bool
	GSTTurnoverAbove5Cr     bool
	HasExports              bool
	CommonCostsAcrossGSTINs bool
	HasRCMServices          bool
	AboveTaxAuditLimit      bool
	DeductsTDS              bool
	CollectsTCS             bool
	HasForeignGroupTxns     bool
	PaysMAT                 bool
	AdvanceTaxPayable       bool
	HasSFTTxns              bool
	ForeignTaxPaid          bool
	HasLoansOrDeposits      bool
	HasMSEDuesBeyond45d     bool
	MeetsCSRThresholds      bool
	InCostAuditSector       bool
	HasForeignInvestment    bool
	PFRegistered            bool
	ESICRegistered          bool
	PTStates                []string
	LWFStates               []string

	paymentTypeSet map[string]struct{}
	thresholds     map[string]int64
}

func (e RuleEnv) Threshold(key string) int64 {
	return e.thresholds[key]
}

func (e RuleEnv) HasPaymentType(pt string) bool {
	_, ok := e.paymentTypeSet[strings.ToLower(strings.TrimSpace(pt))]
	return ok
}

func (e RuleEnv) HasAnyPaymentType(pts ...string) bool {
	for _, pt := range pts {
		if e.HasPaymentType(pt) {
			return true
		}
	}
	return false
}

func BuildRuleEnv(company CompanyProfile, ans Answers, thresholds map[string]int64) RuleEnv {
	isCompany := company.EntityType == "pvt_ltd" || company.EntityType == "public_ltd" || company.EntityType == "opc"
	maxTurn := ans.PrevFYTurnoverPaise
	if ans.ExpectedFYTurnoverPaise > maxTurn {
		maxTurn = ans.ExpectedFYTurnoverPaise
	}
	hasQRMP := false
	for _, g := range company.GSTINs {
		if strings.EqualFold(g.FilingFrequency, "qrmp") {
			hasQRMP = true
			break
		}
	}
	ptSet := make(map[string]struct{}, len(ans.TDSPaymentTypes))
	for _, p := range ans.TDSPaymentTypes {
		ptSet[strings.ToLower(strings.TrimSpace(p))] = struct{}{}
	}
	return RuleEnv{
		EntityType:                company.EntityType,
		IsCompany:                 isCompany,
		IsSubsidiary:              ans.IsSubsidiary,
		HasSubsidiaries:           ans.HasSubsidiaries,
		IsSmallCompany:            ans.IsSmallCompany,
		IsDPIITStartup:            ans.IsDPIITStartup,
		DoesJobWork:               ans.DoesJobWork,
		PrevFYTurnoverPaise:       ans.PrevFYTurnoverPaise,
		ExpectedFYTurnoverPaise:   ans.ExpectedFYTurnoverPaise,
		MaxTurnoverPaise:          maxTurn,
		PaidUpCapitalPaise:        ans.PaidUpCapitalPaise,
		NetWorthPaise:             ans.NetWorthPaise,
		NetProfitPaise:            ans.NetProfitPaise,
		TotalEmployees:            ans.TotalEmployees,
		EmployeesEarningUpto21000: ans.EmployeesEarningUpto21000,
		UsesContractLabour:        ans.UsesContractLabour,
		GSTRegistered:             ans.GSTRegistered || len(company.GSTINs) > 0,
		HasQRMPGSTIN:              hasQRMP,
		GSTTurnoverAbove5Cr:       ans.GSTTurnoverAbove5Cr,
		HasExports:                ans.HasExports,
		CommonCostsAcrossGSTINs:   ans.CommonCostsAcrossGSTINs,
		HasRCMServices:            ans.HasRCMServices,
		AboveTaxAuditLimit:        ans.AboveTaxAuditLimit,
		DeductsTDS:                ans.DeductsTDS,
		CollectsTCS:               ans.CollectsTCS,
		HasForeignGroupTxns:       ans.HasForeignGroupTxns,
		PaysMAT:                   ans.PaysMAT,
		AdvanceTaxPayable:         ans.AdvanceTaxPayable,
		HasSFTTxns:                ans.HasSFTTxns,
		ForeignTaxPaid:            ans.ForeignTaxPaid,
		HasLoansOrDeposits:        ans.HasLoansOrDeposits,
		HasMSEDuesBeyond45d:       ans.HasMSEDuesBeyond45d,
		MeetsCSRThresholds:        ans.MeetsCSRThresholds,
		InCostAuditSector:         ans.InCostAuditSector,
		HasForeignInvestment:      ans.HasForeignInvestment,
		PFRegistered:              ans.PFRegistered,
		ESICRegistered:            ans.ESICRegistered,
		PTStates:                  ans.PTStates,
		LWFStates:                 ans.LWFStates,
		paymentTypeSet:            ptSet,
		thresholds:                thresholds,
	}
}

// EvaluateApplicability runs all active data-driven expr rules, applies form superseding
// (e.g., MGT_7A supersedes MGT_7, AOC_4_XBRL supersedes AOC_4), and expands scoped forms
// (per GSTIN, per state, per director).
func EvaluateApplicability(
	fy string,
	company CompanyProfile,
	ans Answers,
	thresholds map[string]int64,
	forms map[string]FormDefinition,
	rules []ApplicabilityRule,
	source string,
) ([]ApplicableForm, error) {
	env := BuildRuleEnv(company, ans, thresholds)

	matched := make(map[string]ApplicabilityRule)
	superseded := make(map[string]struct{})

	for _, r := range rules {
		if !r.IsActive {
			continue
		}
		program, err := expr.Compile(r.ExprCondition, expr.Env(env), expr.AsBool())
		if err != nil {
			return nil, fmt.Errorf("compile rule %s (%s): %w", r.RuleCode, r.ExprCondition, err)
		}
		res, err := expr.Run(program, env)
		if err != nil {
			return nil, fmt.Errorf("evaluate rule %s: %w", r.RuleCode, err)
		}
		ok, _ := res.(bool)
		if ok {
			matched[r.FormCode] = r
			if r.SupersedesForm != "" {
				superseded[r.SupersedesForm] = struct{}{}
			}
		}
	}

	for code := range superseded {
		delete(matched, code)
	}

	if source == "" {
		source = "onboarding"
	}

	var out []ApplicableForm
	for formCode, rule := range matched {
		def, exists := forms[formCode]
		if !exists {
			continue
		}
		scopes := resolveScopes(def, company, ans)
		for _, scopeKey := range scopes {
			out = append(out, ApplicableForm{
				FormCode:      def.FormCode,
				FormLabel:     def.LabelForFY(fy),
				TaxDomain:     def.TaxDomain,
				ScopeKey:      scopeKey,
				MatchedRuleID: rule.ID,
				RuleCode:      rule.RuleCode,
				Source:        source,
				Reason:        rule.ReasonTemplate,
			})
		}
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].TaxDomain != out[j].TaxDomain {
			return out[i].TaxDomain < out[j].TaxDomain
		}
		if out[i].FormCode != out[j].FormCode {
			return out[i].FormCode < out[j].FormCode
		}
		return out[i].ScopeKey < out[j].ScopeKey
	})
	return out, nil
}

func resolveScopes(def FormDefinition, company CompanyProfile, ans Answers) []string {
	switch def.Scope {
	case "gstin":
		var scopes []string
		for _, g := range company.GSTINs {
			if def.FormCode == "PMT_06" && !strings.EqualFold(g.FilingFrequency, "qrmp") {
				continue
			}
			scopes = append(scopes, g.GSTIN)
		}
		if len(scopes) == 0 {
			return []string{"PRIMARY_GSTIN"}
		}
		return scopes
	case "director":
		var scopes []string
		for _, d := range company.Directors {
			if strings.TrimSpace(d.DIN) != "" {
				scopes = append(scopes, "DIN:"+strings.TrimSpace(d.DIN))
			}
		}
		if len(scopes) == 0 {
			return []string{"COMPANY"}
		}
		return scopes
	case "state":
		var states []string
		switch def.FormCode {
		case "PT_RETURN":
			states = ans.PTStates
		case "LWF_RETURN":
			states = ans.LWFStates
		}
		if len(states) == 0 {
			return []string{company.RegisteredStateCode}
		}
		uniq := make(map[string]struct{}, len(states))
		var out []string
		for _, s := range states {
			code := strings.ToUpper(strings.TrimSpace(s))
			if code != "" {
				if _, seen := uniq[code]; !seen {
					uniq[code] = struct{}{}
					out = append(out, "STATE:"+code)
				}
			}
		}
		sort.Strings(out)
		return out
	default:
		return []string{"COMPANY"}
	}
}
