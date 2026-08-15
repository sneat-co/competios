export type AngularFormatRenderer = (
  request: Request,
  context?: unknown,
) => Promise<Response>;

/**
 * The Angular build emits a web-standard handler. Keeping this dynamic import
 * behind the route adapter prevents it from becoming a second Worker or host;
 * Wrangler bundles it into this one Worker after `build:angular` has emitted
 * the server bundle.
 */
export async function renderAngularFormatExplorer(
  request: Request,
  context?: unknown,
): Promise<Response> {
  // Angular CLI emits this generated module after `build:angular`; it has no
  // source declaration file, so its public web-standard handler is asserted.
  const module =
    // @ts-expect-error generated SSR bundle has no TypeScript declaration
    (await import("../../frontend/dist/competios-web/server/server.mjs")) as {
      default: AngularFormatRenderer;
    };
  return module.default(request, context);
}
