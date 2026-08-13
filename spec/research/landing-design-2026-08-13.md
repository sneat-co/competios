# Competios landing site — design

Founder brainstorm, 2026-08-13. This document records the design and the
decisions behind it. It is the input to a SpecScore Feature; it is not itself a
status-bearing artifact.

**Founder-approved 2026-08-13**, including the mockups' reference states, the
hero promise, the pricing meter and the door slugs. Section 9 records what
remains genuinely open.

Scope: the marketing landing site — home and the pages behind it. **Not** the
tournament, series or bracket pages, which are the application's and are already
gated by Directions A and C in `cup-visual-gate/`.

---

## 1. Positioning

**Competios is a tool for competition organisers.** The homepage speaks to one
reader — the organiser — with one promise, and fans out immediately into the
four shapes of competition it serves.

Rejected alternatives, and why:

- **Offline-first hero.** Warmest and most photographable, and the narrowest. It
  would make Competios an events product, which it is not.
- **Games/SaaS-first hero.** Sharpest wedge and the clearest revenue, but it
  turns the homepage into a developer page and buries the human organiser.
- **Split hero, two CTAs.** Honest about two buyers, converts worse, and reads
  as indecision.

The chosen hero is medium-agnostic because Competios is a domain engine, not a
vertical: one hero survives the addition of a fifth medium.

## 2. Site architecture

**One Worker per product hostname** — the fleet convention, implemented across
`assetus`, `budgetus`, `bookius`, `eventius`, `taxus`, `debtus/landings-splitus`
and `sneat-apps` via `@sneat/astro`'s `src/scripts/assemble-app.mjs`, where *"the
landing owns `dist/index.html` (the `/` home)"* and the product is root-mounted
beside it.

`competios-com` keeps both Custom Domains and both roles:

| Layer | Source |
|---|---|
| `main` | `web/src/worker.ts`, extended with the landing's edge-router behaviour |
| `assets.directory` | merged `dist/`: the `landings/` Astro build plus `web/public`, `run_worker_first: true` |
| Dynamic routes | `/api/*`, `/series/*`, `/competitions/*`, the `/:competition` alias — handled in the Worker exactly as today |
| Everything else | falls through to `ASSETS` — the landing pages |

The `COMPETIOS_API` service binding to `sneat-api-proxy` is untouched. That
binding *is* `api.sneat.cloud` — the same host-agnostic Worker that serves
`api.sneat.cloud/*` and reverse-proxies Cloud Run `sneat-app` — reached
Worker-to-Worker inside Cloudflare rather than over the public internet. It is
kept as a binding rather than a public fetch because it avoids a DNS lookup and
TLS handshake, cannot be caught by a `sneat.cloud` WAF or rate-limit rule
intended for public callers, and keeps browser calls same-origin so the Worker
holds the Bearer and App Check headers instead of exposing the API origin.

**New package `landings/`**, mirroring `togethered/landings/`: Astro 7,
`@sneat/astro`, Wrangler, static output. It takes ToGethered's i18n plumbing,
layout/nav/footer shape, OG-card pipeline and photo handling, and leaves behind
its data model.

**Build.** `astro build` → `dist/`; an `assemble.mjs` (fleet convention, adapted
to merge static-into-static rather than SPA-into-static) folds `web/public` in;
one `wrangler deploy`. One deploy, one artifact, one rollback.

**What moves in `web/`.** Only the catalogue. `/` stops being the catalogue home;
the catalogue lives at `/competitions/`. Origin-neutrality and the `PRODUCT_NAME`
label survive intact.

### Rejected: two Workers split by route

A separate landing Worker would isolate a marketing copy change from a redeploy
of the Worker holding the API proxy and App Check logic. It does not deploy:
`competios-com` claims `competios.com` and `www.competios.com` as
`custom_domain: true`, which takes the whole hostname, and Cloudflare will not
give a second Worker a path route on it. The isolation argument was theoretical
— the Worker code does not change when copy changes, deploys are atomic, and
rollback is one command — and it was traded against a real fleet convention.

## 3. URLs and i18n

**Eight locales**: `en`, `ru`, `es`, `pt`, `de`, `fr`, `uk`, `tr`. English copy
only at launch; no translations are written.

**URL shape**, matching ToGethered:

- `/` — English home, canonical
- `/en/` — 301 → `/`, so the English home has exactly one URL
- `/en/pricing/`, `/es/pricing/`, … — every other page, always locale-prefixed
- `/pricing/`, `/seasons/`, … — bare section URLs 301 to their `/en/` twins

Astro side: `src/pages/index.astro` plus `src/pages/[locale]/*.astro`, with the
home body shared by both routes in one component, as ToGethered's `Home.astro`
does *"so the composition lives in exactly one place."*

**The redirect list must exclude the application's routes.** `series`,
`competitions`, `api` and the `/:competition` alias must never enter it, or a
live bracket URL is 301'd to `/en/competitions/…` and dies. In ToGethered the
Worker only ever fronted static pages; here it sits in front of the application.
The Worker therefore resolves application routes **before** the redirect check,
so ordering enforces this rather than the list being trusted.

**Follow-up (not blocking):** ToGethered's `worker.js` carries a hand-written
section array with a comment to keep it in sync with the routes — a drift trap
that costs a 404 the first time a page is added and the list is not. Since
`redirectLegacy` already lives in `@sneat/astro`, the landing should emit its
top-level routes at build time for the Worker to read. That is an upstream
improvement to the shared package, not bespoke code in Competios.

### Strictness is a config parameter

ToGethered's i18n is deliberately strict: *"a missing translation is a type
error, not a silent English fallback."* Competios needs the opposite at launch
and the same discipline later, so strictness is per-locale configuration.

TypeScript cannot switch strictness from a runtime config, so strictness lives
per-locale in `languages.ts` (`{ code: 'ru', strict: true }`) and is enforced by
a build step, not the type system. Overlays are typed `Partial<DataStrings>`
throughout:

- a **`strict: true`** locale missing a key **fails the build**
- a **lenient** locale **falls back to English and logs the gap**

A build-time coverage report lists untranslated keys per locale, so the fallback
is visible to us and invisible to visitors. This is also how a locale graduates:
translate it, flip the flag, the build starts defending it.

**SEO.** Untranslated locales are `noindex` and excluded from the sitemap, with
`hreflang x-default` on English — otherwise eight identical English pages compete
as duplicate content. They stay fully reachable by URL and by the switcher. A
locale flips to indexed the moment it has real copy. The switcher shows language
names, never flags, per `@sneat/astro`'s existing rule.

## 4. Design language

**Substrate: Direction A, "Tournament Broadsheet"**, already founder-selected for
landing surfaces. `landings/src/styles/tokens.css` carries the hybrid's `:root`
block verbatim — `--accent #a81f3a`, `--paper-bg #faf7f0`, the space and radius
scales, the AA-verified status semantics.

**Warmth: ToGethered's graft.** Direction A alone is a newspaper, and a newspaper
has no joy in it. Six moves put people back in without giving up the artifact:

1. **Bracket cells are people, not slots** — faces and real names in every cell;
   avatars for online players, photos for offline, a game's logo where a studio's
   players are anonymous. The artifact becomes a picture of a community by
   construction.
2. **The bracket is mid-celebration, not mid-table** — one cell has just
   advanced, carrying a won state and a qualified mark. The fold captures the
   moment somebody wins, which is the emotional product.
3. **Reactions in the margins** — two or three overlaid notes in ToGethered's
   sketch-row language.
4. **Photography** — a full-bleed band per door, plus a Moments-style
   celebration strip.
5. **Copy register borrowed from ToGethered, not from SaaS** — warm sentences;
   mono only for numerals.
6. **Human geometry over the editorial grid** — the broadsheet becomes a sheet
   somebody handled, not one that came off a press.

**The landing is paper throughout.** Dark is not a theme in this system; it is
the application's drill-down console, reached through the approved "enter the
arena" handoff. It never appears in marketing. The `/for-games/` code sample
therefore sits in a **paper card with crimson keywords**, not a dark terminal
block.

**Geometry splits by what the object is:**

- **Broadsheet artifacts** (bracket, standings, results) keep `--radius-none` /
  `--radius-hair` — they are printed paper, and rounding them makes them look
  like widgets.
- **Marketing chrome** (buttons, photo cards, CTA bands, pricing tiers, avatars)
  takes ToGethered's soft radii, shadows and slight tilts.

**Type.** Georgia for display, per Direction A — zero webfont cost, present
everywhere, and real Cyrillic coverage, which eight locales including `uk` and
`ru` require. System sans for body and chrome. **Numerals are mono, always** —
seeds, scores, times, prices, tier limits.

**Gold, constrained so it cannot creep.** `--gold #f0a830` joins the palette for
**celebration semantics only**: the advancing cell, the qualified stamp, the
champion's row, the winner's tick. Never chrome, never links, never buttons,
never a background. **At most two gold marks per viewport.** Light gold is 2.03:1
on white and unusable for anything but a solid mark; on paper the readable
variant is `--gold-deep #9a6410`.

**Photography** follows ToGethered's pipeline exactly: Unsplash and Pexels, both
free for commercial use, `PHOTO_CREDITS.md` maintained anyway, every Unsplash
candidate checked for Unsplash+ status before download.

| Scene | Placement |
|---|---|
| Board games, tables tight together | `/one-night/` — the club-night register |
| Basketball / soccer, field or hall | `/seasons/` — the league that runs for months |
| E-sports competition | `/online/` and the `/for-games/` teaser |
| Chess tournament | the CRCC proof block |

## 5. The four doors

The doors are named so each is recognisable on sight. The axis is *"which of
these is me"*, not a taxonomy — an earlier three-door cut mixed *where* with
*how long* and would have stranded a hall league between two doors.

| Door | Reader | Artifact | Slug |
|---|---|---|---|
| **One night** | club night, pub league, school tournament — done by closing time | single-evening bracket | `/one-night/` |
| **A season** | leagues and multi-day cups — weeks of fixtures, standings that carry, promotion and playoffs | **standings table** | `/seasons/` |
| **Online** | remote brackets across time zones, results captured as played | live-state bracket | `/online/` |
| **Inside your game** | tournaments and leaderboards via one integration | paper code card + leaderboard | `/for-games/` |

`/seasons/` matters disproportionately: duration is where Competios is
strongest — stages, fixtures, standings that carry across weeks, qualification
between rounds — and a one-night knockout barely exercises the domain. It is the
page where stages, progression and qualification get named.

## 6. Homepage composition

1. **Hero** — promise in Georgia on `--paper-bg`, one sub-line, primary CTA
   (*Start a competition*) and a quiet secondary (*See a live one* →
   `/competitions/`). Beside it, the 8-team bracket in Direction A paper: real
   faces and names, one match live, one just decided with a gold advance mark,
   one recorded bye. Slight tilt, ToGethered shadow, two or three margin
   reactions.
2. **Four doors** — a 2×2 grid on `--paper-bg-alt`, one sentence and one image
   each, each linking to its page.
3. **One night** — full-bleed board-games photo band with overlaid label; copy
   beside it.
4. **A season** — sport photo band, reversed layout; standings artifact.
5. **Online** — e-sports photo band; live-state bracket.
6. **Inside your game** — paper code card plus a leaderboard artifact.
7. **Proof** — the Chess Raiders Creators Cup, live and linked. One real thing
   beats three claims, and it is the block that ages into a customer list.
8. **Moments strip** — celebration photos, no product.
9. **Pricing teaser** — *free until a thousand people a month are competing*, the
   four tiers compressed, link to `/pricing/`.
10. **CTA band + footer** — footer in ToGethered's three-group shape:
    Product / Ecosystem / About, language switcher, legal.

**"How it works" is deliberately absent from the home.** Each door explains its
own flow, and a generic three-step abstraction is weaker than four concrete ones.

## 7. The other pages

The four door pages share one skeleton, filled differently:

| Page | Its flow |
|---|---|
| `/one-night/` | create → add players → pair round 1 → results roll in → winner by closing time |
| `/seasons/` | set the season → fixtures generate → weekly results → table moves → playoffs qualify |
| `/online/` | schedule across time zones → invite by link → results captured as played → bracket advances itself |
| `/for-games/` | integrate → players compete in your game → leaderboard and tournaments run themselves |

`/for-games/` also carries the pricing tiers, because that is the reader who pays.

**`/how-it-works/`** is no longer a funnel step. It is the **concepts page**: the
vocabulary Competios actually uses — competition, stage, contest, enrolment,
standings, qualification, adjudication — with the four shapes compared in one
table. It is where an organiser who recognises themselves in no door lands, and
it answers *"is this flexible enough for my format?"*

**`/pricing/`** — four tiers in mono, framed as *the club never pays*, with the
three questions a pricing page always gets asked answered inline.

**`/competitions/`** is the application's catalogue, not a landing page. It gets
a first-class nav entry so marketing and product read as one site.

**`/about/`, `/faq/`, `/privacy/`, `/terms/`, 404** — ToGethered's shapes,
Competios' words. The 404 is locale-aware via `localizedNotFound`.

**OG cards** per page via ToGethered's `make-og.mjs` / `check-og.mjs`, generated
at build and checked in CI.

**Deliberately not built:** blog, docs, case studies, integrations gallery.
Nothing to put in them yet, and empty shelves read as an abandoned product.

## 8. Pricing

Founder-set, 2026-08-13:

| Tier | Limit | Price |
|---|---|---|
| Free | 1,000 monthly active participants | $0 |
| — | 10,000 | $10 / month |
| — | 100,000 | $33 / month |
| — | 1,000,000 | $99 / month |

**A "user" is a monthly active participant** — anyone who took part in a
competition that month by playing a match or being on a roster. **Viewers and
organisers are free and unlimited.**

This is the only meter that means the same thing offline, online and embedded; it
cannot be gamed by a public bracket going viral; and it makes the free tier
unmistakably generous. Counting *any* monthly active user would charge an
organiser for marketing success — one bracket on Reddit and a free club is on a
paid tier. Counting cumulative registered accounts is a ratchet: a club that ran
one big season keeps paying years later for people who never came back.

The pricing story is **the community organiser never pays**. A chess club, a
school or a pub league will not cross 1,000 participants a month in a lifetime.
Revenue comes from game studios with real player counts.

Prices are shown monthly in USD with no annual-discount column — there is nothing
to discount yet. **Crossing a tier does not cut anyone off**: the organiser is
asked to upgrade and competitions keep running.

## 9. Open questions

Closed by the founder on 2026-08-13: the hero promise ("Run the competition.
We'll run the bracket."), the pricing meter (monthly active participants,
spectators and organisers free and unlimited), the door slugs (`/one-night/`
and `/seasons/` as written), and the mockups' reference states.

Still open:

1. Nav order, and whether `/how-it-works/` earns a nav slot or lives only in the
   footer and inline links.
2. **Reconciliation with the shipped offline organiser flow.** PR #39 landed an
   offline organiser flow and `spec/plans/offline-tournaments-outreach-mvp.md`
   is live. That work overlaps the `/one-night/` and `/seasons/` doors, and the
   pages must describe what the flow actually ships rather than what this design
   imagined. Do this before writing the door pages' copy.
3. Mobile rendering at 375px is unverified in a browser — the breakpoints are
   written but unconfirmed.

## 10. Next steps

1. Self-contained HTML mockups in `spec/research/landing-visual-gate/` — home,
   `/seasons/`, `/pricing/` — for founder screenshot selection, following the
   `cup-visual-gate` precedent.
2. On selection, `specstudio:specify` this into a SpecScore Feature with
   acceptance criteria, then plan and implement.
