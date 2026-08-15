/**
 * Everything about the site that is NOT words.
 *
 * Slugs, routes, nav and footer ordering, image references and identity values
 * live here exactly once and are shared by all eight locales. A locale overlay
 * may only ever replace text; it can never move a link, rename a slug, reorder
 * a menu or point at a different image. That is what makes the structural
 * comparison in the fallback AC — element tree, hrefs after stripping the
 * locale prefix, image references, sibling order — hold by construction rather
 * than by review.
 */

/** Key into the `chrome.nav` copy table. */
export type NavKey =
  | 'home'
  | 'oneNight'
  | 'seasons'
  | 'online'
  | 'pricing'
  | 'howItWorks'
  | 'about'
  | 'faq'
  | 'privacy'
  | 'terms'
  | 'forGames'
  | 'competitions'
  | 'tournamentFormats'
  | 'games';

/** A landing page that owns a name in the single-segment namespace. */
export interface Section {
  /** URL slug under the locale prefix: `/en/<slug>`. */
  slug: string;
  /** Key into the `nav` copy table. */
  copyKey: NavKey;
}

export const SITE_URL = 'https://competios.com';
export const SITE_NAME = 'Competios.com';
export const COMPANY_URL = 'https://sneat.co';
/** The paper the whole landing is printed on (`--paper-bg`). */
export const THEME_COLOR = '#faf7f0';
export const FAVICON = '/favicon.svg';

/**
 * The landing's own pages. Adding an entry here (and its `.astro` file) is the
 * only hand-edit a new section needs: the route manifest enumerates the built
 * output, so the bare-URL redirect wires itself.
 *
 * `/for-games` publishes under the condition `REQ: page-inventory` sets for it:
 * the founder resolved the Feature's Open Question 2 in its favour, so it ships
 * as a forward-looking page with a waitlist CTA and no present-tense capability
 * claim. Its door card carries an "in development" tag for the same reason.
 */
export const SECTIONS: readonly Section[] = [
  { slug: 'seasons', copyKey: 'seasons' },
  { slug: 'one-night', copyKey: 'oneNight' },
  { slug: 'online', copyKey: 'online' },
  { slug: 'for-games', copyKey: 'forGames' },
  { slug: 'how-it-works', copyKey: 'howItWorks' },
  { slug: 'pricing', copyKey: 'pricing' },
  { slug: 'about', copyKey: 'about' },
  { slug: 'faq', copyKey: 'faq' },
  { slug: 'privacy', copyKey: 'privacy' },
  { slug: 'terms', copyKey: 'terms' },
];

/** A link somewhere in the chrome: a landing route, or a path the Worker owns. */
export interface ChromeLink {
  href: string;
  copyKey: NavKey;
}

/**
 * Header navigation, in render order. `/seasons` leads, per the founder
 * decision recorded in `REQ: seasons-keeps-flagship-slot`.
 *
 * `/competitions` is the application's own catalogue rather than a landing
 * page, and it is in the nav on purpose (design §7: marketing and product
 * should read as one site). It is listed in `APP_ROUTES`, so the per-locale
 * resolver leaves it alone. The entry was held back while that route answered
 * 404 and returned when the catalogue moved there.
 */
export const NAV: readonly ChromeLink[] = [
  { href: '/seasons', copyKey: 'seasons' },
  { href: '/one-night', copyKey: 'oneNight' },
  { href: '/online', copyKey: 'online' },
  { href: '/for-games', copyKey: 'forGames' },
  { href: '/pricing', copyKey: 'pricing' },
  { href: '/competitions', copyKey: 'competitions' },
];

/** Footer link columns, in render order. Structure only — titles are words. */
export const FOOTER_GROUPS: readonly {
  copyKey: 'product' | 'explore' | 'about';
  links: readonly ChromeLink[];
}[] = [
  {
    copyKey: 'product',
    links: [
      { href: '/seasons', copyKey: 'seasons' },
      { href: '/one-night', copyKey: 'oneNight' },
      { href: '/online', copyKey: 'online' },
      { href: '/for-games', copyKey: 'forGames' },
      { href: '/pricing', copyKey: 'pricing' },
    ],
  },
  {
    copyKey: 'explore',
    links: [
      { href: '/how-it-works', copyKey: 'howItWorks' },
      { href: '/competitions', copyKey: 'competitions' },
      { href: '/tournament-formats', copyKey: 'tournamentFormats' },
      { href: '/games', copyKey: 'games' },
    ],
  },
  {
    copyKey: 'about',
    links: [
      { href: '/about', copyKey: 'about' },
      { href: '/faq', copyKey: 'faq' },
      { href: '/privacy', copyKey: 'privacy' },
      { href: '/terms', copyKey: 'terms' },
    ],
  },
];

/**
 * Paths served by the Worker rather than the landing, so the per-locale href
 * resolver must leave them alone instead of prefixing them with a locale.
 */
export const APP_ROUTES: readonly string[] = [
  '/competitions',
  '/events',
  '/games',
  '/tournament-formats',
];

/**
 * The header call to action. There is no self-service creation route anywhere
 * in the product (`REQ: no-self-service-cta`), so the one thing a visitor can
 * actually do is ask to be contacted: this points at the waitlist form on the
 * home page, which every page also carries under the same `#waitlist` id.
 *
 * It is written as a route rather than a bare `#waitlist` anchor because the
 * shared Header resolves a bare anchor against the locale home *without* a
 * separator (`/es#waitlist`), which would make two locales' markup differ in
 * more than words. `/#waitlist` resolves to `/es/#waitlist` — locale-correct,
 * and identical across locales once the prefix is stripped.
 */
export const CTA_HREF = '/#waitlist';

/** The id the waitlist form carries on every page, and the anchor CTAs use. */
export const WAITLIST_ANCHOR = '#waitlist';

/**
 * The endpoint the form posts to. Owned by `landing-waitlist-capture`; these
 * pages only render the form. Until that route ships, a submission answers
 * `405` — which is exactly why English stays `indexed: false`.
 */
export const WAITLIST_ACTION = '/api/v1/public/waitlist';

/** Where a visitor can always reach a human, in every branch of the form. */
export const CONTACT_EMAIL = 'alex@sneat.co';

/**
 * Every photograph the pages reference, written down once.
 *
 * `scripts/photo-credits.mjs` reads the built HTML rather than this list, so a
 * photo added straight into a component is caught too; this constant exists so
 * a page never hard-codes a path and two pages can share one file.
 */
export const IMAGES = {
  boardGamesBand: '/img/scenes/board-games-1600.jpg',
  boardGamesCard: '/img/scenes/board-games-800.jpg',
  leagueBand: '/img/scenes/league-1600.jpg',
  leagueCard: '/img/scenes/league-800.jpg',
  esportsBand: '/img/scenes/esports-1600.jpg',
  esportsCard: '/img/scenes/esports-800.jpg',
  inGameBand: '/img/scenes/in-game-1600.jpg',
  inGameCard: '/img/scenes/in-game-800.jpg',
  chessHall: '/img/scenes/chess-hall-1600.jpg',
  momentBoardGames: '/img/moments/board-games-600.jpg',
  momentSoccer: '/img/moments/soccer-600.jpg',
  momentChess: '/img/moments/chess-600.jpg',
  momentEsports: '/img/moments/esports-600.jpg',
  momentBasketball: '/img/moments/basketball-600.jpg',
} as const;

/**
 * Every page that owns an Open Graph card, by card slug. The default locale's
 * cards sit flat at `/og/<slug>.jpg`; the render routes live at
 * `/og-card/<slug>/` and are screenshotted by `@sneat/astro`'s make-og.mjs.
 *
 * The eight locales share one card per page while no locale is translated —
 * translating a locale is what earns it its own `/og/<locale>/` set, and
 * `check-og.mjs` will demand those cards the moment the routes exist.
 */
export const OG_CARDS: readonly { slug: string; copyKey: OgCopyKey }[] = [
  { slug: 'home', copyKey: 'home' },
  { slug: 'seasons', copyKey: 'seasons' },
  { slug: 'one-night', copyKey: 'oneNight' },
  { slug: 'online', copyKey: 'online' },
  { slug: 'for-games', copyKey: 'forGames' },
  { slug: 'how-it-works', copyKey: 'howItWorks' },
  { slug: 'pricing', copyKey: 'pricing' },
  { slug: 'about', copyKey: 'about' },
  { slug: 'faq', copyKey: 'faq' },
  { slug: 'privacy', copyKey: 'privacy' },
  { slug: 'terms', copyKey: 'terms' },
  { slug: 'not-found', copyKey: 'notFound' },
];

/** Page copy tables that carry an OG card's title and lede. */
export type OgCopyKey =
  | 'home'
  | 'seasons'
  | 'oneNight'
  | 'online'
  | 'howItWorks'
  | 'pricing'
  | 'about'
  | 'faq'
  | 'privacy'
  | 'terms'
  | 'forGames'
  | 'notFound';

/** `/og/<slug>.jpg` — the card a page points `og:image` at. */
export function ogImageFor(slug: string): string {
  return `/og/${slug}.jpg`;
}
