import { FormatScenario, FORMAT_SCENARIOS } from '../formats/format-scenarios';

export const EVENT_FORMATS = FORMAT_SCENARIOS.map((scenario) => ({
  value: scenario.slug,
  label: scenario.name,
  availability: scenario.availability,
  disabled: scenario.availability !== 'supported',
})) satisfies readonly { value: FormatScenario['slug']; label: string; availability: FormatScenario['availability']; disabled: boolean }[];

export function majorDecimalToMinor(source: string, exponent = 2): number | undefined {
  const value = source.trim().replace(/[^0-9.,-]/g, '').replace(',', '.');
  const match = /^(0|[1-9][0-9]*)(?:\.([0-9]{0,2}))?$/.exec(value);
  if (!match) return undefined;
  const whole = match[1]!, fraction = (match[2] ?? '').padEnd(exponent, '0');
  const minor = `${whole}${fraction}`;
  const parsed = Number(minor);
  return Number.isSafeInteger(parsed) ? parsed : undefined;
}

export function normalizedTags(source: string): readonly string[] | undefined {
  const tags = source.split(',').map((tag) => tag.trim().normalize('NFC')).filter(Boolean);
  if (tags.length < 1 || tags.length > 16 || tags.some((tag) => tag.length > 32)) return undefined;
  const keyed = new Set<string>();
  for (const tag of tags) { const key = tag.toLocaleLowerCase(); if (keyed.has(key)) return undefined; keyed.add(key); }
  return tags;
}
