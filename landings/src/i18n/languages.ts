/**
 * The locale set the Competios landing ships, with the two per-locale policy
 * flags the Feature makes explicit configuration rather than derived state.
 *
 * `strict`  — a strict locale missing any translatable key FAILS the build.
 * `indexed` — an indexed locale is crawlable and appears in the sitemap.
 *
 * Both default to `false` for every non-English locale at launch, because no
 * translations exist yet. A locale graduates by being translated and then
 * having its flag flipped by hand; nothing flips either flag automatically.
 *
 * English ships `indexed: false` on purpose too. This Feature stands up the
 * hosting, routing and localisation foundation; the pages that will live on it
 * — the real copy, the doors, the pricing page — are a separate Feature that
 * has not shipped. Placeholder pages become publicly reachable as soon as the
 * Worker serves the landing, and nothing publicly reachable should be
 * crawlable until it says something true. Flipping English to `indexed: true`
 * is part of going live with the pages Feature, not an oversight here.
 *
 * This module is imported by Astro (through Vite) AND by the plain `.mjs`
 * build scripts (through Node's native type stripping), so it must stay free
 * of anything Node cannot strip: no enums, no namespaces, no decorators.
 */
import type { Lang } from '@sneat/astro/i18n';

export interface LandingLang extends Lang {
  /** Missing keys fail the build for this locale. */
  strict: boolean;
  /** This locale is crawlable and listed in the sitemap. */
  indexed: boolean;
}

export const DEFAULT_LOCALE = 'en';

export const LANGUAGES: readonly LandingLang[] = [
  { code: 'en', label: 'English', short: 'EN', tag: 'en', ogLocale: 'en_GB', strict: true, indexed: false },
  { code: 'ru', label: 'Русский', short: 'RU', tag: 'ru', ogLocale: 'ru_RU', strict: false, indexed: false },
  { code: 'es', label: 'Español', short: 'ES', tag: 'es', ogLocale: 'es_ES', strict: false, indexed: false },
  { code: 'pt', label: 'Português', short: 'PT', tag: 'pt', ogLocale: 'pt_PT', strict: false, indexed: false },
  { code: 'de', label: 'Deutsch', short: 'DE', tag: 'de', ogLocale: 'de_DE', strict: false, indexed: false },
  { code: 'fr', label: 'Français', short: 'FR', tag: 'fr', ogLocale: 'fr_FR', strict: false, indexed: false },
  { code: 'uk', label: 'Українська', short: 'UK', tag: 'uk', ogLocale: 'uk_UA', strict: false, indexed: false },
  { code: 'tr', label: 'Türkçe', short: 'TR', tag: 'tr', ogLocale: 'tr_TR', strict: false, indexed: false },
];

export const LOCALE_CODES: readonly string[] = LANGUAGES.map((lang) => lang.code);

export function languageByCode(code: string): LandingLang {
  const found = LANGUAGES.find((lang) => lang.code === code);
  if (!found) throw new Error(`unknown locale ${code}`);
  return found;
}
