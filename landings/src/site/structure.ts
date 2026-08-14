/**
 * Everything about the site that is NOT words.
 *
 * Slugs, routes, nav and footer ordering, image references and identity values
 * live here exactly once and are shared by all eight locales. A locale overlay
 * may only ever replace text; it can never move a link, rename a slug, reorder
 * a menu or point at a different image. That is what makes the structural
 * comparison in the fallback AC — element tree, hrefs after stripping the
 * locale prefix, image references, sibling order — hold by construction rather
 * than by review.
 */

/** A landing page that owns a name in the single-segment namespace. */
export interface Section {
  /** URL slug under the locale prefix: `/en/<slug>`. */
  slug: string;
  /** Key into the `nav` copy table. */
  copyKey: 'pricing';
}

export const SITE_URL = 'https://competios.com';
export const SITE_NAME = 'Competios.com';
export const COMPANY_URL = 'https://sneat.co';
export const THEME_COLOR = '#0b0f1a';
export const FAVICON = '/favicon.svg';

/**
 * The landing's own pages. Adding an entry here (and its `.astro` file) is the
 * only hand-edit a new section needs: the route manifest enumerates the built
 * output, so the bare-URL redirect wires itself.
 */
export const SECTIONS: readonly Section[] = [{ slug: 'pricing', copyKey: 'pricing' }];

/** Header navigation, in render order. */
export const NAV: readonly Section[] = SECTIONS;

/** Footer link columns, in render order. Structure only — titles are words. */
export const FOOTER_GROUPS: readonly { copyKey: 'site'; links: readonly { href: string; copyKey: 'home' | 'pricing' }[] }[] = [
  {
    copyKey: 'site',
    links: [
      { href: '/', copyKey: 'home' },
      { href: '/pricing', copyKey: 'pricing' },
    ],
  },
];

/**
 * Paths served by the Worker rather than the landing, so the per-locale href
 * resolver must leave them alone instead of prefixing them with a locale.
 */
export const APP_ROUTES: readonly string[] = ['/competitions', '/games'];

/** The header call to action points at the Worker's competition catalogue. */
export const CTA_HREF = '/competitions';
