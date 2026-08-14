import { afterEach, describe, expect, it, vi } from "vitest";
import { handleRequest, type WorkerEnv } from "../src/worker";
import routeManifest from "../../landings/src/routing/route-manifest.json";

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

  it("serves the Astro home at the root, which the landing now owns", async () => {
    const observed: string[] = [];
    const response = await handleRequest(new Request("https://competios.com/"), boundEnv(observed));
    expect(response.status).toBe(200);
    expect(await response.text()).toContain("astro home");
    expect(observed).toEqual(["/"]);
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

  it("serves the home at the root with no binding, because it is a static asset", async () => {
    const response = await handleRequest(new Request("https://competios.com/"), unboundEnv());
    expect(response.status).toBe(200);
    expect(await response.text()).toContain("astro home");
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
    for (const path of ["/series", "/games/not-a-game/extra"]) {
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

  it("keeps favicon.ico out of the alias lookup and lets it reach the assets", async () => {
    const aliasCalls: string[] = [];
    const response = await handleRequest(new Request("https://competios.com/favicon.ico"), boundEnv([], aliasCalls));
    expect(response.status).toBe(200);
    expect(aliasCalls).toEqual([]);
  });
});

/**
 * Collects the promises a real `ExecutionContext.waitUntil` would keep alive,
 * so a test can await the off-response-path work instead of racing it.
 */
function deferred(): { waitUntil: (promise: Promise<unknown>) => void; settle: () => Promise<unknown[]> } {
  const pending: Promise<unknown>[] = [];
  return { waitUntil: (promise) => void pending.push(promise), settle: () => Promise.all(pending) };
}

afterEach(() => {
  vi.restoreAllMocks();
});

describe("single-segment rule 1: a locale code", () => {
  it("redirects the default locale to the bare root, so the English home has one URL", async () => {
    const aliasCalls: string[] = [];
    const response = await handleRequest(new Request("https://competios.com/en"), boundEnv([], aliasCalls));
    expect(response.status).toBe(308);
    expect(response.headers.get("location")).toBe("https://competios.com/");
    expect(aliasCalls).toEqual([]);
  });

  it("serves every other locale's home, never redirecting it to /es/es", async () => {
    for (const locale of routeManifest.locales.filter((code) => code !== routeManifest.defaultLocale)) {
      const aliasCalls: string[] = [];
      const response = await handleRequest(new Request(`https://competios.com/${locale}`), boundEnv([], aliasCalls));
      expect(response.status, locale).toBe(200);
      expect(await response.text(), locale).toContain(`astro ${locale} home`);
      expect(aliasCalls, locale).toEqual([]);
    }
  });

  it("keeps the query on the default-locale redirect", async () => {
    const response = await handleRequest(new Request("https://competios.com/en?utm_source=post"), boundEnv());
    expect(response.headers.get("location")).toBe("https://competios.com/?utm_source=post");
  });
});

describe("single-segment rule 2: a bare section name", () => {
  it("redirects to its locale-prefixed twin without consulting the alias", async () => {
    const aliasCalls: string[] = [];
    const response = await handleRequest(new Request("https://competios.com/pricing"), boundEnv([], aliasCalls));
    expect(response.status).toBe(308);
    expect(response.headers.get("location")).toBe("https://competios.com/en/pricing");
    expect(aliasCalls).toEqual([]);
  });

  it("covers every section the build emitted, with no hand-edited list", async () => {
    for (const section of routeManifest.sections) {
      const response = await handleRequest(new Request(`https://competios.com/${section}`), boundEnv());
      expect(response.status, section).toBe(308);
      expect(response.headers.get("location"), section).toBe(`https://competios.com/${routeManifest.defaultLocale}/${section}`);
    }
  });
});

describe("single-segment rule 3: a root entry", () => {
  it("serves each root entry with its own content type and no alias lookup", async () => {
    for (const [entry, type] of [
      ["robots.txt", "text/plain"],
      ["sitemap-index.xml", "application/xml"],
      ["sitemap-0.xml", "application/xml"],
      ["favicon.svg", "image/svg+xml"],
      ["favicon.ico", "image/vnd.microsoft.icon"],
      ["manifest.webmanifest", "application/manifest+json"],
    ] as const) {
      const aliasCalls: string[] = [];
      const response = await handleRequest(new Request(`https://competios.com/${entry}`), boundEnv([], aliasCalls));
      expect(response.status, entry).toBe(200);
      expect(response.headers.get("content-type"), entry).toContain(type);
      expect(aliasCalls, entry).toEqual([]);
    }
  });

  it("claims every root entry the manifest carries, so a new one cannot reach the alias", async () => {
    for (const entry of routeManifest.rootEntries) {
      const aliasCalls: string[] = [];
      await handleRequest(new Request(`https://competios.com/${entry}`), boundEnv([], aliasCalls));
      expect(aliasCalls, entry).toEqual([]);
    }
  });
});

describe("single-segment rule 4: the alias catch-all, unchanged", () => {
  it("resolves a segment in none of the three manifest sets", async () => {
    const aliasCalls: string[] = [];
    const response = await handleRequest(new Request("https://competios.com/live-alias"), boundEnv([], aliasCalls));
    expect(response.status).toBe(308);
    expect(response.headers.get("location")).toBe("https://competios.com/competitions/season-1");
    expect(aliasCalls).toEqual(["live-alias"]);
  });
});

describe("a live alias shadowed by the landing", () => {
  it("gives the landing the URL, keeps the competition canonical, and says so", async () => {
    const warn = vi.spyOn(console, "warn").mockImplementation(() => {});
    const context = deferred();
    const aliasCalls: string[] = [];
    // `pricing` is a landing section AND, here, a live competition alias.
    const env = boundEnv([], aliasCalls, { pricing: "pricing-cup-2026" });

    const response = await handleRequest(new Request("https://competios.com/pricing"), env, context.waitUntil);
    expect(response.status).toBe(308);
    expect(response.headers.get("location")).toBe("https://competios.com/en/pricing");

    await context.settle();
    expect(aliasCalls).toEqual(["pricing"]);
    const report = JSON.parse(warn.mock.calls.at(-1)?.[0] as string);
    expect(report).toMatchObject({
      event: "landing-shadows-alias",
      segment: "pricing",
      rule: "section",
      canonicalPath: "/competitions/pricing-cup-2026",
    });

    // The competition is still reachable at its canonical path.
    const canonical = await handleRequest(new Request("https://competios.com/competitions/pricing-cup-2026"), env);
    expect(canonical.status).not.toBe(404);
  });

  it("reports a locale code shadowing an alias too, and the locale still wins", async () => {
    const warn = vi.spyOn(console, "warn").mockImplementation(() => {});
    const context = deferred();
    const env = boundEnv([], [], { es: "spanish-open" });

    const response = await handleRequest(new Request("https://competios.com/es"), env, context.waitUntil);
    expect(response.status).toBe(200);
    expect(await response.text()).toContain("astro es home");

    await context.settle();
    expect(JSON.parse(warn.mock.calls.at(-1)?.[0] as string)).toMatchObject({ event: "landing-shadows-alias", segment: "es", rule: "locale" });
  });

  it("stays silent when nothing is shadowed", async () => {
    const warn = vi.spyOn(console, "warn").mockImplementation(() => {});
    const context = deferred();
    await handleRequest(new Request("https://competios.com/pricing"), boundEnv(), context.waitUntil);
    await context.settle();
    expect(warn).not.toHaveBeenCalled();
  });

  it("costs the response path nothing: the redirect does not await the alias", async () => {
    const aliasCalls: string[] = [];
    const response = await handleRequest(new Request("https://competios.com/pricing"), boundEnv([], aliasCalls, { pricing: "pricing-cup-2026" }));
    expect(response.status).toBe(308);
    // No ExecutionContext was supplied, so no shadow check ran at all.
    expect(aliasCalls).toEqual([]);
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

describe("landing response headers and cache policy", () => {
  it("stamps the Worker's security headers byte for byte, CSP included", async () => {
    const landing = await handleRequest(new Request("https://competios.com/es/pricing"), boundEnv());
    const kept = await handleRequest(new Request("https://competios.com/games"), boundEnv());
    for (const header of [
      "content-security-policy",
      "cross-origin-opener-policy",
      "cross-origin-resource-policy",
      "permissions-policy",
      "referrer-policy",
      "x-content-type-options",
      "x-frame-options",
    ]) {
      expect(landing.headers.get(header), header).toBe(kept.headers.get(header));
      expect(landing.headers.get(header), header).not.toBeNull();
    }
  });

  it("keeps the shipped policy unrelaxed — no inline allowance was added for the landing", async () => {
    const policy = (await handleRequest(new Request("https://competios.com/es/pricing"), boundEnv())).headers.get("content-security-policy") ?? "";
    expect(policy).not.toContain("unsafe-inline");
    expect(policy).not.toContain("unsafe-eval");
    // The application's own directives survive: narrowing the policy to what a
    // static page needs would break App Check and Firebase sign-in.
    expect(policy).toContain("https://www.gstatic.com/recaptcha/");
    expect(policy).toContain("https://content-firebaseappcheck.googleapis.com");
    expect(policy).toContain("frame-ancestors 'none'");
  });

  it("caches content-hashed build output forever", async () => {
    const response = await handleRequest(new Request("https://competios.com/_astro/site.CAFEBABE.css"), boundEnv());
    expect(response.headers.get("cache-control")).toBe("public, max-age=31536000, immutable");
  });

  it("caches landing documents briefly, so a copy fix can land", async () => {
    for (const path of ["/es/pricing", "/uk", "/en/pricing"]) {
      const response = await handleRequest(new Request(`https://competios.com${path}`), boundEnv());
      expect(response.headers.get("cache-control"), path).toBe("public, max-age=300");
    }
  });

  it("caches images, icons and the small root documents for a day", async () => {
    for (const path of ["/favicon.svg", "/favicon.ico", "/robots.txt", "/sitemap-index.xml", "/manifest.webmanifest"]) {
      const response = await handleRequest(new Request(`https://competios.com${path}`), boundEnv());
      expect(response.headers.get("cache-control"), path).toBe("public, max-age=86400");
    }
  });

  it("leaves /assets/* at the hour it has always had", async () => {
    const response = await handleRequest(new Request("https://competios.com/assets/site.css"), boundEnv());
    expect(response.headers.get("cache-control")).toBe("public, max-age=3600");
  });
});

describe("the root belongs to the landing", () => {
  it("returns the Astro home at /, not the catalogue and not a former in-Worker page", async () => {
    const response = await handleRequest(new Request("https://competios.com/"), boundEnv());
    const body = await response.text();
    expect(response.status).toBe(200);
    expect(body).toContain("astro home");
    expect(body).not.toContain("Find your next competition.");
    expect(body).not.toContain("Make every match matter");
  });

  it("still returns the home when the projection is unavailable, because it is a static asset", async () => {
    const outage: WorkerEnv = {
      ASSETS: boundEnv().ASSETS,
      COMPETIOS_API: { fetch: async () => Response.json({ error: { code: "unavailable" } }, { status: 503 }) },
    };
    const response = await handleRequest(new Request("https://competios.com/"), outage);
    expect(response.status).toBe(200);
    expect(await response.text()).toContain("astro home");
  });

  it("never consults the projection to serve the root", async () => {
    const aliasCalls: string[] = [];
    const seen: string[] = [];
    const env = boundEnv(seen, aliasCalls);
    const spied: WorkerEnv = { ...env, COMPETIOS_API: { fetch: async (request) => { aliasCalls.push(new URL(request.url).pathname); return env.COMPETIOS_API!.fetch(request); } } };
    await handleRequest(new Request("https://competios.com/"), spied);
    expect(aliasCalls).toEqual([]);
  });

  it("caches the home like any other landing document", async () => {
    const response = await handleRequest(new Request("https://competios.com/"), boundEnv());
    expect(response.headers.get("cache-control")).toBe("public, max-age=300");
    expect(response.headers.get("x-frame-options")).toBe("DENY");
  });

  it("keeps HEAD on the root body-free", async () => {
    const response = await handleRequest(new Request("https://competios.com/", { method: "HEAD" }), boundEnv());
    expect(response.status).toBe(200);
    expect(await response.text()).toBe("");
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
    const games = await handleRequest(new Request("https://competios.com/games"), boundEnv());
    expect(await games.text()).toContain('href="/competitions"');
  });
});
