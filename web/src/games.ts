/**
 * The hosted-games catalogue. Its content is a compile-time constant, so the
 * pages are prerendered into the asset directory by
 * `scripts/static-routing.mjs` and served as free static assets; the Worker
 * never renders them at request time.
 */
import { document, escapeHtml, type ProductEnv } from "./document";

type CatalogueStatus = "in-preparation" | "upcoming" | "available";
export type HostedGame = Readonly<{
  slug: string;
  name: string;
  catalogueStatus: CatalogueStatus;
  summary: string;
  availabilityNote: string;
}>;

export const HOSTED_GAMES: readonly HostedGame[] = [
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

export function gamesCataloguePage(env: ProductEnv): string {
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

export function hostedGamePage(env: ProductEnv, game: HostedGame): string {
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

/**
 * Every hosted-game page as `{ file, html }`, `file` relative to the asset
 * directory. `html_handling: drop-trailing-slash` serves `games/index.html` at
 * `/games` and `games/<slug>/index.html` at `/games/<slug>`.
 */
export function staticGamePages(
  env: ProductEnv,
): readonly Readonly<{ path: string; file: string; html: string }>[] {
  return [
    { path: "/games", file: "games/index.html", html: gamesCataloguePage(env) },
    ...HOSTED_GAMES.map((game) => ({
      path: `/games/${encodeURIComponent(game.slug)}`,
      file: `games/${game.slug}/index.html`,
      html: hostedGamePage(env, game),
    })),
  ];
}
