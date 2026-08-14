import { describe, expect, it } from "vitest";
import { handleRequest, type WorkerEnv } from "../src/worker";
import routeManifest from "../../landings/src/routing/route-manifest.json";
import type {
  PublicCompetitionProjection,
  PublicEditionProjection,
  PublicSeriesProjection,
} from "../src/contracts";

/**
 * The regression suite for every route the Feature marks KEPT.
 *
 * `worker.test.ts` already asserts what those routes DO. This file asserts
 * something narrower and, for this Feature, more useful: that the landing's
 * routing rules did not move any of them. Every case here is written against
 * the property the Feature promised — same status, same security headers, same
 * cache-control, protected responses still `private, no-store`, and above all
 * NOT redirected — with the landing manifest loaded and its rules live.
 *
 * It is a new suite rather than a re-run because a re-run cannot fail for the
 * right reason: `worker.test.ts` predates the manifest and would still pass if
 * a landing rule silently swallowed a kept route it happens not to exercise.
 */

const seriesSlug = "chess-raiders-creators-cup";
const editionSlug = "season-1";
const competitionSlug = "crcc-season-1";
const capacity = { minimum: 8, target: 16, maximum: 16, confirmed: 1 } as const;

const edition: PublicEditionProjection = {
  slug: editionSlug,
  competitionSlug,
  title: "CRCC Season 1",
  revision: "edition-r4",
  status: "enrolling",
  dates: "not-announced",
  capacity,
  entrants: [],
  fixtures: [],
};

const series: PublicSeriesProjection = {
  slug: seriesSlug,
  title: "Chess Raiders Creators Cup",
  revision: "series-r9",
  official: true,
  description: "A creator competition.",
  currentEdition: edition,
  momentum: {
    appliedCreators: 1,
    confirmedCreators: 0,
    subscribersFollowers: 1000,
    monthlyViews: 2000,
    receipt: { sourceRevision: "series-r9", countingRuleVersion: "counting-v1" },
  },
};

const competition: PublicCompetitionProjection = {
  slug: competitionSlug,
  title: "CRCC Season 1",
  revision: "competition-r3",
  status: "enrolling",
  dates: "not-announced",
  capacity,
  seriesSlug,
  entrants: [],
  fixtures: [],
};

const notice = { version: "application-privacy-v1", title: "Application privacy notice", blocks: ["A block."] };
const requirements = { version: "crcc-season-1-participation-v1", title: "Edition participation requirements", blocks: ["A block."] };

type Observation = { requests: Request[] };

function env(observation: Observation = { requests: [] }, overrides: Partial<WorkerEnv> = {}): WorkerEnv {
  return {
    ASSETS: {
      fetch: async (request: Request) => {
        const path = new URL(request.url).pathname;
        if (path === "/assets/site.css") return new Response("body{}", { status: 200, headers: { "content-type": "text/css" } });
        if (path === "/") return new Response("<html><body>astro home</body></html>", { status: 200, headers: { "content-type": "text/html; charset=utf-8" } });
        if (path === "/404.html") return new Response("<html><body>landing 404</body></html>", { status: 200, headers: { "content-type": "text/html; charset=utf-8" } });
        return new Response("not found", { status: 404 });
      },
    },
    COMPETIOS_API: {
      fetch: async (request: Request) => {
        observation.requests.push(request);
        const base = "/v0/api4competios/v1/public";
        const path = new URL(request.url).pathname;
        if (path === `${base}/catalogue`) return Response.json({ revision: "catalogue-r1", series: [series], competitions: [competition] });
        if (path === `${base}/series/${seriesSlug}`) return Response.json(series);
        if (path === `${base}/series/${seriesSlug}/editions/${editionSlug}`) return Response.json(edition);
        if (path === `${base}/series/${seriesSlug}/application-privacy-notices/current`) return Response.json(notice);
        if (path === `${base}/series/${seriesSlug}/application-privacy-notices/${notice.version}`) return Response.json(notice);
        if (path === `${base}/series/${seriesSlug}/editions/${editionSlug}/participation-requirements/${requirements.version}`) return Response.json(requirements);
        if (path === `${base}/competitions/${competitionSlug}`) return Response.json(competition);
        if (path === `${base}/competition-aliases/${competitionSlug}`) return Response.json({ canonicalSlug: competitionSlug });
        return Response.json({ error: { code: "not_found" } }, { status: 404 });
      },
    },
    ANGULAR_FORMAT_RENDERER: async () => new Response('<app-root ngh="0"><h1>Tournament formats</h1></app-root>'),
    ...overrides,
  };
}

/** Every header the Worker stamps on everything it serves. */
const SECURITY_HEADERS = [
  "content-security-policy",
  "cross-origin-opener-policy",
  "cross-origin-resource-policy",
  "permissions-policy",
  "referrer-policy",
  "x-content-type-options",
  "x-frame-options",
] as const;

const PUBLIC_ROUTES = [
  "/tournament-formats",
  "/competitions",
  "/games",
  "/games/chess-raiders",
  `/series/${seriesSlug}`,
  `/series/${seriesSlug}/editions/${editionSlug}`,
  `/series/${seriesSlug}/application-privacy-notices/${notice.version}`,
  `/series/${seriesSlug}/editions/${editionSlug}/participation-requirements/${requirements.version}`,
  `/competitions/${competitionSlug}`,
] as const;

const PROTECTED_ROUTES = [
  `/series/${seriesSlug}/apply?edition=${editionSlug}`,
  `/series/${seriesSlug}/my-application?edition=${editionSlug}`,
  `/series/${seriesSlug}/admin/applications?edition=${editionSlug}`,
  `/series/${seriesSlug}/admin/operations?edition=${editionSlug}`,
] as const;

describe("kept routes are not redirected by this Feature", () => {
  it("serves every public kept route with 200 and never a redirect", async () => {
    for (const path of PUBLIC_ROUTES) {
      const response = await handleRequest(new Request(`https://competios.com${path}`), env());
      expect(response.status, path).toBe(200);
      expect(response.headers.get("location"), path).toBeNull();
    }
  });

  it("serves every protected kept route with 200 and never a redirect", async () => {
    for (const path of PROTECTED_ROUTES) {
      const response = await handleRequest(new Request(`https://competios.com${path}`), env());
      expect(response.status, path).toBe(200);
      expect(response.headers.get("location"), path).toBeNull();
    }
  });

  it("keeps /api and /assets out of the landing's namespace entirely", async () => {
    const config = await handleRequest(new Request("https://competios.com/api/v1/public/client-config"), env());
    const asset = await handleRequest(new Request("https://competios.com/assets/site.css"), env());
    expect(config.status).toBe(200);
    expect(asset.status).toBe(200);
    expect(config.headers.get("location")).toBeNull();
    expect(asset.headers.get("location")).toBeNull();
  });

  it("cannot be claimed by a landing section, locale or root entry", () => {
    // The build guard refuses these names; this is the runtime half of the
    // same promise, asserted against the manifest the Worker actually loaded.
    const claimed = new Set([...routeManifest.sections, ...routeManifest.locales, ...routeManifest.rootEntries]);
    for (const reserved of ["api", "assets", "games", "series", "competitions", "tournament-formats"]) {
      expect(claimed.has(reserved), reserved).toBe(false);
    }
  });
});

describe("kept routes keep their statuses, headers and cache-control", () => {
  it("stamps the security headers on every kept route", async () => {
    for (const path of [...PUBLIC_ROUTES, ...PROTECTED_ROUTES, "/api/v1/public/client-config", "/assets/site.css"]) {
      const response = await handleRequest(new Request(`https://competios.com${path}`), env());
      for (const header of SECURITY_HEADERS) {
        expect(response.headers.get(header), `${path} ${header}`).not.toBeNull();
      }
    }
  });

  it("keeps public projection responses shared-cacheable with an ETag", async () => {
    for (const path of PUBLIC_ROUTES) {
      const response = await handleRequest(new Request(`https://competios.com${path}`), env());
      expect(response.headers.get("cache-control"), path).toBe("public, max-age=0, s-maxage=300, stale-while-revalidate=300");
      expect(response.headers.get("etag"), path).toMatch(/^W\//);
    }
  });

  it("keeps every protected response private, no-store", async () => {
    for (const path of PROTECTED_ROUTES) {
      const response = await handleRequest(new Request(`https://competios.com${path}`), env());
      expect(response.headers.get("cache-control"), path).toBe("private, no-store");
    }
  });

  it("keeps the proxied API private, no-store, with its upstream status", async () => {
    const observation: Observation = { requests: [] };
    const response = await handleRequest(
      new Request(`https://competios.com/api/v1/series/${seriesSlug}/creator-applications`, {
        method: "POST",
        headers: { authorization: "Bearer token", "idempotency-key": "key-1", "x-firebase-appcheck": "appcheck", "content-type": "application/json" },
        body: JSON.stringify({ displayName: "A Creator" }),
      }),
      { ...env(observation) },
    );
    expect(response.headers.get("cache-control")).toBe("private, no-store");
    const forwarded = observation.requests.at(-1)!;
    expect(forwarded.headers.get("authorization")).toBe("Bearer token");
    expect(forwarded.headers.get("idempotency-key")).toBe("key-1");
    expect(forwarded.headers.get("x-firebase-appcheck")).toBe("appcheck");
    expect(forwarded.headers.get("cookie")).toBeNull();
  });

  it("keeps the public client configuration publicly cacheable for five minutes", async () => {
    const response = await handleRequest(new Request("https://competios.com/api/v1/public/client-config"), env());
    expect(response.headers.get("cache-control")).toBe("public, max-age=300");
    expect(response.headers.get("content-type")).toContain("application/json");
  });

  it("keeps /assets/* at its existing hour", async () => {
    const response = await handleRequest(new Request("https://competios.com/assets/site.css"), env());
    expect(response.headers.get("cache-control")).toBe("public, max-age=3600");
  });

  it("keeps the method guard on the routes that had one", async () => {
    for (const [path, allow] of [
      ["/assets/site.css", "GET, HEAD"],
      ["/api/v1/public/client-config", "GET, HEAD"],
      [`/series/${seriesSlug}`, "GET, HEAD"],
    ] as const) {
      const response = await handleRequest(new Request(`https://competios.com${path}`, { method: "DELETE" }), env());
      expect(response.status, path).toBe(405);
      expect(response.headers.get("allow"), path).toBe(allow);
    }
  });

  it("keeps the www custom domain redirecting to the apex", async () => {
    const response = await handleRequest(new Request(`http://www.competios.com/series/${seriesSlug}?ref=x`), env());
    expect(response.status).toBe(308);
    expect(response.headers.get("location")).toBe(`https://competios.com/series/${seriesSlug}?ref=x`);
  });

  it("keeps the Worker's own 404 on kept routes", async () => {
    for (const path of ["/series/missing", "/competitions/missing", "/games/not-a-game"]) {
      const response = await handleRequest(new Request(`https://competios.com${path}`), env());
      expect(response.status, path).toBe(404);
      expect(await response.text(), path).toContain("That public page is unavailable");
    }
  });

  it("keeps a kept route's outage a 503, not a landing page", async () => {
    for (const path of [`/series/${seriesSlug}`, `/competitions/${competitionSlug}`]) {
      const response = await handleRequest(new Request(`https://competios.com${path}`), { ASSETS: env().ASSETS });
      expect(response.status, path).toBe(503);
      expect(await response.text(), path).toContain("Public listings are catching up");
    }
  });

  it("keeps the single-segment alias resolving to its canonical competition", async () => {
    const response = await handleRequest(new Request(`https://competios.com/${competitionSlug}`), env());
    expect(response.status).toBe(308);
    expect(response.headers.get("location")).toBe(`https://competios.com/competitions/${competitionSlug}`);
  });
});

describe("trailing-slash normalisation is unchanged", () => {
  it("308s a kept route's trailing slash to the slashless form", async () => {
    const response = await handleRequest(new Request(`https://competios.com/series/${seriesSlug}/?ref=x`), env());
    expect(response.status).toBe(308);
    expect(response.headers.get("location")).toBe(`https://competios.com/series/${seriesSlug}?ref=x`);
  });

  it("308s a LANDING route's trailing slash by the very same rule", async () => {
    // The proof that this Feature agreed with the invariant instead of
    // changing it: the landing's canonical URLs are slashless, so
    // `/en/pricing/` is normalised by the Worker's existing rule, before any
    // landing routing runs.
    for (const [from, to] of [
      ["/en/pricing/", "/en/pricing"],
      ["/es/", "/es"],
      ["/pricing/", "/pricing"],
    ] as const) {
      const response = await handleRequest(new Request(`https://competios.com${from}`), env());
      expect(response.status, from).toBe(308);
      expect(response.headers.get("location"), from).toBe(`https://competios.com${to}`);
    }
  });

  it("leaves the root alone", async () => {
    const response = await handleRequest(new Request("https://competios.com/"), env());
    expect(response.status).toBe(200);
    expect(response.headers.get("location")).toBeNull();
  });
});
