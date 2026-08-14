/**
 * Regenerate the Open Graph cards into `public/og/`.
 *
 *   pnpm run build && pnpm run og:make
 *
 * A thin wrapper over `@sneat/astro`'s make-og.mjs that explains its two peer
 * dependencies instead of failing with a bare module-not-found.
 *
 * `playwright` and `sharp` are deliberately NOT committed devDependencies.
 * Card generation happens when a page's words change — occasionally, on a
 * laptop — while `landings/pnpm-lock.yaml` is installed on every `web` CI run,
 * because the Worker's build builds the landing. Committing a browser
 * automation stack and a native image toolchain there would make every Worker
 * CI run pay for a tool CI never uses. The cards are committed instead, and the
 * build only CHECKS them (`check-og.mjs`), which needs neither package.
 */
import { spawnSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';

const missing = [];
for (const dependency of ['playwright', 'sharp']) {
  try {
    await import(dependency);
  } catch {
    missing.push(dependency);
  }
}

if (missing.length > 0) {
  console.error(`og:make needs ${missing.join(' and ')}, which this package does not commit.\n`);
  console.error('  pnpm add -D playwright sharp   # then, for playwright:');
  console.error('  npx playwright install chromium\n');
  console.error('Regenerate the cards, then drop them again so the lockfile CI installs stays lean:\n');
  console.error('  pnpm run build && pnpm run og:make');
  console.error('  pnpm remove playwright sharp\n');
  process.exit(1);
}

const makeOg = fileURLToPath(new URL('../node_modules/@sneat/astro/src/scripts/make-og.mjs', import.meta.url));
const result = spawnSync(process.execPath, [makeOg, ...process.argv.slice(2)], { stdio: 'inherit' });
process.exit(result.status ?? 1);
