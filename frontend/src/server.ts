import { AngularAppEngine, createRequestHandler } from '@angular/ssr';
import type { EventSsrRequestContext } from './app/events/event-api.service';

const angularApp = new AngularAppEngine();

/** Web-standard request handler for the Competios.com Worker mount. */
export const fetch = (request: Request, context?: EventSsrRequestContext): Promise<Response> =>
  angularApp
    .handle(request, context)
    .then((response) => response ?? new Response('Not found', { status: 404 }));

export default createRequestHandler(fetch);
