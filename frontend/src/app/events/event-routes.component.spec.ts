import { describe, expect, it } from 'vitest';
import { sportCatalog } from '@sneat/extension-sportius-contract';
import { routes } from '../app.routes';
import {
  currencyMinorExponent,
  EVENT_FORMATS,
  formatMinorAmount,
  majorDecimalToMinor,
  normalizedTags,
} from './event-form-support';
import { sportOptions } from './sport-options';
describe('organiser event rules', () => {
  it('keeps public canonical detail separate from terminal manage and register routes', () => {
    const paths = routes.map((route) => route.path);
    expect(paths.indexOf('events/new')).toBeLessThan(paths.indexOf('events/:eventSegment1'));
    expect(paths.indexOf('events/:eventSlug/manage')).toBeLessThan(
      paths.indexOf('events/:eventSegment1'),
    );
    expect(paths.indexOf('events/:eventSlug/register')).toBeLessThan(
      paths.indexOf('events/:eventSegment1'),
    );
    expect(paths.indexOf('events/:eventSegment1/tournaments/:tournamentSlug')).toBeLessThan(
      paths.indexOf('events/:eventSegment1'),
    );
    expect(
      paths.indexOf(
        'events/:eventSegment1/:eventSegment2/:eventSegment3/:eventSegment4/:eventSegment5/manage',
      ),
    ).toBeLessThan(
      paths.indexOf(
        'events/:eventSegment1/:eventSegment2/:eventSegment3/:eventSegment4/:eventSegment5',
      ),
    );
    expect(
      paths.indexOf(
        'events/:eventSegment1/:eventSegment2/:eventSegment3/:eventSegment4/:eventSegment5/register',
      ),
    ).toBeLessThan(
      paths.indexOf(
        'events/:eventSegment1/:eventSegment2/:eventSegment3/:eventSegment4/:eventSegment5',
      ),
    );
    expect(
      routes.find((route) => route.path === 'events/:eventSlug/manage')?.data?.['manage'],
    ).toBe(true);
    expect(
      routes.find((route) => route.path === 'events/:eventSegment1')?.data?.['manage'],
    ).toBeFalsy();
  });
  it('maps the exact published Sportius catalogue through presentation labels', () => {
    const options = sportOptions(
      sportCatalog.map((sport) => ({
        key: sport.id,
        labelKey: sport.labelKey,
        ...(sport.id === 'other' ? { allowsOther: true } : {}),
      })),
    );
    expect(options.map((option) => option.key)).toEqual(sportCatalog.map((sport) => sport.id));
    expect(options.find((option) => option.key === 'table-tennis')?.label).toBe('Table tennis');
    expect(options.find((option) => option.key === 'multi-sport')?.label).toBe('Multi-sport');
    expect(options.find((option) => option.key === 'other')).toMatchObject({
      label: 'Other sport',
      allowsOther: true,
    });
    expect(() => sportOptions(options.slice(1))).toThrow(/Sportius contract/);
  });
  it('uses each ISO currency minor-unit exponent without floating rounding', () => {
    expect(currencyMinorExponent('EUR')).toBe(2);
    expect(currencyMinorExponent('JPY')).toBe(0);
    expect(currencyMinorExponent('KWD')).toBe(3);
    expect(currencyMinorExponent('XYZ')).toBeUndefined();
    expect(majorDecimalToMinor('€25.00', 2)).toBe(2500);
    expect(majorDecimalToMinor('1,234.56', 2)).toBe(123456);
    expect(majorDecimalToMinor('2500', 0)).toBe(2500);
    expect(majorDecimalToMinor('0.290', 3)).toBe(290);
    expect(majorDecimalToMinor('1.999', 2)).toBeUndefined();
    expect(formatMinorAmount(2500, 'JPY')).toContain('2,500');
    expect(majorDecimalToMinor('10000000000.01', 2)).toBe(1000000000001);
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
