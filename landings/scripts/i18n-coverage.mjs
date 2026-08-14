/**
 * Build step: per-locale translation coverage, the strictness gate, and the
 * coverage report.
 *
 *   node scripts/i18n-coverage.mjs
 *
 * A strict locale with any missing key FAILS the build, naming the locale and
 * every missing key, and the `dist/` directory is removed so no artifact
 * survives a failed gate. A non-strict locale with gaps renders English, has
 * each gap listed, and the build succeeds. A locale declared `indexed: true`
 * below full coverage warns.
 *
 * The report is written outside `dist/` on purpose: anything inside it becomes
 * a root entry of the deployed site.
 */
import { mkdirSync, rmSync, writeFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

import { LANGUAGES, DEFAULT_LOCALE } from '../src/i18n/languages.ts';
import { OVERLAYS } from '../src/i18n/overlays.ts';
import { en } from '../src/i18n/strings/en.ts';
import { evaluateCoverage } from '../src/i18n/gate.ts';

const root = join(dirname(fileURLToPath(import.meta.url)), '..');
const reportPath = join(root, '.reports', 'i18n-coverage.json');
const distPath = join(root, 'dist');

const { reports, failures, warnings } = evaluateCoverage(LANGUAGES, en, OVERLAYS, DEFAULT_LOCALE);

mkdirSync(dirname(reportPath), { recursive: true });
writeFileSync(reportPath, `${JSON.stringify({ defaultLocale: DEFAULT_LOCALE, locales: reports }, null, 2)}\n`);

console.log('i18n coverage');
for (const report of reports) {
  const state = report.percent === 100 ? 'complete' : `${report.missing.length} key(s) fall back to English`;
  console.log(`  ${report.locale.padEnd(3)} ${String(report.percent).padStart(5)}%  ${report.translated}/${report.total}  ${state}`);
}
console.log(`  report: ${reportPath}`);

for (const warning of warnings) console.warn(`warning: ${warning}`);

if (failures.length > 0) {
  for (const failure of failures) console.error(`error: ${failure}`);
  // "Nothing deploys" is the behaviour the Feature specifies for a failed
  // strictness gate, so the already-rendered output is removed rather than
  // left for a later step to pick up.
  rmSync(distPath, { recursive: true, force: true });
  console.error(`i18n strictness gate failed; removed ${distPath}`);
  process.exit(1);
}
