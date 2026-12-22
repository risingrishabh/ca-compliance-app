package llm

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// ErrMaskingAssertionFailed is returned if any statutory ID or long digit sequence
// survives redaction; the outbound LLM call MUST be aborted.
var ErrMaskingAssertionFailed = errors.New("masking safety assertion failed: sensitive token detected after redaction")

var (
	reGSTIN   = regexp.MustCompile(`\b[0-9]{2}[A-Z]{5}[0-9]{4}[A-Z][1-9A-Z]Z[0-9A-Z]\b`)
	reCIN     = regexp.MustCompile(`\b[LU][0-9]{5}[A-Z]{2}[0-9]{4}[A-Z]{3}[0-9]{6}\b`)
	rePAN     = regexp.MustCompile(`\b[A-Z]{5}[0-9]{4}[A-Z]\b`)
	reTAN     = regexp.MustCompile(`\b[A-Z]{4}[0-9]{5}[A-Z]\b`)
	reUdyam   = regexp.MustCompile(`\bUDYAM-[A-Z]{2}-[0-9]{2}-[0-9]{7}\b`)
	reIFSC    = regexp.MustCompile(`\b[A-Z]{4}0[A-Z0-9]{6}\b`)
	reEmail   = regexp.MustCompile(`(?i)\b[A-Z0-9._%+\-]+@[A-Z0-9.\-]+\.[A-Z]{2,}\b`)
	rePhone   = regexp.MustCompile(`(?:\+91[\s\-]?)?\b[6-9][0-9]{9}\b`)
	reAadhaar = regexp.MustCompile(`\b[2-9][0-9]{3}[\s\-]?[0-9]{4}[\s\-]?[0-9]{4}\b`)
	reCurrency = regexp.MustCompile(`(?:₹|Rs\.?|INR)\s*[0-9][0-9,]*(?:\.[0-9]{1,2})?`)
	reDecimal  = regexp.MustCompile(`\b[0-9]{1,3}(?:,[0-9]{2,3})+(?:\.[0-9]{1,2})?\b|\b[0-9]+\.[0-9]{2}\b`)
	reLongNum  = regexp.MustCompile(`\b[0-9]{6,}\b`)
)

// EntityDictionary provides company-specific names to mask deterministically before any LLM call.
type EntityDictionary struct {
	CompanyNames []string
	PartyNames   []string
	PersonNames  []string
}

// MaskResult holds the safe redacted snippet and a local-only reverse map (never logged or sent).
type MaskResult struct {
	MaskedText string
	ReverseMap map[string]string
}

// Redact deterministically strips PAN, GSTIN, TAN, CIN, Aadhaar, IFSC, emails, phone numbers,
// monetary amounts, long numeric identifiers, and company/party/person names.
func Redact(input string, dict EntityDictionary) (MaskResult, error) {
	masked := input
	rev := make(map[string]string)

	// 1. Replace longest entity names first to prevent partial substring leaks.
	masked = replaceDictionary(masked, dict.CompanyNames, "COMPANY", rev)
	masked = replaceDictionary(masked, dict.PartyNames, "PARTY", rev)
	masked = replaceDictionary(masked, dict.PersonNames, "PERSON", rev)

	// 2. Statutory & PII regex scrubbers (ordered from most specific to most general).
	masked = reGSTIN.ReplaceAllString(masked, "[GSTIN]")
	masked = reCIN.ReplaceAllString(masked, "[CIN]")
	masked = reUdyam.ReplaceAllString(masked, "[UDYAM]")
	masked = reIFSC.ReplaceAllString(masked, "[IFSC]")
	masked = rePAN.ReplaceAllString(masked, "[PAN]")
	masked = reTAN.ReplaceAllString(masked, "[TAN]")
	masked = reEmail.ReplaceAllString(masked, "[EMAIL]")
	masked = reAadhaar.ReplaceAllString(masked, "[AADHAAR]")
	masked = rePhone.ReplaceAllString(masked, "[PHONE]")
	masked = reCurrency.ReplaceAllString(masked, "[AMOUNT]")
	masked = reDecimal.ReplaceAllString(masked, "[AMOUNT]")
	masked = reLongNum.ReplaceAllString(masked, "[REF_NUM]")

	// 3. Post-mask safety assertion: abort if any statutory pattern or >=6-digit number remains.
	if reGSTIN.MatchString(masked) || rePAN.MatchString(masked) || reTAN.MatchString(masked) || reLongNum.MatchString(masked) {
		return MaskResult{}, ErrMaskingAssertionFailed
	}

	return MaskResult{
		MaskedText: masked,
		ReverseMap: rev,
	}, nil
}

func replaceDictionary(text string, names []string, prefix string, rev map[string]string) string {
	clean := make([]string, 0, len(names))
	for _, n := range names {
		if t := strings.TrimSpace(n); len(t) >= 2 {
			clean = append(clean, t)
		}
	}
	sort.Slice(clean, func(i, j int) bool {
		return len(clean[i]) > len(clean[j])
	})

	out := text
	for idx, name := range clean {
		placeholder := fmt.Sprintf("[%s_%d]", prefix, idx+1)
		re := regexp.MustCompile(`(?i)` + regexp.QuoteMeta(name))
		if re.MatchString(out) {
			out = re.ReplaceAllString(out, placeholder)
			rev[placeholder] = name
		}
	}
	return out
}
