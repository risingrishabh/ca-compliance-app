import { useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { useQueryClient } from '@tanstack/react-query';
import { Plus, Trash2 } from 'lucide-react';
import {
  onboardingApi,
  type AuditorInput,
  type CompanyProfile,
  type FiledFormHistory,
  type LabourRegInput,
  type OnboardingAnswers,
} from '@/api/onboarding';
import { useAuth } from '@/features/auth/AuthContext';
import { parseINRToPaise } from '@/lib/format';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';
import { Input } from '@/components/ui/input';

const TDS_PAYMENT_OPTIONS = ['salary', 'rent', 'contractors', 'professionals', 'commission', 'interest', 'non_residents'];

interface GSTINRow {
  gstin: string;
  filing_frequency: 'monthly' | 'qrmp';
  registration_type: string;
}

interface DirectorRow {
  full_name: string;
  din: string;
  pan: string;
  designation: string;
}

export function OnboardingWizard() {
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const { financialYear } = useAuth();

  const [step, setStep] = useState<1 | 2>(1);
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);

  // Step 1: Statutory company details
  const [legalName, setLegalName] = useState('');
  const [entityType, setEntityType] = useState<CompanyProfile['entity_type']>('pvt_ltd');
  const [cin, setCin] = useState('');
  const [pan, setPan] = useState('');
  const [tan, setTan] = useState('');
  const [doi, setDoi] = useState('2022-04-01');
  const [onboardingDate, setOnboardingDate] = useState('2026-09-15');
  const [stateCode, setStateCode] = useState('27');
  const [email, setEmail] = useState('');
  const [phone, setPhone] = useState('');
  const [udyamNumber, setUdyamNumber] = useState('');
  const [iecCode, setIecCode] = useState('');
  const [dpiitNumber, setDpiitNumber] = useState('');
  const [software, setSoftware] = useState<'tally' | 'other' | 'none'>('tally');

  // Dynamic multi-GSTIN, Labour Registrations, multi-Director, and Statutory Auditor rows
  const [gstinRows, setGstinRows] = useState<GSTINRow[]>([{ gstin: '', filing_frequency: 'monthly', registration_type: 'regular' }]);
  const [labourRegs, setLabourRegs] = useState<LabourRegInput[]>([]);
  const [directorRows, setDirectorRows] = useState<DirectorRow[]>([{ full_name: '', din: '', pan: '', designation: 'Director' }]);
  const [auditors, setAuditors] = useState<AuditorInput[]>([]);

  // Step 2: Branching questionnaire (Sections A-H)
  const [isSmallCompany, setIsSmallCompany] = useState(true);
  const [hasSubsidiaries, setHasSubsidiaries] = useState(false);
  const [isDPIITStartup, setIsDPIITStartup] = useState(false);
  const [sector, setSector] = useState('it_services');
  const [holdsStock, setHoldsStock] = useState(false);
  const [doesJobWork, setDoesJobWork] = useState(false);
  const [prevTurnoverINR, setPrevTurnoverINR] = useState('35000000');
  const [paidUpINR, setPaidUpINR] = useState('1000000');
  const [totalEmployees, setTotalEmployees] = useState(15);
  const [empUpto21k, setEmpUpto21k] = useState(2);
  const [usesContractLabour, setUsesContractLabour] = useState(false);

  const [gstRegistered, setGstRegistered] = useState(true);
  const [gstAbove5Cr, setGstAbove5Cr] = useState(false);
  const [hasExports, setHasExports] = useState(false);
  const [commonISD, setCommonISD] = useState(false);

  const [deductsTDS, setDeductsTDS] = useState(true);
  const [tdsTypes, setTdsTypes] = useState<string[]>(['salary', 'professionals']);
  const [collectsTCS, setCollectsTCS] = useState(false);
  const [aboveTaxAudit, setAboveTaxAudit] = useState(false);
  const [hasForeignGroup, setHasForeignGroup] = useState(false);
  const [paysMAT, setPaysMAT] = useState(false);
  const [advanceTax, setAdvanceTax] = useState(true);
  const [hasSFT, setHasSFT] = useState(false);
  const [foreignTaxPaid, setForeignTaxPaid] = useState(false);

  const [hasMSE45d, setHasMSE45d] = useState(false);
  const [meetsCSR, setMeetsCSR] = useState(false);
  const [inCostAudit, setInCostAudit] = useState(false);
  const [hasForeignInv, setHasForeignInv] = useState(false);
  const [ptStatesCSV, setPtStatesCSV] = useState('MH');
  const [lwfStatesCSV, setLwfStatesCSV] = useState('');

  // Section H: Pre-filed history & prior compliance context
  const [filedForms, setFiledForms] = useState<FiledFormHistory[]>([]);
  const [previousCA, setPreviousCA] = useState('');
  const [previousSoftware, setPreviousSoftware] = useState('');
  const [openNotices, setOpenNotices] = useState(false);
  const [knownUnpaidDues, setKnownUnpaidDues] = useState(false);

  const isCompany = entityType === 'pvt_ltd' || entityType === 'public_ltd' || entityType === 'opc';

  const toggleTDSType = (val: string) => {
    setTdsTypes((prev) => (prev.includes(val) ? prev.filter((x) => x !== val) : [...prev, val]));
  };

  const handleComplete = async () => {
    setError(null);
    setSubmitting(true);
    try {
      const validGSTINs = gstinRows
        .filter((g) => g.gstin.trim().length > 0)
        .map((g) => ({
          gstin: g.gstin.trim().toUpperCase(),
          state_code: g.gstin.trim().slice(0, 2) || stateCode,
          registration_type: g.registration_type || 'regular',
          filing_frequency: g.filing_frequency,
          qrmp_due_day: 22,
          effective_from: doi,
        }));

      const validDirectors = directorRows
        .filter((d) => d.full_name.trim().length > 0)
        .map((d) => ({
          full_name: d.full_name.trim(),
          din: d.din.trim(),
          pan: (d.pan.trim() || pan.trim()).toUpperCase(),
          designation: d.designation.trim() || 'Director',
          email: email.trim(),
          mobile: phone.trim(),
          is_authorised_signatory: true,
          has_dsc: true,
        }));

      const validLabourRegs = labourRegs
        .filter((l) => l.registration_number.trim().length > 0)
        .map((l) => ({
          registration_type: l.registration_type,
          state_code: l.state_code.trim().toUpperCase() || stateCode,
          registration_number: l.registration_number.trim().toUpperCase(),
          effective_from: l.effective_from || doi,
        }));

      const validAuditors = auditors.filter((a) => a.firm_name.trim().length > 0);

      const profile: CompanyProfile = {
        legal_name: legalName.trim(),
        trade_name: legalName.trim(),
        entity_type: entityType,
        cin: cin.trim() || undefined,
        date_of_incorporation: doi,
        pan: pan.trim().toUpperCase(),
        tan: tan.trim().toUpperCase() || undefined,
        registered_address: { state_code: stateCode },
        registered_state_code: stateCode,
        email: email.trim(),
        phone: phone.trim(),
        udyam_number: udyamNumber.trim().toUpperCase() || undefined,
        iec_code: iecCode.trim().toUpperCase() || undefined,
        dpiit_number: dpiitNumber.trim().toUpperCase() || undefined,
        accounting_software: software,
        books_maintained_upto: onboardingDate,
        onboarding_date: onboardingDate,
        gstins: validGSTINs,
        labour_registrations: validLabourRegs,
        directors: validDirectors,
        auditors: validAuditors,
      };

      const created = await onboardingApi.createCompany(profile);
      const companyId = created.id!;

      const answers: OnboardingAnswers = {
        is_subsidiary: false,
        has_subsidiaries: hasSubsidiaries,
        is_small_company: isSmallCompany,
        is_dpiit_startup: isDPIITStartup,
        msme_category: isSmallCompany ? 'small' : 'none',
        sector,
        supply_nature: 'services',
        sells_on_marketplaces: false,
        holds_stock: holdsStock,
        does_job_work: doesJobWork,
        prev_fy_turnover_paise: parseINRToPaise(prevTurnoverINR || '0'),
        expected_fy_turnover_paise: parseINRToPaise(prevTurnoverINR || '0'),
        paid_up_capital_paise: parseINRToPaise(paidUpINR || '0'),
        net_worth_paise: parseINRToPaise(paidUpINR || '0'),
        net_profit_paise: 0,
        total_employees: totalEmployees,
        employees_earning_upto_21000: totalEmployees > 0 ? empUpto21k : 0,
        uses_contract_labour: usesContractLabour,
        gst_registered: gstRegistered || validGSTINs.length > 0,
        gst_turnover_above_5cr: gstAbove5Cr,
        has_exports: hasExports,
        common_costs_across_gstins: commonISD,
        has_rcm_services: false,
        tax_regime: '115baa',
        above_tax_audit_limit: aboveTaxAudit,
        cash_above_5pct: false,
        deducts_tds: deductsTDS,
        tds_payment_types: deductsTDS ? tdsTypes : [],
        collects_tcs: collectsTCS,
        has_foreign_group_txns: hasForeignGroup,
        pays_mat: paysMAT,
        advance_tax_payable: advanceTax,
        has_sft_txns: hasSFT,
        foreign_tax_paid: foreignTaxPaid,
        has_loans_or_deposits: false,
        has_mse_dues_beyond_45d: hasMSE45d,
        meets_csr_thresholds: meetsCSR,
        in_cost_audit_sector: inCostAudit,
        has_foreign_investment: hasForeignInv,
        pf_registered: validLabourRegs.some((l) => l.registration_type === 'pf'),
        esic_registered: validLabourRegs.some((l) => l.registration_type === 'esic'),
        pt_states: ptStatesCSV
          .split(',')
          .map((s) => s.trim().toUpperCase())
          .filter(Boolean),
        lwf_states: lwfStatesCSV
          .split(',')
          .map((s) => s.trim().toUpperCase())
          .filter(Boolean),
        filed_forms: filedForms.filter((f) => f.form_code && f.period_key && f.acknowledgement_number),
        previous_ca: previousCA.trim() || undefined,
        previous_software: previousSoftware.trim() || undefined,
        open_notices: openNotices,
        known_unpaid_dues: knownUnpaidDues,
      };

      await onboardingApi.evaluateOnboarding(companyId, financialYear, answers);
      await queryClient.invalidateQueries({ queryKey: ['companies'] });
      navigate(`/companies/${companyId}`);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to complete onboarding');
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <div className="space-y-6 max-w-4xl">
      <div>
        <h1 className="text-2xl font-semibold tracking-tight text-slate-900">Onboard New Company (FY {financialYear})</h1>
        <p className="text-sm text-slate-500 mt-1">
          Step {step} of 2 — {step === 1 ? 'Statutory Company Details, GSTINs, Directors & Auditors' : 'Branching Applicability Questionnaire & Pre-Filed History'}
        </p>
      </div>

      {error && (
        <div className="rounded-md border border-red-200 bg-red-50 px-4 py-3 text-sm text-red-700">{error}</div>
      )}

      {step === 1 ? (
        <Card>
          <CardHeader>
            <CardTitle>Company Details (Spec 1.2)</CardTitle>
            <CardDescription>Enter PAN, multi-state GSTINs, directors, auditors, accounting software, and onboarding date.</CardDescription>
          </CardHeader>
          <CardContent className="space-y-6">
            <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
              <div>
                <label className="text-xs font-medium text-slate-700">Legal Name *</label>
                <Input value={legalName} onChange={(e) => setLegalName(e.target.value)} placeholder="NovaSpark Tech Pvt Ltd" />
              </div>
              <div>
                <label className="text-xs font-medium text-slate-700">Entity Type *</label>
                <select
                  value={entityType}
                  onChange={(e) => setEntityType(e.target.value as CompanyProfile['entity_type'])}
                  className="flex h-9 w-full rounded-md border border-slate-300 bg-white px-3 text-sm"
                >
                  <option value="pvt_ltd">Private Limited</option>
                  <option value="public_ltd">Public Limited</option>
                  <option value="opc">One Person Company (OPC)</option>
                  <option value="llp">LLP</option>
                  <option value="partnership">Partnership</option>
                  <option value="proprietorship">Proprietorship</option>
                </select>
              </div>
              <div>
                <label className="text-xs font-medium text-slate-700">PAN *</label>
                <Input value={pan} onChange={(e) => setPan(e.target.value.toUpperCase())} placeholder="AAACN1234A" maxLength={10} />
              </div>
              <div>
                <label className="text-xs font-medium text-slate-700">TAN (if deducts TDS)</label>
                <Input value={tan} onChange={(e) => setTan(e.target.value.toUpperCase())} placeholder="MUMN12345B" maxLength={10} />
              </div>
              {isCompany && (
                <div>
                  <label className="text-xs font-medium text-slate-700">CIN</label>
                  <Input value={cin} onChange={(e) => setCin(e.target.value.toUpperCase())} placeholder="U72900MH2022PTC123456" />
                </div>
              )}
              <div>
                <label className="text-xs font-medium text-slate-700">Accounting Software *</label>
                <select
                  value={software}
                  onChange={(e) => setSoftware(e.target.value as 'tally' | 'other' | 'none')}
                  className="flex h-9 w-full rounded-md border border-slate-300 bg-white px-3 text-sm"
                >
                  <option value="tally">TallyPrime (skips Tally-held monthly uploads)</option>
                  <option value="other">Other ERP</option>
                  <option value="none">None (full monthly document checklist)</option>
                </select>
              </div>
              <div>
                <label className="text-xs font-medium text-slate-700">Incorporation Date *</label>
                <Input type="date" value={doi} onChange={(e) => setDoi(e.target.value)} />
              </div>
              <div>
                <label className="text-xs font-medium text-slate-700">Onboarding Date (Backlog Cutoff) *</label>
                <Input type="date" value={onboardingDate} onChange={(e) => setOnboardingDate(e.target.value)} />
              </div>
              <div>
                <label className="text-xs font-medium text-slate-700">Work Email *</label>
                <Input type="email" value={email} onChange={(e) => setEmail(e.target.value)} placeholder="finance@company.in" />
              </div>
              <div>
                <label className="text-xs font-medium text-slate-700">Phone *</label>
                <Input value={phone} onChange={(e) => setPhone(e.target.value)} placeholder="9820012345" />
              </div>
              <div>
                <label className="text-xs font-medium text-slate-700">Registered State Code</label>
                <Input value={stateCode} onChange={(e) => setStateCode(e.target.value)} placeholder="27" maxLength={2} />
              </div>
              <div>
                <label className="text-xs font-medium text-slate-700">Udyam Registration No (if MSME)</label>
                <Input value={udyamNumber} onChange={(e) => setUdyamNumber(e.target.value.toUpperCase())} placeholder="UDYAM-MH-01-0001234" />
              </div>
              <div>
                <label className="text-xs font-medium text-slate-700">IEC Code (if Exporter/Importer)</label>
                <Input value={iecCode} onChange={(e) => setIecCode(e.target.value.toUpperCase())} placeholder="0312345678 / PAN" />
              </div>
              <div>
                <label className="text-xs font-medium text-slate-700">DPIIT Recognition No (if Startup)</label>
                <Input value={dpiitNumber} onChange={(e) => setDpiitNumber(e.target.value.toUpperCase())} placeholder="DIPP12345" />
              </div>
            </div>

            {/* Dynamic Labour Registrations (PF / ESIC / PT / LWF) */}
            <div className="border-t border-slate-200 pt-4 space-y-2">
              <div className="flex items-center justify-between">
                <h4 className="text-sm font-semibold text-slate-900">Labour &amp; State Registrations (PF / ESIC / PT / LWF — Optional)</h4>
                <Button
                  type="button"
                  size="sm"
                  variant="outline"
                  onClick={() =>
                    setLabourRegs((p) => [
                      ...p,
                      { registration_type: 'pf', state_code: stateCode || '27', registration_number: '' },
                    ])
                  }
                >
                  <Plus className="h-3.5 w-3.5 mr-1" /> Add Registration
                </Button>
              </div>
              {labourRegs.map((reg, idx) => (
                <div key={idx} className="grid grid-cols-1 md:grid-cols-4 gap-2 items-center">
                  <select
                    value={reg.registration_type}
                    onChange={(e) =>
                      setLabourRegs((p) =>
                        p.map((r, i) =>
                          i === idx ? { ...r, registration_type: e.target.value as LabourRegInput['registration_type'] } : r,
                        ),
                      )
                    }
                    className="h-9 rounded-md border border-slate-300 bg-white px-2 text-sm"
                  >
                    <option value="pf">EPF Code</option>
                    <option value="esic">ESIC Code</option>
                    <option value="pt">Professional Tax (PT)</option>
                    <option value="lwf">Labour Welfare Fund (LWF)</option>
                  </select>
                  <Input
                    value={reg.state_code}
                    onChange={(e) =>
                      setLabourRegs((p) => p.map((r, i) => (i === idx ? { ...r, state_code: e.target.value.toUpperCase() } : r)))
                    }
                    placeholder="State (e.g. MH or 27)"
                    maxLength={4}
                  />
                  <Input
                    value={reg.registration_number}
                    onChange={(e) =>
                      setLabourRegs((p) =>
                        p.map((r, i) => (i === idx ? { ...r, registration_number: e.target.value.toUpperCase() } : r)),
                      )
                    }
                    placeholder="MH/BAN/0012345"
                  />
                  <Button type="button" size="sm" variant="ghost" onClick={() => setLabourRegs((p) => p.filter((_, i) => i !== idx))}>
                    <Trash2 className="h-3.5 w-3.5 text-slate-500" />
                  </Button>
                </div>
              ))}
            </div>

            {/* Dynamic Multi-GSTIN Rows */}
            <div className="border-t border-slate-200 pt-4 space-y-2">
              <div className="flex items-center justify-between">
                <h4 className="text-sm font-semibold text-slate-900">GST Registrations (Multi-State GSTINs)</h4>
                <Button
                  type="button"
                  size="sm"
                  variant="outline"
                  onClick={() => setGstinRows((p) => [...p, { gstin: '', filing_frequency: 'monthly', registration_type: 'regular' }])}
                >
                  <Plus className="h-3.5 w-3.5 mr-1" /> Add GSTIN
                </Button>
              </div>
              {gstinRows.map((row, idx) => (
                <div key={idx} className="grid grid-cols-1 md:grid-cols-4 gap-2 items-center">
                  <Input
                    value={row.gstin}
                    onChange={(e) =>
                      setGstinRows((p) => p.map((r, i) => (i === idx ? { ...r, gstin: e.target.value.toUpperCase() } : r)))
                    }
                    placeholder="27AAACN1234A1Z5"
                    maxLength={15}
                  />
                  <select
                    value={row.registration_type}
                    onChange={(e) =>
                      setGstinRows((p) => p.map((r, i) => (i === idx ? { ...r, registration_type: e.target.value } : r)))
                    }
                    className="h-9 rounded-md border border-slate-300 bg-white px-2 text-sm"
                  >
                    <option value="regular">Regular</option>
                    <option value="composition">Composition</option>
                    <option value="isd">ISD</option>
                    <option value="sez">SEZ</option>
                  </select>
                  <select
                    value={row.filing_frequency}
                    onChange={(e) =>
                      setGstinRows((p) =>
                        p.map((r, i) => (i === idx ? { ...r, filing_frequency: e.target.value as 'monthly' | 'qrmp' } : r)),
                      )
                    }
                    className="h-9 rounded-md border border-slate-300 bg-white px-2 text-sm"
                  >
                    <option value="monthly">Monthly</option>
                    <option value="qrmp">QRMP (Quarterly + PMT-06)</option>
                  </select>
                  <Button
                    type="button"
                    size="sm"
                    variant="ghost"
                    onClick={() => setGstinRows((p) => p.filter((_, i) => i !== idx))}
                    disabled={gstinRows.length === 1}
                  >
                    <Trash2 className="h-3.5 w-3.5 text-slate-500" />
                  </Button>
                </div>
              ))}
            </div>

            {/* Dynamic Multi-Director Rows */}
            <div className="border-t border-slate-200 pt-4 space-y-2">
              <div className="flex items-center justify-between">
                <h4 className="text-sm font-semibold text-slate-900">Directors / Designated Partners (for DIR-3 KYC)</h4>
                <Button
                  type="button"
                  size="sm"
                  variant="outline"
                  onClick={() => setDirectorRows((p) => [...p, { full_name: '', din: '', pan: '', designation: 'Director' }])}
                >
                  <Plus className="h-3.5 w-3.5 mr-1" /> Add Director
                </Button>
              </div>
              {directorRows.map((row, idx) => (
                <div key={idx} className="grid grid-cols-1 md:grid-cols-4 gap-2 items-center">
                  <Input
                    value={row.full_name}
                    onChange={(e) =>
                      setDirectorRows((p) => p.map((r, i) => (i === idx ? { ...r, full_name: e.target.value } : r)))
                    }
                    placeholder="Full Name"
                  />
                  <Input
                    value={row.din}
                    onChange={(e) =>
                      setDirectorRows((p) => p.map((r, i) => (i === idx ? { ...r, din: e.target.value } : r)))
                    }
                    placeholder="DIN (8 digits)"
                    maxLength={8}
                  />
                  <Input
                    value={row.pan}
                    onChange={(e) =>
                      setDirectorRows((p) => p.map((r, i) => (i === idx ? { ...r, pan: e.target.value.toUpperCase() } : r)))
                    }
                    placeholder="Director PAN"
                    maxLength={10}
                  />
                  <Button
                    type="button"
                    size="sm"
                    variant="ghost"
                    onClick={() => setDirectorRows((p) => p.filter((_, i) => i !== idx))}
                    disabled={directorRows.length === 1}
                  >
                    <Trash2 className="h-3.5 w-3.5 text-slate-500" />
                  </Button>
                </div>
              ))}
            </div>

            {/* Statutory Auditor Rows */}
            <div className="border-t border-slate-200 pt-4 space-y-2">
              <div className="flex items-center justify-between">
                <h4 className="text-sm font-semibold text-slate-900">Statutory Auditor (Optional — for ADT-1)</h4>
                <Button
                  type="button"
                  size="sm"
                  variant="outline"
                  onClick={() =>
                    setAuditors((p) => [
                      ...p,
                      { firm_name: '', frn: '', partner_name: '', membership_number: '', appointment_fy: financialYear, tenure_years: 5 },
                    ])
                  }
                >
                  <Plus className="h-3.5 w-3.5 mr-1" /> Add Auditor
                </Button>
              </div>
              {auditors.map((aud, idx) => (
                <div key={idx} className="grid grid-cols-1 md:grid-cols-5 gap-2 items-center">
                  <Input
                    value={aud.firm_name}
                    onChange={(e) => setAuditors((p) => p.map((a, i) => (i === idx ? { ...a, firm_name: e.target.value } : a)))}
                    placeholder="Audit Firm Name"
                  />
                  <Input
                    value={aud.frn}
                    onChange={(e) => setAuditors((p) => p.map((a, i) => (i === idx ? { ...a, frn: e.target.value } : a)))}
                    placeholder="FRN"
                  />
                  <Input
                    value={aud.partner_name}
                    onChange={(e) => setAuditors((p) => p.map((a, i) => (i === idx ? { ...a, partner_name: e.target.value } : a)))}
                    placeholder="Partner Name"
                  />
                  <Input
                    value={aud.membership_number}
                    onChange={(e) =>
                      setAuditors((p) => p.map((a, i) => (i === idx ? { ...a, membership_number: e.target.value } : a)))
                    }
                    placeholder="ICAI Mem No"
                  />
                  <Button type="button" size="sm" variant="ghost" onClick={() => setAuditors((p) => p.filter((_, i) => i !== idx))}>
                    <Trash2 className="h-3.5 w-3.5 text-slate-500" />
                  </Button>
                </div>
              ))}
            </div>

            <div className="flex justify-end pt-4">
              <Button onClick={() => setStep(2)} disabled={!legalName.trim() || pan.trim().length !== 10}>
                Continue to Branching Questions →
              </Button>
            </div>
          </CardContent>
        </Card>
      ) : (
        <Card>
          <CardHeader>
            <CardTitle>Branching Applicability Questionnaire (Spec 1.3)</CardTitle>
            <CardDescription>Dependent questions appear automatically based on your answers. Rules evaluate deterministically in Go.</CardDescription>
          </CardHeader>
          <CardContent className="space-y-6 text-sm">
            {/* Size & Workforce */}
            <div className="space-y-3">
              <h4 className="font-semibold text-slate-900">A–C. Profile, Turnover &amp; Workforce</h4>
              <div className="grid grid-cols-1 md:grid-cols-3 gap-3">
                <div>
                  <label className="text-xs text-slate-600">Last FY Turnover (₹)</label>
                  <Input value={prevTurnoverINR} onChange={(e) => setPrevTurnoverINR(e.target.value)} />
                </div>
                <div>
                  <label className="text-xs text-slate-600">Paid-Up Capital (₹)</label>
                  <Input value={paidUpINR} onChange={(e) => setPaidUpINR(e.target.value)} />
                </div>
                <div>
                  <label className="text-xs text-slate-600">Primary Sector</label>
                  <select value={sector} onChange={(e) => setSector(e.target.value)} className="flex h-9 w-full rounded-md border border-slate-300 bg-white px-2 text-sm">
                    <option value="it_services">IT / Services</option>
                    <option value="manufacturing">Manufacturing</option>
                    <option value="trading">Trading</option>
                    <option value="healthcare">Healthcare</option>
                    <option value="ecommerce">E-Commerce</option>
                  </select>
                </div>
                <div>
                  <label className="text-xs text-slate-600">Total Employees</label>
                  <Input type="number" min={0} value={totalEmployees} onChange={(e) => setTotalEmployees(Number(e.target.value))} />
                </div>
                {totalEmployees > 0 && (
                  <div>
                    <label className="text-xs text-slate-600">Employees earning ≤ ₹21,000/mo</label>
                    <Input type="number" min={0} value={empUpto21k} onChange={(e) => setEmpUpto21k(Number(e.target.value))} />
                  </div>
                )}
              </div>
              <div className="flex flex-wrap gap-4 pt-1">
                <label className="flex items-center gap-2"><input type="checkbox" checked={isSmallCompany} onChange={(e) => setIsSmallCompany(e.target.checked)} /> Small Company</label>
                <label className="flex items-center gap-2"><input type="checkbox" checked={hasSubsidiaries} onChange={(e) => setHasSubsidiaries(e.target.checked)} /> Has Subsidiaries</label>
                <label className="flex items-center gap-2"><input type="checkbox" checked={isDPIITStartup} onChange={(e) => setIsDPIITStartup(e.target.checked)} /> DPIIT Startup</label>
                <label className="flex items-center gap-2"><input type="checkbox" checked={holdsStock} onChange={(e) => setHoldsStock(e.target.checked)} /> Holds Stock</label>
                <label className="flex items-center gap-2"><input type="checkbox" checked={doesJobWork} onChange={(e) => setDoesJobWork(e.target.checked)} /> Job Work</label>
                <label className="flex items-center gap-2"><input type="checkbox" checked={usesContractLabour} onChange={(e) => setUsesContractLabour(e.target.checked)} /> Contract Labour</label>
              </div>
            </div>

            {/* GST Branch */}
            <div className="space-y-2 border-t border-slate-200 pt-4">
              <h4 className="font-semibold text-slate-900">D. GST</h4>
              <label className="flex items-center gap-2 font-medium">
                <input type="checkbox" checked={gstRegistered} onChange={(e) => setGstRegistered(e.target.checked)} /> GST Registered
              </label>
              {gstRegistered && (
                <div className="flex flex-wrap gap-4 pl-5 pt-1 text-slate-700">
                  <label className="flex items-center gap-2"><input type="checkbox" checked={gstAbove5Cr} onChange={(e) => setGstAbove5Cr(e.target.checked)} /> Turnover &gt; ₹5 Cr (E-Invoicing / 9C)</label>
                  <label className="flex items-center gap-2"><input type="checkbox" checked={hasExports} onChange={(e) => setHasExports(e.target.checked)} /> Zero-Rated Exports (LUT)</label>
                  <label className="flex items-center gap-2"><input type="checkbox" checked={commonISD} onChange={(e) => setCommonISD(e.target.checked)} /> Common Costs Across GSTINs (GSTR-6)</label>
                </div>
              )}
            </div>

            {/* Income Tax & TDS Branch */}
            <div className="space-y-2 border-t border-slate-200 pt-4">
              <h4 className="font-semibold text-slate-900">E. Income Tax &amp; TDS</h4>
              <div className="flex flex-wrap gap-4">
                <label className="flex items-center gap-2 font-medium"><input type="checkbox" checked={deductsTDS} onChange={(e) => setDeductsTDS(e.target.checked)} /> Deducts TDS</label>
                <label className="flex items-center gap-2"><input type="checkbox" checked={collectsTCS} onChange={(e) => setCollectsTCS(e.target.checked)} /> Collects TCS</label>
                <label className="flex items-center gap-2"><input type="checkbox" checked={aboveTaxAudit} onChange={(e) => setAboveTaxAudit(e.target.checked)} /> Above Tax Audit Limit</label>
                <label className="flex items-center gap-2"><input type="checkbox" checked={hasForeignGroup} onChange={(e) => setHasForeignGroup(e.target.checked)} /> Foreign Group Txns (TP)</label>
                <label className="flex items-center gap-2"><input type="checkbox" checked={paysMAT} onChange={(e) => setPaysMAT(e.target.checked)} /> Pays MAT</label>
                <label className="flex items-center gap-2"><input type="checkbox" checked={advanceTax} onChange={(e) => setAdvanceTax(e.target.checked)} /> Advance Tax Payable</label>
                <label className="flex items-center gap-2"><input type="checkbox" checked={hasSFT} onChange={(e) => setHasSFT(e.target.checked)} /> SFT Txns</label>
                <label className="flex items-center gap-2"><input type="checkbox" checked={foreignTaxPaid} onChange={(e) => setForeignTaxPaid(e.target.checked)} /> Foreign Tax Paid</label>
              </div>
              {deductsTDS && (
                <div className="pl-5 pt-2">
                  <p className="text-xs text-slate-500 mb-1.5">Select TDS payment types:</p>
                  <div className="flex flex-wrap gap-3">
                    {TDS_PAYMENT_OPTIONS.map((pt) => (
                      <label key={pt} className="flex items-center gap-1.5 capitalize">
                        <input type="checkbox" checked={tdsTypes.includes(pt)} onChange={() => toggleTDSType(pt)} />
                        {pt.replace('_', ' ')}
                      </label>
                    ))}
                  </div>
                </div>
              )}
            </div>

            {/* Company Law Branch */}
            {isCompany && (
              <div className="space-y-2 border-t border-slate-200 pt-4">
                <h4 className="font-semibold text-slate-900">F. Company Law (MCA &amp; FEMA)</h4>
                <div className="flex flex-wrap gap-4">
                  <label className="flex items-center gap-2"><input type="checkbox" checked={hasMSE45d} onChange={(e) => setHasMSE45d(e.target.checked)} /> MSE Dues &gt; 45 Days (MSME-1)</label>
                  <label className="flex items-center gap-2"><input type="checkbox" checked={meetsCSR} onChange={(e) => setMeetsCSR(e.target.checked)} /> CSR Eligible (CSR-2)</label>
                  <label className="flex items-center gap-2"><input type="checkbox" checked={inCostAudit} onChange={(e) => setInCostAudit(e.target.checked)} /> Cost Audit Sector (CRA-2/4)</label>
                  <label className="flex items-center gap-2"><input type="checkbox" checked={hasForeignInv} onChange={(e) => setHasForeignInv(e.target.checked)} /> Foreign Investment FDI/ODI (FLA)</label>
                </div>
              </div>
            )}

            {/* Labour States */}
            <div className="grid grid-cols-1 md:grid-cols-2 gap-4 border-t border-slate-200 pt-4">
              <div>
                <label className="text-xs text-slate-600">G. PT Applicable States (comma-separated, e.g. MH, KA)</label>
                <Input value={ptStatesCSV} onChange={(e) => setPtStatesCSV(e.target.value)} />
              </div>
              <div>
                <label className="text-xs text-slate-600">LWF Applicable States (comma-separated)</label>
                <Input value={lwfStatesCSV} onChange={(e) => setLwfStatesCSV(e.target.value)} />
              </div>
            </div>

            {/* Section H: Pre-Filed History */}
            <div className="border-t border-slate-200 pt-4 space-y-2">
              <div className="flex items-center justify-between">
                <div>
                  <h4 className="font-semibold text-slate-900">H. Already-Filed Forms in FY {financialYear} (Optional)</h4>
                  <p className="text-xs text-slate-500">Mark periods already filed before onboarding so they are excluded from Backlog.</p>
                </div>
                <Button
                  type="button"
                  size="sm"
                  variant="outline"
                  onClick={() =>
                    setFiledForms((p) => [
                      ...p,
                      { form_code: 'GSTR_1', period_key: '2026-04', filed_date: '2026-05-10', acknowledgement_number: '' },
                    ])
                  }
                >
                  <Plus className="h-3.5 w-3.5 mr-1" /> Add Filed Return
                </Button>
              </div>
              {filedForms.map((ff, idx) => (
                <div key={idx} className="grid grid-cols-1 md:grid-cols-5 gap-2 items-center">
                  <select
                    value={ff.form_code}
                    onChange={(e) => setFiledForms((p) => p.map((r, i) => (i === idx ? { ...r, form_code: e.target.value } : r)))}
                    className="h-9 rounded-md border border-slate-300 bg-white px-2 text-xs"
                  >
                    <option value="GSTR_1">GSTR-1</option>
                    <option value="GSTR_3B">GSTR-3B</option>
                    <option value="TDS_RES_Q">Form 140 / 26Q</option>
                    <option value="TDS_SAL_Q">Form 138 / 24Q</option>
                    <option value="EPF_ECR">EPF ECR</option>
                    <option value="ESIC_RETURN">ESIC Return</option>
                  </select>
                  <Input
                    value={ff.period_key}
                    onChange={(e) => setFiledForms((p) => p.map((r, i) => (i === idx ? { ...r, period_key: e.target.value } : r)))}
                    placeholder="2026-04 or 2026-Q1"
                  />
                  <Input
                    type="date"
                    value={ff.filed_date}
                    onChange={(e) => setFiledForms((p) => p.map((r, i) => (i === idx ? { ...r, filed_date: e.target.value } : r)))}
                  />
                  <Input
                    value={ff.acknowledgement_number}
                    onChange={(e) =>
                      setFiledForms((p) => p.map((r, i) => (i === idx ? { ...r, acknowledgement_number: e.target.value } : r)))
                    }
                    placeholder="ARN / Token No"
                  />
                  <Button type="button" size="sm" variant="ghost" onClick={() => setFiledForms((p) => p.filter((_, i) => i !== idx))}>
                    <Trash2 className="h-3.5 w-3.5 text-slate-500" />
                  </Button>
                </div>
              ))}

              <div className="grid grid-cols-1 md:grid-cols-2 gap-3 pt-2">
                <div>
                  <label className="text-xs text-slate-600">Previous CA / Firm (Optional)</label>
                  <Input
                    value={previousCA}
                    onChange={(e) => setPreviousCA(e.target.value)}
                    placeholder="M/s Mehta & Associates"
                  />
                </div>
                <div>
                  <label className="text-xs text-slate-600">Previous Tax / Accounting Software (Optional)</label>
                  <Input
                    value={previousSoftware}
                    onChange={(e) => setPreviousSoftware(e.target.value)}
                    placeholder="Tally ERP 9 / Winman / ClearTax"
                  />
                </div>
                <label className="flex items-center gap-2 text-xs text-slate-700">
                  <input type="checkbox" checked={openNotices} onChange={(e) => setOpenNotices(e.target.checked)} />
                  Open GST / Income Tax notices or pending demands
                </label>
                <label className="flex items-center gap-2 text-xs text-slate-700">
                  <input type="checkbox" checked={knownUnpaidDues} onChange={(e) => setKnownUnpaidDues(e.target.checked)} />
                  Known unpaid statutory tax dues from prior periods
                </label>
              </div>
            </div>

            <div className="flex items-center justify-between pt-4 border-t border-slate-200">
              <Button variant="outline" onClick={() => setStep(1)}>
                ← Back to Company Details
              </Button>
              <Button onClick={() => void handleComplete()} disabled={submitting}>
                {submitting ? 'Evaluating Rules & Building Calendar...' : 'Evaluate Rules & Generate Calendar'}
              </Button>
            </div>
          </CardContent>
        </Card>
      )}
    </div>
  );
}
