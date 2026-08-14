import { describe, expect, it } from 'vitest';
import { EVENT_FORMATS, majorDecimalToMinor, normalizedTags } from './event-form-support';
describe('organiser event rules', () => {
  it('converts exact decimal text to amountMinor without floating rounding', () => { expect(majorDecimalToMinor('25.00')).toBe(2500); expect(majorDecimalToMinor('0.29')).toBe(29); expect(majorDecimalToMinor('1.999')).toBeUndefined(); });
  it('normalizes valid tags and rejects duplicate or over-bound input', () => { expect(normalizedTags('board games, community')).toEqual(['board games', 'community']); expect(normalizedTags('Chess, chess')).toBeUndefined(); expect(normalizedTags(Array(17).fill('x').join(','))).toBeUndefined(); });
  it('presents only supported formats as creatable', () => { expect(EVENT_FORMATS.filter((format) => !format.disabled).map((format) => format.value)).toEqual(['single-elimination', 'round-robin']); expect(EVENT_FORMATS.some((format) => format.value === 'swiss' && format.disabled)).toBe(true); });
});
