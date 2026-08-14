/**
 * Angular's platform-neutral server build leaves the deprecated `xhr2` fallback
 * as an external dynamic import. Competios SSR always installs HttpClient's
 * fetch backend, so resolving this module is a fail-closed guard for Wrangler:
 * any accidental return to server-side XHR fails clearly instead of bundling
 * the Node-only and redirect-unsafe implementation into the Worker.
 */
class UnsupportedXmlHttpRequest {
  constructor() {
    throw new Error('Angular Worker SSR must use the fetch HttpClient backend');
  }
}

export default { XMLHttpRequest: UnsupportedXmlHttpRequest };
