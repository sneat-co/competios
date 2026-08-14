import { describe, expect, it } from 'vitest';
import {
  currencyMinorExponent,
  EVENT_FORMATS,
  formatMinorAmount,
  majorDecimalToMinor,
  normalizedTags,
} from './event-form-support';
describe('organiser event rules', () => {
  it('uses each ISO currency minor-unit exponent without floating rounding', () => {
    expect(currencyMinorExponent('EUR')).toBe(2);
    expect(currencyMinorExponent('JPY')).toBe(0);
    expect(currencyMinorExponent('KWD')).toBe(3);
    expect(majorDecimalToMinor('€25.00', 2)).toBe(2500);
    expect(majorDecimalToMinor('1,234.56', 2)).toBe(123456);
    expect(majorDecimalToMinor('2500', 0)).toBe(2500);
    expect(majorDecimalToMinor('0.290', 3)).toBe(290);
    expect(majorDecimalToMinor('1.999', 2)).toBeUndefined();
    expect(formatMinorAmount(2500, 'JPY')).toContain('2,500');
  });
  it('normalizes valid tags and enforces UTF-8 byte bounds', () => {
    expect(normalizedTags('board games, community')).toEqual(['board games', 'community']);
    expect(normalizedTags('Chess, chess')).toBeUndefined();
    expect(normalizedTags('é, e\u0301')).toBeUndefined();
    expect(normalizedTags('😀'.repeat(8))).toEqual(['😀'.repeat(8)]);
    expect(normalizedTags('😀'.repeat(9))).toBeUndefined();
    expect(normalizedTags(Array(17).fill('x').join(','))).toBeUndefined();
  });
  it('presents only supported formats as creatable', () => {
    expect(
      EVENT_FORMATS.filter((format) => !format.disabled).map((format) => format.value),
    ).toEqual(['single-elimination', 'round-robin']);
    expect(EVENT_FORMATS.some((format) => format.value === 'swiss' && format.disabled)).toBe(true);
  });
});
