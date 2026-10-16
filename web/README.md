# Competios public surface

Origin-neutral Cloudflare Worker root mount for public, redacted Competios
projections. `PRODUCT_NAME` controls the current public product label
(`competios.com` today); no projection, receipt, callback or link stores that
label or a hostname, so a later Competios.com cutover is a host-only change.

Routes are `/`, `/series/:slug`,
`/series/:slug/editions/:edition`, `/competitions/:slug`, and the safe
historical `/:competition` alias. Creator applications are prepared at
`/series/:slug/apply?edition=:edition`. The complete form works anonymously and
saves only in browser local storage. Firebase sign-in starts on submit, and an
ID token is sent only to the same-origin API proxy; tokens are never persisted
by this client.

## Authority boundary

The Worker requires a `COMPETIOS_API` service binding. Production binds the
existing account-owned `sneat-api-proxy` Worker and prefixes calls with the
validated `COMPETIOS_API_BASE_PATH` (`/v0/api4competios`). It never contains a CRCC
fixture, derives official status from a slug, reads Firestore, or accepts a
browser-supplied Space/role assertion. The bound service provides:

- `GET /v1/public/catalogue`
- `GET /v1/public/series/:slug`
- `GET /v1/public/series/:slug/editions/:edition`
- `GET /v1/public/competitions/:slug`
- `GET /v1/public/competition-aliases/:alias`
- authenticated application/review command routes under `/v1/…`

Browser `/api/v1/…` calls are forwarded through that binding with selected
Bearer, App Check and idempotency headers. Cookies and forwarding headers are
never forwarded. Protected responses are always `private, no-store`.

`FIREBASE_WEB_CONFIG` is a host variable containing the public Firebase Web
configuration JSON. `FIREBASE_APP_CHECK_SITE_KEY` optionally publishes a
validated reCAPTCHA v3 site key alongside it. When that site key is published,
the backend transport deployment must use required App Check mode; optional or
disabled transport modes are only valid while client App Check configuration is
absent. The host passes that fact to `api4competios.Config` through
`ClientAppCheckConfigured`, and production handler construction fails closed on
any mismatch. An absent or malformed Firebase configuration leaves public browsing
and drafting available while submit fails honestly as unconfigured.

Both non-secret values may be managed in the Cloudflare dashboard.
`wrangler.jsonc` therefore sets top-level `keep_vars: true`; CI deployments
must retain that setting so publishing code cannot erase dashboard-managed
Firebase or reCAPTCHA v3 configuration. The reCAPTCHA secret remains in the
Firebase/Google registration and is never a Worker variable.

The initial application JavaScript has an enforced 30 KiB gzip budget.
Firebase Auth is a separate lazy chunk and is fetched only after submit; the
catalogue, Series, edition and bracket pages load neither bundle.

## One Worker, one artifact

`competios.com` and `www.competios.com` are Custom Domains on this Worker,
which takes the whole hostname — so the marketing landing in
[`../landings`](../landings/README.md) cannot be a Worker of its own. It ships
inside this one, as static assets.

`pnpm build` therefore produces the merged distribution rather than just this
package's client bundle:

1. `wrangler types` and `tsc --noEmit`
2. `build:client` — esbuild bundles `src/client.ts` to `public/assets/` and
   measures the 30 KiB gzip budget on `public/assets/site.js`
3. `build:landing` — installs and builds `landings/`, merges `web/public`
   (including `_headers`) over `landings/dist/`, then runs
   `scripts/static-routing.mjs`, which writes `_redirects` from the landing
   route manifest and prerenders the `/games` pages from `src/games.ts`
4. the budget again, this time against `../landings/dist/assets/site.js` — the
   file the deploy actually publishes, so a merge that dropped or shadowed the
   entry point fails here rather than shipping unmeasured

`wrangler.jsonc` points `assets.directory` at `../landings/dist`. Because `pnpm verify` runs `pnpm build`
before `wrangler check startup` and `wrangler deploy --dry-run`, verification
works in a checkout where `landings/dist/` has never been built.

## What runs code, and what is a static asset

Static asset requests are free; Worker invocations count against the
account's daily Workers quota. `run_worker_first` therefore lists only the
paths whose response needs code — `/api/*` (client configuration from host
variables, and the `sneat-api-proxy` service-binding proxy), `/events`,
`/competitions` and `/series/*` (pages rendered from backend projections) and
`/tournament-formats` (Angular SSR). Everything else — the landing, `/games`,
`/assets/*`, `/_astro/*` — is served by the asset router, with security and
cache headers from `public/_headers` and the locale and bare-section
redirects from the generated `_redirects`.

`not_found_handling` is `"none"`, so an asset miss still reaches the Worker: a
single-segment miss is a historical competition alias that only the backend
can resolve, and anything else gets the locale-aware 404. `www.competios.com`
is redirected to the apex by the Worker only on Worker paths; static paths
need a zone redirect rule for that host.

Run `pnpm install`, then `pnpm test`, `pnpm build`, `pnpm check:types`,
`pnpm dry-run`, and `pnpm startup` — or `pnpm verify` for all of it in the
order the release uses.
