// @ts-check
import { defineConfig } from 'astro/config';

/**
 * Two settings here are load-bearing for the Feature rather than taste:
 *
 * `trailingSlash: 'never'` — the site's canonical URLs carry no trailing
 * slash, agreeing with the Worker's existing 308 normalisation instead of
 * changing it. `web/wrangler.jsonc` sets `"html_handling":
 * "drop-trailing-slash"` so Cloudflare's asset resolution agrees too.
 *
 * `build.inlineStylesheets: 'never'` and `vite.build.assetsInlineLimit: 0` —
 * the Worker stamps `style-src 'self'; script-src 'self'` on landing
 * responses and this Feature keeps that policy unrelaxed, so every stylesheet
 * and script must be an external file. Astro's default ('auto') inlines small
 * stylesheets, which would silently break the policy the first time a page's
 * CSS happened to fall under the threshold.
 *
 * The sitemap is emitted by `scripts/sitemap.mjs` rather than
 * `@astrojs/sitemap`: REQ: locale-indexing-flag excludes a locale declared
 * `indexed: false` from the sitemap entirely, and the sitemap documents must
 * exist and answer 200 even when no locale is indexed yet — neither of which
 * the integration's page filter expresses.
 */
export default defineConfig({
  site: 'https://competios.com',
  trailingSlash: 'never',
  build: {
    format: 'directory',
    inlineStylesheets: 'never',
    assets: '_astro',
  },
  vite: {
    build: {
      assetsInlineLimit: 0,
    },
  },
});
