import { FormatScenario, FORMAT_SCENARIOS } from '../formats/format-scenarios';

export const MAX_PARTICIPATION_AMOUNT_MINOR = 1_000_000_000_000;

export const EVENT_FORMATS = FORMAT_SCENARIOS.map((scenario) => ({
  value: scenario.slug,
  label: scenario.name,
  availability: scenario.availability,
  disabled: scenario.availability !== 'supported',
})) satisfies readonly {
  value: FormatScenario['slug'];
  label: string;
  availability: FormatScenario['availability'];
  disabled: boolean;
}[];

export function currencyMinorExponent(currency: string): number | undefined {
  if (!/^[A-Z]{3}$/.test(currency)) return undefined;
  try {
    const supportedValuesOf = (
      Intl as typeof Intl & {
        supportedValuesOf?: (key: 'currency') => string[];
      }
    ).supportedValuesOf;
    if (!supportedValuesOf || !supportedValuesOf('currency').includes(currency)) return undefined;
    return new Intl.NumberFormat('en', { style: 'currency', currency }).resolvedOptions()
      .maximumFractionDigits;
  } catch {
    return undefined;
  }
}

export function majorDecimalToMinor(source: string, exponent = 2): number | undefined {
  if (!Number.isInteger(exponent) || exponent < 0 || exponent > 6) return undefined;
  const value = source
    .trim()
    .replace(/[^0-9.,-]/g, '')
    .replaceAll(',', '');
  const pattern =
    exponent === 0
      ? /^(0|[1-9][0-9]*)$/
      : new RegExp(`^(0|[1-9][0-9]*)(?:\\.([0-9]{0,${exponent}}))?$`);
  const match = pattern.exec(value);
  if (!match) return undefined;
  const whole = match[1]!,
    fraction = (match[2] ?? '').padEnd(exponent, '0');
  const minor = `${whole}${fraction}`;
  const parsed = Number(minor);
  return Number.isSafeInteger(parsed) ? parsed : undefined;
}

export function formatMinorAmount(amountMinor: number, currency: string): string {
  const exponent = currencyMinorExponent(currency);
  if (exponent === undefined || !Number.isSafeInteger(amountMinor))
    return `${amountMinor} ${currency}`;
  return new Intl.NumberFormat('en', { style: 'currency', currency }).format(
    amountMinor / 10 ** exponent,
  );
}

export function decimalText(amountMajor: number, exponent: number): string {
  return amountMajor.toFixed(exponent);
}

export function utf8Length(source: string): number {
  return new TextEncoder().encode(source.normalize('NFC')).length;
}

export function normalizedTags(source: string): readonly string[] | undefined {
  const tags = source
    .split(',')
    .map((tag) => tag.trim().normalize('NFC'))
    .filter(Boolean);
  if (tags.length < 1 || tags.length > 16 || tags.some((tag) => utf8Length(tag) > 32))
    return undefined;
  const keyed = new Set<string>();
  for (const tag of tags) {
    const key = tag.toLowerCase().normalize('NFC');
    if (keyed.has(key)) return undefined;
    keyed.add(key);
  }
  return tags;
}

export function newEventCommandID(prefix: string): string {
  const random =
    globalThis.crypto?.randomUUID?.() ?? `${Date.now()}-${Math.random().toString(36).slice(2)}`;
  return `${prefix}-${random}`;
}
