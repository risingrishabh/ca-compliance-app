-- +goose Up
-- +goose StatementBegin

-- 1. Dual-FY Form Definitions (FY 2025-26 = Income-tax Act 1961 labels; FY 2026-27+ = Income-tax Act 2025 labels)
INSERT INTO form_definitions (form_code, tax_domain, label_fy_2025_26, label_fy_2026_27, scope, frequency, preparable_by_app, description) VALUES
('ITR_6',           'Income Tax', 'ITR-6',                   'ITR-6',                   'company',  'annual',      FALSE, 'Income Tax Return for Companies'),
('ADVANCE_TAX',     'Income Tax', 'Advance Tax',             'Advance Tax',             'company',  'installment', FALSE, 'Quarterly Advance Tax Installments'),
('TAX_AUDIT',       'Income Tax', 'Form 3CA/3CB/3CD',        'Form 26',                 'company',  'annual',      FALSE, 'Tax Audit Report'),
('TP_AUDIT',        'Income Tax', 'Form 3CEB',               'Form 48',                 'company',  'annual',      FALSE, 'Transfer Pricing Audit Report for international/specified domestic transactions'),
('MAT_REPORT',      'Income Tax', 'Form 29B',                'Form 66',                 'company',  'annual',      FALSE, 'Minimum Alternate Tax Accountant Report'),
('SFT_RETURN',      'Income Tax', 'Form 61A',                'Form 165',                'company',  'annual',      FALSE, 'Statement of Financial Transactions'),
('FTC_CLAIM',       'Income Tax', 'Form 67',                 'Form 67',                 'company',  'annual',      FALSE, 'Foreign Tax Credit Statement'),
('TAX_CREDIT_STMT', 'Income Tax', 'Form 26AS',               'Form 168',                'company',  'annual',      FALSE, 'Annual Tax Credit Statement (Reference)'),
('TDS_CHALLAN',     'TDS',        'Monthly TDS Challan',     'Monthly TDS Challan',     'company',  'monthly',     TRUE,  'Monthly TDS/TCS Challan Payment'),
('TDS_SAL_Q',       'TDS',        'Form 24Q',                'Form 138',                'company',  'quarterly',   TRUE,  'Quarterly TDS Return for Salaries'),
('TDS_SAL_CERT',    'TDS',        'Form 16',                 'Form 130',                'company',  'annual',      FALSE, 'Annual Salary TDS Certificate'),
('TDS_RES_Q',       'TDS',        'Form 26Q',                'Form 140',                'company',  'quarterly',   TRUE,  'Quarterly TDS Return for Resident Non-Salary Payments'),
('TDS_RES_CERT',    'TDS',        'Form 16A',                'Form 131',                'company',  'quarterly',   FALSE, 'Quarterly Non-Salary TDS Certificate'),
('TDS_NRI_Q',       'TDS',        'Form 27Q',                'Form 144',                'company',  'quarterly',   TRUE,  'Quarterly TDS Return for Non-Resident Payments'),
('TDS_NRI_CERT',    'TDS',        'Form 15CA/15CB',          'Form 145/146',            'company',  'event',       FALSE, 'Foreign Remittance Undertaking & CA Certificate'),
('TCS_Q',           'TCS',        'Form 27EQ',               'Form 143',                'company',  'quarterly',   TRUE,  'Quarterly Tax Collected at Source Return'),
('AOC_4',           'MCA',        'AOC-4',                   'AOC-4',                   'company',  'annual',      FALSE, 'Filing of Financial Statements with ROC'),
('AOC_4_XBRL',      'MCA',        'AOC-4 XBRL',              'AOC-4 XBRL',              'company',  'annual',      FALSE, 'XBRL Filing of Financial Statements with ROC'),
('AOC_4_CFS',       'MCA',        'AOC-4 CFS',               'AOC-4 CFS',               'company',  'annual',      FALSE, 'Consolidated Financial Statements Filing'),
('MGT_7',           'MCA',        'MGT-7',                   'MGT-7',                   'company',  'annual',      FALSE, 'Annual Return for Companies (Non-Small)'),
('MGT_7A',          'MCA',        'MGT-7A',                  'MGT-7A',                  'company',  'annual',      FALSE, 'Abridged Annual Return for OPC / Small Companies'),
('MGT_8',           'MCA',        'MGT-8',                   'MGT-8',                   'company',  'annual',      FALSE, 'PCS Certification on Annual Return'),
('ADT_1',           'MCA',        'ADT-1',                   'ADT-1',                   'company',  'annual',      FALSE, 'Notice of Appointment of Statutory Auditor'),
('DIR_3_KYC',       'MCA',        'DIR-3 KYC',               'DIR-3 KYC',               'director', 'annual',      FALSE, 'Annual Director KYC Verification'),
('DPT_3',           'MCA',        'DPT-3',                   'DPT-3',                   'company',  'annual',      FALSE, 'Return of Deposits / Exempted Borrowings'),
('CSR_2',           'MCA',        'CSR-2',                   'CSR-2',                   'company',  'annual',      FALSE, 'Report on Corporate Social Responsibility'),
('CRA_2',           'MCA',        'CRA-2',                   'CRA-2',                   'company',  'annual',      FALSE, 'Intimation of Appointment of Cost Auditor'),
('CRA_4',           'MCA',        'CRA-4',                   'CRA-4',                   'company',  'annual',      FALSE, 'Filing of Cost Audit Report'),
('MSME_1',          'MCA',        'MSME-1',                  'MSME-1',                  'company',  'half_yearly', FALSE, 'Half-Yearly Return for MSE Supplier Dues > 45 Days'),
('FLA_RETURN',      'FEMA',       'FLA Return',              'FLA Return',              'company',  'annual',      FALSE, 'RBI Foreign Liabilities and Assets Annual Return'),
('GSTR_1',          'GST',        'GSTR-1',                  'GSTR-1',                  'gstin',    'monthly',     TRUE,  'Details of Outward Supplies'),
('GSTR_3B',         'GST',        'GSTR-3B',                 'GSTR-3B',                 'gstin',    'monthly',     TRUE,  'Monthly/Quarterly GST Summary Return & Tax Payment'),
('PMT_06',          'GST',        'PMT-06',                  'PMT-06',                  'gstin',    'monthly',     TRUE,  'QRMP Monthly Tax Deposit Challan (Months 1 & 2 of Quarter)'),
('GSTR_9',          'GST',        'GSTR-9',                  'GSTR-9',                  'gstin',    'annual',      FALSE, 'Annual GST Return'),
('GSTR_9C',         'GST',        'GSTR-9C',                 'GSTR-9C',                 'gstin',    'annual',      FALSE, 'GST Annual Reconciliation Statement'),
('E_INVOICING',     'GST',        'E-Invoicing Mandate',     'E-Invoicing Mandate',     'gstin',    'event',       FALSE, 'Mandatory IRN E-Invoicing on B2B/Export Supplies'),
('LUT_RFD_11',      'GST',        'LUT (RFD-11)',            'LUT (RFD-11)',            'gstin',    'annual',      FALSE, 'Letter of Undertaking for Zero-Rated Exports'),
('GSTR_6',          'GST',        'GSTR-6 (ISD)',            'GSTR-6 (ISD)',            'gstin',    'monthly',     FALSE, 'Input Service Distributor Monthly Return'),
('ITC_04',          'GST',        'ITC-04',                  'ITC-04',                  'gstin',    'half_yearly', FALSE, 'Declaration for Goods Sent to / Received from Job Worker'),
('EPF_ECR',         'Labour',     'EPF ECR',                 'EPF ECR',                 'company',  'monthly',     TRUE,  'Monthly Employees Provident Fund Electronic Challan-cum-Return'),
('ESIC_CONTRIB',    'Labour',     'ESIC Contribution',       'ESIC Contribution',       'company',  'monthly',     TRUE,  'Monthly ESIC Contribution Filing'),
('PT_RETURN',       'Labour',     'Professional Tax',        'Professional Tax',        'state',    'monthly',     FALSE, 'State Professional Tax Monthly Return'),
('LWF_RETURN',      'Labour',     'Labour Welfare Fund',     'Labour Welfare Fund',     'state',    'half_yearly', FALSE, 'State Labour Welfare Fund Return'),
('UNIFIED_LABOUR',  'Labour',     'Unified Annual Labour Return', 'Unified Annual Labour Return', 'company', 'annual', FALSE, 'Shram Suvidha Unified Annual Labour Return'),
('POSH_ANNUAL',     'Labour',     'POSH Annual Report',      'POSH Annual Report',      'company',  'annual',      FALSE, 'Annual Report under POSH Act (ICC)'),
('CONTRACT_LABOUR', 'Labour',     'Contract Labour Returns', 'Contract Labour Returns', 'company',  'half_yearly', FALSE, 'CLRA Half-Yearly / Annual Contract Labour Return')
ON CONFLICT (form_code) DO NOTHING;

-- 2. Statutory Thresholds stored as data per FY (₹ amounts in whole paise)
INSERT INTO statutory_thresholds (effective_fy, threshold_key, value_int64, unit, statutory_ref) VALUES
('2025-26', 'mgt8_paidup_paise',             10000000000,   'paise',     'Companies Act Sec 92(2) — ₹10 Cr'),
('2025-26', 'mgt8_turnover_paise',           50000000000,   'paise',     'Companies Act Sec 92(2) — ₹50 Cr'),
('2025-26', 'aoc4_xbrl_paidup_paise',        5000000000,    'paise',     'Companies (Filing of Documents in XBRL) — ₹5 Cr'),
('2025-26', 'aoc4_xbrl_turnover_paise',      100000000000,  'paise',     'Companies (Filing of Documents in XBRL) — ₹100 Cr'),
('2025-26', 'csr_networth_paise',            500000000000,  'paise',     'Companies Act Sec 135 — ₹500 Cr'),
('2025-26', 'csr_turnover_paise',            1000000000000, 'paise',     'Companies Act Sec 135 — ₹1,000 Cr'),
('2025-26', 'csr_netprofit_paise',           5000000000,    'paise',     'Companies Act Sec 135 — ₹5 Cr'),
('2025-26', 'gstr9_turnover_paise',          2000000000,    'paise',     'CGST Sec 44 — ₹2 Cr'),
('2025-26', 'gstr9c_einvoice_turnover_paise',5000000000,    'paise',     'CGST Rule 48(4) & Sec 44 — ₹5 Cr'),
('2025-26', 'epf_employee_threshold',        20,            'employees', 'EPF & MP Act Sec 1(3)'),
('2025-26', 'esic_employee_threshold',       10,            'employees', 'ESI Act Sec 2(12)'),
('2025-26', 'esic_wage_ceiling_paise',       2100000,       'paise',     'ESI Rules — ₹21,000/month'),
('2025-26', 'posh_employee_threshold',       10,            'employees', 'POSH Act Sec 4'),
('2026-27', 'mgt8_paidup_paise',             10000000000,   'paise',     'Companies Act Sec 92(2) — ₹10 Cr'),
('2026-27', 'mgt8_turnover_paise',           50000000000,   'paise',     'Companies Act Sec 92(2) — ₹50 Cr'),
('2026-27', 'aoc4_xbrl_paidup_paise',        5000000000,    'paise',     'Companies (Filing of Documents in XBRL) — ₹5 Cr'),
('2026-27', 'aoc4_xbrl_turnover_paise',      100000000000,  'paise',     'Companies (Filing of Documents in XBRL) — ₹100 Cr'),
('2026-27', 'csr_networth_paise',            500000000000,  'paise',     'Companies Act Sec 135 — ₹500 Cr'),
('2026-27', 'csr_turnover_paise',            1000000000000, 'paise',     'Companies Act Sec 135 — ₹1,000 Cr'),
('2026-27', 'csr_netprofit_paise',           5000000000,    'paise',     'Companies Act Sec 135 — ₹5 Cr'),
('2026-27', 'gstr9_turnover_paise',          2000000000,    'paise',     'CGST Sec 44 — ₹2 Cr'),
('2026-27', 'gstr9c_einvoice_turnover_paise',5000000000,    'paise',     'CGST Rule 48(4) & Sec 44 — ₹5 Cr'),
('2026-27', 'epf_employee_threshold',        20,            'employees', 'EPF & MP Act Sec 1(3)'),
('2026-27', 'esic_employee_threshold',       10,            'employees', 'ESI Act Sec 2(12)'),
('2026-27', 'esic_wage_ceiling_paise',       2100000,       'paise',     'ESI Rules — ₹21,000/month'),
('2026-27', 'posh_employee_threshold',       10,            'employees', 'POSH Act Sec 4')
ON CONFLICT (effective_fy, threshold_key) DO NOTHING;

-- 3. Applicability Rules evaluated via expr-lang/expr (all 30+ rules from plan.md 1.4)
INSERT INTO applicability_rules (rule_code, form_code, version, expr_condition, supersedes_form, reason_template, is_active) VALUES
('RULE_COMPANY_ITR6',       'ITR_6',           1, 'IsCompany', NULL, 'Entity is a company under the Companies Act', TRUE),
('RULE_COMPANY_AOC4',       'AOC_4',           1, 'IsCompany', NULL, 'Mandatory annual financial statement filing for companies', TRUE),
('RULE_COMPANY_AOC4_XBRL',  'AOC_4_XBRL',      1, 'IsCompany && (PaidUpCapitalPaise >= Threshold("aoc4_xbrl_paidup_paise") || PrevFYTurnoverPaise >= Threshold("aoc4_xbrl_turnover_paise"))', 'AOC_4', 'Paid-up capital >= ₹5 Cr or turnover >= ₹100 Cr triggers XBRL filing', TRUE),
('RULE_COMPANY_AOC4_CFS',   'AOC_4_CFS',       1, 'IsCompany && HasSubsidiaries', NULL, 'Company has one or more subsidiaries', TRUE),
('RULE_COMPANY_MGT7',       'MGT_7',           1, 'IsCompany && !IsSmallCompany && EntityType != "opc"', NULL, 'Non-small company annual return', TRUE),
('RULE_COMPANY_MGT7A',      'MGT_7A',          1, 'IsCompany && (IsSmallCompany || EntityType == "opc")', 'MGT_7', 'Small company or OPC qualifies for abridged MGT-7A', TRUE),
('RULE_COMPANY_MGT8',       'MGT_8',           1, 'IsCompany && (PaidUpCapitalPaise >= Threshold("mgt8_paidup_paise") || PrevFYTurnoverPaise >= Threshold("mgt8_turnover_paise"))', NULL, 'Paid-up capital >= ₹10 Cr or turnover >= ₹50 Cr requires PCS certificate MGT-8', TRUE),
('RULE_COMPANY_ADT1',       'ADT_1',           1, 'IsCompany', NULL, 'Statutory auditor appointment/ratification filing for companies', TRUE),
('RULE_COMPANY_DIR3_KYC',   'DIR_3_KYC',       1, 'IsCompany', NULL, 'Annual KYC required for every DIN-holding director', TRUE),
('RULE_COMPANY_DPT3',       'DPT_3',           1, 'IsCompany', NULL, 'Annual return of deposits / exempted loans for companies', TRUE),
('RULE_ADVANCE_TAX',        'ADVANCE_TAX',     1, 'IsCompany && AdvanceTaxPayable', NULL, 'Estimated annual tax liability makes advance tax payable', TRUE),
('RULE_COMPANY_CSR2',       'CSR_2',           1, 'IsCompany && (MeetsCSRThresholds || NetWorthPaise >= Threshold("csr_networth_paise") || PrevFYTurnoverPaise >= Threshold("csr_turnover_paise") || NetProfitPaise >= Threshold("csr_netprofit_paise"))', NULL, 'Meets Section 135 CSR thresholds', TRUE),
('RULE_COMPANY_CRA2',       'CRA_2',           1, 'IsCompany && InCostAuditSector', NULL, 'Operates in notified cost-audit sector', TRUE),
('RULE_COMPANY_CRA4',       'CRA_4',           1, 'IsCompany && InCostAuditSector', NULL, 'Operates in notified cost-audit sector', TRUE),
('RULE_COMPANY_MSME1',      'MSME_1',          1, 'IsCompany && HasMSEDuesBeyond45d', NULL, 'Micro/small enterprise supplier dues unpaid beyond 45 days', TRUE),
('RULE_COMPANY_FLA',        'FLA_RETURN',      1, 'IsCompany && HasForeignInvestment', NULL, 'Company has inward FDI or outward ODI foreign investment', TRUE),
('RULE_GST_GSTR1',          'GSTR_1',          1, 'GSTRegistered', NULL, 'GST registered entity files GSTR-1 per GSTIN', TRUE),
('RULE_GST_GSTR3B',         'GSTR_3B',         1, 'GSTRegistered', NULL, 'GST registered entity files GSTR-3B per GSTIN', TRUE),
('RULE_GST_PMT06',          'PMT_06',          1, 'GSTRegistered && HasQRMPGSTIN', NULL, 'QRMP scheme requires monthly PMT-06 challan in months 1 & 2 of each quarter', TRUE),
('RULE_GST_GSTR9',          'GSTR_9',          1, 'GSTRegistered && MaxTurnoverPaise > Threshold("gstr9_turnover_paise")', NULL, 'GST aggregate turnover exceeds ₹2 Cr', TRUE),
('RULE_GST_GSTR9C',         'GSTR_9C',         1, 'GSTRegistered && (GSTTurnoverAbove5Cr || MaxTurnoverPaise > Threshold("gstr9c_einvoice_turnover_paise"))', NULL, 'GST aggregate turnover exceeds ₹5 Cr', TRUE),
('RULE_GST_EINVOICE',       'E_INVOICING',     1, 'GSTRegistered && (GSTTurnoverAbove5Cr || MaxTurnoverPaise > Threshold("gstr9c_einvoice_turnover_paise"))', NULL, 'GST aggregate turnover exceeds ₹5 Cr e-invoicing threshold', TRUE),
('RULE_GST_LUT',            'LUT_RFD_11',      1, 'GSTRegistered && HasExports', NULL, 'Zero-rated exports require annual LUT (RFD-11)', TRUE),
('RULE_GST_GSTR6',          'GSTR_6',          1, 'GSTRegistered && CommonCostsAcrossGSTINs', NULL, 'Common input services distributed across multiple GSTINs require ISD GSTR-6', TRUE),
('RULE_GST_ITC04',          'ITC_04',          1, 'GSTRegistered && DoesJobWork', NULL, 'Goods sent to/received from job workers require ITC-04', TRUE),
('RULE_TDS_CHALLAN',        'TDS_CHALLAN',     1, 'DeductsTDS', NULL, 'Monthly TDS deposit challan required for deductors', TRUE),
('RULE_TDS_SALARY_Q',       'TDS_SAL_Q',       1, 'DeductsTDS && HasPaymentType("salary")', NULL, 'Deducts TDS on employee salaries', TRUE),
('RULE_TDS_SALARY_CERT',    'TDS_SAL_CERT',    1, 'DeductsTDS && HasPaymentType("salary")', NULL, 'Annual salary TDS certificate required for employees', TRUE),
('RULE_TDS_RESIDENT_Q',     'TDS_RES_Q',       1, 'DeductsTDS && HasAnyPaymentType("rent", "contractors", "professionals", "commission", "interest")', NULL, 'Deducts TDS on resident non-salary payments', TRUE),
('RULE_TDS_RESIDENT_CERT',  'TDS_RES_CERT',    1, 'DeductsTDS && HasAnyPaymentType("rent", "contractors", "professionals", "commission", "interest")', NULL, 'Quarterly non-salary TDS certificates required', TRUE),
('RULE_TDS_NRI_Q',          'TDS_NRI_Q',       1, 'DeductsTDS && HasPaymentType("non_residents")', NULL, 'Deducts TDS on payments to non-residents', TRUE),
('RULE_TDS_NRI_CERT',       'TDS_NRI_CERT',    1, 'DeductsTDS && HasPaymentType("non_residents")', NULL, 'Foreign remittance declarations required for non-resident payments', TRUE),
('RULE_TCS_QUARTERLY',      'TCS_Q',           1, 'CollectsTCS', NULL, 'Entity collects Tax Collected at Source (TCS)', TRUE),
('RULE_IT_TAX_AUDIT',       'TAX_AUDIT',       1, 'AboveTaxAuditLimit', NULL, 'Turnover/cash ratio exceeds Income Tax audit limit', TRUE),
('RULE_IT_TP_AUDIT',        'TP_AUDIT',        1, 'HasForeignGroupTxns', NULL, 'International transactions with foreign group companies require transfer pricing audit', TRUE),
('RULE_IT_MAT',             'MAT_REPORT',      1, 'PaysMAT', NULL, 'Company is liable to Minimum Alternate Tax (MAT)', TRUE),
('RULE_IT_SFT',             'SFT_RETURN',      1, 'HasSFTTxns', NULL, 'Reportable Specified Financial Transactions present', TRUE),
('RULE_IT_FTC',             'FTC_CLAIM',       1, 'ForeignTaxPaid', NULL, 'Foreign tax paid requires Form 67 to claim Foreign Tax Credit', TRUE),
('RULE_LABOUR_EPF',         'EPF_ECR',         1, 'PFRegistered || TotalEmployees >= Threshold("epf_employee_threshold")', NULL, '20+ employees or voluntary EPF registration', TRUE),
('RULE_LABOUR_ESIC',        'ESIC_CONTRIB',    1, 'ESICRegistered || (TotalEmployees >= Threshold("esic_employee_threshold") && EmployeesEarningUpto21000 > 0)', NULL, '10+ employees with eligible staff earning <= ₹21,000/month or ESIC registered', TRUE),
('RULE_LABOUR_PT',          'PT_RETURN',       1, 'len(PTStates) > 0', NULL, 'Employees present in Professional Tax applicable states', TRUE),
('RULE_LABOUR_LWF',         'LWF_RETURN',      1, 'len(LWFStates) > 0', NULL, 'Employees present in Labour Welfare Fund applicable states', TRUE),
('RULE_LABOUR_UNIFIED',     'UNIFIED_LABOUR',  1, 'TotalEmployees > 0', NULL, 'Company employs staff requiring Unified Annual Labour Return', TRUE),
('RULE_LABOUR_POSH',        'POSH_ANNUAL',     1, 'TotalEmployees >= Threshold("posh_employee_threshold")', NULL, '10+ employees require annual POSH report', TRUE),
('RULE_LABOUR_CONTRACT',    'CONTRACT_LABOUR', 1, 'UsesContractLabour', NULL, 'Company engages contract labour', TRUE)
ON CONFLICT (rule_code) DO NOTHING;

-- 4. Active Branching Question Tree (Version 1, Sections A through H)
INSERT INTO question_trees (version, is_active, schema_jsonb) VALUES (
  1,
  TRUE,
  '{
    "version": 1,
    "sections": [
      {
        "id": "A",
        "title": "Type and Age",
        "questions": [
          {"key": "is_subsidiary", "label": "Is this entity a subsidiary of another company?", "type": "boolean"},
          {"key": "has_subsidiaries", "label": "Does this entity have any subsidiaries?", "type": "boolean"},
          {"key": "is_small_company", "label": "Does it qualify as a Small Company under Sec 2(85) of the Companies Act?", "type": "boolean"},
          {"key": "is_dpiit_startup", "label": "Is it a DPIIT-recognized startup?", "type": "boolean"},
          {"key": "msme_category", "label": "MSME Category", "type": "select", "options": ["none", "micro", "small", "medium"]}
        ]
      },
      {
        "id": "B",
        "title": "Sector and Business",
        "questions": [
          {"key": "sector", "label": "Primary Sector", "type": "select", "options": ["it_services", "manufacturing", "trading", "real_estate", "healthcare", "insurance", "nbfc", "ecommerce", "other"]},
          {"key": "supply_nature", "label": "Nature of Supply", "type": "select", "options": ["goods", "services", "both"]},
          {"key": "sells_on_marketplaces", "label": "Sells on e-commerce marketplaces?", "type": "boolean"},
          {"key": "holds_stock", "label": "Holds physical inventory / stock?", "type": "boolean"},
          {"key": "does_job_work", "label": "Sends or receives goods for job work?", "type": "boolean"}
        ]
      },
      {
        "id": "C",
        "title": "Size and Workforce",
        "questions": [
          {"key": "prev_fy_turnover_paise", "label": "Last FY Turnover (INR)", "type": "money_paise"},
          {"key": "expected_fy_turnover_paise", "label": "Expected Current FY Turnover (INR)", "type": "money_paise"},
          {"key": "paid_up_capital_paise", "label": "Paid-Up Share Capital (INR)", "type": "money_paise"},
          {"key": "net_worth_paise", "label": "Net Worth (INR)", "type": "money_paise"},
          {"key": "net_profit_paise", "label": "Net Profit (INR)", "type": "money_paise"},
          {"key": "total_employees", "label": "Total Employees", "type": "integer"},
          {"key": "employees_earning_upto_21000", "label": "Employees earning ₹21,000/month or less", "type": "integer", "visible_when": "total_employees > 0"},
          {"key": "uses_contract_labour", "label": "Engages contract labour?", "type": "boolean"}
        ]
      },
      {
        "id": "D",
        "title": "GST",
        "questions": [
          {"key": "gst_registered", "label": "Is the company GST registered?", "type": "boolean"},
          {"key": "gst_turnover_above_5cr", "label": "Did aggregate turnover exceed ₹5 crore in any preceding FY since 2017-18?", "type": "boolean", "visible_when": "gst_registered == true"},
          {"key": "has_exports", "label": "Does the company make zero-rated exports (with LUT)?", "type": "boolean", "visible_when": "gst_registered == true"},
          {"key": "common_costs_across_gstins", "label": "Distributes common input costs across multiple GSTINs (ISD)?", "type": "boolean", "visible_when": "gst_registered == true"},
          {"key": "has_rcm_services", "label": "Procures reverse-charge (RCM) services?", "type": "boolean", "visible_when": "gst_registered == true"}
        ]
      },
      {
        "id": "E",
        "title": "Income Tax and TDS",
        "questions": [
          {"key": "tax_regime", "label": "Corporate Tax Regime", "type": "select", "options": ["old", "115baa", "115bab", "115bac"]},
          {"key": "above_tax_audit_limit", "label": "Above Income Tax audit limit?", "type": "boolean"},
          {"key": "cash_above_5pct", "label": "Cash receipts or payments above 5%?", "type": "boolean"},
          {"key": "deducts_tds", "label": "Deducts TDS on any payments?", "type": "boolean"},
          {"key": "tds_payment_types", "label": "Types of payments subject to TDS", "type": "multiselect", "options": ["salary", "rent", "contractors", "professionals", "commission", "interest", "non_residents"], "visible_when": "deducts_tds == true"},
          {"key": "collects_tcs", "label": "Collects TCS?", "type": "boolean"},
          {"key": "has_foreign_group_txns", "label": "Has transactions with foreign group companies (Transfer Pricing)?", "type": "boolean"},
          {"key": "pays_mat", "label": "Liable to Minimum Alternate Tax (MAT)?", "type": "boolean"},
          {"key": "advance_tax_payable", "label": "Estimated annual tax payable >= ₹10,000 (Advance Tax)?", "type": "boolean"},
          {"key": "has_sft_txns", "label": "Has reportable SFT transactions?", "type": "boolean"},
          {"key": "foreign_tax_paid", "label": "Paid foreign taxes eligible for Foreign Tax Credit?", "type": "boolean"}
        ]
      },
      {
        "id": "F",
        "title": "Company Law (MCA & FEMA)",
        "visible_when": "is_company == true",
        "questions": [
          {"key": "last_agm_date", "label": "Last / Planned AGM Date (YYYY-MM-DD)", "type": "date"},
          {"key": "has_loans_or_deposits", "label": "Has outstanding loans or deposits (DPT-3)?", "type": "boolean"},
          {"key": "has_mse_dues_beyond_45d", "label": "Micro/small enterprise supplier dues unpaid beyond 45 days?", "type": "boolean"},
          {"key": "meets_csr_thresholds", "label": "Meets Section 135 CSR thresholds?", "type": "boolean"},
          {"key": "in_cost_audit_sector", "label": "Operates in a cost-audit notified sector?", "type": "boolean"},
          {"key": "has_foreign_investment", "label": "Has inward FDI or outward ODI foreign investment?", "type": "boolean"}
        ]
      },
      {
        "id": "G",
        "title": "Labour & Payroll",
        "questions": [
          {"key": "pf_registered", "label": "Registered under EPF?", "type": "boolean"},
          {"key": "esic_registered", "label": "Registered under ESIC?", "type": "boolean"},
          {"key": "pt_states", "label": "States with Professional Tax (state codes, e.g. MH, KA, TN)", "type": "state_list"},
          {"key": "lwf_states", "label": "States with Labour Welfare Fund (state codes)", "type": "state_list"}
        ]
      },
      {
        "id": "H",
        "title": "Filing History & Backlog",
        "questions": [
          {"key": "filed_forms", "label": "Forms already filed this FY (with acknowledgement numbers)", "type": "filed_forms_list"},
          {"key": "previous_ca", "label": "Previous CA Firm", "type": "text"},
          {"key": "open_notices", "label": "Any open tax notices or demands?", "type": "boolean"},
          {"key": "known_unpaid_dues", "label": "Any known unpaid statutory tax dues?", "type": "boolean"}
        ]
      }
    ]
  }'::jsonb
) ON CONFLICT (version) DO NOTHING;

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DELETE FROM question_trees WHERE version = 1;
DELETE FROM applicability_rules WHERE rule_code LIKE 'RULE_%';
DELETE FROM statutory_thresholds WHERE effective_fy IN ('2025-26', '2026-27');
DELETE FROM form_definitions;
-- +goose StatementEnd
