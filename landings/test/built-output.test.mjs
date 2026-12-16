/**
 * Assertions against the real `dist/`, because these are properties of the
 * BUILD OUTPUT and no amount of source review substitutes for reading what was
 * actually emitted:
 *
 *  - no inline `<style>`, `<script>` or style attribute, so the Worker's
 *    unrelaxed `style-src 'self'; script-src 'self'` policy holds;
 *  - slashless canonical URLs;
 *  - `noindex` exactly where the `indexed` flags say, and `hreflang x-default`
 *    on English in every case;
 *  - two locales identical in structure, differing only in words.
 *
 * Run `pnpm run build` first; `pnpm run verify` does.
 */
import test from 'node:test';
import assert from 'node:assert/strict';
import { existsSync, readFileSync, readdirSync, statSync } from 'node:fs';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';

import { LANGUAGES, LOCALE_CODES, DEFAULT_LOCALE } from '../src/i18n/languages.ts';

const dist = fileURLToPath(new URL('../dist', import.meta.url));

if (!existsSync(dist)) {
  throw new Error(`no build output at ${dist} — run \`pnpm run build\` before the tests (\`pnpm run verify\` does)`);
}

// `games/` is not the landing's: `web/scripts/static-routing.mjs` prerenders
// the Worker-styled hosted-game pages into the merged distribution after the
// landing build, under a prefix the landing is forbidden to emit.
const NOT_LANDING = new Set([join(dist, 'games')]);

function documents(directory = dist, found = []) {
  for (const entry of readdirSync(directory)) {
    const path = join(directory, entry);
    if (NOT_LANDING.has(path)) continue;
    if (statSync(path).isDirectory()) documents(path, found);
    else if (path.endsWith('.html')) found.push(path);
  }
  return found;
}

const HTML = documents();
const read = (relative) => readFileSync(join(dist, relative), 'utf8');

test('the build emitted every locale home, section and 404 document', () => {
  assert.ok(existsSync(join(dist, 'index.html')));
  assert.ok(existsSync(join(dist, '404.html')));
  for (const locale of LOCALE_CODES) {
    assert.ok(existsSync(join(dist, locale, 'index.html')), `${locale} home`);
    assert.ok(existsSync(join(dist, locale, 'pricing', 'index.html')), `${locale} pricing`);
    assert.ok(existsSync(join(dist, locale, '404', 'index.html')), `${locale} 404`);
  }
});

test('no document contains an inline style, an inline executable script or a style attribute', () => {
  const findings = [];
  for (const path of HTML) {
    const html = readFileSync(path, 'utf8');
    if (/<style[\s>]/i.test(html)) findings.push(`${path}: inline <style>`);
    for (const match of html.matchAll(/<script\b([^>]*)>/gi)) {
      if (match[1].trim() === 'type="application/ld+json"') {
        const data = html.slice(match.index + match[0].length).split('</script>')[0];
        assert.equal(JSON.parse(data)['@context'], 'https://schema.org');
        continue;
      }
      if (!/\bsrc\s*=/i.test(match[1])) findings.push(`${path}: inline <script${match[1]}>`);
    }
    if (/\sstyle\s*=\s*["']/i.test(html)) findings.push(`${path}: style attribute`);
  }
  assert.deepEqual(findings, []);
});

test('stylesheets and scripts are external files under /_astro/', () => {
  const home = read('index.html');
  assert.match(home, /<link rel="stylesheet" href="\/_astro\/[^"]+\.css">/);
  for (const match of home.matchAll(/<script\b[^>]*\bsrc="([^"]+)"/gi)) {
    assert.match(match[1], /^\/_astro\//);
  }
});

test('canonical URLs carry no trailing slash, except the root itself', () => {
  const canonical = (html) => /<link rel="canonical" href="([^"]+)">/.exec(html)?.[1];
  assert.equal(canonical(read('index.html')), 'https://competios.com/');
  assert.equal(canonical(read('es/index.html')), 'https://competios.com/es');
  assert.equal(canonical(read('uk/pricing/index.html')), 'https://competios.com/uk/pricing');
});

test('every English page carries hreflang x-default', () => {
  for (const relative of ['index.html', 'en/pricing/index.html', '404.html']) {
    assert.match(read(relative), /<link rel="alternate" hreflang="x-default" href="[^"]+">/);
  }
});

test('the hreflang cluster lists every declared locale', () => {
  const html = read('index.html');
  for (const language of LANGUAGES) {
    assert.match(html, new RegExp(`hreflang="${language.tag}"`), `${language.code} alternate`);
  }
});

test('a locale declared indexed:false serves noindex on every one of its pages', () => {
  for (const language of LANGUAGES.filter((entry) => !entry.indexed)) {
    for (const relative of [
      language.code === DEFAULT_LOCALE ? 'index.html' : `${language.code}/index.html`,
      `${language.code}/pricing/index.html`,
    ]) {
      assert.match(read(relative), /<meta name="robots" content="noindex, nofollow">/, relative);
    }
  }
});

test('a locale declared indexed:false is still reachable by URL and from the switcher', () => {
  const home = read('index.html');
  for (const language of LANGUAGES.filter((entry) => entry.code !== DEFAULT_LOCALE)) {
    assert.ok(existsSync(join(dist, language.code, 'index.html')), `${language.code} document exists`);
    assert.match(home, new RegExp(`href="/${language.code}"`), `${language.code} in the language switcher`);
  }
});

test('404 documents are noindex regardless of the locale flag', () => {
  assert.match(read('404.html'), /<meta name="robots" content="noindex, nofollow">/);
  assert.match(read('uk/404/index.html'), /<meta name="robots" content="noindex, nofollow">/);
});

/**
 * A structural signature: the element sequence plus every `href`/`src` with
 * its locale prefix stripped. Text nodes are ignored on purpose — words are
 * exactly what a locale is allowed to change. Attributes other than href/src
 * are ignored too, since `lang`, `og:locale` and the alternate list legitimately
 * differ per locale.
 */
function structure(html) {
  const signature = [];
  const prefix = new RegExp(`^/(${LOCALE_CODES.join('|')})(?=/|$)`);
  const normalise = (value) => {
    const path = value.startsWith('https://competios.com') ? value.slice('https://competios.com'.length) : value;
    if (!path.startsWith('/')) return path;
    return path.replace(prefix, '') || '/';
  };
  for (const match of html.matchAll(/<(\/?)([a-zA-Z][a-zA-Z0-9-]*)\b([^>]*)>/g)) {
    const [, closing, tag, attributes] = match;
    if (closing) {
      signature.push(`/${tag}`);
      continue;
    }
    const href = /\bhref="([^"]*)"/.exec(attributes)?.[1];
    const src = /\bsrc="([^"]*)"/.exec(attributes)?.[1];
    signature.push(
      `${tag}${href === undefined ? '' : ` href=${normalise(href)}`}${src === undefined ? '' : ` src=${normalise(src)}`}`,
    );
  }
  return signature;
}

test('two locales render the identical structure, differing only in words', () => {
  assert.deepEqual(structure(read('es/pricing/index.html')), structure(read('uk/pricing/index.html')));
  assert.deepEqual(structure(read('es/index.html')), structure(read('ru/index.html')));
});

test('the English home at / and its /en twin share one body', () => {
  const body = (html) => /<main id="main" class="container">([\s\S]*?)<\/main>/.exec(html)?.[1];
  assert.ok(body(read('index.html')));
  assert.equal(body(read('index.html')), body(read('en/index.html')));
});

test('robots.txt, the sitemaps and the icons are at the dist root', () => {
  for (const entry of ['robots.txt', 'sitemap-index.xml', 'sitemap-0.xml', 'manifest.webmanifest', 'favicon.ico', 'favicon.svg']) {
    assert.ok(existsSync(join(dist, entry)), entry);
  }
});

test('the emitted route manifest matches the build output', () => {
  const manifest = JSON.parse(readFileSync(fileURLToPath(new URL('../src/routing/route-manifest.json', import.meta.url)), 'utf8'));
  assert.deepEqual(manifest.locales, [...LOCALE_CODES]);
  assert.equal(manifest.defaultLocale, DEFAULT_LOCALE);
  assert.ok(manifest.sections.includes('pricing'));
  for (const entry of ['robots.txt', 'sitemap-index.xml', 'sitemap-0.xml', 'favicon.ico', 'favicon.svg', 'manifest.webmanifest', '_astro', '404.html']) {
    assert.ok(manifest.rootEntries.includes(entry), `${entry} claimed as a root entry`);
  }
  assert.ok(!manifest.rootEntries.includes('index.html'), 'the root document is / itself, not a root entry');
  for (const locale of LOCALE_CODES) assert.ok(!manifest.rootEntries.includes(locale), `${locale} is a locale, not a root entry`);
});
