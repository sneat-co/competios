import { AngularAppEngine, createRequestHandler } from '@angular/ssr';

const angularApp = new AngularAppEngine();

/** Web-standard request handler for the Competios.com Worker mount. */
export const fetch = (request: Request): Promise<Response> =>
  angularApp.handle(request).then((response) => response ?? new Response('Not found', { status: 404 }));

export default createRequestHandler(fetch);
