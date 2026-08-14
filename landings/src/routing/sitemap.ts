/**
 * The sitemap, built from the declared `indexed` flags.
 *
 * A locale declared `indexed: false` is excluded entirely — no `<url>` of its
 * own and no `hreflang` alternate pointing at it — while staying fully
 * reachable by direct URL and from the language switcher. That is the delivery
 * half of REQ: locale-indexing-flag; the `noindex` meta is the other half.
 *
 * The documents are emitted even when NO locale is indexed. `sitemap-index.xml`
 * and `sitemap-0.xml` are root entries the Worker serves, and a root entry that
 * exists only sometimes is a root entry that 404s the day someone links it. An
 * empty `<urlset>` is valid and says exactly the true thing: nothing here is
 * offered for indexing yet.
 */
import type { LandingLang } from '../i18n/languages.ts';

export interface SitemapEntry {
  /** Absolute URL of the page. */
  loc: string;
  /** hreflang cluster for this route, indexed locales only, plus x-default. */
  alternates: { hreflang: string; href: string }[];
}

function escapeXml(value: string): string {
  return value.replace(/[&<>"']/g, (character) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&apos;' })[character]!);
}

/**
 * Every route the site publishes, as `/`-rooted slashless paths: each locale's
 * home plus each section under that locale.
 *
 * The default locale's home is the bare root and its `/en` twin is not a
 * separate route — the Worker 308s it — so it is never listed.
 */
export function routesFor(locale: string, defaultLocale: string, sections: readonly string[]): string[] {
  const home = locale === defaultLocale ? '/' : `/${locale}`;
  return [home, ...sections.map((section) => `/${locale}/${section}`)];
}

export function sitemapEntries(
  site: string,
  languages: readonly LandingLang[],
  sections: readonly string[],
  defaultLocale: string,
): SitemapEntry[] {
  const indexed = languages.filter((lang) => lang.indexed);
  const defaultIsIndexed = indexed.some((lang) => lang.code === defaultLocale);
  const absolute = (path: string) => new URL(path, site).href;
  const entries: SitemapEntry[] = [];

  for (const lang of indexed) {
    for (const path of routesFor(lang.code, defaultLocale, sections)) {
      // The locale-independent route, so the cluster lines the same page up
      // across locales.
      const route = path === '/' ? '/' : path.slice(`/${lang.code}`.length) || '/';
      const alternates = indexed.map((other) => ({
        hreflang: other.tag,
        href: absolute(routeFor(other.code, defaultLocale, route)),
      }));
      if (defaultIsIndexed) {
        alternates.push({ hreflang: 'x-default', href: absolute(routeFor(defaultLocale, defaultLocale, route)) });
      }
      entries.push({ loc: absolute(path), alternates });
    }
  }
  return entries;
}

function routeFor(locale: string, defaultLocale: string, route: string): string {
  if (route === '/') return locale === defaultLocale ? '/' : `/${locale}`;
  return `/${locale}${route}`;
}

export function renderUrlset(entries: readonly SitemapEntry[]): string {
  const urls = entries
    .map((entry) => {
      const links = entry.alternates
        .map((alternate) => `    <xhtml:link rel="alternate" hreflang="${escapeXml(alternate.hreflang)}" href="${escapeXml(alternate.href)}"/>`)
        .join('\n');
      return `  <url>\n    <loc>${escapeXml(entry.loc)}</loc>\n${links}${links ? '\n' : ''}  </url>`;
    })
    .join('\n');
  return `<?xml version="1.0" encoding="UTF-8"?>\n<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9" xmlns:xhtml="http://www.w3.org/1999/xhtml">\n${urls}${urls ? '\n' : ''}</urlset>\n`;
}

export function renderSitemapIndex(site: string, files: readonly string[]): string {
  const items = files.map((file) => `  <sitemap>\n    <loc>${escapeXml(new URL(file, site).href)}</loc>\n  </sitemap>`).join('\n');
  return `<?xml version="1.0" encoding="UTF-8"?>\n<sitemapindex xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">\n${items}${items ? '\n' : ''}</sitemapindex>\n`;
}
