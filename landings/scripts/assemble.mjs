/**
 * Merge `web/public` into `landings/dist/` to produce the single distribution
 * the `competios-com` Worker serves as its `assets.directory`.
 *
 *   node scripts/assemble.mjs [publicDir] [distDir]
 *
 * The fleet's `@sneat/astro/scripts/assemble-app.mjs` is adapted rather than
 * reused: it merges an Angular SPA build and preserves that build's
 * `index.html` as an application shell. `web/` has no SPA — its `index.html`
 * does not exist and its Worker code is code, not static output — so the only
 * thing to move is `web/public`, and the landing keeps `dist/index.html`
 * unconditionally.
 *
 * Runs AFTER `landings` has built (which includes the route manifest) and
 * AFTER `web` has bundled its client. The manifest is emitted first on
 * purpose: `assets` is one of the prefixes the Worker owns, so `assets/`
 * arriving at the dist root here must NOT be enumerated as a landing root
 * entry — the Worker's own `/assets/*` branch serves it, not the manifest's
 * root-entry rule.
 *
 * The size-budget entry point is asserted rather than assumed: a merge that
 * dropped or shadowed `assets/site.js` would leave the budget check measuring
 * nothing, which is the one failure the budget exists to catch.
 */
import { access, cp, readdir } from 'node:fs/promises';
import { dirname, join, sep } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const publicDir = process.argv[2] ?? join(root, '..', 'web', 'public');
const distDir = process.argv[3] ?? join(root, 'dist');
const ENTRY_POINT = join('assets', 'site.js');

async function exists(path) {
  try {
    await access(path);
    return true;
  } catch {
    return false;
  }
}

if (!(await exists(join(distDir, 'index.html')))) {
  throw new Error(`assemble: no landing build at ${distDir}/index.html — run \`pnpm run build\` in landings/ first`);
}
if (!(await exists(join(publicDir, ENTRY_POINT)))) {
  throw new Error(
    `assemble: no ${ENTRY_POINT} under ${publicDir} — run \`pnpm run build\` in web/ first; ` +
      'the merged distribution must keep the entry point the 30 KiB gzip budget measures',
  );
}

// The landing owns the root document. `web/public` has no `index.html` today,
// and if one ever appears it must not silently become the site's front door.
await cp(publicDir, distDir, {
  recursive: true,
  force: true,
  filter: (source) => !source.endsWith(`${sep}index.html`),
});

if (!(await exists(join(distDir, ENTRY_POINT)))) {
  throw new Error(`assemble: ${ENTRY_POINT} is missing from ${distDir} after the merge`);
}

const merged = await readdir(join(distDir, 'assets'));
console.log(`assemble: merged ${publicDir} into ${distDir} (assets/: ${merged.join(', ')})`);
