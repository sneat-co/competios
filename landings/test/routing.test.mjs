/**
 * The route manifest's three sets, the reserved-prefix guard, and the sitemap's
 * `indexed` filter.
 */
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

import { buildManifest, reservedCollisions, rootEntriesFrom, sectionsFrom } from '../src/routing/build-output.ts';
import { renderSitemapIndex, renderUrlset, routesFor, sitemapEntries } from '../src/routing/sitemap.ts';
import { APP_ROUTES, FOOTER_GROUPS } from '../src/site/structure.ts';

const dir = (name) => ({ name, isDirectory: true });
const file = (name) => ({ name, isDirectory: false });

const LOCALES = ['en', 'ru', 'es', 'pt', 'de', 'fr', 'uk', 'tr'];

const ROOT_LISTING = [
  ...LOCALES.map(dir),
  dir('_astro'),
  dir('og'),
  file('index.html'),
  file('404.html'),
  file('robots.txt'),
  file('sitemap-index.xml'),
  file('sitemap-0.xml'),
  file('manifest.webmanifest'),
  file('favicon.ico'),
  file('favicon.svg'),
];

const EN_LISTING = [dir('pricing'), dir('about'), dir('404'), file('index.html')];

const { reservedPrefixes } = JSON.parse(readFileSync(new URL('../src/routing/worker-route-inventory.json', import.meta.url), 'utf8'));

test('sections are the route names under the default locale, not the built top level', () => {
  assert.deepEqual(sectionsFrom(EN_LISTING), ['about', 'pricing']);
});

test('the 404 document is not a section — it is selected, never redirected to', () => {
  assert.ok(!sectionsFrom(EN_LISTING).includes('404'));
});

test('root entries are everything at the root that is neither a locale nor the root document', () => {
  assert.deepEqual(rootEntriesFrom(ROOT_LISTING, LOCALES), [
    '404.html',
    '_astro',
    'favicon.ico',
    'favicon.svg',
    'manifest.webmanifest',
    'og',
    'robots.txt',
    'sitemap-0.xml',
    'sitemap-index.xml',
  ]);
});

test('a new root file is claimed with no hand-edit to any list', () => {
  const before = rootEntriesFrom(ROOT_LISTING, LOCALES);
  const after = rootEntriesFrom([...ROOT_LISTING, file('humans.txt')], LOCALES);
  assert.ok(!before.includes('humans.txt'));
  assert.ok(after.includes('humans.txt'));
});

test('a new page under the default locale is claimed with no hand-edit to any list', () => {
  assert.ok(sectionsFrom([...EN_LISTING, dir('faq')]).includes('faq'));
});

test('the manifest carries all three sets plus the default locale', () => {
  const manifest = buildManifest('en', LOCALES, ROOT_LISTING, EN_LISTING);
  assert.deepEqual(Object.keys(manifest).sort(), ['defaultLocale', 'locales', 'rootEntries', 'sections']);
  assert.equal(manifest.defaultLocale, 'en');
  assert.deepEqual(manifest.locales, LOCALES);
});

test('the shipped build has no reserved-prefix collision', () => {
  const manifest = buildManifest('en', LOCALES, ROOT_LISTING, EN_LISTING);
  assert.deepEqual(reservedCollisions(manifest, reservedPrefixes), []);
});

for (const reserved of ['games', 'series', 'competitions', 'events', 'api', 'assets', 'tournament-formats']) {
  test(`a section named ${reserved} is refused`, () => {
    const manifest = buildManifest('en', LOCALES, ROOT_LISTING, [...EN_LISTING, dir(reserved)]);
    assert.deepEqual(reservedCollisions(manifest, reservedPrefixes), [`section "${reserved}"`]);
  });

  test(`a root entry named ${reserved} is refused`, () => {
    const manifest = buildManifest('en', LOCALES, [...ROOT_LISTING, dir(reserved)], EN_LISTING);
    assert.deepEqual(reservedCollisions(manifest, reservedPrefixes), [`root entry "${reserved}"`]);
  });
}

test('the reserved set is exactly the Worker prefixes the inventory declares', () => {
  assert.deepEqual([...reservedPrefixes].sort(), ['api', 'assets', 'competitions', 'events', 'games', 'series', 'tournament-formats']);
});

test('the format explorer is a canonical application route discoverable from the Explore footer', () => {
  assert.ok(APP_ROUTES.includes('/tournament-formats'));
  const explore = FOOTER_GROUPS.find((group) => group.copyKey === 'explore');
  assert.ok(explore?.links.some((link) => link.href === '/tournament-formats' && link.copyKey === 'tournamentFormats'));
});

const lang = (code, indexed) => ({ code, label: code, short: code.toUpperCase(), tag: code, ogLocale: `${code}_X`, strict: false, indexed });

test('the default locale home is the bare root, never a /en twin', () => {
  assert.deepEqual(routesFor('en', 'en', ['pricing']), ['/', '/en/pricing']);
  assert.deepEqual(routesFor('es', 'en', ['pricing']), ['/es', '/es/pricing']);
});

test('a locale declared indexed:false contributes no url and no alternate', () => {
  const entries = sitemapEntries('https://competios.com', [lang('en', true), lang('es', false)], ['pricing'], 'en');
  assert.deepEqual(entries.map((entry) => entry.loc), ['https://competios.com/', 'https://competios.com/en/pricing']);
  for (const entry of entries) {
    assert.ok(!entry.alternates.some((alternate) => alternate.href.includes('/es')));
  }
});

test('a locale declared indexed:true is listed with its pages', () => {
  const entries = sitemapEntries('https://competios.com', [lang('en', true), lang('uk', true)], ['pricing'], 'en');
  assert.deepEqual(entries.map((entry) => entry.loc), [
    'https://competios.com/',
    'https://competios.com/en/pricing',
    'https://competios.com/uk',
    'https://competios.com/uk/pricing',
  ]);
});

test('the sitemap documents are still emitted when nothing is indexed', () => {
  const xml = renderUrlset(sitemapEntries('https://competios.com', [lang('en', false)], ['pricing'], 'en'));
  assert.match(xml, /<urlset[^>]*>/);
  assert.ok(!xml.includes('<url>'));
  assert.match(renderSitemapIndex('https://competios.com', ['/sitemap-0.xml']), /sitemap-0\.xml/);
});
