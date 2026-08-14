import { describe, expect, it } from "vitest";
import { handleRequest, type WorkerEnv } from "../src/worker";

/**
 * The landing half of the Worker's routing: the static-asset fallthrough that
 * `run_worker_first: true` makes mandatory, and the narrowing of the
 * `!binding` guard that had to happen with it.
 *
 * The existing `worker.test.ts` is left untouched. Its assertions are the
 * contract the Feature promises not to move — kept routes serving exactly as
 * they do today, including how they fail — so it is more useful as an
 * unmodified witness than as a file to extend.
 */

/** The documents the merged distribution actually contains, near enough. */
const DOCUMENTS: Record<string, { body: string; type: string }> = {
  "/index.html": { body: "<!doctype html><html lang=\"en\"><body>astro home</body></html>", type: "text/html; charset=utf-8" },
  "/404.html": { body: "<!doctype html><html lang=\"en\"><body>astro english 404</body></html>", type: "text/html; charset=utf-8" },
  "/es/index.html": { body: "<!doctype html><html lang=\"es\"><body>astro es home</body></html>", type: "text/html; charset=utf-8" },
  "/uk/index.html": { body: "<!doctype html><html lang=\"uk\"><body>astro uk home</body></html>", type: "text/html; charset=utf-8" },
  "/en/pricing/index.html": { body: "<!doctype html><html lang=\"en\"><body>astro en pricing</body></html>", type: "text/html; charset=utf-8" },
  "/es/pricing/index.html": { body: "<!doctype html><html lang=\"es\"><body>astro es pricing</body></html>", type: "text/html; charset=utf-8" },
  "/uk/pricing/index.html": { body: "<!doctype html><html lang=\"uk\"><body>astro uk pricing</body></html>", type: "text/html; charset=utf-8" },
  "/uk/404/index.html": { body: "<!doctype html><html lang=\"uk\"><body>astro uk 404</body></html>", type: "text/html; charset=utf-8" },
  "/robots.txt": { body: "User-agent: *\nAllow: /\n", type: "text/plain; charset=utf-8" },
  "/sitemap-index.xml": { body: "<?xml version=\"1.0\"?><sitemapindex/>", type: "application/xml" },
  "/favicon.svg": { body: "<svg/>", type: "image/svg+xml" },
  "/favicon.ico": { body: "icon-bytes", type: "image/x-icon" },
  "/manifest.webmanifest": { body: "{}", type: "application/manifest+json" },
  "/_astro/site.CAFEBABE.css": { body: ".a{}", type: "text/css" },
  "/assets/site.css": { body: "body { color: white; }", type: "text/css" },
};

/**
 * Stands in for Cloudflare's asset router with
 * `"html_handling": "drop-trailing-slash"`: a slashless path resolves either
 * `<path>.html` or `<path>/index.html`, and anything unknown is a 404 — which
 * is the signal the Worker's fallthrough depends on.
 */
function assetsFor(observed: string[] = []): WorkerEnv["ASSETS"] {
  return {
    fetch: async (request: Request) => {
      const path = new URL(request.url).pathname;
      observed.push(path);
      const document = DOCUMENTS[path] ?? DOCUMENTS[`${path}.html`] ?? DOCUMENTS[`${path}/index.html`] ?? DOCUMENTS[path === "/" ? "/index.html" : ""];
      if (!document) return new Response("not found", { status: 404 });
      return new Response(document.body, { status: 200, headers: { "content-type": document.type } });
    },
  };
}

/** No projection binding at all — the degraded case the guard used to mishandle. */
function unboundEnv(observed: string[] = []): WorkerEnv {
  return { ASSETS: assetsFor(observed) };
}

function boundEnv(observed: string[] = [], aliasCalls: string[] = []): WorkerEnv {
  return {
    ASSETS: assetsFor(observed),
    COMPETIOS_API: {
      fetch: async (request: Request) => {
        const path = new URL(request.url).pathname;
        const alias = /^\/v0\/api4competios\/v1\/public\/competition-aliases\/(.+)$/.exec(path);
        if (alias?.[1]) {
          aliasCalls.push(alias[1]);
          if (alias[1] === "live-alias") return Response.json({ canonicalSlug: "season-1" });
          return Response.json({ error: { code: "not_found" } }, { status: 404 });
        }
        if (path === "/v0/api4competios/v1/public/catalogue") {
          return Response.json({ revision: "catalogue-r1", series: [], competitions: [] });
        }
        return Response.json({ error: { code: "not_found" } }, { status: 404 });
      },
    },
  };
}

describe("static-asset fallthrough for landing documents", () => {
  it("serves a locale-prefixed landing document, which run_worker_first makes the Worker's job", async () => {
    for (const [path, marker] of [
      ["/es/pricing", "astro es pricing"],
      ["/uk/pricing", "astro uk pricing"],
      ["/en/pricing", "astro en pricing"],
    ] as const) {
      const response = await handleRequest(new Request(`https://competios.com${path}`), boundEnv());
      expect(response.status, path).toBe(200);
      expect(await response.text(), path).toContain(marker);
    }
  });

  it("serves content-hashed build output", async () => {
    const response = await handleRequest(new Request("https://competios.com/_astro/site.CAFEBABE.css"), boundEnv());
    expect(response.status).toBe(200);
    expect(response.headers.get("content-type")).toContain("text/css");
  });

  it("stamps the Worker's security headers on a landing document", async () => {
    const response = await handleRequest(new Request("https://competios.com/es/pricing"), boundEnv());
    expect(response.headers.get("content-security-policy")).toBe(
      (await handleRequest(new Request("https://competios.com/games"), boundEnv())).headers.get("content-security-policy"),
    );
    expect(response.headers.get("x-frame-options")).toBe("DENY");
    expect(response.headers.get("referrer-policy")).toBe("no-referrer");
  });

  it("keeps HEAD body-free for a landing document", async () => {
    const response = await handleRequest(new Request("https://competios.com/es/pricing", { method: "HEAD" }), boundEnv());
    expect(response.status).toBe(200);
    expect(await response.text()).toBe("");
  });

  it("returns a 404 rather than a stray asset when the distribution has nothing there", async () => {
    const response = await handleRequest(new Request("https://competios.com/es/nowhere"), boundEnv());
    expect(response.status).toBe(404);
  });

  it("never reaches the fallthrough for the root, which is still the Worker's", async () => {
    const observed: string[] = [];
    const response = await handleRequest(new Request("https://competios.com/"), boundEnv(observed));
    expect(response.status).toBe(200);
    expect(await response.text()).not.toContain("astro home");
    expect(observed).toEqual([]);
  });
});

describe("the binding guard no longer swallows the landing", () => {
  it("still fails a kept projection route exactly as it does today", async () => {
    for (const path of ["/series/anything", "/series/anything/editions/season-1", "/competitions/anything"]) {
      const response = await handleRequest(new Request(`https://competios.com${path}`), unboundEnv());
      expect(response.status, path).toBe(503);
      expect(await response.text(), path).toContain("Public listings are catching up");
    }
  });

  it("still serves the in-Worker landing at the root with no binding", async () => {
    const response = await handleRequest(new Request("https://competios.com/"), unboundEnv());
    expect(response.status).toBe(200);
    expect(await response.text()).toContain("Make every match matter");
  });

  it("serves landing documents even with no binding, because they are static", async () => {
    const response = await handleRequest(new Request("https://competios.com/uk/pricing"), unboundEnv());
    expect(response.status).toBe(200);
    expect(await response.text()).toContain("astro uk pricing");
  });

  it("keeps the hosted-game pages binding-free, as before", async () => {
    const games = await handleRequest(new Request("https://competios.com/games"), unboundEnv());
    const chess = await handleRequest(new Request("https://competios.com/games/chess-raiders"), unboundEnv());
    expect(games.status).toBe(200);
    expect(chess.status).toBe(200);
  });

  it("does not resolve a Worker-owned prefix from static assets", async () => {
    const observed: string[] = [];
    for (const path of ["/series", "/competitions", "/games/not-a-game/extra"]) {
      const response = await handleRequest(new Request(`https://competios.com${path}`), boundEnv(observed));
      expect(response.status, path).toBe(404);
    }
    expect(observed).toEqual([]);
  });
});

describe("the single-segment alias still owns what it owned", () => {
  it("resolves a live alias to its canonical competition", async () => {
    const aliasCalls: string[] = [];
    const response = await handleRequest(new Request("https://competios.com/live-alias"), boundEnv([], aliasCalls));
    expect(response.status).toBe(308);
    expect(response.headers.get("location")).toBe("https://competios.com/competitions/season-1");
    expect(aliasCalls).toEqual(["live-alias"]);
  });

  it("404s an unresolved single segment", async () => {
    const response = await handleRequest(new Request("https://competios.com/not-an-alias"), boundEnv());
    expect(response.status).toBe(404);
  });

  it("fails a single segment with no binding as it does today", async () => {
    const response = await handleRequest(new Request("https://competios.com/anything"), unboundEnv());
    expect(response.status).toBe(503);
  });

  it("keeps favicon.ico out of the alias lookup and lets it reach the assets", async () => {
    const aliasCalls: string[] = [];
    const response = await handleRequest(new Request("https://competios.com/favicon.ico"), boundEnv([], aliasCalls));
    expect(response.status).toBe(200);
    expect(aliasCalls).toEqual([]);
  });
});
