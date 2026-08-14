/**
 * Build step: every photograph a page references must be in the build AND in
 * `PHOTO_CREDITS.md`.
 *
 *   node scripts/photo-credits.mjs
 *
 * Two failures, both fatal, both from `REQ: photography-from-shortlist`:
 *
 *   missing file    a page points at an image the build does not contain, so
 *                   the site would ship a broken image
 *   missing credit  an image ships with no row naming its source, photo-page
 *                   URL, photographer and licence — a licensing risk, not a
 *                   cosmetic one
 *
 * It reads the BUILT HTML rather than a hand-kept list, so a photo dropped
 * straight into a component is caught exactly like one added through
 * `src/site/structure.ts`. `_astro/` assets are excluded: those are the
 * bundler's own output, not photography.
 *
 * A credited image no page references is only a warning — a photo can be
 * retired from a page before its row is cleaned up, and that ships nothing
 * broken.
 */
import { existsSync, readFileSync, readdirSync, statSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const dist = join(root, 'dist');
const creditsPath = join(root, 'PHOTO_CREDITS.md');

if (!existsSync(dist)) {
  console.error(`error: no build output at ${dist} — run \`astro build\` first`);
  process.exit(1);
}
if (!existsSync(creditsPath)) {
  console.error(`error: ${creditsPath} is missing; every shipped photograph needs a credit row`);
  process.exit(1);
}

const credits = readFileSync(creditsPath, 'utf8');

function documents(directory, found = []) {
  for (const entry of readdirSync(directory)) {
    const path = join(directory, entry);
    if (statSync(path).isDirectory()) documents(path, found);
    else if (path.endsWith('.html')) found.push(path);
  }
  return found;
}

/** Every `<img src>` a built page asks for, excluding the bundler's assets. */
const referenced = new Map();
for (const page of documents(dist)) {
  const html = readFileSync(page, 'utf8');
  for (const match of html.matchAll(/<img\b[^>]*\bsrc="([^"]+)"/gi)) {
    const src = match[1];
    if (!src.startsWith('/') || src.startsWith('/_astro/')) continue;
    if (!referenced.has(src)) referenced.set(src, []);
    referenced.get(src).push(page.replace(dist, ''));
  }
}

const missingFile = [];
const missingCredit = [];
for (const [src, pages] of referenced) {
  if (!existsSync(join(dist, src.replace(/^\//, '')))) missingFile.push(`${src} (referenced by ${pages[0]})`);
  if (!credits.includes(src)) missingCredit.push(`${src} (referenced by ${pages[0]})`);
}

/** Every image path PHOTO_CREDITS.md claims, so a stale row is visible. */
const credited = [...credits.matchAll(/`(\/img\/[^`]+)`/g)].map((match) => match[1]);
for (const path of credited) {
  if (!referenced.has(path)) console.warn(`photo credits: warning — ${path} is credited but no page references it`);
}

if (missingFile.length > 0 || missingCredit.length > 0) {
  console.error('\nphoto credits: FAILED\n');
  for (const entry of missingFile) console.error(`  missing from the build: ${entry}`);
  for (const entry of missingCredit) console.error(`  missing from PHOTO_CREDITS.md: ${entry}`);
  console.error('\n  Fix: add the file, or add its row naming source, photo-page URL, photographer and licence.\n');
  process.exit(1);
}

console.log(
  `photo credits: ${referenced.size} image(s) referenced by the build, every one present and credited`,
);
