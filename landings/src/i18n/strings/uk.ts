/**
 * uk overlay — partial by design.
 *
 * Empty at launch: this Feature ships the localisation machinery, not the
 * translations. Every key omitted here renders the English string from
 * `en.ts`, the gap is listed in the build's coverage report, and the build
 * succeeds because `uk` is declared `strict: false` in `languages.ts`.
 * Add keys here to translate them; the type permits any subset.
 */
import type { Overlay } from './en.ts';

export const uk: Overlay = {};

export default uk;
