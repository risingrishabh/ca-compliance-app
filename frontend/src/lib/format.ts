/**
 * Formats an integer paise amount (int64 from Go backend) using the Indian numbering system.
 * Example: 123456789 paise -> "₹12,34,567.89"
 */
export function formatINR(paise: number): string {
  const safePaise = Math.trunc(paise);
  const negative = safePaise < 0;
  const absPaise = Math.abs(safePaise);
  const rupees = Math.floor(absPaise / 100);
  const remPaise = absPaise % 100;

  const formattedRupees = new Intl.NumberFormat('en-IN').format(rupees);
  const paiseStr = remPaise.toString().padStart(2, '0');
  return `${negative ? '-' : ''}₹${formattedRupees}.${paiseStr}`;
}

/**
 * Parses a decimal INR string (e.g. "1,25,000.50") strictly into integer paise without floating-point drift.
 */
export function parseINRToPaise(input: string): number {
  const cleaned = input.replace(/[₹,\s]/g, '');
  if (!/^-?\d+(\.\d{1,2})?$/.test(cleaned)) {
    throw new Error(`Invalid INR amount: "${input}"`);
  }
  const negative = cleaned.startsWith('-');
  const unsigned = negative ? cleaned.slice(1) : cleaned;
  const [rupeePart, paisePart = ''] = unsigned.split('.');
  const paisePadded = paisePart.padEnd(2, '0');
  const total = Number(rupeePart) * 100 + Number(paisePadded);
  return negative ? -total : total;
}

export const SUPPORTED_FINANCIAL_YEARS = ['2025-26', '2026-27', '2027-28'] as const;
export type FinancialYear = (typeof SUPPORTED_FINANCIAL_YEARS)[number];

export function resolveFormLabel(fy: FinancialYear, label1961Act: string, label2025Act: string): string {
  return fy === '2025-26' ? label1961Act : label2025Act;
}
