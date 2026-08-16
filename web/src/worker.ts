import type {
  ClientConfiguration,
  PublicAction,
  PublicCapacity,
  PublicCatalogueProjection,
  PublicCompetitionProjection,
  PublicDates,
  PublicDocument,
  PublicEditionProjection,
  PublicFixture,
  PublicMomentum,
  PublicNavigationTarget,
  PublicSeriesProjection,
  PublicSeriesSummary,
} from "./contracts";
import {
  PublicApi,
  PublicNotFoundError,
  type ApiBinding,
  validSlug,
} from "./public-api";
import routeInventory from "../../landings/src/routing/worker-route-inventory.json";
import routeManifest from "../../landings/src/routing/route-manifest.json";
import { competitionOverviewMarkup } from "./views/competition-overview";
import { competitionEntrantsMarkup } from "./views/competition-entrants";
import { competitionFixturesMarkup } from "./views/competition-fixtures";
import { competitionStandingsMarkup } from "./views/competition-standings";
import { competitionChampionMarkup } from "./views/competition-champion";
import {
  renderAngularFormatExplorer,
  type AngularFormatRenderer,
} from "./angular-format-explorer";
import { ANGULAR_BUILD_REVISION } from "./generated/angular-build-revision";
import {
  validCanonicalEventPath,
  validCanonicalTournamentPath,
  validEventSegment,
  type EventProjection,
  type SportDescriptor,
  type TournamentActivityDescriptor,
  type TournamentDetailProjection,
} from "./event-projections";

type Assets = { fetch(request: Request): Promise<Response> };
export type WorkerEnv = {
  ASSETS: Assets;
  COMPETIOS_API?: ApiBinding;
  COMPETIOS_API_BASE_PATH?: string;
  PRODUCT_NAME?: string;
  FIREBASE_WEB_CONFIG?: string;
  FIREBASE_APP_CHECK_SITE_KEY?: string;
  /** Test seam; production always imports the Angular Worker handler. */
  ANGULAR_FORMAT_RENDERER?: AngularFormatRenderer;
};
type CanonicalRoute = Readonly<{ path: string; projection: object }>;
type CatalogueStatus = "in-preparation" | "upcoming" | "available";
type HostedGame = Readonly<{
  slug: string;
  name: string;
  catalogueStatus: CatalogueStatus;
  summary: string;
  availabilityNote: string;
}>;
type Seo = Readonly<{ canonicalPath: string; description: string }>;
type EventSsrSnapshot = Readonly<{
  events?: readonly EventProjection[];
  event?: EventProjection;
  tournament?: TournamentDetailProjection;
  sports?: readonly SportDescriptor[];
  activities?: readonly TournamentActivityDescriptor[];
}>;

const HTML_HEADERS = { "content-type": "text/html; charset=utf-8" };
const SECURITY_HEADERS = {
  "content-security-policy":
    "default-src 'none'; style-src 'self'; script-src 'self' https://www.google.com/recaptcha/ https://www.gstatic.com/recaptcha/; connect-src 'self' https://identitytoolkit.googleapis.com https://securetoken.googleapis.com https://content-firebaseappcheck.googleapis.com https://www.google.com/recaptcha/; frame-src https://*.firebaseapp.com https://accounts.google.com https://www.google.com/recaptcha/ https://recaptcha.google.com/recaptcha/; img-src 'self' https: data:; base-uri 'none'; form-action 'self'; frame-ancestors 'none'",
  "cross-origin-opener-policy": "same-origin-allow-popups",
  "cross-origin-resource-policy": "same-origin",
  "permissions-policy": "camera=(), microphone=(), geolocation=(), payment=()",
  "referrer-policy": "no-referrer",
  "x-content-type-options": "nosniff",
  "x-frame-options": "DENY",
} as const;
/**
 * Single-segment path prefixes this Worker owns, read from the same file the
 * landing build's reserved-prefix guard reads. Restating the set here as a
 * literal is exactly what that shared file exists to prevent: the guard and
 * the router would then be two lists that agree only by review.
 */
const WORKER_PREFIXES: ReadonlySet<string> = new Set(
  routeInventory.reservedPrefixes,
);

/**
 * What the landing claims in the single-segment namespace, emitted by its
 * build. Three sets, because the build produces three and they need different
 * rules — and because a fourth slice appearing later must show up here rather
 * than as a new special case in this file.
 *
 * `favicon.ico` used to survive only because it was one of five names
 * hardcoded in the alias exclusion set. It is now a root entry like any other,
 * so the next root file the build adds does not silently 404.
 */
const LANDING_LOCALES: ReadonlySet<string> = new Set(routeManifest.locales);
const LANDING_SECTIONS: ReadonlySet<string> = new Set(routeManifest.sections);
const LANDING_ROOT_ENTRIES: ReadonlySet<string> = new Set(
  routeManifest.rootEntries,
);
const LANDING_DEFAULT_LOCALE = routeManifest.defaultLocale;

const OPAQUE_VALUE = /^[A-Za-z0-9_-]{1,128}$/;
const DEFAULT_PRODUCT_NAME = "Competios.com";
const FORMAT_EXPLORER_SLUGS = new Set([
  "single-elimination",
  "double-elimination",
  "round-robin",
  "swiss",
  "groups-playoffs",
]);
const MAX_PROXY_BODY_BYTES = 64 * 1024;
const DEFAULT_COMPETIOS_API_BASE_PATH = "/v0/api4competios";

function competiosApi(env: WorkerEnv): ApiBinding | undefined {
  if (!env.COMPETIOS_API) return undefined;
  const basePath =
    env.COMPETIOS_API_BASE_PATH?.trim() || DEFAULT_COMPETIOS_API_BASE_PATH;
  if (
    !/^\/(?:[a-z0-9-]+\/)*[a-z0-9-]+$/.test(basePath) ||
    basePath.length > 128
  )
    return undefined;
  return {
    fetch: (request) => {
      const source = new URL(request.url);
      source.pathname = `${basePath}${source.pathname}`;
      return env.COMPETIOS_API!.fetch(new Request(source, request));
    },
  };
}

function productName(env: WorkerEnv): string {
  const value = env.PRODUCT_NAME?.trim();
  return value && value.length <= 80 ? value : DEFAULT_PRODUCT_NAME;
}

function escapeHtml(value: string): string {
  return value.replace(
    /[&<>'"]/g,
    (character) =>
      ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", "'": "&#39;", '"': "&quot;" })[
        character
      ] ?? character,
  );
}

function opaqueContext(url: URL): URLSearchParams {
  const query = new URLSearchParams();
  for (const key of ["action", "ref"] as const) {
    const value = url.searchParams.get(key);
    if (value && OPAQUE_VALUE.test(value)) query.set(key, value);
  }
  return query;
}

function withOpaqueContext(path: string, query: URLSearchParams): string {
  const value = query.toString();
  return value ? `${path}?${value}` : path;
}

function document(
  env: WorkerEnv,
  title: string,
  content: string,
  interactive = false,
  footer = "Public competition discovery. No account is needed to browse or prepare an application; sign-in is required only when you submit.",
  currentNavigation?: "competitions" | "games",
  seo?: Seo,
): string {
  const product = escapeHtml(productName(env));
  const script = interactive
    ? '<script type="module" src="/assets/site.js"></script>'
    : "";
  // "Home" now leaves the Worker for the landing's home page; the catalogue
  // has its own nav entry at its new mount point, so moving it did not make it
  // unreachable from the pages that used to sit under it.
  const competitionsCurrent =
    currentNavigation === "competitions" ? ' aria-current="page"' : "";
  const gamesCurrent =
    currentNavigation === "games" ? ' aria-current="page"' : "";
  const seoMarkup = seo
    ? `<meta name="description" content="${escapeHtml(seo.description)}"><link rel="canonical" href="https://competios.com${escapeHtml(seo.canonicalPath)}"><meta property="og:title" content="${escapeHtml(title)} · ${product}"><meta property="og:description" content="${escapeHtml(seo.description)}"><meta property="og:url" content="https://competios.com${escapeHtml(seo.canonicalPath)}">`
    : "";
  return `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>${escapeHtml(title)} · ${product}</title>${seoMarkup}<link rel="stylesheet" href="/assets/site.css">${script}</head><body><header><div class="shell site-header"><a class="brand" href="/">${product}</a><nav aria-label="Primary"><a href="/">Home</a><a href="/competitions"${competitionsCurrent}>Competitions</a><a href="/games"${gamesCurrent}>Games</a></nav></div></header><main class="shell">${content}</main><footer><div class="shell"><p>${escapeHtml(footer)}</p><nav aria-label="Footer"><a href="/competitions">Competitions</a><a href="/games">Games</a></nav></div></footer></body></html>`;
}

function dates(value: PublicDates): string {
  if (value === "not-announced") return "Dates not announced";
  return value.endsAt
    ? `${value.startsAt} – ${value.endsAt}`
    : `Starts ${value.startsAt}`;
}

function capacity(value: PublicCapacity): string {
  return `${value.confirmed} confirmed · ${value.minimum} minimum · ${value.target} target · ${value.maximum} maximum`;
}

function navigationHref(target: PublicNavigationTarget): string | undefined {
  switch (target.kind) {
    case "series":
      return validSlug(target.seriesSlug)
        ? `/series/${encodeURIComponent(target.seriesSlug)}`
        : undefined;
    case "edition":
      return validSlug(target.seriesSlug) && validSlug(target.editionSlug)
        ? `/series/${encodeURIComponent(target.seriesSlug)}/editions/${encodeURIComponent(target.editionSlug)}`
        : undefined;
    case "competition":
      return validSlug(target.competitionSlug)
        ? `/competitions/${encodeURIComponent(target.competitionSlug)}`
        : undefined;
    case "creator-application":
      return validSlug(target.seriesSlug) && validSlug(target.editionSlug)
        ? `/series/${encodeURIComponent(target.seriesSlug)}/apply?edition=${encodeURIComponent(target.editionSlug)}`
        : undefined;
    case "player-qualifier":
      return validSlug(target.seriesSlug) && validSlug(target.editionSlug)
        ? `/series/${encodeURIComponent(target.seriesSlug)}/editions/${encodeURIComponent(target.editionSlug)}#qualifiers`
        : undefined;
    case "series-rules":
      return validSlug(target.seriesSlug)
        ? `/series/${encodeURIComponent(target.seriesSlug)}#rules`
        : undefined;
    case "application-privacy-notice":
      return validSlug(target.seriesSlug) &&
        /^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$/.test(target.documentVersion)
        ? `/series/${encodeURIComponent(target.seriesSlug)}/application-privacy-notices/${encodeURIComponent(target.documentVersion)}`
        : undefined;
    case "edition-participation-requirements":
      return validSlug(target.seriesSlug) &&
        validSlug(target.editionSlug) &&
        /^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$/.test(target.documentVersion)
        ? `/series/${encodeURIComponent(target.seriesSlug)}/editions/${encodeURIComponent(target.editionSlug)}/participation-requirements/${encodeURIComponent(target.documentVersion)}`
        : undefined;
    case "battle":
      return validSlug(target.competitionSlug) &&
        OPAQUE_VALUE.test(target.battleReference)
        ? `/competitions/${encodeURIComponent(target.competitionSlug)}?action=battle&ref=${encodeURIComponent(target.battleReference)}`
        : undefined;
  }
}

function actionLink(action: PublicAction, context: URLSearchParams): string {
  const href = navigationHref(action.target);
  if (!href) return "";
  const targetURL = new URL(href, "https://public.invalid");
  for (const [key, value] of context)
    if (!targetURL.searchParams.has(key))
      targetURL.searchParams.set(key, value);
  const target = `${targetURL.pathname}${targetURL.search}${targetURL.hash}`;
  return `<a class="button" href="${escapeHtml(target)}">${escapeHtml(action.label)}</a>`;
}

function safePublicHref(value: string): string | undefined {
  if (value.length > 2048) return undefined;
  try {
    const url = new URL(value);
    return url.protocol === "https:" && !url.username && !url.password
      ? url.toString()
      : undefined;
  } catch {
    return undefined;
  }
}

function orderedSeries(
  series: readonly PublicSeriesSummary[],
): readonly PublicSeriesSummary[] {
  return [...series].sort((left, right) => {
    const leftRank = left.official
      ? (left.editorialRank ?? Number.MAX_SAFE_INTEGER)
      : Number.MAX_SAFE_INTEGER;
    const rightRank = right.official
      ? (right.editorialRank ?? Number.MAX_SAFE_INTEGER)
      : Number.MAX_SAFE_INTEGER;
    return leftRank - rightRank || left.title.localeCompare(right.title);
  });
}

const GAMES_CATALOGUE_REVISION = "games-catalogue-r1";
const HOSTED_GAMES: readonly HostedGame[] = [
  {
    slug: "chess-raiders",
    name: "Chess Raiders",
    catalogueStatus: "in-preparation",
    summary: "Chess Raiders is preparing its first Competios Cups.",
    availabilityNote:
      "Creator and bot competition details will appear here when their official entries and dates are published.",
  },
  {
    slug: "bidding-tic-tac-toe",
    name: "Bidding Tic-Tac-Toe",
    catalogueStatus: "upcoming",
    summary: "A planned future game provider for Competios.",
    availabilityNote:
      "Not yet hosted on Competios. No competitions or entries are available.",
  },
];

function catalogueStatusLabel(status: CatalogueStatus): string {
  switch (status) {
    case "in-preparation":
      return "In preparation";
    case "upcoming":
      return "Upcoming · Not yet hosted";
    case "available":
      return "Available";
  }
}

function gamesCataloguePage(env: WorkerEnv): string {
  const card = (game: HostedGame) =>
    `<article class="card game-card"><span class="status">${escapeHtml(catalogueStatusLabel(game.catalogueStatus))}</span><h2><a href="/games/${encodeURIComponent(game.slug)}">${escapeHtml(game.name)}</a></h2><p>${escapeHtml(game.summary)}</p><p class="meta">${escapeHtml(game.availabilityNote)}</p></article>`;
  const preparing = HOSTED_GAMES.filter(
    (game) => game.catalogueStatus !== "upcoming",
  )
    .map(card)
    .join("");
  const upcoming = HOSTED_GAMES.filter(
    (game) => game.catalogueStatus === "upcoming",
  )
    .map(card)
    .join("");
  return document(
    env,
    "Games",
    `<p class="eyebrow">Game integrations</p><h1>Games on Competios.</h1><p>This is a catalogue of hosted and planned game integrations. Each listing states its current readiness rather than promising an entry, match or replay that is not yet available.</p><section aria-label="Games in preparation"><h2>In preparation</h2><div class="grid games-grid">${preparing}</div></section><section aria-label="Coming next"><h2>Coming next</h2><div class="grid games-grid">${upcoming}</div></section><section class="catalogue-note" aria-label="Availability rule"><h2>When a game becomes available</h2><p>A game is marked available only after its provider is registered and its authoritative public competition projection is ready. No game is available yet.</p></section>`,
    false,
    "Game readiness is published independently from Cup entries and results. No account is needed to browse.",
    "games",
    {
      canonicalPath: "/games",
      description:
        "Read the current readiness of hosted and planned game integrations on Competios.",
    },
  );
}

function hostedGameBySlug(slug: string): HostedGame | undefined {
  return HOSTED_GAMES.find((game) => game.slug === slug);
}

function hostedGamePage(env: WorkerEnv, game: HostedGame): string {
  const path = `/games/${encodeURIComponent(game.slug)}`;
  return document(
    env,
    game.name,
    `<p class="eyebrow"><a href="/games">Games on Competios</a></p><h1>${escapeHtml(game.name)}</h1><p class="status">${escapeHtml(catalogueStatusLabel(game.catalogueStatus))}</p><p>${escapeHtml(game.summary)}</p><section class="card"><h2>Current readiness</h2><p>${escapeHtml(game.availabilityNote)}</p><p class="meta">This is a readiness page. It does not offer a provider, game, Cup entry, match, or replay before those official public details are published.</p></section>`,
    false,
    "Game readiness is published independently from Cup entries and results. No account is needed to browse.",
    "games",
    {
      canonicalPath: path,
      description: `${game.name} readiness on Competios: ${catalogueStatusLabel(game.catalogueStatus)}.`,
    },
  );
}

function cataloguePage(
  env: WorkerEnv,
  catalogue: PublicCatalogueProjection,
  context: URLSearchParams,
): string {
  const cards = orderedSeries(catalogue.series)
    .map((series) => {
      const edition = series.currentEdition;
      const official = series.official
        ? '<span class="badge">Official association</span>'
        : "";
      const editionMarkup = edition
        ? `<p class="meta">${escapeHtml(edition.title)} · ${escapeHtml(dates(edition.dates))}<br>${escapeHtml(capacity(edition.capacity))}</p>`
        : '<p class="empty">No current edition has been published.</p>';
      return `<article class="card">${official}<h2><a href="/series/${encodeURIComponent(series.slug)}">${escapeHtml(series.title)}</a></h2><p>${escapeHtml(series.description)}</p>${editionMarkup}</article>`;
    })
    .join("");
  const competitionCards = catalogue.competitions
    .map(
      (competition) =>
        `<article class="card"><h2><a href="/competitions/${encodeURIComponent(competition.slug)}">${escapeHtml(competition.title)}</a></h2><p class="meta">${escapeHtml(dates(competition.dates))}<br>${escapeHtml(capacity(competition.capacity))}</p></article>`,
    )
    .join("");
  const telegram =
    context.size > 0
      ? '<p class="meta">A deep link kept only an opaque action reference. It grants no authority.</p>'
      : "";
  return document(
    env,
    "Public competitions",
    `<p class="eyebrow">Discover competitions</p><h1>Find your next competition.</h1><p>Every listing comes from a published, redacted Competios projection. Unlisted and unavailable records look the same as records that do not exist.</p>${telegram}<section aria-label="Series"><h2>Series</h2><div class="grid">${cards || '<p class="empty">No public series have been published yet.</p>'}</div></section><section aria-label="Competitions"><h2>Competitions</h2><div class="grid">${competitionCards || '<p class="empty">No public competitions have been published yet.</p>'}</div></section>`,
    false,
    undefined,
    "competitions",
  );
}

function formatMetric(value: number): string {
  return new Intl.NumberFormat("en", {
    notation: "compact",
    maximumFractionDigits: 1,
  }).format(value);
}

function momentumMarkup(momentum: PublicMomentum): string {
  return `<div class="stats" aria-label="Public momentum"><div><strong>${momentum.appliedCreators}</strong><span>public applicants</span></div><div><strong>${momentum.confirmedCreators}</strong><span>confirmed creators</span></div><div><strong>${escapeHtml(formatMetric(momentum.subscribersFollowers))}</strong><span>primary-channel followers</span></div><div><strong>${escapeHtml(formatMetric(momentum.monthlyViews))}</strong><span>monthly views</span></div></div><p class="meta">Counting rule: ${escapeHtml(momentum.receipt.countingRuleVersion)} · projection ${escapeHtml(momentum.receipt.sourceRevision)}</p>`;
}

function seriesPage(
  env: WorkerEnv,
  series: PublicSeriesProjection,
  context: URLSearchParams,
): string {
  const edition = series.currentEdition;
  const status = edition
    ? `<section class="card"><h2>${escapeHtml(edition.title)}</h2><p>${escapeHtml(dates(edition.dates))}</p><p>${escapeHtml(capacity(edition.capacity))}</p><p><a href="/series/${encodeURIComponent(series.slug)}/editions/${encodeURIComponent(edition.slug)}">View edition</a></p></section>`
    : '<p class="empty">The next edition has not been announced.</p>';
  const actions = (series.actions ?? [])
    .map((action) => actionLink(action, context))
    .join("");
  const applicationStatus = edition
    ? `<a class="button secondary" href="/series/${encodeURIComponent(series.slug)}/my-application?edition=${encodeURIComponent(edition.slug)}">Check my application</a>`
    : "";
  const official = series.official
    ? '<p><span class="badge">Official association</span></p>'
    : "";
  const telegram =
    context.size > 0
      ? '<p class="meta">This deep link kept only an opaque action/reference. It grants no authority.</p>'
      : "";
  const rules = series.rules?.length
    ? `<ul>${series.rules.map((rule) => `<li>${escapeHtml(rule)}</li>`).join("")}</ul>`
    : '<p class="empty">Rules have not been published.</p>';
  const creators = series.creators?.length
    ? `<div class="grid">${series.creators
        .map((creator) => {
          const metrics = creator.metrics
            ?.map(
              (metric) =>
                `${escapeHtml(metric.type)}: ${escapeHtml(formatMetric(metric.exactValue))} (${escapeHtml(metric.source)}, ${escapeHtml(metric.verificationStatus)})`,
            )
            .join(" · ");
          const primaryHref = safePublicHref(creator.primary.url);
          const primary = primaryHref
            ? `<a href="${escapeHtml(primaryHref)}" rel="nofollow noopener">${escapeHtml(creator.primary.platform)}</a>`
            : escapeHtml(creator.primary.platform);
          return `<article class="card"><span class="status">${escapeHtml(creator.status)}</span><h3>${escapeHtml(creator.displayName)}</h3><p>${primary}${creator.coarseRegion ? ` · ${escapeHtml(creator.coarseRegion)}` : ""}${creator.category ? ` · ${escapeHtml(creator.category)}` : ""}</p>${metrics ? `<p class="meta">${metrics}</p>` : ""}</article>`;
        })
        .join("")}</div>`
    : '<p class="empty">No creators have chosen to appear publicly yet.</p>';
  const history = series.history?.length
    ? `<div class="grid">${series.history.map((item) => `<article class="card"><h3><a href="/series/${encodeURIComponent(series.slug)}/editions/${encodeURIComponent(item.slug)}">${escapeHtml(item.title)}</a></h3><p>${escapeHtml(item.champion ? `Champion: ${item.champion}` : "Champion not yet decided")}</p></article>`).join("")}</div>`
    : '<p class="empty">No completed editions have been published yet.</p>';
  return document(
    env,
    series.title,
    `<p class="eyebrow">Tournament series</p><h1>${escapeHtml(series.title)}</h1>${official}<p>${escapeHtml(series.description)}</p>${telegram}<div class="actions">${actions}${applicationStatus}</div><h2>Current edition</h2>${status}<section id="momentum"><h2>Public momentum</h2>${momentumMarkup(series.momentum)}</section><section id="creators"><h2>Creators</h2>${creators}</section><section id="rules"><h2>Series rules</h2>${rules}</section><section><h2>History</h2>${history}</section>`,
  );
}

function fixtureMarkup(fixture: PublicFixture): string {
  const participants =
    fixture.participantDisplayNames?.join(" vs ") ??
    (fixture.status === "bye" ? "Explicit bye" : "Awaiting participants");
  const battle = fixture.battleTarget
    ? navigationHref(fixture.battleTarget)
    : undefined;
  return `<li class="fixture"><span class="status">Round ${fixture.round} · ${escapeHtml(fixture.status)}</span><strong>${escapeHtml(fixture.label)}</strong><span>${escapeHtml(participants)}</span>${fixture.winnerDisplayName ? `<span>Winner: ${escapeHtml(fixture.winnerDisplayName)}</span>` : ""}${battle ? `<a href="${escapeHtml(battle)}">Open battle</a>` : ""}</li>`;
}

function editionPage(
  env: WorkerEnv,
  series: PublicSeriesProjection,
  edition: PublicEditionProjection,
): string {
  const entrants = edition.entrants?.length
    ? `<div class="grid">${edition.entrants.map((entrant) => `<article class="card"><h3>${escapeHtml(entrant.displayName)}</h3><p><strong>Creator:</strong> ${escapeHtml(entrant.creatorDisplayName)}<br><strong>Community Champion:</strong> ${escapeHtml(entrant.communityChampionDisplayName)}</p></article>`).join("")}</div>`
    : '<p class="empty">Confirmed creator/champion teams will appear here.</p>';
  const qualifiers = edition.qualifiers?.length
    ? `<div class="grid">${edition.qualifiers.map((qualifier) => `<article class="card"><span class="status">${escapeHtml(qualifier.status)}</span><h3>${escapeHtml(qualifier.creatorDisplayName)}</h3><p>${escapeHtml(qualifier.sourceLabel ?? "Qualifier not announced")}</p>${qualifier.communityChampionDisplayName ? `<p>Community Champion: <strong>${escapeHtml(qualifier.communityChampionDisplayName)}</strong></p>` : ""}${qualifier.competitionSlug ? `<p><a href="/competitions/${encodeURIComponent(qualifier.competitionSlug)}">View qualifier</a></p>` : ""}</article>`).join("")}</div>`
    : '<p class="empty">Qualifiers will appear as creators confirm them.</p>';
  const fixtures = edition.fixtures?.length
    ? `<ol class="bracket">${edition.fixtures.map(fixtureMarkup).join("")}</ol>`
    : '<p class="empty">The bracket appears after entries lock. Nobody needs to do anything here yet.</p>';
  return document(
    env,
    edition.title,
    `<p class="eyebrow"><a href="/series/${encodeURIComponent(series.slug)}">${escapeHtml(series.title)}</a></p><h1>${escapeHtml(edition.title)}</h1><p>${escapeHtml(dates(edition.dates))}</p><p>${escapeHtml(capacity(edition.capacity))}</p><section><h2>Creator and Community Champion</h2><p>Each confirmed creator is paired with the winner of that creator’s community qualifier. Together they form one event-local entry.</p>${entrants}</section><section id="qualifiers"><h2>Qualifiers</h2>${qualifiers}</section><section><h2>Bracket and battles</h2>${fixtures}</section><section><h2>Champion</h2><p>${escapeHtml(edition.champion ?? "Not decided")}</p></section>`,
  );
}

function competitionPage(
  env: WorkerEnv,
  competition: PublicCompetitionProjection,
): string {
  const seriesLink = competition.seriesSlug
    ? `<p class="meta">Part of <a href="/series/${encodeURIComponent(competition.seriesSlug)}">its public series</a>.</p>`
    : "";
  const overview = competitionOverviewMarkup(
    competition,
    escapeHtml,
    seriesLink,
  );
  const entrantsBody = competitionEntrantsMarkup(
    competition.entrants,
    escapeHtml,
  );
  const fixturesBody = competitionFixturesMarkup(
    competition.fixtures,
    escapeHtml,
  );
  const standingsBody = competitionStandingsMarkup(
    competition.fixtures,
    escapeHtml,
    competition.format,
    competition.standings,
  );
  const standingsMeta =
    competition.format === "round-robin" &&
    competition.standings &&
    competition.standings.length > 0
      ? "Server-authoritative standings."
      : "Derived from completed fixtures. Tie-break: head-to-head → wins → name.";
  const standingsSection = standingsBody
    ? `<section aria-label="Standings"><h2>Standings</h2><p class="meta">${standingsMeta}</p>${standingsBody}</section>`
    : "";
  const championBody = competitionChampionMarkup(
    competition.champion,
    competition.status,
    escapeHtml,
  );
  return document(
    env,
    competition.title,
    `<p class="eyebrow">Competition</p><h1>${escapeHtml(competition.title)}</h1>${overview}<section aria-label="Entrants"><h2>Entrants</h2>${entrantsBody}</section><section aria-label="Fixtures and results"><h2>Fixtures and results</h2>${fixturesBody}</section>${standingsSection}<section aria-label="Champion"><h2>Champion</h2>${championBody}</section>`,
    false,
    undefined,
    undefined,
    {
      canonicalPath: `/competitions/${encodeURIComponent(competition.slug)}`,
      description: `${competition.title} — public competition results and progress on Competios.`,
    },
  );
}

function applicationPage(
  env: WorkerEnv,
  series: PublicSeriesProjection,
  editionSlug: string,
  notice: PublicDocument,
): string {
  const noticeHref = `/series/${encodeURIComponent(series.slug)}/application-privacy-notices/${encodeURIComponent(notice.version)}`;
  return document(
    env,
    `Apply to ${series.title}`,
    `<p class="eyebrow"><a href="/series/${encodeURIComponent(series.slug)}">${escapeHtml(series.title)}</a></p><h1>Creator application</h1><p>Fill this in without an account. Your draft stays only in this browser. When you submit, you will be asked to sign in and the same draft will continue.</p><form class="application" data-creator-application data-series="${escapeHtml(series.slug)}" data-edition="${escapeHtml(editionSlug)}"><input type="hidden" name="applicationNoticeVersion" value="${escapeHtml(notice.version)}"><div class="form-grid"><label>Public display name<input name="displayName" autocomplete="name" required maxlength="80"></label><label>Primary platform<select name="platform" required><option value="">Choose one</option><option>YouTube</option><option>Twitch</option><option>TikTok</option><option>Instagram</option><option>Other</option></select></label><label class="wide">Primary channel URL<input name="channelURL" type="url" inputmode="url" required maxlength="500" placeholder="https://…"></label><label>Country or broad region<input name="coarseRegion" maxlength="80"></label><label>Content category<input name="category" maxlength="80"></label><label class="wide">Private contact for organisers<input name="contact" autocomplete="email" maxlength="320" required></label><label class="wide">Why do you want to join?<textarea name="motivation" required maxlength="2000" rows="5"></textarea></label><label class="wide">How would you run your community qualifier?<textarea name="qualifierPlan" required maxlength="2000" rows="5"></textarea></label></div><fieldset><legend>Self-reported primary-channel metrics</legend><p class="meta">Enter your current exact numbers. These are creator-reported, not verified by the platform.</p><label>Audience measure<select name="audienceMetricType" required><option value="subscribers">Subscribers</option><option value="followers">Followers</option></select></label><label>Subscribers or followers<input name="audienceCount" type="number" inputmode="numeric" required min="0" max="9007199254740991" step="1"></label><label>Monthly views<input name="monthlyViews" type="number" inputmode="numeric" required min="0" max="9007199254740991" step="1"></label></fieldset><fieldset><legend>Public profile choices</legend><label class="check"><input type="checkbox" name="listingConsent"> Show my approved public profile in the creator directory.</label><label class="check"><input type="checkbox" name="metricsConsent"> Show my consented primary-channel metrics with their source and verification label.</label></fieldset><label class="check"><input type="checkbox" name="applicationNoticeAccepted" required> I confirm this application is accurate and I have read the <a href="${escapeHtml(noticeHref)}">${escapeHtml(notice.title)} (${escapeHtml(notice.version)})</a>.</label><p class="meta">Edition participation requirements are sent separately if your application is approved. You accept or decline those requirements before you can be confirmed.</p><p class="form-status" role="status" aria-live="polite" data-form-status></p><button class="button" type="submit">Sign in and submit</button></form>`,
    true,
  );
}

function publicDocumentPage(
  env: WorkerEnv,
  back: string,
  value: PublicDocument,
): string {
  return document(
    env,
    value.title,
    `<p class="eyebrow"><a href="${escapeHtml(back)}">Tournament series</a></p><h1>${escapeHtml(value.title)}</h1><p class="meta">Version ${escapeHtml(value.version)}</p>${value.blocks.map((block) => `<p>${escapeHtml(block)}</p>`).join("")}`,
  );
}

function creatorApplicationStatusPage(
  env: WorkerEnv,
  seriesSlug: string,
  editionSlug: string,
): string {
  const edition = validSlug(editionSlug)
    ? ` data-edition="${escapeHtml(editionSlug)}"`
    : "";
  const back = `/series/${encodeURIComponent(seriesSlug)}`;
  return document(
    env,
    "My creator application",
    `<p class="eyebrow"><a href="${back}">Tournament series</a></p><h1>My creator application</h1><p>Sign in with the account that submitted the application. Your private status and invitation choices are never cached in this page.</p><section class="card protected-panel" data-creator-application-status data-series="${escapeHtml(seriesSlug)}"${edition}><p class="form-status" role="status" aria-live="polite" data-protected-status>Sign in to view your current status.</p><button class="button" type="button" data-protected-sign-in>Sign in and view status</button><div data-protected-content hidden></div></section>`,
    true,
    "Private application information is shown only after sign-in and is never included in public listings.",
  );
}

function reviewerQueuePage(
  env: WorkerEnv,
  seriesSlug: string,
  editionSlug: string,
): string {
  const back = `/series/${encodeURIComponent(seriesSlug)}`;
  const edition = editionSlug ? ` value="${escapeHtml(editionSlug)}"` : "";
  const operations = editionSlug
    ? `<p><a class="button secondary" href="/series/${encodeURIComponent(seriesSlug)}/admin/operations?edition=${encodeURIComponent(editionSlug)}">Tournament operations</a></p>`
    : "";
  return document(
    env,
    "Review creator applications",
    `<p class="eyebrow"><a href="${back}">Tournament series</a></p><h1>Review creator applications</h1><p>This protected workspace keeps application review, private notes, invitation, and creator confirmation distinct. Every mutation is version-checked and safe to retry.</p>${operations}<section class="protected-panel" data-reviewer-queue data-series="${escapeHtml(seriesSlug)}"><label>Edition slug<input data-reviewer-edition required maxlength="64" pattern="[a-z0-9](?:[a-z0-9-]{0,62}[a-z0-9])?"${edition}></label><p class="form-status" role="status" aria-live="polite" data-protected-status>Reviewer sign-in is required after you choose an edition.</p><button class="button" type="button" data-protected-sign-in>Sign in as reviewer</button><div data-protected-content hidden><div class="toolbar"><label>Application state<select data-reviewer-filter><option value="">All states</option><option value="submitted">Submitted</option><option value="under-review">Under review</option><option value="shortlisted">Shortlisted</option><option value="approved">Approved</option><option value="declined">Declined</option><option value="withdrawn">Withdrawn</option></select></label></div><div class="review-list" data-reviewer-list></div><button class="button secondary" type="button" data-reviewer-next hidden>Load next page</button></div></section>`,
    true,
    "Protected organiser tools require reviewer authority; public association alone never grants access.",
  );
}

function organiserOperationsPage(
  env: WorkerEnv,
  seriesSlug: string,
  editionSlug: string,
): string {
  const back = `/series/${encodeURIComponent(seriesSlug)}/admin/applications?edition=${encodeURIComponent(editionSlug)}`;
  return document(
    env,
    "Tournament operations",
    `<p class="eyebrow"><a href="${back}">Review creator applications</a></p><h1>Tournament operations</h1><p>Creator → verified qualifier → community champion → exact two-person entry → bye-capable bracket → battle → verified result.</p><section class="card protected-panel" data-organiser-operations data-series="${escapeHtml(seriesSlug)}" data-edition="${escapeHtml(editionSlug)}"><h2>Protected operation choices</h2><p>This workspace only renders sealed choices issued for your current authority. Organisers never type internal IDs, authority evidence, source provenance, roster members, or results.</p><p class="form-status" role="status" aria-live="polite" data-protected-status>Sign in to load available tournament operations.</p><button class="button" type="button" data-protected-sign-in>Sign in and load operations</button><div data-protected-content hidden></div></section>`,
    true,
    "Tournament operations are protected and are never included in the public edition or competition projection.",
  );
}

function notFound(env: WorkerEnv, head = false): Response {
  return htmlResponse(
    404,
    document(
      env,
      "Not found",
      '<p class="eyebrow">Not found</p><h1>That public page is unavailable.</h1><p>It may not exist or may not be publicly listed.</p><p><a class="button" href="/competitions">Browse public competitions</a></p>',
    ),
    "no-store",
    undefined,
    head,
  );
}

function unavailable(env: WorkerEnv, head = false): Response {
  return htmlResponse(
    503,
    document(
      env,
      "Temporarily unavailable",
      '<p class="eyebrow">Temporarily unavailable</p><h1>Public listings are catching up.</h1><p>Please try again shortly.</p>',
    ),
    "no-store",
    undefined,
    head,
  );
}

function htmlResponse(
  status: number,
  body: string,
  cacheControl: string,
  etag?: string,
  head = false,
): Response {
  const headers = new Headers({
    ...HTML_HEADERS,
    ...SECURITY_HEADERS,
    "cache-control": cacheControl,
  });
  if (etag) headers.set("etag", etag);
  return new Response(head ? null : body, { status, headers });
}

async function routeEtag(
  path: string,
  context: URLSearchParams,
  projection: object,
): Promise<string> {
  const digest = await crypto.subtle.digest(
    "SHA-256",
    new TextEncoder().encode(
      JSON.stringify({ path, context: context.toString(), projection }),
    ),
  );
  return `W/\"${Array.from(new Uint8Array(digest))
    .map((byte) => byte.toString(16).padStart(2, "0"))
    .join("")}\"`;
}

export function formatExplorerEtag(
  path: string,
  context: URLSearchParams,
  buildRevision = ANGULAR_BUILD_REVISION,
  projection?: unknown,
): Promise<string> {
  return routeEtag(path, context, {
    buildRevision,
    projection: projection ?? null,
  });
}

async function publicResponse(
  request: Request,
  route: CanonicalRoute,
  context: URLSearchParams,
  page: string,
): Promise<Response> {
  const etag = await routeEtag(route.path, context, route.projection);
  const headers = new Headers({
    ...HTML_HEADERS,
    ...SECURITY_HEADERS,
    "cache-control":
      "public, max-age=0, s-maxage=300, stale-while-revalidate=300",
    etag,
  });
  if (request.headers.get("if-none-match") === etag)
    return new Response(null, { status: 304, headers });
  return new Response(request.method === "HEAD" ? null : page, { headers });
}

function canonicalRedirect(url: URL, path: string): Response {
  const location = new URL(
    withOpaqueContext(path, opaqueContext(url)),
    url.origin,
  );
  return new Response(null, {
    status: 308,
    headers: {
      ...SECURITY_HEADERS,
      location: location.toString(),
      "cache-control": "public, max-age=300",
    },
  });
}

function pathCanonicalRedirect(url: URL, path: string): Response {
  const location = new URL(url.origin);
  location.pathname = path;
  location.search = url.search;
  return new Response(null, {
    status: 308,
    headers: {
      ...SECURITY_HEADERS,
      location: location.toString(),
      "cache-control": "public, max-age=300",
    },
  });
}

function clientConfiguration(env: WorkerEnv): ClientConfiguration {
  const result: {
    productName: string;
    firebase?: NonNullable<ClientConfiguration["firebase"]>;
    appCheck?: NonNullable<ClientConfiguration["appCheck"]>;
  } = { productName: productName(env) };
  if (!env.FIREBASE_WEB_CONFIG) return result;
  try {
    const value: unknown = JSON.parse(env.FIREBASE_WEB_CONFIG);
    if (typeof value !== "object" || value === null) return result;
    const config = value as Record<string, unknown>;
    if (
      ["apiKey", "authDomain", "projectId", "appId"].every(
        (key) =>
          typeof config[key] === "string" && (config[key] as string).length > 0,
      )
    ) {
      result.firebase = {
        apiKey: config.apiKey as string,
        authDomain: config.authDomain as string,
        projectId: config.projectId as string,
        appId: config.appId as string,
      };
      const siteKey = env.FIREBASE_APP_CHECK_SITE_KEY;
      if (siteKey && validAppCheckSiteKey(siteKey))
        result.appCheck = { siteKey };
    }
  } catch {
    // Invalid host configuration is reported to the client as unavailable auth;
    // the raw value and parse error are never exposed.
  }
  return result;
}

function validAppCheckSiteKey(value: string): boolean {
  return (
    value === value.trim() &&
    /^[A-Za-z0-9_-]{30,128}$/.test(value) &&
    !/(?:secret|private|token)/i.test(value)
  );
}

function jsonResponse(
  value: unknown,
  status = 200,
  cacheControl = "no-store",
): Response {
  return new Response(JSON.stringify(value), {
    status,
    headers: {
      ...SECURITY_HEADERS,
      "content-type": "application/json; charset=utf-8",
      "cache-control": cacheControl,
    },
  });
}

async function proxyApi(
  request: Request,
  env: WorkerEnv,
  url: URL,
): Promise<Response> {
  const binding = competiosApi(env);
  if (!binding)
    return jsonResponse(
      {
        error: {
          code: "not_configured",
          message: "Competios API is not configured",
        },
      },
      503,
      "private, no-store",
    );
  if (!url.pathname.startsWith("/api/v1/"))
    return jsonResponse(
      { error: { code: "not_found", message: "not found" } },
      404,
      "private, no-store",
    );
  if (!["GET", "POST", "PATCH", "DELETE"].includes(request.method))
    return new Response(null, {
      status: 405,
      headers: {
        ...SECURITY_HEADERS,
        allow: "GET, POST, PATCH, DELETE",
        "cache-control": "private, no-store",
      },
    });
  const contentLength = Number(request.headers.get("content-length") ?? "0");
  if (!Number.isFinite(contentLength) || contentLength > MAX_PROXY_BODY_BYTES)
    return jsonResponse(
      {
        error: {
          code: "request_too_large",
          message: "request body is too large",
        },
      },
      413,
      "private, no-store",
    );
  const upstream = new URL(
    url.pathname.slice(4) + url.search,
    "https://competios.internal",
  );
  const headers = new Headers({ accept: "application/json" });
  for (const name of [
    "authorization",
    "content-type",
    "if-match",
    "idempotency-key",
    "x-firebase-appcheck",
  ]) {
    const value = request.headers.get(name);
    if (value) headers.set(name, value);
  }
  const init: RequestInit = {
    method: request.method,
    headers,
    redirect: "manual",
  };
  if (request.method !== "GET") {
    const body = await request.arrayBuffer();
    if (body.byteLength > MAX_PROXY_BODY_BYTES)
      return jsonResponse(
        {
          error: {
            code: "request_too_large",
            message: "request body is too large",
          },
        },
        413,
        "private, no-store",
      );
    init.body = body;
  }
  const upstreamRequest = new Request(upstream, init);
  let response: Response;
  try {
    response = await binding.fetch(upstreamRequest);
  } catch {
    return jsonResponse(
      { error: { code: "unavailable", message: "service unavailable" } },
      503,
      "private, no-store",
    );
  }
  const responseHeaders = new Headers({
    ...SECURITY_HEADERS,
    "cache-control": "private, no-store",
  });
  const contentType = response.headers.get("content-type");
  if (contentType) responseHeaders.set("content-type", contentType);
  const retryAfter = response.headers.get("retry-after");
  if (retryAfter) responseHeaders.set("retry-after", retryAfter);
  return new Response(response.body, {
    status: response.status,
    headers: responseHeaders,
  });
}

/** `/series/x/y` → `"series"`; `/` → `""`. */
function firstSegment(path: string): string {
  return path.split("/")[1] ?? "";
}

/**
 * A path the Worker keeps, as opposed to one the landing owns. `/` is NOT in
 * this set: the root belongs to the landing, and the catalogue that used to
 * live there is served from `/competitions`.
 */
function keptByWorker(path: string): boolean {
  return WORKER_PREFIXES.has(firstSegment(path));
}

/**
 * Serve a landing document from static assets.
 *
 * `run_worker_first: true` means the Worker sees every request before the
 * asset router does, so nothing the landing build emits resolves unless the
 * Worker asks for it explicitly. Returns `undefined` when the asset router has
 * nothing at that path, which is what lets the caller fall through to a 404 it
 * composes itself.
 */
async function landingAsset(
  request: Request,
  env: WorkerEnv,
): Promise<Response | undefined> {
  const asset = await env.ASSETS.fetch(request);
  if (asset.status === 404) return undefined;
  const headers = new Headers(asset.headers);
  // The Worker's own header set, verbatim — including the Content-Security-
  // Policy exactly as shipped. It is not narrowed to the directives a static
  // page happens to need: the same constant is stamped on the application
  // routes, where `script-src`'s reCAPTCHA origins, `connect-src`'s Firebase
  // identity and App Check endpoints and `frame-src`'s auth popups are all
  // load-bearing. One constant, one policy, no drift.
  for (const [key, value] of Object.entries(SECURITY_HEADERS))
    headers.set(key, value);
  headers.set(
    "cache-control",
    landingCacheControl(
      new URL(request.url).pathname,
      headers.get("content-type"),
    ),
  );
  return new Response(request.method === "HEAD" ? null : asset.body, {
    status: asset.status,
    headers,
  });
}

/**
 * Cache lifetime by asset class.
 *
 * The Worker's `/assets/*` branch hardcodes `public, max-age=3600`, which is
 * wrong for both of the landing's classes in opposite directions: build output
 * is content-hashed and can be cached forever, while an HTML document is the
 * thing a copy fix has to reach quickly.
 *
 * `/assets/*` keeps its existing hour — it is the application's bundle, served
 * by its own branch, and this Feature does not touch it.
 */
function landingCacheControl(path: string, contentType: string | null): string {
  // Content-hashed build output: the name changes when the bytes do.
  if (path.startsWith("/_astro/")) return "public, max-age=31536000, immutable";
  // Documents. Short, because copy changes must be able to land.
  if (contentType?.includes("text/html")) return "public, max-age=300";
  // Images, fonts and OG cards — and, at the same cadence, the small root
  // documents (`robots.txt`, the sitemaps, the web manifest, the favicons)
  // that are neither hashed nor HTML. A day is the Feature's figure for the
  // named classes and the honest default for the rest: they are rewritten by a
  // deploy, not by an editor.
  return "public, max-age=86400";
}

function applicationAssetCacheControl(path: string): string {
  if (/^\/assets\/angular\/.+-[A-Z0-9]{8,}\.(?:css|js)$/.test(path))
    return "public, max-age=31536000, immutable";
  return "public, max-age=3600";
}

async function handlePublic(
  request: Request,
  env: WorkerEnv,
  url: URL,
  waitUntil: WaitUntil,
): Promise<Response> {
  const binding = competiosApi(env);
  const head = request.method === "HEAD";
  const path = url.pathname;
  const context = opaqueContext(url);
  if (
    path === "/tournament-formats" ||
    /^\/tournament-formats\/[^/]+$/.test(path)
  ) {
    const slug = path.split("/")[2];
    if (slug && !FORMAT_EXPLORER_SLUGS.has(slug)) return notFound(env, head);
    return angularFormatExplorerResponse(request, env, path, context);
  }
  if (/^\/events(?:\/|$)/i.test(path)) {
    return handleAngularEventRoute(request, env, url, binding, path, context);
  }
  if (legacyEventAliasCandidate(path)) {
    if (!binding) return unavailable(env, head);
    try {
      const route = await new PublicApi(binding).eventRoute(request, path);
      if (!route.alias || route.canonicalPath === path)
        return unavailable(env, head);
      return canonicalRedirect(url, route.canonicalPath);
    } catch (error) {
      if (!(error instanceof PublicNotFoundError))
        return unavailable(env, head);
      // An unchanged Competition or Edition without a wrapper remains on its
      // preserved pre-Task-2 route until its explicit migration commits.
    }
  }
  if (path === "/games")
    return publicResponse(
      request,
      {
        path,
        projection: { revision: GAMES_CATALOGUE_REVISION, games: HOSTED_GAMES },
      },
      context,
      gamesCataloguePage(env),
    );
  const hostedGameMatch = /^\/games\/([^/]+)$/.exec(path);
  if (hostedGameMatch?.[1]) {
    const game = hostedGameBySlug(hostedGameMatch[1]);
    if (!game) return notFound(env, head);
    return publicResponse(
      request,
      { path, projection: { revision: GAMES_CATALOGUE_REVISION, game } },
      context,
      hostedGamePage(env, game),
    );
  }
  if (keptByWorker(path))
    return handleKeptRoute(request, env, url, binding, path, context, head);
  return handleLandingNamespace(
    request,
    env,
    url,
    binding,
    path,
    head,
    waitUntil,
  );
}

function legacyEventAliasCandidate(path: string): boolean {
  return (
    /^\/competitions\/[^/]+\/?$/i.test(path) ||
    /^\/series\/[^/]+\/editions\/[^/]+\/?$/i.test(path)
  );
}

function canonicalStaticEventPath(path: string): string | undefined {
  const trimmed =
    path.length > 1 && path.endsWith("/") ? path.slice(0, -1) : path;
  if (trimmed.toLowerCase() === "/events") return "/events";
  if (trimmed.toLowerCase() === "/events/new") return "/events/new";
  const manage = /^\/events\/(.+)\/manage$/i.exec(trimmed);
  if (manage?.[1]) {
    const eventPath = `/events/${manage[1].toLowerCase()}`;
    if (validCanonicalEventPath(eventPath)) return `${eventPath}/manage`;
  }
  const register = /^\/events\/(.+)\/register$/i.exec(trimmed);
  if (register?.[1]) {
    const eventPath = `/events/${register[1].toLowerCase()}`;
    if (validCanonicalEventPath(eventPath)) return `${eventPath}/register`;
  }
  return undefined;
}

function eventSsrContext(snapshot: EventSsrSnapshot): object {
  const unavailableProjection = () =>
    Promise.reject(new Error("SSR Event projection was not prefetched"));
  return {
    eventApi: {
      listEvents: () =>
        snapshot.events
          ? Promise.resolve(snapshot.events)
          : unavailableProjection(),
      sports: () =>
        snapshot.sports
          ? Promise.resolve(snapshot.sports)
          : unavailableProjection(),
      activities: () =>
        snapshot.activities
          ? Promise.resolve(snapshot.activities)
          : unavailableProjection(),
      getEvent: (path: string) => {
        const expected = snapshot.event?.canonicalPath.slice("/events/".length);
        return snapshot.event && path === expected
          ? Promise.resolve(snapshot.event)
          : unavailableProjection();
      },
      getTournament: (eventPath: string, tournamentSlug: string) => {
        const expectedPath = snapshot.tournament?.eventCanonicalPath.slice(
          "/events/".length,
        );
        return snapshot.tournament &&
          eventPath === expectedPath &&
          tournamentSlug === snapshot.tournament.tournament.slug
          ? Promise.resolve(snapshot.tournament)
          : unavailableProjection();
      },
    },
  };
}

async function handleAngularEventRoute(
  request: Request,
  env: WorkerEnv,
  url: URL,
  binding: ApiBinding | undefined,
  path: string,
  context: URLSearchParams,
): Promise<Response> {
  const head = request.method === "HEAD";
  const staticPath = canonicalStaticEventPath(path);
  if (staticPath) {
    if (path !== staticPath) return pathCanonicalRedirect(url, staticPath);
    if (staticPath.endsWith("/manage")) {
      return angularFormatExplorerResponse(request, env, staticPath, context, {
        private: true,
      });
    }
    if (staticPath.endsWith("/register")) {
      if (!binding) return unavailable(env, head);
      try {
        const eventPath = staticPath.slice("/events/".length, -"/register".length);
        const event = await new PublicApi(binding).event(request, `/events/${eventPath}`);
        const snapshot = { event };
        return angularFormatExplorerResponse(request, env, staticPath, context, {
          projection: snapshot,
          requestContext: eventSsrContext(snapshot),
        });
      } catch {
        return unavailable(env, head);
      }
    }
    if (staticPath === "/events/new") {
      if (!binding) return unavailable(env, head);
      try {
        const api = new PublicApi(binding);
        const [sports, activities] = await Promise.all([
          api.sportDescriptors(request),
          api.activityDescriptors(request),
        ]);
        const snapshot = { sports, activities };
        return angularFormatExplorerResponse(
          request,
          env,
          staticPath,
          context,
          {
            private: true,
            requestContext: eventSsrContext(snapshot),
          },
        );
      } catch {
        return unavailable(env, head);
      }
    }
    if (!binding) return unavailable(env, head);
    try {
      const events = await new PublicApi(binding).events(request);
      const snapshot = { events };
      return angularFormatExplorerResponse(request, env, staticPath, context, {
        projection: snapshot,
        requestContext: eventSsrContext(snapshot),
      });
    } catch {
      return unavailable(env, head);
    }
  }

  if (!binding) return unavailable(env, head);
  const api = new PublicApi(binding);
  try {
    const route = await api.eventRoute(request, path);
    if (route.alias || route.canonicalPath !== path)
      return canonicalRedirect(url, route.canonicalPath);
    if (validCanonicalTournamentPath(route.canonicalPath)) {
      const tournament = await api.tournament(request, route.canonicalPath);
      const snapshot = { tournament };
      return angularFormatExplorerResponse(
        request,
        env,
        route.canonicalPath,
        context,
        {
          projection: snapshot,
          requestContext: eventSsrContext(snapshot),
        },
      );
    }
    if (validCanonicalEventPath(route.canonicalPath)) {
      const event = await api.event(request, route.canonicalPath);
      const snapshot = { event };
      return angularFormatExplorerResponse(
        request,
        env,
        route.canonicalPath,
        context,
        {
          projection: snapshot,
          requestContext: eventSsrContext(snapshot),
        },
      );
    }
    return notFound(env, head);
  } catch (error) {
    if (error instanceof PublicNotFoundError) return notFound(env, head);
    return unavailable(env, head);
  }
}

type AngularResponseOptions = Readonly<{
  projection?: unknown;
  requestContext?: unknown;
  private?: boolean;
}>;

async function angularFormatExplorerResponse(
  request: Request,
  env: WorkerEnv,
  path: string,
  context: URLSearchParams,
  options: AngularResponseOptions = {},
): Promise<Response> {
  const etag = options.private
    ? undefined
    : await formatExplorerEtag(
        path,
        context,
        ANGULAR_BUILD_REVISION,
        options.projection,
      );
  const cacheControl = options.private
    ? "private, no-store"
    : "public, max-age=0, s-maxage=300, stale-while-revalidate=300";
  const headers = new Headers({
    ...HTML_HEADERS,
    ...SECURITY_HEADERS,
    "cache-control": cacheControl,
  });
  if (etag) headers.set("etag", etag);
  if (etag && request.headers.get("if-none-match") === etag)
    return new Response(null, { status: 304, headers });
  if (request.method === "HEAD")
    return new Response(null, { status: 200, headers });
  try {
    const rendered = await (
      env.ANGULAR_FORMAT_RENDERER ?? renderAngularFormatExplorer
    )(request, options.requestContext);
    if (!rendered.ok) return unavailable(env, request.method === "HEAD");
    if (request.method === "HEAD") {
      return new Response(null, { status: rendered.status, headers });
    }
    const body = await ensureAngularAuthBoundaryScript(rendered);
    return new Response(body, {
      status: rendered.status,
      headers,
    });
  } catch (error) {
    console.error(
      JSON.stringify({
        message: "Angular tournament format rendering failed",
        error: error instanceof Error ? error.message : String(error),
        stack: error instanceof Error ? error.stack : undefined,
        path,
      }),
    );
    return unavailable(env, request.method === "HEAD");
  }
}

/** Angular SSR pages need site.js so Google sign-in works on create/register submit. */
async function ensureAngularAuthBoundaryScript(
  rendered: Response,
): Promise<string> {
  const html = await rendered.text();
  if (html.includes("/assets/site.js")) return html;
  const tag = '<script type="module" src="/assets/site.js"></script>';
  if (html.includes("</body>")) {
    return html.replace("</body>", `${tag}</body>`);
  }
  return `${html}${tag}`;
}

/**
 * Everything the Worker keeps, unchanged — including how it fails.
 *
 * The `!binding` guard used to short-circuit the whole of `handlePublic`,
 * returning 503 for every path that was neither `/` nor `/games`. That cannot
 * distinguish a kept route from a landing document, so it would have taken
 * every landing page to 503 whenever `COMPETIOS_API` was absent. Moving it
 * behind the kept-route match fixes that without the opposite error: a blanket
 * fallthrough would turn each of these 503s into a landing 404, and would
 * resolve `/` from `index.html` — releasing the root three tasks before the
 * task that is allowed to.
 */
async function handleKeptRoute(
  request: Request,
  env: WorkerEnv,
  url: URL,
  binding: ApiBinding | undefined,
  path: string,
  context: URLSearchParams,
  head: boolean,
): Promise<Response> {
  if (!binding) return unavailable(env, head);
  const api = new PublicApi(binding);
  try {
    // The public catalogue, at its new mount point. Only the path changed:
    // the page is still composed from the same projection, still
    // origin-neutral, and still labelled from `PRODUCT_NAME`. An empty
    // catalogue now renders its own empty states rather than standing in for a
    // home page — the home is the landing's, and it is a static asset.
    if (path === "/competitions") {
      const catalogue = await api.catalogue(request);
      return publicResponse(
        request,
        { path, projection: catalogue },
        context,
        cataloguePage(env, catalogue, context),
      );
    }
    const applicationStatusMatch = /^\/series\/([^/]+)\/my-application$/.exec(
      path,
    );
    if (applicationStatusMatch?.[1] && validSlug(applicationStatusMatch[1])) {
      if (
        [...url.searchParams.keys()].some((key) => key !== "edition") ||
        url.searchParams.getAll("edition").length > 1
      )
        return notFound(env, head);
      const editionSlug = url.searchParams.get("edition") ?? "";
      if (editionSlug && !validSlug(editionSlug)) return notFound(env, head);
      return htmlResponse(
        200,
        creatorApplicationStatusPage(
          env,
          applicationStatusMatch[1],
          editionSlug,
        ),
        "private, no-store",
        undefined,
        head,
      );
    }
    const reviewerQueueMatch = /^\/series\/([^/]+)\/admin\/applications$/.exec(
      path,
    );
    if (reviewerQueueMatch?.[1] && validSlug(reviewerQueueMatch[1])) {
      if (
        [...url.searchParams.keys()].some((key) => key !== "edition") ||
        url.searchParams.getAll("edition").length > 1
      )
        return notFound(env, head);
      const editionSlug = url.searchParams.get("edition") ?? "";
      if (editionSlug && !validSlug(editionSlug)) return notFound(env, head);
      return htmlResponse(
        200,
        reviewerQueuePage(env, reviewerQueueMatch[1], editionSlug),
        "private, no-store",
        undefined,
        head,
      );
    }
    const organiserOperationsMatch =
      /^\/series\/([^/]+)\/admin\/operations$/.exec(path);
    if (
      organiserOperationsMatch?.[1] &&
      validSlug(organiserOperationsMatch[1])
    ) {
      if (
        [...url.searchParams.keys()].some((key) => key !== "edition") ||
        url.searchParams.getAll("edition").length !== 1
      )
        return notFound(env, head);
      const editionSlug = url.searchParams.get("edition") ?? "";
      if (!validSlug(editionSlug)) return notFound(env, head);
      return htmlResponse(
        200,
        organiserOperationsPage(env, organiserOperationsMatch[1], editionSlug),
        "private, no-store",
        undefined,
        head,
      );
    }
    const seriesMatch = /^\/series\/([^/]+)$/.exec(path);
    if (seriesMatch?.[1]) {
      const series = await api.series(request, seriesMatch[1]);
      return publicResponse(
        request,
        { path, projection: series },
        context,
        seriesPage(env, series, context),
      );
    }
    const applicationMatch = /^\/series\/([^/]+)\/apply$/.exec(path);
    if (applicationMatch?.[1]) {
      const editionSlug = url.searchParams.get("edition") ?? "";
      if (!validSlug(editionSlug)) return notFound(env, head);
      const [series, notice] = await Promise.all([
        api.series(request, applicationMatch[1]),
        api.currentApplicationPrivacyNotice(request, applicationMatch[1]),
      ]);
      if (!series.currentEdition || series.currentEdition.slug !== editionSlug)
        return notFound(env, head);
      return htmlResponse(
        200,
        applicationPage(env, series, editionSlug, notice),
        "private, no-store",
        undefined,
        request.method === "HEAD",
      );
    }
    const noticeMatch =
      /^\/series\/([^/]+)\/application-privacy-notices\/([^/]+)$/.exec(path);
    if (noticeMatch?.[1] && noticeMatch[2]) {
      const value = await api.applicationPrivacyNotice(
        request,
        noticeMatch[1],
        noticeMatch[2],
      );
      return publicResponse(
        request,
        { path, projection: value },
        context,
        publicDocumentPage(
          env,
          `/series/${encodeURIComponent(noticeMatch[1])}`,
          value,
        ),
      );
    }
    const requirementsMatch =
      /^\/series\/([^/]+)\/editions\/([^/]+)\/participation-requirements\/([^/]+)$/.exec(
        path,
      );
    if (
      requirementsMatch?.[1] &&
      requirementsMatch[2] &&
      requirementsMatch[3]
    ) {
      const value = await api.participationRequirements(
        request,
        requirementsMatch[1],
        requirementsMatch[2],
        requirementsMatch[3],
      );
      return publicResponse(
        request,
        { path, projection: value },
        context,
        publicDocumentPage(
          env,
          `/series/${encodeURIComponent(requirementsMatch[1])}/editions/${encodeURIComponent(requirementsMatch[2])}`,
          value,
        ),
      );
    }
    const editionMatch = /^\/series\/([^/]+)\/editions\/([^/]+)$/.exec(path);
    if (editionMatch?.[1] && editionMatch[2]) {
      const [series, edition] = await Promise.all([
        api.series(request, editionMatch[1]),
        api.edition(request, editionMatch[1], editionMatch[2]),
      ]);
      return publicResponse(
        request,
        { path, projection: { series, edition } },
        context,
        editionPage(env, series, edition),
      );
    }
    const competitionMatch = /^\/competitions\/([^/]+)$/.exec(path);
    if (competitionMatch?.[1]) {
      const competition = await api.competition(request, competitionMatch[1]);
      return publicResponse(
        request,
        { path, projection: competition },
        context,
        competitionPage(env, competition),
      );
    }
  } catch (error) {
    // `/` is no longer here to special-case. Every projection-backed route
    // keeps the behaviour it already had.
    if (error instanceof PublicNotFoundError) return notFound(env, head);
    return unavailable(env, head);
  }
  return notFound(env, head);
}

/**
 * A landing locale, section or root entry can collide with a competition alias
 * created after the deploy, because alias slugs are backend data resolved at
 * request time. The landing wins — a marketing URL is stable and public, and
 * the competition stays reachable at its canonical `/competitions/:slug` — but
 * the collision must not be silent, or the organiser never learns to rename.
 *
 * The check runs on `waitUntil`, off the response path: proving a slug is
 * shadowed costs an API round-trip, and paying it on every `/es` would be a
 * latency tax on the common case to report the rare one.
 */
function reportShadowedAlias(
  request: Request,
  binding: ApiBinding | undefined,
  segment: string,
  rule: "locale" | "section" | "root entry",
  waitUntil: WaitUntil,
): void {
  if (!binding || !waitUntil) return;
  waitUntil(
    (async () => {
      try {
        const canonicalSlug = await new PublicApi(binding).alias(
          request,
          segment,
        );
        console.warn(
          JSON.stringify({
            event: "landing-shadows-alias",
            segment,
            rule,
            canonicalPath: `/competitions/${encodeURIComponent(canonicalSlug)}`,
            message: `the landing ${rule} "${segment}" shadows a live competition alias; the competition is still reachable at its canonical path`,
          }),
        );
      } catch {
        // No alias by that name: nothing is shadowed, and a projection outage
        // must never turn into noise on a static page's request path.
      }
    })(),
  );
}

/**
 * The landing's own 404, in the language the visitor was reading.
 *
 * A dead link under `/uk/` answering in English is a worse answer than a 404,
 * and a mistyped single segment is overwhelmingly a visitor rather than an API
 * caller — so both get a page with the site's own navigation instead of the
 * Worker's `document()` shell. Every route the Worker keeps still gets that
 * shell, unchanged.
 */
async function landingNotFound(
  request: Request,
  env: WorkerEnv,
  path: string,
  head: boolean,
): Promise<Response> {
  const segment = firstSegment(path);
  const localised =
    LANDING_LOCALES.has(segment) && segment !== LANDING_DEFAULT_LOCALE;
  const documentPath = localised ? `/${segment}/404` : "/404.html";
  const asset = await env.ASSETS.fetch(
    new Request(new URL(documentPath, request.url), { method: "GET" }),
  );
  if (asset.status !== 200) return notFound(env, head);
  const headers = new Headers(asset.headers);
  for (const [key, value] of Object.entries(SECURITY_HEADERS))
    headers.set(key, value);
  headers.set("cache-control", "no-store");
  return new Response(head ? null : asset.body, { status: 404, headers });
}

/**
 * The single-segment rules, then the alias catch-all, then the landing's own
 * documents, then the locale-aware 404.
 *
 * Order is the whole contract, and it is the reason this Feature exists:
 * ordering alone was never enough, because the alias catch-all owns the ENTIRE
 * single-segment namespace. A manifest carrying only section names leaves
 * `/es` … `/tr` to the alias; one carrying only the built top level leaves
 * `/pricing` to it; one omitting root entries leaves `/robots.txt` and the
 * sitemap to it — and with the sitemap, the whole delivery mechanism the
 * indexing flag depends on. Rules 1-3 together partition everything the build
 * emits at the root, so nothing it produces reaches rule 4 by omission.
 */
async function handleLandingNamespace(
  request: Request,
  env: WorkerEnv,
  url: URL,
  binding: ApiBinding | undefined,
  path: string,
  head: boolean,
  waitUntil: WaitUntil,
): Promise<Response> {
  const singleSegment = /^\/([^/]+)$/.exec(path)?.[1];
  if (singleSegment) {
    // Rule 1 — a locale code. The default locale redirects to the bare root so
    // the English home keeps exactly one URL; every other locale SERVES its
    // own home, and is never redirected to `/es/es`.
    if (LANDING_LOCALES.has(singleSegment)) {
      reportShadowedAlias(request, binding, singleSegment, "locale", waitUntil);
      if (singleSegment === LANDING_DEFAULT_LOCALE)
        return pathCanonicalRedirect(url, "/");
      return (
        (await landingAsset(request, env)) ??
        landingNotFound(request, env, path, head)
      );
    }

    // Rule 2 — a section name. Every single-segment landing path is by
    // construction a bare section, so a redirect is always the behaviour here;
    // the document itself is served from the locale-prefixed URL.
    if (LANDING_SECTIONS.has(singleSegment)) {
      reportShadowedAlias(
        request,
        binding,
        singleSegment,
        "section",
        waitUntil,
      );
      return pathCanonicalRedirect(
        url,
        `/${LANDING_DEFAULT_LOCALE}/${singleSegment}`,
      );
    }

    // Rule 3 — a root entry: `robots.txt`, the sitemaps, the favicons, the web
    // manifest. Served with its own content type. No redirect.
    if (LANDING_ROOT_ENTRIES.has(singleSegment)) {
      reportShadowedAlias(
        request,
        binding,
        singleSegment,
        "root entry",
        waitUntil,
      );
      return (
        (await landingAsset(request, env)) ??
        landingNotFound(request, env, path, head)
      );
    }

    // Rule 4 — the alias catch-all, exactly as it behaves today. A single
    // segment is a competition alias until proved otherwise, and an alias
    // needs the projection, so with no binding this fails as it does today.
    if (!binding) return unavailable(env, head);
    try {
      const canonicalSlug = await new PublicApi(binding).alias(
        request,
        singleSegment,
      );
      return canonicalRedirect(
        url,
        `/competitions/${encodeURIComponent(canonicalSlug)}`,
      );
    } catch (error) {
      if (error instanceof PublicNotFoundError)
        return landingNotFound(request, env, path, head);
      return unavailable(env, head);
    }
  }
  return (
    (await landingAsset(request, env)) ??
    landingNotFound(request, env, path, head)
  );
}

/**
 * `ExecutionContext.waitUntil`, or `undefined` when there is none. Optional so
 * the exported handler stays callable as `handleRequest(request, env)` — every
 * existing test does, and the only thing it buys is the off-response-path
 * shadowed-alias report.
 */
export type WaitUntil = ((promise: Promise<unknown>) => void) | undefined;

export async function handleRequest(
  request: Request,
  env: WorkerEnv,
  waitUntil?: WaitUntil,
): Promise<Response> {
  const url = new URL(request.url);
  if (url.hostname === "www.competios.com") {
    url.protocol = "https:";
    url.hostname = "competios.com";
    url.port = "";
    return new Response(null, {
      status: 308,
      headers: {
        ...SECURITY_HEADERS,
        location: url.toString(),
        "cache-control": "public, max-age=3600",
      },
    });
  }
  const path = url.pathname;
  if (path.startsWith("/assets/")) {
    if (request.method !== "GET" && request.method !== "HEAD")
      return new Response(null, {
        status: 405,
        headers: {
          ...SECURITY_HEADERS,
          allow: "GET, HEAD",
          "cache-control": "no-store",
        },
      });
    const asset = await env.ASSETS.fetch(request);
    const headers = new Headers(asset.headers);
    for (const [key, value] of Object.entries(SECURITY_HEADERS))
      headers.set(key, value);
    // A successful conditional request is 304, for which Response.ok is false.
    // It still represents the same valid content-hashed asset and must retain
    // the immutable policy advertised by its preceding 200 response.
    const successfulAssetResponse = asset.ok || asset.status === 304;
    headers.set(
      "cache-control",
      successfulAssetResponse ? applicationAssetCacheControl(path) : "no-store",
    );
    return new Response(request.method === "HEAD" ? null : asset.body, {
      status: asset.status,
      headers,
    });
  }
  if (path === "/api/v1/public/client-config") {
    if (request.method !== "GET" && request.method !== "HEAD")
      return new Response(null, {
        status: 405,
        headers: {
          ...SECURITY_HEADERS,
          allow: "GET, HEAD",
          "cache-control": "no-store",
        },
      });
    const response = jsonResponse(
      clientConfiguration(env),
      200,
      "public, max-age=300",
    );
    return request.method === "HEAD"
      ? new Response(null, {
          status: response.status,
          headers: response.headers,
        })
      : response;
  }
  if (path.startsWith("/api/")) return proxyApi(request, env, url);
  if (request.method !== "GET" && request.method !== "HEAD")
    return new Response(null, {
      status: 405,
      headers: {
        ...SECURITY_HEADERS,
        allow: "GET, HEAD",
        "cache-control": "no-store",
      },
    });
  if (
    path.length > 1 &&
    path.endsWith("/") &&
    !/^\/events(?:\/|$)/i.test(path) &&
    !legacyEventAliasCandidate(path)
  ) {
    return pathCanonicalRedirect(url, path.slice(0, -1));
  }
  return handlePublic(request, env, url, waitUntil);
}

export default {
  fetch: (request, env, ctx) =>
    handleRequest(request, env, (promise) => ctx.waitUntil(promise)),
} satisfies ExportedHandler<WorkerEnv>;
