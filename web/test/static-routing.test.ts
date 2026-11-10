import { readFileSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";
import { handleRequest } from "../src/worker";
import { staticGamePages } from "../src/games";
import { loadGames, redirectRules } from "../scripts/static-routing.mjs";
import { PUBLIC_NESTED_ROUTES } from "../../landings/src/site/structure";
import routeManifest from "../../landings/src/routing/route-manifest.json";
import routeInventory from "../../landings/src/routing/worker-route-inventory.json";

/**
 * The static half of the routing: what the asset router answers without
 * invoking the Worker. `wrangler dev` applies the same files; these tests pin
 * their content so a drift between them and the Worker fails here.
 */

const webRoot = join(__dirname, "..");
const headersFile = readFileSync(join(webRoot, "public", "_headers"), "utf8");

/** `_headers` as `{ pattern: lines[] }`, comments and blank lines dropped. */
function headerRules(source: string): Map<string, string[]> {
  const rules = new Map<string, string[]>();
  let current: string[] | undefined;
  for (const line of source.split("\n")) {
    if (!line.trim() || line.startsWith("#")) continue;
    if (!line.startsWith(" ")) {
      current = [];
      rules.set(line.trim(), current);
    } else current?.push(line.trim());
  }
  return rules;
}

function wranglerConfig(): {
  main?: string;
  assets: { run_worker_first: string[]; not_found_handling: string; html_handling: string };
} {
  const source = readFileSync(join(webRoot, "wrangler.jsonc"), "utf8")
    .split("\n")
    .filter((line) => !line.trim().startsWith("//"))
    .join("\n");
  return JSON.parse(source);
}

const SECURITY_HEADERS = [
  "content-security-policy",
  "cross-origin-opener-policy",
  "cross-origin-resource-policy",
  "permissions-policy",
  "referrer-policy",
  "x-content-type-options",
  "x-frame-options",
] as const;

describe("_headers", () => {
  const rules = headerRules(headersFile);

  it("stamps the Worker's security headers on every static response, byte for byte", async () => {
    const all = rules.get("/*") ?? [];
    const worker = await handleRequest(new Request("https://competios.com/series/missing"), {
      ASSETS: { fetch: async () => new Response("", { status: 404 }) },
      COMPETIOS_API: { fetch: async () => Response.json({ error: { code: "not_found" } }, { status: 404 }) },
    });
    for (const header of SECURITY_HEADERS) {
      const line = all.find((value) => value.toLowerCase().startsWith(`${header}:`));
      expect(line, header).toBeDefined();
      expect(line!.slice(header.length + 1).trim(), header).toBe(worker.headers.get(header));
    }
  });

  it("keeps the shipped policy unrelaxed — no inline allowance was added for the landing", () => {
    const policy = (rules.get("/*") ?? []).find((line) => line.startsWith("Content-Security-Policy:")) ?? "";
    expect(policy).not.toContain("unsafe-inline");
    expect(policy).not.toContain("unsafe-eval");
    expect(policy).toContain("https://content-firebaseappcheck.googleapis.com");
    expect(policy).toContain("frame-ancestors 'none'");
  });

  it("caches each asset class as the Worker did", () => {
    const expected: Record<string, string> = {
      "/*": "public, max-age=300",
      "/_astro/*": "public, max-age=31536000, immutable",
      "/assets/*": "public, max-age=3600",
      "/assets/angular/*": "public, max-age=31536000, immutable",
      "/img/*": "public, max-age=86400",
      "/og/*": "public, max-age=86400",
      "/favicon.ico": "public, max-age=86400",
      "/favicon.svg": "public, max-age=86400",
      "/manifest.webmanifest": "public, max-age=86400",
      "/robots.txt": "public, max-age=86400",
      "/sitemap-*": "public, max-age=86400",
    };
    expect([...rules.keys()].sort()).toEqual(Object.keys(expected).sort());
    for (const [pattern, value] of Object.entries(expected)) {
      const lines = rules.get(pattern) ?? [];
      expect(lines, pattern).toContain(`Cache-Control: ${value}`);
      // Cloudflare joins a header two matching rules both set, so every
      // narrower rule must detach the default first.
      if (pattern !== "/*") expect(lines[0], pattern).toBe("! Cache-Control");
    }
  });

  it("covers every root entry the landing build emits that is not a document", () => {
    const covered = new Set(["_astro", "img", "og", "favicon.ico", "favicon.svg", "manifest.webmanifest", "robots.txt", "sitemap-0.xml", "sitemap-index.xml"]);
    // Documents (`404.html`, `og-card/*`) take the `/*` five minutes.
    const documents = new Set(["404.html", "og-card"]);
    for (const entry of routeManifest.rootEntries) {
      expect(covered.has(entry) || documents.has(entry), entry).toBe(true);
    }
  });
});

describe("_redirects", () => {
  it("sends the default locale to the bare root and every bare section to its locale twin", () => {
    const lines = redirectRules(routeManifest).split("\n").filter((line) => line && !line.startsWith("#"));
    expect(lines).toEqual([
      `/${routeManifest.defaultLocale} / 308`,
      ...routeManifest.sections.map((section) => `/${section} /${routeManifest.defaultLocale}/${section} 308`),
      ...PUBLIC_NESTED_ROUTES.map((route) => `/${route} /${routeManifest.defaultLocale}/${route} 308`),
    ]);
  });

  it("never redirects a path the Worker owns", () => {
    for (const line of redirectRules(routeManifest).split("\n")) {
      const source = line.split(" ")[0]?.split("/")[1] ?? "";
      expect(routeInventory.reservedPrefixes, line).not.toContain(source);
    }
  });
});

describe("prerendered game pages", () => {
  it("writes /games and one page per hosted game where drop-trailing-slash serves them", () => {
    const pages = staticGamePages({});
    expect(pages.map((page) => [page.path, page.file])).toEqual([
      ["/games", "games/index.html"],
      ["/games/chess-raiders", "games/chess-raiders/index.html"],
      ["/games/bidding-tic-tac-toe", "games/bidding-tic-tac-toe/index.html"],
    ]);
  });

  it("renders the same HTML when the build bundles the module for Node", async () => {
    const games = await loadGames();
    expect(games.staticGamePages({})).toEqual(staticGamePages({}));
  });
});

describe("wrangler.jsonc", () => {
  const config = wranglerConfig();

  it("runs the Worker first only on the paths whose response needs code", () => {
    expect(config.main).toBe("src/worker.ts");
    expect(config.assets.run_worker_first).toEqual([
      "/api/*",
      "/events",
      "/events/*",
      "/competitions",
      "/competitions/*",
      "/series/*",
      "/tournament-formats",
      "/tournament-formats/*",
    ]);
  });

  it("lists every Worker-owned prefix except the two that are static now", () => {
    const listed = new Set(config.assets.run_worker_first.map((pattern) => pattern.split("/")[1]));
    for (const prefix of routeInventory.reservedPrefixes) {
      if (prefix === "assets" || prefix === "games") expect(listed.has(prefix), prefix).toBe(false);
      else expect(listed.has(prefix), prefix).toBe(true);
    }
  });

  it("lets an asset miss reach the Worker, because a single segment may be a competition alias", () => {
    expect(config.assets.not_found_handling).toBe("none");
    expect(config.assets.html_handling).toBe("drop-trailing-slash");
  });
});
