/**
 * Assertions about the PUBLISHED PAGES, read out of the real `dist/`.
 *
 * These cover the mechanically checkable half of `landing-pages-and-copy`. The
 * other half — whether a sentence overclaims — is a review against
 * `spec/research/landing-copy-reconciliation-2026-08-14.md`, which no test can
 * do. What a test CAN do is pin the things that would silently regress:
 *
 *  - the page inventory, including `/for-games` being absent and unlinked;
 *  - that primary CTAs create a competition at `/events/new`;
 *  - that every page carries a working direct-email contact and no dead form;
 *  - that the Proof block claims no liveness;
 *  - that the pricing page presents the recurring Venue policy rather than a
 *    fake meter, per-event core price, or automated checkout;
 *  - that every page owns an OG card that exists in the build;
 *  - that every referenced photograph is credited.
 *
 * Run `pnpm run build` first; `pnpm run verify` does.
 */
import test from 'node:test';
import assert from 'node:assert/strict';
import { existsSync, readFileSync, readdirSync, statSync } from 'node:fs';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';

import { LOCALE_CODES } from '../src/i18n/languages.ts';
import { SECTIONS } from '../src/site/structure.ts';

const root = fileURLToPath(new URL('..', import.meta.url));
const dist = join(root, 'dist');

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
/** The published pages: everything except the OG card render routes. */
const PAGES = HTML.filter((path) => !path.includes(`${join('dist', 'og-card')}`) && !path.includes('/og-card/'));
const read = (relative) => readFileSync(join(dist, relative), 'utf8');
/** Tags stripped, entities decoded, whitespace collapsed — the visible words. */
const text = (html) =>
  html
    .replace(/<[^>]+>/g, ' ')
    .replace(/&#8217;|&rsquo;/g, '’')
    .replace(/&amp;/g, '&')
    .replace(/&nbsp;/g, ' ')
    .replace(/\s+/g, ' ');

const INVENTORY = [
  'seasons',
  'one-night',
  'online',
  'for-games',
  'pricing',
  'how-it-works',
  'about',
  'faq',
  'privacy',
  'terms',
];

test('the page inventory is published, in every locale, plus the 404 documents', () => {
  assert.ok(existsSync(join(dist, 'index.html')), 'the English home at /');
  assert.ok(existsSync(join(dist, '404.html')), 'the English 404 document');
  for (const locale of LOCALE_CODES) {
    assert.ok(existsSync(join(dist, locale, 'index.html')), `${locale} home`);
    assert.ok(existsSync(join(dist, locale, '404', 'index.html')), `${locale} 404`);
    for (const section of INVENTORY) {
      assert.ok(existsSync(join(dist, locale, section, 'index.html')), `${locale}/${section}`);
    }
  }
});

test('the declared sections and the built inventory are the same set', () => {
  assert.deepEqual([...SECTIONS.map((section) => section.slug)].sort(), [...INVENTORY].sort());
});

test('the global footer discovers the canonical tournament format explorer', () => {
  for (const path of PAGES) {
    const html = readFileSync(path, 'utf8');
    assert.ok(html.includes('href="/tournament-formats"'), `${path.replace(dist, '')} links to the format explorer`);
  }
});

/**
 * The founder resolved the Feature's Open Question 2 in favour of publishing,
 * on the condition `REQ: page-inventory` names: forward-looking only. Every
 * capability claim in this door's flow is `not built`, so the page may not put
 * one in the present tense, and the honesty is what this test guards — not the
 * page's existence, which the inventory test already covers.
 *
 * The patterns are deliberately blunt: they fire on a negated phrasing too
 * ("not something you can call today"), because a reader skimming the page
 * sees the capability and misses the negation exactly as the regex does. The
 * fix is to reword, not to loosen the pattern.
 */
test('/for-games claims no present-tense capability', () => {
  const words = text(read('en/for-games/index.html'));
  for (const pattern of [
    /\bour (SDK|API|integration)\b/i,
    /\bwe (provide|offer|expose|support)\b/i,
    /\byou can (call|integrate|embed|report)\b/i,
    /\bleaderboards? (is|are) (live|available)\b/i,
    /\bavailable today\b/i,
  ]) {
    assert.ok(!pattern.test(words), `/for-games reads as present-tense capability: ${pattern}`);
  }
  assert.match(words, /not built yet|does not exist|being built|we are building/i);
});

test('/for-games shows no code sample for an endpoint that does not exist', () => {
  const html = read('en/for-games/index.html');
  assert.ok(!/<code[\s>]/i.test(html));
  assert.ok(!/<pre[\s>]/i.test(html));
  assert.ok(!/POST \/v1\//.test(text(html)));
});

/**
 * Self-service create is live at `/events/new`. Primary CTAs must use that
 * path (`REQ: create-competition-cta`). Imperatives that imply a *different*
 * broken promise (free trial / four minutes) stay banned.
 */
const BANNED_CTA = [
  /start free/i,
  /sign up/i,
  /get started/i,
  /try it free/i,
  /in about four minutes/i,
];

test('primary CTAs create a competition at /events/new', () => {
  const findings = [];
  for (const path of PAGES) {
    if (path.endsWith('404.html') || path.includes(`${join('404', 'index.html')}`)) continue;
    if (path.includes(`${join('privacy', 'index.html')}`) || path.includes(`${join('terms', 'index.html')}`)) continue;
    const html = readFileSync(path, 'utf8');
    const words = text(html);
    for (const pattern of BANNED_CTA) {
      const match = pattern.exec(words);
      if (match) findings.push(`${path.replace(dist, '')}: ${match[0]}`);
    }
    assert.match(html, /href="\/events\/new"/, `${path.replace(dist, '')} links to create`);
    assert.match(words, /create competition/i, `${path.replace(dist, '')} names create`);
  }
  assert.deepEqual(findings, []);
});

test('every commercial page carries a direct email contact and no dead form', () => {
  for (const path of PAGES) {
    if (path.endsWith('404.html') || path.includes(`${join('404', 'index.html')}`)) continue;
    if (path.includes(`${join('privacy', 'index.html')}`) || path.includes(`${join('terms', 'index.html')}`)) continue;
    const html = readFileSync(path, 'utf8');
    assert.match(html, /href="mailto:alex@sneat\.co\?subject=/, `${path.replace(dist, '')} links directly to email`);
    assert.ok(!/<form\b/i.test(html), `${path.replace(dist, '')} renders no undeployed contact form`);
    assert.ok(html.includes('id="waitlist"'), `${path.replace(dist, '')} anchors the contact band`);
  }
});

test('the landing contact band submits no personal data to the site', () => {
  const html = read('index.html');
  assert.ok(!/<form\b/i.test(html));
  assert.ok(!/<input\b/i.test(html));
  assert.match(text(html), /not added to a mailing list/i);
});

test('every primary call to action resolves to create, home, or direct email', () => {
  for (const path of PAGES) {
    const html = readFileSync(path, 'utf8');
    for (const match of html.matchAll(/<a\b[^>]*class="[^"]*btn-primary[^"]*"[^>]*href="([^"]+)"/g)) {
      const href = match[1];
      const ok =
        href === '/events/new' ||
        href === '/events' ||
        href === '#waitlist' ||
        href.endsWith('/#waitlist') ||
        href === '/' ||
        /^\/[a-z]{2}$/.test(href) ||
        href.startsWith('mailto:alex@sneat.co?subject=');
      assert.ok(ok, `${path.replace(dist, '')}: primary CTA points at ${href}`);
    }
  }
});

test('the Proof block claims no liveness while none is verified', () => {
  const words = text(read('index.html'));
  assert.ok(!/running now/i.test(words));
  assert.ok(!/live now/i.test(words));
  assert.ok(!/accepting applications/i.test(words));
  assert.match(words, /not running yet/i, 'the Creators Cup is described as not running');
  assert.ok(!read('index.html').includes('live-chip'), 'no live-status chip is rendered');
});

test('the pricing page publishes the bounded Venue subscription without fake checkout or usage metering', () => {
  const words = text(read('en/pricing/index.html'));
  for (const pattern of [/your usage/i, /usage dashboard/i, /billing dashboard/i, /current usage/i, /you have used/i, /monthly active participants/i]) {
    assert.ok(!pattern.test(words), `pricing implies a meter: ${pattern}`);
  }
  assert.match(words, /manual invoice/i);
  assert.match(words, /no online checkout/i);
  assert.match(words, /€0/);
  assert.match(words, /€9/);
  assert.match(words, /€99/);
  assert.match(words, /€199/);
  assert.match(words, /€399/);
  assert.match(words, /€599/);
  assert.match(words, /€999/);
  assert.match(words, /same Venue plan/i);
  assert.match(words, /unlimited supported events/i);
  assert.match(words, /up to 100 participants in each event/i);
  assert.match(words, /101–1,000 participants/i);
  assert.match(words, /more than 1,000,000 participants/i);
  assert.match(words, /does not require a Venue subscription/i);
  assert.match(words, /pricing policy, not a claim/i);
  assert.match(words, /5% when Competios handles payment/i);
  assert.match(words, /€1 per paid participant/i);
  assert.match(words, /does not collect registration payments today/i);
  assert.doesNotMatch(words, /€100|€250|€1,000|from €750/i);
  assert.match(words, /board-game store/i);
  assert.match(words, /paid subscriptions begin only after/i);
  assert.match(words, /readiness gate/i);
});

test('the homepage bounds GameBoard.live as a not-yet-integrated companion', () => {
  const html = read('index.html');
  const words = text(html);
  assert.ok(html.includes('href="https://gameboard.live"'));
  assert.match(words, /Competios owns the competition/i);
  assert.match(words, /GameBoard\.live owns the live game/i);
  assert.match(words, /strongest live surface today is basketball/i);
  assert.match(words, /chess clock and PGN tools/i);
  assert.match(words, /do not exchange results automatically today/i);
});

test('the shipped strengths the reconciliation found unclaimed all appear', () => {
  const words = PAGES.map((path) => text(readFileSync(path, 'utf8'))).join(' ');
  assert.match(words, /immutable/i, 'immutable results');
  assert.match(words, /adjudication/i, 'recorded adjudication');
  assert.match(words, /idempotency/i, 'idempotency-safe retries');
  assert.match(words, /version-fenced/i, 'version-fenced concurrent writes');
  assert.match(words, /no account/i, 'the public page needs no account');
});

test('every published page points at an OG card that exists in the build', () => {
  for (const path of PAGES) {
    const html = readFileSync(path, 'utf8');
    const card = /<meta property="og:image" content="([^"]+)"/.exec(html)?.[1];
    assert.ok(card, `${path.replace(dist, '')} has an og:image`);
    const file = card.replace(/^https?:\/\/[^/]+/, '').replace(/^\//, '');
    assert.ok(existsSync(join(dist, file)), `${path.replace(dist, '')} → ${card} exists`);
  }
});

test('each inventory page owns its own card rather than falling back to one', () => {
  const slugFor = (relative) => /<meta property="og:image" content="[^"]*\/og\/([^"]+)\.jpg"/.exec(read(relative))?.[1];
  assert.equal(slugFor('index.html'), 'home');
  assert.equal(slugFor('404.html'), 'not-found');
  for (const section of INVENTORY) {
    assert.equal(slugFor(`en/${section}/index.html`), section, `${section} card`);
  }
});

test('every photograph a page references is present and credited', () => {
  const credits = readFileSync(join(root, 'PHOTO_CREDITS.md'), 'utf8');
  const referenced = new Set();
  for (const path of PAGES) {
    for (const match of readFileSync(path, 'utf8').matchAll(/<img\b[^>]*\bsrc="([^"]+)"/g)) {
      if (match[1].startsWith('/') && !match[1].startsWith('/_astro/')) referenced.add(match[1]);
    }
  }
  assert.ok(referenced.size >= 9, 'the pages reference the photography');
  for (const src of referenced) {
    assert.ok(existsSync(join(dist, src.replace(/^\//, ''))), `${src} is in the build`);
    assert.ok(credits.includes(src), `${src} has a row in PHOTO_CREDITS.md`);
  }
});

test('every photograph carries an alt text and intrinsic dimensions', () => {
  const findings = [];
  for (const path of PAGES) {
    for (const match of readFileSync(path, 'utf8').matchAll(/<img\b([^>]*)>/g)) {
      const attributes = match[1];
      if (!/\balt="[^"]{5,}"/.test(attributes)) findings.push(`${path.replace(dist, '')}: ${attributes.trim()}`);
      if (!/\bwidth="\d+"/.test(attributes) || !/\bheight="\d+"/.test(attributes)) {
        findings.push(`${path.replace(dist, '')}: no intrinsic size`);
      }
    }
  }
  assert.deepEqual(findings, []);
});

test('the door grid leads with /seasons, per the founder decision', () => {
  const html = read('index.html');
  const doors = [...html.matchAll(/<a class="door[^"]*" href="([^"]+)"/g)].map((match) => match[1]);
  assert.deepEqual(doors, ['/en/seasons', '/en/one-night', '/en/online', '/en/for-games']);
});

test('/seasons keeps its season material in the development half only', () => {
  const html = read('en/seasons/index.html');
  const soon = /<div class="half half-soon">([\s\S]*?)<\/div>\s*<\/div>\s*<\/div>/.exec(html)?.[1] ?? '';
  const words = text(html);
  const soonWords = text(soon);
  for (const term of ['promotion', 'home and away', 'playoff']) {
    const total = [...words.matchAll(new RegExp(term, 'gi'))].length;
    const inSoon = [...soonWords.matchAll(new RegExp(term, 'gi'))].length;
    assert.equal(total, inSoon, `"${term}" appears outside the in-development half`);
  }
});
