/**
 * What the build actually emitted, expressed as the three sets the Worker
 * needs — `locales`, `sections`, `rootEntries` (REQ: route-manifest-shape).
 *
 * These are pure functions over directory listings rather than filesystem
 * walks so the rules can be tested against fixtures — including the ones a
 * real build cannot easily produce, like a section named `games`.
 *
 * The three sets together partition everything the build puts at the root, so
 * nothing the build produces reaches the Worker's alias catch-all by omission.
 * That is why `rootEntries` is enumerated from the output and never written by
 * hand: the next root file somebody adds is claimed automatically.
 */

/** One entry of a directory listing. */
export interface DirEntry {
  name: string;
  isDirectory: boolean;
}

/**
 * The built 404 documents are not sections. They live under the locale
 * directory like a page does, but they are selected by the Worker's
 * locale-aware 404 rule, never redirected to from a bare URL.
 */
const NOT_A_SECTION = new Set(['404']);

/** The bare root document; `/` is the default locale's home, not a root entry. */
const NOT_A_ROOT_ENTRY = new Set(['index.html']);

export interface RouteManifest {
  defaultLocale: string;
  locales: string[];
  sections: string[];
  rootEntries: string[];
}

/**
 * Route names under the default locale — the pages themselves. Not "the built
 * top level": under a `[locale]/` layout the built top level is the locale
 * directories, which is a different set.
 */
export function sectionsFrom(defaultLocaleEntries: readonly DirEntry[]): string[] {
  return defaultLocaleEntries
    .filter((entry) => entry.isDirectory)
    .map((entry) => entry.name)
    .filter((name) => !NOT_A_SECTION.has(name))
    .sort();
}

/**
 * Everything the build emits at the root that is neither a locale directory
 * nor the root document: `robots.txt`, the sitemaps, the web manifest, the
 * favicons, the 404 document and the `_astro` directory.
 */
export function rootEntriesFrom(rootEntries: readonly DirEntry[], locales: readonly string[]): string[] {
  const localeSet = new Set(locales);
  return rootEntries
    .map((entry) => entry.name)
    .filter((name) => !localeSet.has(name) && !NOT_A_ROOT_ENTRY.has(name))
    .sort();
}

export function buildManifest(
  defaultLocale: string,
  locales: readonly string[],
  rootListing: readonly DirEntry[],
  defaultLocaleListing: readonly DirEntry[],
): RouteManifest {
  return {
    defaultLocale,
    locales: [...locales],
    sections: sectionsFrom(defaultLocaleListing),
    rootEntries: rootEntriesFrom(rootListing, locales),
  };
}

/**
 * Sections and root entries that collide with a prefix the Worker owns.
 *
 * Root entries are checked too, not only sections: anything in
 * `landings/public/` lands at the dist root, so a `public/games/` folder would
 * otherwise be exempt from the check and then permanently shadowed by the
 * Worker's own `/games` route.
 */
export function reservedCollisions(manifest: RouteManifest, reservedPrefixes: readonly string[]): string[] {
  const reserved = new Set(reservedPrefixes);
  const collisions: string[] = [];
  for (const section of manifest.sections) if (reserved.has(section)) collisions.push(`section "${section}"`);
  for (const entry of manifest.rootEntries) if (reserved.has(entry)) collisions.push(`root entry "${entry}"`);
  for (const locale of manifest.locales) if (reserved.has(locale)) collisions.push(`locale "${locale}"`);
  return collisions;
}
