/**
 * The HTML shell shared by every Worker-rendered page and by the hosted-game
 * pages that `scripts/static-routing.mjs` prerenders into the asset
 * directory at build time. It lives outside `worker.ts` so the build can
 * render those static pages without importing the Angular SSR bundle.
 */
export type ProductEnv = Readonly<{ PRODUCT_NAME?: string }>;
export type Seo = Readonly<{ canonicalPath: string; description: string }>;

export const DEFAULT_PRODUCT_NAME = "Competios.com";

export function productName(env: ProductEnv): string {
  const value = env.PRODUCT_NAME?.trim();
  return value && value.length <= 80 ? value : DEFAULT_PRODUCT_NAME;
}

export function escapeHtml(value: string): string {
  return value.replace(
    /[&<>'"]/g,
    (character) =>
      ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", "'": "&#39;", '"': "&quot;" })[
        character
      ] ?? character,
  );
}

export function document(
  env: ProductEnv,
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
