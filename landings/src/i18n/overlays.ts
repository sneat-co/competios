/**
 * Every locale overlay, in one static map.
 *
 * Static imports, not a glob: Astro's build and the plain Node build scripts
 * must see the same set, and a glob that resolves differently in the two would
 * let a locale render from a file the strictness gate never measured.
 */
import type { Overlay } from './strings/en.ts';
import { ru } from './strings/ru.ts';
import { es } from './strings/es.ts';
import { pt } from './strings/pt.ts';
import { de } from './strings/de.ts';
import { fr } from './strings/fr.ts';
import { uk } from './strings/uk.ts';
import { tr } from './strings/tr.ts';

/**
 * `en` has no overlay: it is the source. It is listed so the map's key set is
 * exactly the declared locale set, which the build asserts.
 */
export const OVERLAYS: Readonly<Record<string, Overlay>> = { en: {}, ru, es, pt, de, fr, uk, tr };
