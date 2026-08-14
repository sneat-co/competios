/**
 * The single English source for every translatable string on the landing.
 *
 * This object is the contract: its key set defines what "translated" means,
 * the strictness gate measures overlays against it, and a key missing from an
 * overlay renders the English value here. Nothing structural lives in this
 * file — slugs, routes, ordering and image references are in
 * `src/site/structure.ts` and are shared by every locale.
 *
 * Copy is deliberately minimal. Page composition is a separate Feature; these
 * are the words the foundation itself needs to render a page at all.
 */
export const en = {
  /** The site's own one-liner, in this page's language, for structured data. */
  siteDescription: 'Competitions for people and bots, run in public.',

  chrome: {
    tagline: 'Competitions for people and bots.',
    owner: 'Competios.com',
    ecosystemLabel: 'Sneat Co.',
    cta: 'Browse competitions',
    ctaShort: 'Browse',
    nav: {
      home: 'Home',
      pricing: 'Pricing',
    },
    footerGroups: {
      site: 'Site',
    },
    a11y: {
      skipToContent: 'Skip to content',
      brandHome: 'Competios.com home',
      primaryNav: 'Primary',
      langSwitcher: 'Change language',
    },
  },

  home: {
    title: 'Competios.com',
    description: 'A home for competitions run across games: clear entry rules, public progress, trusted results and public replays.',
    eyebrow: 'Competitions for people and bots',
    heading: 'Make every match matter.',
    lede: 'Competios is a home for competitions run across games: clear entry rules, public progress, trusted results and public replays.',
  },

  pricing: {
    title: 'Pricing',
    description: 'What running a competition on Competios costs.',
    eyebrow: 'Pricing',
    heading: 'Pricing.',
    lede: 'Pricing details are being prepared and will be published here.',
  },

  notFound: {
    title: 'Page not found',
    description: 'That page does not exist.',
    eyebrow: 'Not found',
    heading: 'That page does not exist.',
    lede: 'The link may be out of date, or the page may have moved.',
    back: 'Go to the home page',
  },
} as const;

/** The shape every locale overlay is measured against. */
export type Copy = typeof en;

/** An overlay may translate any subset of keys, at any depth. */
export type PartialCopy<T> = {
  [K in keyof T]?: T[K] extends string ? string : PartialCopy<T[K]>;
};

/** A locale overlay: any subset of `Copy`, never a superset. */
export type Overlay = PartialCopy<Copy>;

export default en;
