/**
 * The fallback and coverage maths, as pure functions.
 *
 * One implementation serves both consumers: the pages merge an overlay over
 * the English source at render time, and the build's strictness gate measures
 * the same overlay against the same source. If these were two implementations
 * a page could render a string the gate believed was missing, or the reverse.
 */

/** A nested table of translatable strings. Leaves are strings; nothing else. */
export type StringTree = { readonly [key: string]: string | StringTree };

function isTree(value: unknown): value is StringTree {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

/** `{ a: { b: 'x' } }` → `{ 'a.b': 'x' }`. */
export function flatten(tree: StringTree, prefix = ''): Record<string, string> {
  const flat: Record<string, string> = {};
  for (const [key, value] of Object.entries(tree)) {
    const path = prefix ? `${prefix}.${key}` : key;
    if (typeof value === 'string') flat[path] = value;
    else if (isTree(value)) Object.assign(flat, flatten(value, path));
  }
  return flat;
}

/**
 * Overlay over source. A key the overlay omits — or supplies as blank — keeps
 * the source string, so a page always renders words rather than an empty slot.
 * The overlay never adds structure: keys it carries that the source does not
 * are dropped, because rendering depends on the source's shape.
 */
export function mergeCopy<T extends StringTree>(source: T, overlay: unknown): T {
  if (!isTree(overlay)) return source;
  const merged: Record<string, unknown> = {};
  for (const [key, value] of Object.entries(source)) {
    const candidate = (overlay as Record<string, unknown>)[key];
    if (typeof value === 'string') {
      merged[key] = typeof candidate === 'string' && candidate.trim() !== '' ? candidate : value;
    } else if (isTree(value)) {
      merged[key] = mergeCopy(value, candidate);
    } else {
      merged[key] = value;
    }
  }
  return merged as T;
}

export interface LocaleCoverage {
  locale: string;
  /** Translatable keys the English source declares. */
  total: number;
  /** Keys this overlay supplies as a non-blank string. */
  translated: number;
  /** Dotted paths that fall back to English, sorted. */
  missing: string[];
  /** Dotted paths the overlay carries that the source does not declare. */
  unknown: string[];
  /** 0–100, rounded to one decimal. 100 exactly means fully translated. */
  percent: number;
}

/** Measure one overlay against the English source. */
export function coverageFor(locale: string, source: StringTree, overlay: unknown): LocaleCoverage {
  const sourceKeys = Object.keys(flatten(source));
  const overlayKeys = isTree(overlay) ? flatten(overlay) : {};
  const missing = sourceKeys.filter((key) => {
    const value = overlayKeys[key];
    return typeof value !== 'string' || value.trim() === '';
  });
  const unknown = Object.keys(overlayKeys).filter((key) => !sourceKeys.includes(key));
  const translated = sourceKeys.length - missing.length;
  const percent = sourceKeys.length === 0 ? 100 : Math.round((translated / sourceKeys.length) * 1000) / 10;
  return { locale, total: sourceKeys.length, translated, missing: missing.sort(), unknown: unknown.sort(), percent };
}
