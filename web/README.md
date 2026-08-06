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

The initial application JavaScript has an enforced 30 KiB gzip budget.
Firebase Auth is a separate lazy chunk and is fetched only after submit; the
catalogue, Series, edition and bracket pages load neither bundle.

Run `pnpm install`, then `pnpm test`, `pnpm build`, `pnpm check:types`,
`pnpm dry-run`, and `pnpm startup`.
