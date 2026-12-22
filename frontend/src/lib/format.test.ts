import { describe, expect, it } from 'vitest';
import { formatINR, parseINRToPaise, resolveFormLabel } from './format';

describe('formatINR & parseINRToPaise', () => {
  it('formats paise in Indian numbering system', () => {
    expect(formatINR(0)).toBe('₹0.00');
    expect(formatINR(10000)).toBe('₹100.00');
    expect(formatINR(123456789)).toBe('₹12,34,567.89');
    expect(formatINR(-2050)).toBe('-₹20.50');
  });

  it('parses decimal INR strings to exact integer paise', () => {
    expect(parseINRToPaise('₹12,34,567.89')).toBe(123456789);
    expect(parseINRToPaise('100')).toBe(10000);
    expect(parseINRToPaise('-20.5')).toBe(-2050);
    expect(() => parseINRToPaise('12.345')).toThrow();
  });

  it('resolves old vs new Income Tax Act form labels by financial year', () => {
    expect(resolveFormLabel('2025-26', 'Form 26Q', 'Form 140')).toBe('Form 26Q');
    expect(resolveFormLabel('2026-27', 'Form 26Q', 'Form 140')).toBe('Form 140');
  });
});
