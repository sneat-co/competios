/**
 * The per-locale copy a page renders: the English source with that locale's
 * overlay applied. Structure comes from `src/site/structure.ts` and is the
 * same object for every locale.
 */
import { en } from './strings/en.ts';
import type { Copy } from './strings/en.ts';
import { OVERLAYS } from './overlays.ts';
import { mergeCopy } from './coverage.ts';

const cache = new Map<string, Copy>();

/** Words for `locale`, falling back to English key by key. */
export function copyFor(locale: string): Copy {
  const cached = cache.get(locale);
  if (cached) return cached;
  const merged = mergeCopy(en, OVERLAYS[locale] ?? {});
  cache.set(locale, merged);
  return merged;
}
