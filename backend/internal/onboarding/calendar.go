package onboarding

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ParseFYStartYear parses "2026-27" -> 2026.
func ParseFYStartYear(fy string) (int, error) {
	parts := strings.Split(fy, "-")
	if len(parts) != 2 || len(parts[0]) != 4 {
		return 0, fmt.Errorf("invalid financial year %q (expected YYYY-YY)", fy)
	}
	y, err := strconv.Atoi(parts[0])
	if err != nil {
		return 0, fmt.Errorf("invalid financial year start %q: %w", fy, err)
	}
	return y, nil
}

// GenerateCalendar builds the complete Financial Year compliance schedule for all applicable forms,
// applies government due-date extensions, reconciles Section H pre-filed acknowledgements,
// and marks every unfiled obligation due prior to the onboarding month as backlog.
func GenerateCalendar(
	fy string,
	company CompanyProfile,
	ans Answers,
	applicable []ApplicableForm,
	extensions []DueDateExtension,
	asOfDate time.Time,
) ([]Obligation, error) {
	startYear, err := ParseFYStartYear(fy)
	if err != nil {
		return nil, err
	}

	onboardingDate, err := parseDateOrDefault(company.OnboardingDate, asOfDate)
	if err != nil {
		return nil, err
	}
	backlogCutoff := time.Date(onboardingDate.Year(), onboardingDate.Month(), 1, 0, 0, 0, 0, time.UTC)

	gstinMap := make(map[string]GSTINInput, len(company.GSTINs))
	for _, g := range company.GSTINs {
		gstinMap[g.GSTIN] = g
	}

	extIndex := make(map[string]DueDateExtension, len(extensions))
	for _, ext := range extensions {
		key := fmt.Sprintf("%s|%s|%s", ext.FormCode, ext.PeriodKey, ext.StateCode)
		extIndex[key] = ext
	}

	filedIndex := make(map[string]FiledFormHistory, len(ans.FiledForms))
	for _, f := range ans.FiledForms {
		scope := f.ScopeKey
		if scope == "" {
			scope = "COMPANY"
		}
		filedIndex[fmt.Sprintf("%s|%s|%s", f.FormCode, scope, f.PeriodKey)] = f
		// Also index without scope for convenience when single GSTIN / company-wide
		filedIndex[fmt.Sprintf("%s|*|%s", f.FormCode, f.PeriodKey)] = f
	}

	var obligations []Obligation
	for _, af := range applicable {
		items := buildFormObligations(fy, startYear, af, gstinMap, ans)
		for _, ob := range items {
			// Apply government extension (state-specific first, then pan-India)
			stateCode := ""
			if g, ok := gstinMap[af.ScopeKey]; ok {
				stateCode = g.StateCode
			} else if strings.HasPrefix(af.ScopeKey, "STATE:") {
				stateCode = strings.TrimPrefix(af.ScopeKey, "STATE:")
			}
			ob.EffectiveDueDate = ob.StatutoryDueDate
			if ext, ok := extIndex[fmt.Sprintf("%s|%s|%s", ob.FormCode, ob.PeriodKey, stateCode)]; ok {
				ob.EffectiveDueDate = ext.ExtendedDueDate
			} else if ext, ok := extIndex[fmt.Sprintf("%s|%s|", ob.FormCode, ob.PeriodKey)]; ok {
				ob.EffectiveDueDate = ext.ExtendedDueDate
			}

			// Reconcile Section H already-filed forms
			if hist, ok := lookupFiled(filedIndex, ob.FormCode, ob.ScopeKey, ob.PeriodKey); ok {
				ob.Status = "filed"
				ob.AcknowledgementNumber = hist.AcknowledgementNumber
				if fd, err := time.Parse("2006-01-02", hist.FiledDate); err == nil {
					ob.FiledDate = &fd
				}
				ob.IsBacklog = false
			} else if ob.EffectiveDueDate.Before(backlogCutoff) {
				// Any unfiled obligation due before the onboarding month is backlog!
				ob.IsBacklog = true
				ob.Status = "overdue"
			} else if ob.EffectiveDueDate.Before(dateOnly(asOfDate)) {
				ob.Status = "overdue"
			} else {
				ob.Status = "upcoming"
			}
			obligations = append(obligations, ob)
		}
	}

	sort.Slice(obligations, func(i, j int) bool {
		if !obligations[i].EffectiveDueDate.Equal(obligations[j].EffectiveDueDate) {
			return obligations[i].EffectiveDueDate.Before(obligations[j].EffectiveDueDate)
		}
		if obligations[i].FormCode != obligations[j].FormCode {
			return obligations[i].FormCode < obligations[j].FormCode
		}
		return obligations[i].ScopeKey < obligations[j].ScopeKey
	})
	return obligations, nil
}

func buildFormObligations(fy string, startYear int, af ApplicableForm, gstinMap map[string]GSTINInput, ans Answers) []Obligation {
	var out []Obligation
	base := func(periodKey string, pStart, pEnd, due time.Time, estimated bool) Obligation {
		return Obligation{
			FormCode:         af.FormCode,
			FormLabel:        af.FormLabel,
			TaxDomain:        af.TaxDomain,
			ScopeKey:         af.ScopeKey,
			PeriodKey:        periodKey,
			PeriodStart:      pStart,
			PeriodEnd:        pEnd,
			StatutoryDueDate: due,
			EffectiveDueDate: due,
			EstimatedDueDate: estimated,
		}
	}

	// FY months helper: idx 0 = April startYear, idx 11 = March startYear+1
	fyMonth := func(idx int) (int, time.Month) {
		m := 4 + idx
		y := startYear
		if m > 12 {
			m -= 12
			y++
		}
		return y, time.Month(m)
	}
	nextMonthDue := func(y int, m time.Month, day int) time.Time {
		ny, nm := y, m+1
		if nm > 12 {
			nm = 1
			ny++
		}
		return time.Date(ny, nm, day, 0, 0, 0, 0, time.UTC)
	}
	monthBounds := func(y int, m time.Month) (time.Time, time.Time, string) {
		start := time.Date(y, m, 1, 0, 0, 0, 0, time.UTC)
		end := start.AddDate(0, 1, -1)
		return start, end, fmt.Sprintf("%04d-%02d", y, int(m))
	}

	switch af.FormCode {
	case "GSTR_1":
		g := gstinMap[af.ScopeKey]
		if strings.EqualFold(g.FilingFrequency, "qrmp") {
			for q := 1; q <= 4; q++ {
				ps, pe, pk, due := quarterSchedule(startYear, q, 13)
				out = append(out, base(pk, ps, pe, due, false))
			}
		} else {
			for i := 0; i < 12; i++ {
				y, m := fyMonth(i)
				ps, pe, pk := monthBounds(y, m)
				out = append(out, base(pk, ps, pe, nextMonthDue(y, m, 11), false))
			}
		}
	case "GSTR_3B":
		g := gstinMap[af.ScopeKey]
		if strings.EqualFold(g.FilingFrequency, "qrmp") {
			dueDay := int(g.QRMPDueDay)
			if dueDay != 22 && dueDay != 24 {
				dueDay = 22
			}
			for q := 1; q <= 4; q++ {
				ps, pe, pk, due := quarterSchedule(startYear, q, dueDay)
				out = append(out, base(pk, ps, pe, due, false))
			}
		} else {
			for i := 0; i < 12; i++ {
				y, m := fyMonth(i)
				ps, pe, pk := monthBounds(y, m)
				out = append(out, base(pk, ps, pe, nextMonthDue(y, m, 20), false))
			}
		}
	case "PMT_06":
		// Months 1 and 2 of each quarter (Apr, May, Jul, Aug, Oct, Nov, Jan, Feb) -> due 25th of next month
		for i := 0; i < 12; i++ {
			if i%3 == 2 {
				continue // Quarter-end month paid via GSTR-3B
			}
			y, m := fyMonth(i)
			ps, pe, pk := monthBounds(y, m)
			out = append(out, base(pk, ps, pe, nextMonthDue(y, m, 25), false))
		}
	case "GSTR_6":
		for i := 0; i < 12; i++ {
			y, m := fyMonth(i)
			ps, pe, pk := monthBounds(y, m)
			out = append(out, base(pk, ps, pe, nextMonthDue(y, m, 13), false))
		}
	case "TDS_CHALLAN":
		// 7th of next month; 30 April for March!
		for i := 0; i < 12; i++ {
			y, m := fyMonth(i)
			ps, pe, pk := monthBounds(y, m)
			due := nextMonthDue(y, m, 7)
			if m == time.March {
				due = time.Date(startYear+1, time.April, 30, 0, 0, 0, 0, time.UTC)
			}
			out = append(out, base(pk, ps, pe, due, false))
		}
	case "TDS_SAL_Q", "TDS_RES_Q", "TDS_NRI_Q":
		// 31 Jul (Q1), 31 Oct (Q2), 31 Jan (Q3), 31 May (Q4)
		dues := []time.Time{
			time.Date(startYear, time.July, 31, 0, 0, 0, 0, time.UTC),
			time.Date(startYear, time.October, 31, 0, 0, 0, 0, time.UTC),
			time.Date(startYear+1, time.January, 31, 0, 0, 0, 0, time.UTC),
			time.Date(startYear+1, time.May, 31, 0, 0, 0, 0, time.UTC),
		}
		for q := 1; q <= 4; q++ {
			ps, pe, pk, _ := quarterSchedule(startYear, q, 1)
			out = append(out, base(pk, ps, pe, dues[q-1], false))
		}
	case "TDS_RES_CERT":
		// 15 days after quarterly TDS return due date
		dues := []time.Time{
			time.Date(startYear, time.August, 15, 0, 0, 0, 0, time.UTC),
			time.Date(startYear, time.November, 15, 0, 0, 0, 0, time.UTC),
			time.Date(startYear+1, time.February, 15, 0, 0, 0, 0, time.UTC),
			time.Date(startYear+1, time.June, 15, 0, 0, 0, 0, time.UTC),
		}
		for q := 1; q <= 4; q++ {
			ps, pe, pk, _ := quarterSchedule(startYear, q, 1)
			out = append(out, base(pk, ps, pe, dues[q-1], false))
		}
	case "TCS_Q":
		// 15th after each quarter
		for q := 1; q <= 4; q++ {
			ps, pe, pk, due := quarterSchedule(startYear, q, 15)
			out = append(out, base(pk, ps, pe, due, false))
		}
	case "EPF_ECR", "ESIC_CONTRIB", "PT_RETURN":
		for i := 0; i < 12; i++ {
			y, m := fyMonth(i)
			ps, pe, pk := monthBounds(y, m)
			out = append(out, base(pk, ps, pe, nextMonthDue(y, m, 15), false))
		}
	case "ADVANCE_TAX":
		installments := []struct {
			key string
			due time.Time
		}{
			{"Q1", time.Date(startYear, time.June, 15, 0, 0, 0, 0, time.UTC)},
			{"Q2", time.Date(startYear, time.September, 15, 0, 0, 0, 0, time.UTC)},
			{"Q3", time.Date(startYear, time.December, 15, 0, 0, 0, 0, time.UTC)},
			{"Q4", time.Date(startYear+1, time.March, 15, 0, 0, 0, 0, time.UTC)},
		}
		fyStart := time.Date(startYear, time.April, 1, 0, 0, 0, 0, time.UTC)
		for _, inst := range installments {
			out = append(out, base(fmt.Sprintf("%s-%s", fy, inst.key), fyStart, inst.due, inst.due, false))
		}
	case "MSME_1":
		// Half-yearly: 30 April (for prior Oct-Mar) and 31 October (for Apr-Sep)
		out = append(out,
			base(fmt.Sprintf("%s-H1-Apr", fy),
				time.Date(startYear-1, time.October, 1, 0, 0, 0, 0, time.UTC),
				time.Date(startYear, time.March, 31, 0, 0, 0, 0, time.UTC),
				time.Date(startYear, time.April, 30, 0, 0, 0, 0, time.UTC), false),
			base(fmt.Sprintf("%s-H2-Oct", fy),
				time.Date(startYear, time.April, 1, 0, 0, 0, 0, time.UTC),
				time.Date(startYear, time.September, 30, 0, 0, 0, 0, time.UTC),
				time.Date(startYear, time.October, 31, 0, 0, 0, 0, time.UTC), false),
		)
	case "ITC_04", "LWF_RETURN", "CONTRACT_LABOUR":
		out = append(out,
			base(fmt.Sprintf("%s-H1", fy),
				time.Date(startYear, time.April, 1, 0, 0, 0, 0, time.UTC),
				time.Date(startYear, time.September, 30, 0, 0, 0, 0, time.UTC),
				time.Date(startYear, time.October, 25, 0, 0, 0, 0, time.UTC), false),
			base(fmt.Sprintf("%s-H2", fy),
				time.Date(startYear, time.October, 1, 0, 0, 0, 0, time.UTC),
				time.Date(startYear+1, time.March, 31, 0, 0, 0, 0, time.UTC),
				time.Date(startYear+1, time.April, 25, 0, 0, 0, 0, time.UTC), false),
		)
	case "TDS_SAL_CERT":
		out = append(out, annualObligation(base, fy, startYear, time.Date(startYear+1, time.June, 15, 0, 0, 0, 0, time.UTC), false))
	case "DPT_3":
		out = append(out, annualObligation(base, fy, startYear, time.Date(startYear, time.June, 30, 0, 0, 0, 0, time.UTC), false))
	case "FLA_RETURN":
		out = append(out, annualObligation(base, fy, startYear, time.Date(startYear, time.July, 15, 0, 0, 0, 0, time.UTC), false))
	case "DIR_3_KYC", "TAX_AUDIT":
		out = append(out, annualObligation(base, fy, startYear, time.Date(startYear, time.September, 30, 0, 0, 0, 0, time.UTC), false))
	case "ITR_6", "TP_AUDIT", "MAT_REPORT", "FTC_CLAIM":
		out = append(out, annualObligation(base, fy, startYear, time.Date(startYear, time.October, 31, 0, 0, 0, 0, time.UTC), false))
	case "SFT_RETURN":
		out = append(out, annualObligation(base, fy, startYear, time.Date(startYear, time.May, 31, 0, 0, 0, 0, time.UTC), false))
	case "AOC_4", "AOC_4_XBRL", "AOC_4_CFS", "ADT_1", "CRA_2", "CRA_4":
		agm, est := resolveAGMDate(startYear, ans.LastAGMDate)
		out = append(out, annualObligation(base, fy, startYear, agm.AddDate(0, 0, 30), est))
	case "MGT_7", "MGT_7A", "MGT_8", "CSR_2":
		agm, est := resolveAGMDate(startYear, ans.LastAGMDate)
		out = append(out, annualObligation(base, fy, startYear, agm.AddDate(0, 0, 60), est))
	case "GSTR_9", "GSTR_9C":
		out = append(out, annualObligation(base, fy, startYear, time.Date(startYear, time.December, 31, 0, 0, 0, 0, time.UTC), false))
	case "LUT_RFD_11":
		out = append(out, annualObligation(base, fy, startYear, time.Date(startYear, time.March, 31, 0, 0, 0, 0, time.UTC), false))
	case "UNIFIED_LABOUR", "POSH_ANNUAL":
		out = append(out, annualObligation(base, fy, startYear, time.Date(startYear+1, time.January, 31, 0, 0, 0, 0, time.UTC), false))
	}
	return out
}

func annualObligation(
	base func(string, time.Time, time.Time, time.Time, bool) Obligation,
	fy string,
	startYear int,
	due time.Time,
	estimated bool,
) Obligation {
	return base(
		"FY"+fy,
		time.Date(startYear, time.April, 1, 0, 0, 0, 0, time.UTC),
		time.Date(startYear+1, time.March, 31, 0, 0, 0, 0, time.UTC),
		due,
		estimated,
	)
}

func resolveAGMDate(startYear int, raw string) (time.Time, bool) {
	if strings.TrimSpace(raw) != "" {
		if parsed, err := time.Parse("2006-01-02", strings.TrimSpace(raw)); err == nil {
			return parsed, false
		}
	}
	return time.Date(startYear, time.September, 30, 0, 0, 0, 0, time.UTC), true
}

func quarterSchedule(startYear, q, dueDay int) (time.Time, time.Time, string, time.Time) {
	switch q {
	case 1: // Apr-Jun
		return time.Date(startYear, time.April, 1, 0, 0, 0, 0, time.UTC),
			time.Date(startYear, time.June, 30, 0, 0, 0, 0, time.UTC),
			fmt.Sprintf("%d-Q1", startYear),
			time.Date(startYear, time.July, dueDay, 0, 0, 0, 0, time.UTC)
	case 2: // Jul-Sep
		return time.Date(startYear, time.July, 1, 0, 0, 0, 0, time.UTC),
			time.Date(startYear, time.September, 30, 0, 0, 0, 0, time.UTC),
			fmt.Sprintf("%d-Q2", startYear),
			time.Date(startYear, time.October, dueDay, 0, 0, 0, 0, time.UTC)
	case 3: // Oct-Dec
		return time.Date(startYear, time.October, 1, 0, 0, 0, 0, time.UTC),
			time.Date(startYear, time.December, 31, 0, 0, 0, 0, time.UTC),
			fmt.Sprintf("%d-Q3", startYear),
			time.Date(startYear+1, time.January, dueDay, 0, 0, 0, 0, time.UTC)
	default: // Jan-Mar
		return time.Date(startYear+1, time.January, 1, 0, 0, 0, 0, time.UTC),
			time.Date(startYear+1, time.March, 31, 0, 0, 0, 0, time.UTC),
			fmt.Sprintf("%d-Q4", startYear),
			time.Date(startYear+1, time.April, dueDay, 0, 0, 0, 0, time.UTC)
	}
}

func lookupFiled(idx map[string]FiledFormHistory, formCode, scopeKey, periodKey string) (FiledFormHistory, bool) {
	if h, ok := idx[fmt.Sprintf("%s|%s|%s", formCode, scopeKey, periodKey)]; ok {
		return h, true
	}
	h, ok := idx[fmt.Sprintf("%s|*|%s", formCode, periodKey)]
	return h, ok
}

func parseDateOrDefault(raw string, fallback time.Time) (time.Time, error) {
	if strings.TrimSpace(raw) == "" {
		return dateOnly(fallback), nil
	}
	t, err := time.Parse("2006-01-02", strings.TrimSpace(raw))
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid date %q: %w", raw, err)
	}
	return t, nil
}

func dateOnly(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}
