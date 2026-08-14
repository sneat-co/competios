/**
 * Builds the objects `@sneat/astro`'s shared Header and Footer render: the
 * locale-independent `SiteMeta` and the per-locale `SiteChrome`.
 *
 * Structure comes from `structure.ts` and words come from `copyFor(locale)`,
 * so the two never mix: a locale can change every label here and still produce
 * the identical element tree, link set and ordering.
 */
import type { SiteMeta, SiteChrome } from '@sneat/astro/config';
import { copyFor } from '../i18n/copy.ts';
import {
  APP_ROUTES,
  COMPANY_URL,
  CTA_HREF,
  FAVICON,
  FOOTER_GROUPS,
  NAV,
  SITE_NAME,
  SITE_URL,
  THEME_COLOR,
} from './structure.ts';

export const siteMeta: SiteMeta = {
  name: SITE_NAME,
  url: SITE_URL,
  companyUrl: COMPANY_URL,
  favicon: FAVICON,
  themeColor: THEME_COLOR,
  appRoutes: [...APP_ROUTES],
  // Analytics are out of scope for this Feature; the shared component renders
  // nothing at all when no measurement id is given, which also keeps the
  // Content-Security-Policy free of the inline bootstrap it would otherwise
  // emit.
  gaMeasurementId: null,
};

export function chromeFor(locale: string): SiteChrome {
  const copy = copyFor(locale);
  return {
    brand: 'Competios',
    tld: '.com',
    nav: NAV.map((section) => ({ href: `/${section.slug}`, label: copy.chrome.nav[section.copyKey] })),
    cta: { href: CTA_HREF, label: copy.chrome.cta, labelShort: copy.chrome.ctaShort },
    footer: {
      tagline: copy.chrome.tagline,
      groups: FOOTER_GROUPS.map((group) => ({
        title: copy.chrome.footerGroups[group.copyKey],
        links: group.links.map((link) => ({ href: link.href, label: copy.chrome.nav[link.copyKey] })),
      })),
      owner: copy.chrome.owner,
      ecosystemHref: COMPANY_URL,
      ecosystemLabel: copy.chrome.ecosystemLabel,
    },
    a11y: {
      skipToContent: copy.chrome.a11y.skipToContent,
      brandHome: copy.chrome.a11y.brandHome,
      primaryNav: copy.chrome.a11y.primaryNav,
    },
  };
}
