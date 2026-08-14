/**
 * The site's bound i18n instance.
 *
 * `@sneat/astro`'s `createI18n` is the shared plumbing; the only thing added
 * here is the site's canonical URL shape. The fleet helper returns a trailing
 * slash for locale homes (`/es/`), while Competios' canonical URLs carry no
 * trailing slash at all — the Worker 308s `/es/` to `/es`, so emitting the
 * slashed form in our own markup would spend a redirect on every internal
 * link. `localeHref` is wrapped rather than reimplemented so the locale maths
 * stays in one place.
 */
import { createI18n } from '@sneat/astro/i18n';
import type { I18n } from '@sneat/astro/i18n';
import { LANGUAGES, DEFAULT_LOCALE } from './languages.ts';

/** `/es/` → `/es`; `/` stays `/`. */
export function slashless(path: string): string {
  return path.length > 1 && path.endsWith('/') ? path.slice(0, -1) : path;
}

const base = createI18n({
  langs: LANGUAGES.map(({ code, label, short, tag, ogLocale }) => ({ code, label, short, tag, ogLocale })),
  defaultLocale: DEFAULT_LOCALE,
  defaultLocaleOwnsRoot: true,
});

export const i18n: I18n = {
  ...base,
  localeHref: (code: string, route?: string) => slashless(base.localeHref(code, route)),
  localeParams: () => base.localeParams(),
};

export const { langs, defaultLocale, localeHref, routeFromPath, localeFromPath, localeParams } = i18n;
