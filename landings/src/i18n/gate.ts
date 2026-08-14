/**
 * The build-time strictness gate, as a pure function over declared locales,
 * the English source and the overlay set.
 *
 * Strictness is per-locale CONFIGURATION, not a property of the type system:
 * the overlay type permits any subset of keys for every locale, and it is the
 * `strict` flag in `languages.ts` that decides whether a gap is a build
 * failure or a logged fallback. That is what lets a locale graduate by having
 * one boolean flipped after it is translated.
 *
 * Indexing is evaluated here too, but only to WARN: `indexed: true` below full
 * coverage is a judgment call an editor is allowed to make, not a build error.
 */
import type { LandingLang } from './languages.ts';
import type { StringTree, LocaleCoverage } from './coverage.ts';
import { coverageFor } from './coverage.ts';

export interface GateResult {
  /** Per-locale coverage, in declaration order. This is the report. */
  reports: LocaleCoverage[];
  /** Conditions that fail the build. Empty means the build proceeds. */
  failures: string[];
  /** Conditions worth naming that do not fail the build. */
  warnings: string[];
}

/**
 * Console lists are capped; the coverage report holds the exhaustive record.
 * A strict-locale FAILURE is never capped — the Feature requires it to name
 * every missing key, and that message is the only place a failing build shows
 * them.
 */
function preview(keys: readonly string[], limit = 8): string {
  return keys.length <= limit
    ? keys.join(', ')
    : `${keys.slice(0, limit).join(', ')} … and ${keys.length - limit} more (full list in the coverage report)`;
}

export function evaluateCoverage(
  languages: readonly LandingLang[],
  source: StringTree,
  overlays: Readonly<Record<string, unknown>>,
  defaultLocale: string,
): GateResult {
  const reports: LocaleCoverage[] = [];
  const failures: string[] = [];
  const warnings: string[] = [];

  const declared = new Set(languages.map((lang) => lang.code));
  for (const code of Object.keys(overlays)) {
    if (!declared.has(code)) failures.push(`overlay "${code}" is not a declared locale`);
  }

  for (const lang of languages) {
    if (!(lang.code in overlays)) failures.push(`locale "${lang.code}" is declared but has no overlay entry`);

    // The default locale IS the source, so it is complete by definition: it is
    // measured against itself, which reports every key as translated.
    const report = coverageFor(lang.code, source, lang.code === defaultLocale ? source : overlays[lang.code]);
    reports.push(report);

    if (report.unknown.length > 0) {
      warnings.push(`locale "${lang.code}" overlay carries ${report.unknown.length} key(s) the English source does not declare, which render nothing: ${preview(report.unknown)}`);
    }

    if (report.missing.length > 0) {
      if (lang.strict) {
        failures.push(`locale "${lang.code}" is declared strict but is missing ${report.missing.length} translatable key(s): ${report.missing.join(', ')}`);
      } else {
        warnings.push(`locale "${lang.code}" falls back to English for ${report.missing.length} of ${report.total} key(s): ${preview(report.missing)}`);
      }
    }

    if (lang.indexed && report.percent < 100) {
      warnings.push(`locale "${lang.code}" is declared indexed at ${report.percent}% coverage; these keys will be indexed in English: ${preview(report.missing)}`);
    }
  }

  return { reports, failures, warnings };
}
