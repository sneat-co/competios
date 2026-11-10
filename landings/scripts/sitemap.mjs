/**
 * Build step: write `dist/sitemap-0.xml` and `dist/sitemap-index.xml`.
 *
 *   node scripts/sitemap.mjs
 *
 * Runs after `astro build` and BEFORE `scripts/route-manifest.mjs`, so the two
 * sitemap documents are already at the dist root when the manifest enumerates
 * root entries. That is what makes them reachable: they are single-segment
 * paths, and a single-segment path the manifest does not claim falls through
 * to the Worker's alias catch-all and 404s.
 */
import { readdirSync, writeFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

import { LANGUAGES, DEFAULT_LOCALE } from '../src/i18n/languages.ts';
import { sectionsFrom } from '../src/routing/build-output.ts';
import { renderSitemapIndex, renderUrlset, sitemapEntries } from '../src/routing/sitemap.ts';
import { PUBLIC_NESTED_ROUTES, SITE_URL } from '../src/site/structure.ts';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const dist = join(root, 'dist');

const sections = sectionsFrom(
  readdirSync(join(dist, DEFAULT_LOCALE), { withFileTypes: true }).map((entry) => ({
    name: entry.name,
    isDirectory: entry.isDirectory(),
  })),
);

const entries = sitemapEntries(SITE_URL, LANGUAGES, [...sections, ...PUBLIC_NESTED_ROUTES], DEFAULT_LOCALE);
writeFileSync(join(dist, 'sitemap-0.xml'), renderUrlset(entries));
writeFileSync(join(dist, 'sitemap-index.xml'), renderSitemapIndex(SITE_URL, ['/sitemap-0.xml']));

const indexed = LANGUAGES.filter((lang) => lang.indexed).map((lang) => lang.code);
console.log(
  `sitemap: ${entries.length} url(s) from ${indexed.length} indexed locale(s)` +
    `${indexed.length ? ` (${indexed.join(', ')})` : ' — every locale is declared indexed: false, so the sitemap is intentionally empty'}`,
);
