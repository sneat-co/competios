/**
 * The overlay/fallback and strictness-gate rules, exercised against fixtures.
 *
 * Fixtures rather than the shipped locales: the interesting cases — a strict
 * locale WITH a gap, an indexed locale below full coverage — cannot exist in
 * the shipped configuration, which is exactly the point of shipping it that
 * way. The last test pins the shipped configuration itself.
 */
import test from 'node:test';
import assert from 'node:assert/strict';

import { coverageFor, flatten, mergeCopy } from '../src/i18n/coverage.ts';
import { evaluateCoverage } from '../src/i18n/gate.ts';
import { LANGUAGES, DEFAULT_LOCALE } from '../src/i18n/languages.ts';
import { OVERLAYS } from '../src/i18n/overlays.ts';
import { en } from '../src/i18n/strings/en.ts';

const SOURCE = {
  title: 'Make every match matter.',
  nav: { home: 'Home', pricing: 'Pricing' },
};

const lang = (code, overrides = {}) => ({
  code,
  label: code,
  short: code.toUpperCase(),
  tag: code,
  ogLocale: `${code}_${code.toUpperCase()}`,
  strict: false,
  indexed: false,
  ...overrides,
});

test('flatten reduces a nested tree to dotted paths', () => {
  assert.deepEqual(flatten(SOURCE), {
    title: 'Make every match matter.',
    'nav.home': 'Home',
    'nav.pricing': 'Pricing',
  });
});

test('an overlay translating some keys renders the rest in English', () => {
  const merged = mergeCopy(SOURCE, { nav: { home: 'Inicio' } });
  assert.equal(merged.nav.home, 'Inicio');
  assert.equal(merged.nav.pricing, 'Pricing');
  assert.equal(merged.title, 'Make every match matter.');
});

test('a blank overlay value falls back rather than rendering an empty slot', () => {
  const merged = mergeCopy(SOURCE, { title: '   ' });
  assert.equal(merged.title, 'Make every match matter.');
});

test('an overlay cannot add structure the source does not declare', () => {
  const merged = mergeCopy(SOURCE, { nav: { about: 'About' }, extra: 'x' });
  assert.deepEqual(Object.keys(merged).sort(), ['nav', 'title']);
  assert.deepEqual(Object.keys(merged.nav).sort(), ['home', 'pricing']);
});

test('coverage names the missing keys and the unknown ones', () => {
  const report = coverageFor('es', SOURCE, { nav: { home: 'Inicio', about: 'Acerca' } });
  assert.deepEqual(report.missing, ['nav.pricing', 'title']);
  assert.deepEqual(report.unknown, ['nav.about']);
  assert.equal(report.total, 3);
  assert.equal(report.translated, 1);
  assert.equal(report.percent, 33.3);
});

test('a strict locale missing a key fails the gate, naming locale and keys', () => {
  const { failures } = evaluateCoverage(
    [lang('en', { strict: true, indexed: true }), lang('es', { strict: true })],
    SOURCE,
    { en: {}, es: { nav: { home: 'Inicio' } } },
    'en',
  );
  assert.equal(failures.length, 1);
  assert.match(failures[0], /locale "es"/);
  assert.match(failures[0], /nav\.pricing/);
  assert.match(failures[0], /title/);
});

test('the same locale non-strict succeeds and reports the gap', () => {
  const { failures, warnings, reports } = evaluateCoverage(
    [lang('en', { strict: true }), lang('es')],
    SOURCE,
    { en: {}, es: { nav: { home: 'Inicio' } } },
    'en',
  );
  assert.deepEqual(failures, []);
  assert.ok(warnings.some((warning) => /locale "es" falls back to English for 2 of 3/.test(warning)));
  assert.equal(reports.find((report) => report.locale === 'es').percent, 33.3);
});

test('the default locale is complete by definition, never measured as a gap', () => {
  const { reports, failures } = evaluateCoverage([lang('en', { strict: true })], SOURCE, { en: {} }, 'en');
  assert.deepEqual(failures, []);
  assert.equal(reports[0].percent, 100);
  assert.deepEqual(reports[0].missing, []);
});

test('an indexed locale below full coverage warns but still builds', () => {
  const { failures, warnings } = evaluateCoverage(
    [lang('en', { strict: true }), lang('es', { indexed: true })],
    SOURCE,
    { en: {}, es: { title: 'Que cada partido cuente.' } },
    'en',
  );
  assert.deepEqual(failures, []);
  assert.ok(warnings.some((warning) => /locale "es" is declared indexed at 33.3% coverage/.test(warning)));
});

test('a locale declared with no overlay entry fails the gate', () => {
  const { failures } = evaluateCoverage([lang('en'), lang('es')], SOURCE, { en: {} }, 'en');
  assert.ok(failures.some((failure) => /locale "es" is declared but has no overlay entry/.test(failure)));
});

test('an overlay for an undeclared locale fails the gate', () => {
  const { failures } = evaluateCoverage([lang('en')], SOURCE, { en: {}, zz: {} }, 'en');
  assert.ok(failures.some((failure) => /overlay "zz" is not a declared locale/.test(failure)));
});

test('the shipped configuration builds: eight locales, no strict non-English locale', () => {
  const { failures } = evaluateCoverage(LANGUAGES, en, OVERLAYS, DEFAULT_LOCALE);
  assert.deepEqual(failures, []);
  assert.equal(LANGUAGES.length, 8);
  for (const language of LANGUAGES) {
    if (language.code === DEFAULT_LOCALE) continue;
    assert.equal(language.strict, false, `${language.code} must ship non-strict: no translations exist yet`);
  }
});

test('no locale is indexed yet, English included, so no placeholder page can be crawled', () => {
  assert.deepEqual(
    LANGUAGES.filter((language) => language.indexed).map((language) => language.code),
    [],
  );
});
