/**
 * Build step: emit the route manifest and refuse a reserved-prefix collision.
 *
 *   node scripts/route-manifest.mjs
 *
 * The manifest — `{defaultLocale, locales, sections, rootEntries}` — is the
 * single place that answers "what does the landing claim in the Worker's
 * single-segment namespace". `sections` and `rootEntries` are both enumerated
 * from the build output, so adding a page or a root file wires its URL with no
 * hand-edited list anywhere.
 *
 * The reserved set is read from `src/routing/worker-route-inventory.json`, the
 * same file `web/src/worker.ts` reads, so the two can never drift apart. A
 * section OR root entry equal to one of those names fails the build and the
 * `dist/` directory is removed, because a collision that reaches production is
 * a page the Worker permanently shadows.
 *
 * Runs LAST, after `scripts/sitemap.mjs`, so the sitemap documents are already
 * present and get claimed as root entries.
 */
import { existsSync, readFileSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

import { LANGUAGES, DEFAULT_LOCALE, LOCALE_CODES } from '../src/i18n/languages.ts';
import { buildManifest, reservedCollisions } from '../src/routing/build-output.ts';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const dist = join(root, 'dist');
const manifestPath = join(root, 'src', 'routing', 'route-manifest.json');
const inventoryPath = join(root, 'src', 'routing', 'worker-route-inventory.json');

const listing = (path) =>
  readdirSync(path, { withFileTypes: true }).map((entry) => ({ name: entry.name, isDirectory: entry.isDirectory() }));

// `scripts/assemble.mjs` copies `web/public` — which contains `assets/` — into
// this same directory. `assets` is a prefix the Worker owns, so running the
// enumeration after the merge reports a reserved-prefix collision against the
// pipeline's own output: a true statement about the merged distribution, and
// entirely the wrong thing to say. Refuse explicitly rather than let that read
// as a real collision in a landing page's name.
if (existsSync(join(dist, 'assets', 'site.js'))) {
  console.error(
    `error: ${dist} has already been merged with web/public (assets/site.js is present).\n` +
      '       The route manifest enumerates the LANDING build; it must run before scripts/assemble.mjs.\n' +
      '       Run `pnpm run build` in landings/ for a clean enumeration.',
  );
  process.exit(1);
}

const manifest = buildManifest(DEFAULT_LOCALE, LOCALE_CODES, listing(dist), listing(join(dist, DEFAULT_LOCALE)));

const { reservedPrefixes } = JSON.parse(readFileSync(inventoryPath, 'utf8'));
const collisions = reservedCollisions(manifest, reservedPrefixes);

if (collisions.length > 0) {
  for (const collision of collisions) {
    console.error(`error: ${collision} collides with a path prefix the competios-com Worker owns`);
  }
  console.error(`error: reserved prefixes are ${reservedPrefixes.join(', ')} (see ${inventoryPath})`);
  rmSync(dist, { recursive: true, force: true });
  console.error(`route manifest guard failed; removed ${dist}`);
  process.exit(1);
}

// The manifest is written into src/, not dist/: the Worker imports it at build
// time, and a copy inside dist/ would itself become a publicly served root
// entry describing the site's own routing table.
//
// It is COMMITTED rather than ignored, for two reasons. The Worker's own
// typecheck resolves it in any checkout, and a change to the landing's claim
// on the Worker's namespace shows up as a reviewable diff instead of appearing
// only at deploy time. `--check` fails instead of writing, so CI can prove the
// committed file still matches what the build produces.
const serialised = `${JSON.stringify(manifest, null, 2)}\n`;
if (process.argv.includes('--check')) {
  const committed = existsSync(manifestPath) ? readFileSync(manifestPath, 'utf8') : '';
  if (committed !== serialised) {
    console.error(`error: ${manifestPath} is out of date — run \`pnpm run build\` and commit the result`);
    process.exit(1);
  }
  console.log(`route manifest: committed file matches the build output`);
  process.exit(0);
}
writeFileSync(manifestPath, serialised);

console.log(`route manifest: ${manifest.sections.length} section(s), ${manifest.rootEntries.length} root entry(ies), ${manifest.locales.length} locale(s)`);
console.log(`  sections:    ${manifest.sections.join(', ') || '—'}`);
console.log(`  rootEntries: ${manifest.rootEntries.join(', ') || '—'}`);
console.log(`  written to ${manifestPath}`);

// `LANGUAGES` is imported so the manifest and the declared locale set are read
// from the same module; a divergence would be a silently wrong manifest.
if (manifest.locales.length !== LANGUAGES.length) {
  throw new Error('route manifest locales diverged from the declared locale set');
}
