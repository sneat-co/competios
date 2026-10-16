import { describe, expect, it } from "vitest";
import { handleRequest, type WorkerEnv } from "../src/worker";
import routeManifest from "../../landings/src/routing/route-manifest.json";

/**
 * The landing half of the Worker's routing, now that `run_worker_first` lists
 * only the dynamic prefixes and `not_found_handling` is `"none"`: everything
 * the landing build emits is served by the asset router (its headers and
 * redirects are asserted in `static-routing.test.ts`), so the Worker sees a
 * landing-namespace request only when the asset router had nothing there.
 * What is left for code is the historical single-segment alias, the
 * locale-aware 404, and the catalogue at `/competitions`.
 */

const HTML = "text/html; charset=utf-8";
const document = (marker: string) => ({ body: `<!doctype html><html><body data-landing>${marker}</body></html>`, type: HTML });

/**
 * The documents the merged distribution actually contains — generated from the
 * real route manifest, so a locale or section added to the landing shows up
 * here rather than in a second hand-maintained list.
 */
const DOCUMENTS: Record<string, { body: string; type: string }> = {
  "/index.html": document("astro home"),
  "/404.html": document("astro english 404"),
  "/robots.txt": { body: "User-agent: *\nAllow: /\n", type: "text/plain; charset=utf-8" },
  "/sitemap-index.xml": { body: '<?xml version="1.0"?><sitemapindex/>', type: "application/xml" },
  "/sitemap-0.xml": { body: '<?xml version="1.0"?><urlset/>', type: "application/xml" },
  "/favicon.svg": { body: "<svg/>", type: "image/svg+xml" },
  "/favicon.ico": { body: "icon-bytes", type: "image/vnd.microsoft.icon" },
  "/manifest.webmanifest": { body: "{}", type: "application/manifest+json" },
  "/_astro/site.CAFEBABE.css": { body: ".a{}", type: "text/css" },
  "/assets/site.css": { body: "body { color: white; }", type: "text/css" },
};
for (const locale of routeManifest.locales) {
  DOCUMENTS[`/${locale}/index.html`] = document(`astro ${locale} home`);
  DOCUMENTS[`/${locale}/404/index.html`] = document(`astro ${locale} 404`);
  for (const section of routeManifest.sections) {
    DOCUMENTS[`/${locale}/${section}/index.html`] = document(`astro ${locale} ${section}`);
  }
}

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

function boundEnv(observed: string[] = [], aliasCalls: string[] = [], aliases: Record<string, string> = { "live-alias": "season-1" }): WorkerEnv {
  return {
    ASSETS: assetsFor(observed),
    COMPETIOS_API: {
      fetch: async (request: Request) => {
        const path = new URL(request.url).pathname;
        const alias = /^\/v0\/api4competios\/v1\/public\/competition-aliases\/(.+)$/.exec(path);
        if (alias?.[1]) {
          aliasCalls.push(alias[1]);
          const canonicalSlug = aliases[alias[1]];
          if (canonicalSlug) return Response.json({ canonicalSlug });
          return Response.json({ error: { code: "not_found" } }, { status: 404 });
        }
        if (path === "/v0/api4competios/v1/public/catalogue") {
          return Response.json({ revision: "catalogue-r1", series: [], competitions: [] });
        }
        const competition = /^\/v0\/api4competios\/v1\/public\/competitions\/(.+)$/.exec(path);
        // Only competitions an alias actually points at exist here, so
        // `/competitions/missing` still 404s the way the Worker's own tests
        // expect.
        if (competition?.[1] && Object.values(aliases).includes(competition[1])) {
          return Response.json({
            slug: competition[1],
            title: "A competition",
            revision: "competition-r1",
            status: "enrolling",
            format: "single-elimination",
            dates: "not-announced",
            capacity: { minimum: 2, target: 4, maximum: 8, confirmed: 0 },
            entrants: [],
            fixtures: [],
          });
        }
        return Response.json({ error: { code: "not_found" } }, { status: 404 });
      },
    },
  };
}

describe("a landing-namespace miss", () => {
  it("returns a 404 rather than a stray asset when the distribution has nothing there", async () => {
    const response = await handleRequest(new Request("https://competios.com/es/nowhere"), boundEnv());
    expect(response.status).toBe(404);
  });

  it("never asks the projection about a multi-segment miss", async () => {
    const aliasCalls: string[] = [];
    const response = await handleRequest(new Request("https://competios.com/deep/nowhere"), boundEnv([], aliasCalls));
    expect(response.status).toBe(404);
    expect(aliasCalls).toEqual([]);
  });

  it("answers a miss under a Worker-owned static prefix with the Worker's own 404, binding or not", async () => {
    for (const env of [boundEnv(), unboundEnv()]) {
      for (const path of ["/assets/missing.js", "/games/not-a-game", "/games/not-a-game/extra"]) {
        const response = await handleRequest(new Request(`https://competios.com${path}`), env);
        expect(response.status, path).toBe(404);
        expect(await response.text(), path).toContain("That public page is unavailable");
      }
    }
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

  it("does not resolve a Worker-owned prefix from static assets", async () => {
    const observed: string[] = [];
    for (const path of ["/series", "/series/missing"]) {
      const response = await handleRequest(new Request(`https://competios.com${path}`), boundEnv(observed));
      expect(response.status, path).toBe(404);
    }
    // `/competitions` is the catalogue's new mount point — a kept route now,
    // and still never an asset lookup.
    const catalogue = await handleRequest(new Request("https://competios.com/competitions"), boundEnv(observed));
    expect(catalogue.status).toBe(200);
    expect(await catalogue.text()).toContain("Find your next competition.");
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

});

describe("locale-preserving 404s", () => {
  it("answers a dead link under a locale prefix in that locale", async () => {
    const response = await handleRequest(new Request("https://competios.com/uk/does-not-exist"), boundEnv());
    expect(response.status).toBe(404);
    expect(await response.text()).toContain("astro uk 404");
  });

  it("answers an unresolved single segment with the landing's own English 404, not the Worker's shell", async () => {
    const response = await handleRequest(new Request("https://competios.com/does-not-exist"), boundEnv());
    expect(response.status).toBe(404);
    const body = await response.text();
    expect(body).toContain("astro english 404");
    expect(body).not.toContain("That public page is unavailable");
  });

  it("uses the English 404 for a dead link under the default locale prefix", async () => {
    const response = await handleRequest(new Request("https://competios.com/en/does-not-exist"), boundEnv());
    expect(response.status).toBe(404);
    expect(await response.text()).toContain("astro english 404");
  });

  it("leaves every route the Worker keeps on the Worker's own 404", async () => {
    for (const path of ["/competitions/missing", "/series/missing", "/games/not-a-game"]) {
      const response = await handleRequest(new Request(`https://competios.com${path}`), boundEnv());
      expect(response.status, path).toBe(404);
      expect(await response.text(), path).toContain("That public page is unavailable");
    }
  });

  it("never caches a 404", async () => {
    const response = await handleRequest(new Request("https://competios.com/uk/does-not-exist"), boundEnv());
    expect(response.headers.get("cache-control")).toBe("no-store");
  });
});

describe("the catalogue at its new mount point", () => {
  it("serves the public catalogue at /competitions", async () => {
    const response = await handleRequest(new Request("https://competios.com/competitions"), boundEnv());
    expect(response.status).toBe(200);
    expect(await response.text()).toContain("Find your next competition.");
  });

  it("stays origin-neutral and labelled from PRODUCT_NAME", async () => {
    const env = { ...boundEnv(), PRODUCT_NAME: "Competios.com" };
    const response = await handleRequest(new Request("https://preview.example/competitions"), env);
    const body = await response.text();
    expect(body).toContain("<title>Public competitions · Competios.com</title>");
    // Not one absolute URL anywhere: the catalogue is served on whatever host
    // asked for it, and moving its mount point did not change that.
    expect(body).not.toContain("https://competios.com");
  });

  it("renders its own empty states rather than standing in for a home page", async () => {
    const empty: WorkerEnv = {
      ASSETS: boundEnv().ASSETS,
      COMPETIOS_API: { fetch: async () => Response.json({ revision: "empty-r1", series: [], competitions: [] }) },
    };
    const response = await handleRequest(new Request("https://competios.com/competitions"), empty);
    const body = await response.text();
    expect(response.status).toBe(200);
    expect(body).toContain("No public series have been published yet.");
    expect(body).toContain("No public competitions have been published yet.");
    expect(body).not.toContain("Make every match matter");
  });

  it("is 503 when the projection is unavailable, like every other kept route", async () => {
    const response = await handleRequest(new Request("https://competios.com/competitions"), { ASSETS: boundEnv().ASSETS });
    expect(response.status).toBe(503);
    expect(await response.text()).toContain("Public listings are catching up");
  });

  it("is reachable from the Worker's own pages", async () => {
    const page = await handleRequest(new Request("https://competios.com/series/missing"), boundEnv());
    expect(await page.text()).toContain('href="/competitions"');
  });
});
