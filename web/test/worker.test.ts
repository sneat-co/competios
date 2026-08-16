import { describe, expect, it } from "vitest";
import type {
  PublicCatalogueProjection,
  PublicCompetitionProjection,
  PublicEditionProjection,
  PublicSeriesProjection,
} from "../src/contracts";
import type {
  EventProjection,
  TournamentDetailProjection,
} from "../src/event-projections";
import {
  formatExplorerEtag,
  handleRequest,
  type WorkerEnv,
} from "../src/worker";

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
  qualifiers: [
    {
      creatorDisplayName: "A Creator",
      status: "enrolling",
      sourceLabel: "A Creator community qualifier",
      competitionSlug: "creator-qualifier",
    },
  ],
  fixtures: [],
};
const series: PublicSeriesProjection = {
  slug: seriesSlug,
  title: "Chess Raiders Creators Cup",
  revision: "series-r9",
  editorialRank: 1,
  official: true,
  description:
    "Creators host community qualifiers. The winner becomes their Community Champion, and creator and champion fight together in CRCC.",
  rules: [
    "One creator and one Community Champion form an event-local entry.",
    "Season 1 starts with 8–16 confirmed entries.",
  ],
  currentEdition: edition,
  history: [],
  creators: [
    {
      displayName: "A Creator",
      primary: { platform: "YouTube", url: "https://youtube.example/creator" },
      status: "applied",
      metrics: [
        {
          type: "subscribers",
          exactValue: 1200,
          source: "creator-reported",
          verificationStatus: "unverified",
          reportedAt: "2026-08-01T00:00:00Z",
        },
      ],
    },
  ],
  momentum: {
    appliedCreators: 1,
    confirmedCreators: 0,
    subscribersFollowers: 1200,
    monthlyViews: 0,
    receipt: {
      sourceRevision: "series-r9",
      countingRuleVersion: "consented-primary-channel-v1",
    },
  },
  actions: [
    {
      label: "Apply as a creator",
      target: { kind: "creator-application", seriesSlug, editionSlug },
    },
    {
      label: "Find a qualifier",
      target: { kind: "player-qualifier", seriesSlug, editionSlug },
    },
    {
      label: "Read series rules",
      target: { kind: "series-rules", seriesSlug },
    },
  ],
};
const competition: PublicCompetitionProjection = {
  slug: competitionSlug,
  title: "CRCC Season 1",
  revision: "competition-r3",
  status: "enrolling",
  dates: "not-announced",
  capacity,
  seriesSlug,
  legacyAliases: [competitionSlug],
  entrants: [],
  fixtures: [],
};
const catalogue: PublicCatalogueProjection = {
  revision: "catalogue-r7",
  series: [
    {
      slug: "crcc-community",
      title: "CRCC Community Nights",
      revision: "series-r2",
      official: false,
      description: "A community-run series.",
    },
    {
      slug: series.slug,
      title: series.title,
      revision: series.revision,
      editorialRank: 1,
      official: true,
      description: series.description,
      currentEdition: edition,
    },
  ],
  competitions: [competition],
};
const eventTournament = {
  slug: "main",
  canonicalPath: "/events/summer-games/tournaments/main",
  name: "Community Cup",
  description: "A free community knockout.",
  activityKey: "organiser-scored",
  entryKind: "individual" as const,
  format: "single-elimination",
  capacity: 6,
  admission: "open",
  lifecycle: "published" as const,
  status: "enrolling" as const,
  version: 2,
  competitionVersion: 8,
  enrolledCount: 6,
  waitlistedCount: 0,
  price: {
    offerID: "offer-1",
    offerVersion: 1,
    amountMinor: 0,
    currency: "EUR",
    chargeBasis: "per_entry",
    offerChecksum: "sha256:free",
    fulfilmentMode: "direct" as const,
  },
};
const publicEvent: EventProjection = {
  slug: "summer-games",
  canonicalPath: "/events/summer-games",
  name: "Summer Games",
  description: "A public Event served through generated Angular SSR.",
  kind: "other",
  tags: ["community"],
  status: "published",
  version: 2,
  tournaments: [eventTournament],
};
const publicTournament: TournamentDetailProjection = {
  eventCanonicalPath: publicEvent.canonicalPath,
  tournament: eventTournament,
  matches: [
    {
      round: 3,
      roundName: "Final",
      position: 1,
      status: "completed",
      schedulingStatus: "confirmed",
      scheduledAt: "2026-08-15T19:30:00Z",
      participants: [
        { displayName: "Ada", rank: 1, result: "finished", advanced: true },
        {
          displayName: "Contestant 2",
          rank: 2,
          result: "finished",
          advanced: false,
        },
      ],
    },
  ],
  standings: [
    {
      rank: 1,
      displayName: "Ada",
      played: 3,
      wins: 3,
      draws: 0,
      losses: 0,
      points: 9,
    },
    {
      rank: 2,
      displayName: "Contestant 2",
      played: 3,
      wins: 2,
      draws: 0,
      losses: 1,
      points: 6,
    },
  ],
  champion: "Ada",
};
const applicationPrivacyNotice = {
  version: "application-privacy-v1",
  title: "Application privacy notice",
  blocks: [
    "Public profile and consented metrics may be public. Contacts and free text are never public.",
    "On decline or withdrawal, the public listing disappears immediately. Private contact and free text are physically redacted no later than 90 days after the terminal event.",
  ],
};
const participationRequirements = {
  version: "crcc-season-1-participation-v1",
  title: "Edition participation requirements",
  blocks: ["Read these requirements before accepting an invitation."],
};

type ApiObservation = {
  requests: Request[];
  response?: (request: Request) => Response | Promise<Response>;
};

function testEnv(
  observation: ApiObservation = { requests: [] },
  overrides: Partial<WorkerEnv> = {},
): WorkerEnv {
  return {
    ASSETS: {
      fetch: async () =>
        new Response("body { color: white; }", {
          headers: { "content-type": "text/css" },
        }),
    },
    COMPETIOS_API: {
      fetch: async (request) => {
        observation.requests.push(request);
        if (observation.response) return observation.response(request);
        const path = new URL(request.url).pathname;
        if (path === "/v0/api4competios/v1/public/catalogue")
          return Response.json(catalogue);
        if (path === `/v0/api4competios/v1/public/series/${seriesSlug}`)
          return Response.json(series);
        if (
          path ===
          `/v0/api4competios/v1/public/series/${seriesSlug}/editions/${editionSlug}`
        )
          return Response.json(edition);
        if (
          path ===
          `/v0/api4competios/v1/public/series/${seriesSlug}/application-privacy-notices/current`
        )
          return Response.json(applicationPrivacyNotice);
        if (
          path ===
          `/v0/api4competios/v1/public/series/${seriesSlug}/application-privacy-notices/${applicationPrivacyNotice.version}`
        )
          return Response.json(applicationPrivacyNotice);
        if (
          path ===
          `/v0/api4competios/v1/public/series/${seriesSlug}/editions/${editionSlug}/participation-requirements/${participationRequirements.version}`
        )
          return Response.json(participationRequirements);
        if (
          path === `/v0/api4competios/v1/public/competitions/${competitionSlug}`
        )
          return Response.json(competition);
        if (
          path ===
          `/v0/api4competios/v1/public/competition-aliases/${competitionSlug}`
        )
          return Response.json({ canonicalSlug: competitionSlug });
        if (path === "/v0/api4competios/v1/public/events")
          return Response.json([publicEvent]);
        if (path === "/v0/api4competios/v1/public/events/summer-games")
          return Response.json(publicEvent);
        if (
          path ===
          "/v0/api4competios/v1/public/events/summer-games/tournaments/main"
        )
          return Response.json(publicTournament);
        if (path === "/v0/api4competios/v1/public/events/league/2026") {
          return Response.json({
            ...publicEvent,
            canonicalPath: "/events/league/2026",
            tournaments: [
              {
                ...eventTournament,
                canonicalPath: "/events/league/2026/tournaments/main",
              },
            ],
          });
        }
        if (
          path ===
          "/v0/api4competios/v1/public/events/league/2026/tournaments/main"
        ) {
          return Response.json({
            ...publicTournament,
            eventCanonicalPath: "/events/league/2026",
            tournament: {
              ...eventTournament,
              canonicalPath: "/events/league/2026/tournaments/main",
            },
          });
        }
        if (path === "/v0/api4competios/v1/public/events/sport-descriptors")
          return Response.json([
            {
              key: "other",
              labelKey: "sportius.sport.other",
              allowsOther: true,
            },
          ]);
        if (path === "/v0/api4competios/v1/public/events/activity-descriptors")
          return Response.json([
            {
              key: "organiser-scored",
              label: "Organiser-scored activity",
              description: "The organiser records results.",
              supportedEntryKinds: ["individual", "pair", "team-space"],
              supportedFormats: ["single-elimination", "round-robin"],
            },
          ]);
        if (path.startsWith("/v0/api4competios/v1/public/event-routes/")) {
          const token = path.slice(path.lastIndexOf("/") + 1);
          const rawPath = Buffer.from(token, "base64url").toString("utf8");
          if (rawPath === "/competitions/legacy-summer") {
            return new Response(null, {
              status: 308,
              headers: { location: "/events/summer-games/tournaments/main" },
            });
          }
          if (
            [
              "/EVENTS/Summer-Games",
              "/events/summer-games/",
              "/events/%73ummer-games",
              "/series/legacy/editions/season-2026",
            ].includes(rawPath)
          ) {
            return new Response(null, {
              status: 308,
              headers: { location: "/events/summer-games" },
            });
          }
          if (rawPath === "/events/summer-games")
            return Response.json({ canonicalPath: rawPath, alias: false });
          if (rawPath === "/events/summer-games/tournaments/main")
            return Response.json({ canonicalPath: rawPath, alias: false });
          if (
            rawPath === "/events/league/2026" ||
            rawPath === "/events/league/2026/tournaments/main"
          )
            return Response.json({ canonicalPath: rawPath, alias: false });
          return Response.json(
            { error: { code: "not_found" } },
            { status: 404 },
          );
        }
        return Response.json({ error: { code: "not_found" } }, { status: 404 });
      },
    },
    ...overrides,
  };
}

type EventRendererApi = {
  listEvents(): Promise<readonly EventProjection[]>;
  getEvent(path: string): Promise<EventProjection>;
  getTournament(
    path: string,
    slug: string,
  ): Promise<TournamentDetailProjection>;
  sports(): Promise<readonly unknown[]>;
  activities(): Promise<readonly unknown[]>;
};

function eventRenderer(
  rendered: string[] = [],
): NonNullable<WorkerEnv["ANGULAR_FORMAT_RENDERER"]> {
  return async (request, context) => {
    const path = new URL(request.url).pathname;
    rendered.push(path);
    const api = (context as { eventApi?: EventRendererApi } | undefined)
      ?.eventApi;
    let content = "Private event workspace";
    if (path === "/events")
      content = (await api!.listEvents()).map((event) => event.name).join(", ");
    else if (path === "/events/new")
      content = `Create competition ${(await api!.activities()).length} activity`;
    else if (/^\/events\/.+\/manage$/.test(path)) content = "Manage event";
    else if (/^\/events\/.+\/register$/.test(path)) content = "Register";
    else {
      const marker = path.lastIndexOf("/tournaments/");
      if (marker > 0) {
        const eventPath = path.slice("/events/".length, marker);
        const tournamentSlug = path.slice(marker + "/tournaments/".length);
        content = (await api!.getTournament(eventPath, tournamentSlug))
          .tournament.name;
      } else {
        content = (await api!.getEvent(path.slice("/events/".length))).name;
      }
    }
    return new Response(
      `<app-root ngh="0"><h1>${content}</h1></app-root><script type="application/json" id="ng-state">${JSON.stringify({ content })}</script>`,
      { headers: { "content-type": "text/html" } },
    );
  };
}

describe("origin-neutral Competios public root mount", () => {
  it("couples format explorer ETags to the built Angular revision", async () => {
    const context = new URLSearchParams();
    await expect(
      formatExplorerEtag("/tournament-formats/swiss", context, "build-a"),
    ).resolves.not.toBe(
      await formatExplorerEtag("/tournament-formats/swiss", context, "build-b"),
    );
  });
  it("mounts the Angular tournament-format SSR slice with Worker cache, headers, HEAD, and explicit unknown-slug behavior", async () => {
    const rendered: Request[] = [];
    const env = testEnv(
      { requests: [] },
      {
        ANGULAR_FORMAT_RENDERER: async (request) => {
          rendered.push(request);
          return new Response(
            '<app-root ngh="0"><h1>Swiss system</h1></app-root><script type="application/json" id="ng-state">{}</script>',
            { headers: { "content-type": "text/html" } },
          );
        },
      },
    );
    const get = await handleRequest(
      new Request("https://competios.com/tournament-formats/swiss"),
      env,
    );
    const etag = get.headers.get("etag");
    expect(get.status).toBe(200);
    expect(get.headers.get("content-security-policy")).toContain(
      "style-src 'self'",
    );
    expect(get.headers.get("cache-control")).toContain("s-maxage=300");
    expect(await get.text()).toContain("Swiss system");
    expect(rendered).toHaveLength(1);

    const head = await handleRequest(
      new Request("https://competios.com/tournament-formats", {
        method: "HEAD",
      }),
      env,
    );
    expect(head.status).toBe(200);
    expect(await head.text()).toBe("");
    const cached = await handleRequest(
      new Request("https://competios.com/tournament-formats/swiss", {
        headers: { "if-none-match": etag! },
      }),
      env,
    );
    expect(cached.status).toBe(304);
    const slash = await handleRequest(
      new Request("https://competios.com/tournament-formats/swiss/"),
      env,
    );
    expect(slash.status).toBe(308);
    expect(slash.headers.get("location")).toBe(
      "https://competios.com/tournament-formats/swiss",
    );
    const unknown = await handleRequest(
      new Request("https://competios.com/tournament-formats/not-real"),
      env,
    );
    expect(unknown.status).toBe(404);
    expect(rendered).toHaveLength(1);
  });

  it("renders public Event catalogue/detail/nested routes from safe request-context projections", async () => {
    const observation: ApiObservation = { requests: [] };
    const rendered: string[] = [];
    const env = testEnv(observation, {
      ANGULAR_FORMAT_RENDERER: eventRenderer(rendered),
    });

    const list = await handleRequest(
      new Request("https://competios.com/events"),
      env,
    );
    const detail = await handleRequest(
      new Request("https://competios.com/events/summer-games"),
      env,
    );
    const nested = await handleRequest(
      new Request("https://competios.com/events/summer-games/tournaments/main"),
      env,
    );
    const recurring = await handleRequest(
      new Request("https://competios.com/events/league/2026"),
      env,
    );
    const recurringNested = await handleRequest(
      new Request("https://competios.com/events/league/2026/tournaments/main"),
      env,
    );

    expect(list.status).toBe(200);
    expect(await list.text()).toContain("Summer Games");
    expect(await detail.text()).toContain("Summer Games");
    expect(await nested.text()).toContain("Community Cup");
    expect(await recurring.text()).toContain("Summer Games");
    expect(await recurringNested.text()).toContain("Community Cup");
    expect(rendered).toEqual([
      "/events",
      "/events/summer-games",
      "/events/summer-games/tournaments/main",
      "/events/league/2026",
      "/events/league/2026/tournaments/main",
    ]);
    expect(
      observation.requests.map((value) => new URL(value.url).pathname),
    ).toEqual([
      "/v0/api4competios/v1/public/events",
      expect.stringContaining("/v0/api4competios/v1/public/event-routes/"),
      "/v0/api4competios/v1/public/events/summer-games",
      expect.stringContaining("/v0/api4competios/v1/public/event-routes/"),
      "/v0/api4competios/v1/public/events/summer-games/tournaments/main",
      expect.stringContaining("/v0/api4competios/v1/public/event-routes/"),
      "/v0/api4competios/v1/public/events/league/2026",
      expect.stringContaining("/v0/api4competios/v1/public/event-routes/"),
      "/v0/api4competios/v1/public/events/league/2026/tournaments/main",
    ]);
  });

  it("keeps Event manage/new cold routes private and canonical while public HEAD remains content-aware", async () => {
    const observation: ApiObservation = { requests: [] };
    const rendered: string[] = [];
    const env = testEnv(observation, {
      ANGULAR_FORMAT_RENDERER: eventRenderer(rendered),
    });

    const manage = await handleRequest(
      new Request("https://competios.com/events/summer-games/manage"),
      env,
    );
    const register = await handleRequest(
      new Request("https://competios.com/events/summer-games/register"),
      env,
    );
    const recurringManage = await handleRequest(
      new Request("https://competios.com/events/league/2026/winter/manage"),
      env,
    );
    const recurringManageCanonical = await handleRequest(
      new Request("https://competios.com/EVENTS/League/2026/Winter/manage/"),
      env,
    );
    const manageHead = await handleRequest(
      new Request("https://competios.com/events/summer-games/manage", {
        method: "HEAD",
      }),
      env,
    );
    const create = await handleRequest(
      new Request("https://competios.com/events/new"),
      env,
    );
    const publicHead = await handleRequest(
      new Request("https://competios.com/events/summer-games", {
        method: "HEAD",
      }),
      env,
    );

    expect(manage.status).toBe(200);
    expect(await manage.text()).toContain("Manage event");
    expect(manage.headers.get("cache-control")).toBe("private, no-store");
    expect(manage.headers.get("etag")).toBeNull();
    expect(register.status).toBe(200);
    expect(await register.text()).toContain("Register");
    expect(register.headers.get("etag")).toBeTruthy();
    expect(recurringManage.status).toBe(200);
    expect(await recurringManage.text()).toContain("Manage event");
    expect(recurringManage.headers.get("cache-control")).toBe(
      "private, no-store",
    );
    expect(recurringManageCanonical.status).toBe(308);
    expect(recurringManageCanonical.headers.get("location")).toBe(
      "https://competios.com/events/league/2026/winter/manage",
    );
    expect(manageHead.headers.get("cache-control")).toBe("private, no-store");
    expect(await manageHead.text()).toBe("");
    expect(create.headers.get("cache-control")).toBe("private, no-store");
    expect(create.headers.get("etag")).toBeNull();
    const createPage = await create.text();
    expect(createPage).toContain("Create competition");
    expect(createPage).toContain("/assets/site.js");
    expect(publicHead.status).toBe(200);
    expect(publicHead.headers.get("etag")).toBeTruthy();
    expect(await publicHead.text()).toBe("");
    expect(rendered).toEqual([
      "/events/summer-games/manage",
      "/events/summer-games/register",
      "/events/league/2026/winter/manage",
      "/events/new",
    ]);
  });

  it("canonicalises Event aliases and spelling in one visibility-safe 308 and redacts invalid routes", async () => {
    const env = testEnv(
      { requests: [] },
      { ANGULAR_FORMAT_RENDERER: eventRenderer() },
    );
    for (const [path, canonical] of [
      ["/EVENTS/Summer-Games", "/events/summer-games"],
      ["/events/summer-games/", "/events/summer-games"],
      ["/events/%73ummer-games", "/events/summer-games"],
      ["/series/legacy/editions/season-2026", "/events/summer-games"],
      ["/competitions/legacy-summer", "/events/summer-games/tournaments/main"],
    ]) {
      const response = await handleRequest(
        new Request(`https://competios.com${path}`),
        env,
      );
      expect(response.status, path).toBe(308);
      expect(response.headers.get("location"), path).toBe(
        `https://competios.com${canonical}`,
      );
    }
    const head = await handleRequest(
      new Request("https://competios.com/EVENTS/Summer-Games", {
        method: "HEAD",
      }),
      env,
    );
    expect(head.status).toBe(308);
    expect(await head.text()).toBe("");
    for (const path of [
      "/events/%2573ummer-games",
      "/events/draft",
      "/events/missing",
    ]) {
      const response = await handleRequest(
        new Request(`https://competios.com${path}`),
        env,
      );
      expect(response.status, path).toBe(404);
      expect(response.headers.get("location"), path).toBeNull();
    }
  });

  it("keeps noncolliding reserved-looking slugs public without shadowing application routes", async () => {
    const managedEvent = {
      ...publicEvent,
      slug: "manage",
      canonicalPath: "/events/manage",
      tournaments: [
        {
          ...eventTournament,
          slug: "new",
          canonicalPath: "/events/manage/tournaments/new",
        },
      ],
    };
    const observation: ApiObservation = {
      requests: [],
      response: (request) => {
        const path = new URL(request.url).pathname;
        if (path.startsWith("/v0/api4competios/v1/public/event-routes/")) {
          const token = path.slice(path.lastIndexOf("/") + 1);
          const rawPath = Buffer.from(token, "base64url").toString("utf8");
          if (
            rawPath === "/events/manage" ||
            rawPath === "/events/manage/tournaments/new"
          ) {
            return Response.json({ canonicalPath: rawPath, alias: false });
          }
        }
        if (path === "/v0/api4competios/v1/public/events/manage")
          return Response.json(managedEvent);
        if (
          path === "/v0/api4competios/v1/public/events/manage/tournaments/new"
        )
          return Response.json({
            eventCanonicalPath: "/events/manage",
            tournament: managedEvent.tournaments[0],
            matches: [],
          });
        return Response.json({ error: { code: "not_found" } }, { status: 404 });
      },
    };
    const env = testEnv(observation, {
      ANGULAR_FORMAT_RENDERER: eventRenderer(),
    });

    const publicDetail = await handleRequest(
      new Request("https://competios.com/events/manage"),
      env,
    );
    const publicTournament = await handleRequest(
      new Request("https://competios.com/events/manage/tournaments/new"),
      env,
    );
    const privateManage = await handleRequest(
      new Request("https://competios.com/events/manage/manage"),
      env,
    );

    expect(publicDetail.status).toBe(200);
    expect(publicDetail.headers.get("cache-control")).toContain("s-maxage=300");
    expect(await publicDetail.text()).toContain("Summer Games");
    expect(publicTournament.status).toBe(200);
    expect(await publicTournament.text()).toContain("Community Cup");
    expect(privateManage.status).toBe(200);
    expect(privateManage.headers.get("cache-control")).toBe(
      "private, no-store",
    );
  });

  it("changes public Event HTML ETag with the projection and never validates stale transferred state", async () => {
    let revision = 2;
    const observation: ApiObservation = {
      requests: [],
      response: (request) => {
        const path = new URL(request.url).pathname;
        if (path.startsWith("/v0/api4competios/v1/public/event-routes/"))
          return Response.json({
            canonicalPath: "/events/summer-games",
            alias: false,
          });
        if (path === "/v0/api4competios/v1/public/events/summer-games") {
          return Response.json({
            ...publicEvent,
            name: revision === 2 ? "Summer Games" : "Updated Summer Games",
            version: revision,
          });
        }
        return Response.json({ error: {} }, { status: 404 });
      },
    };
    const env = testEnv(observation, {
      ANGULAR_FORMAT_RENDERER: eventRenderer(),
    });
    const first = await handleRequest(
      new Request("https://competios.com/events/summer-games"),
      env,
    );
    const oldEtag = first.headers.get("etag")!;
    expect(await first.text()).toContain("Summer Games");

    revision = 3;
    const changed = await handleRequest(
      new Request("https://competios.com/events/summer-games", {
        headers: { "if-none-match": oldEtag },
      }),
      env,
    );
    const currentEtag = changed.headers.get("etag")!;
    expect(changed.status).toBe(200);
    expect(currentEtag).not.toBe(oldEtag);
    expect(await changed.text()).toContain("Updated Summer Games");
    const current = await handleRequest(
      new Request("https://competios.com/events/summer-games", {
        headers: { "if-none-match": currentEtag },
      }),
      env,
    );
    expect(current.status).toBe(304);
  });

  it("serves content-hashed Angular assets immutably while retaining the legacy asset cache", async () => {
    const env = testEnv({ requests: [] });
    const angular = await handleRequest(
      new Request("https://competios.com/assets/angular/main-ABCDEFGH.js"),
      env,
    );
    const legacy = await handleRequest(
      new Request("https://competios.com/assets/site.css"),
      env,
    );
    expect(angular.headers.get("cache-control")).toBe(
      "public, max-age=31536000, immutable",
    );
    expect(legacy.headers.get("cache-control")).toBe("public, max-age=3600");
  });

  it("keeps a valid conditionally cached Angular asset immutable on 304", async () => {
    const env = testEnv(
      { requests: [] },
      {
        ASSETS: {
          fetch: async () =>
            new Response(null, {
              status: 304,
              headers: { etag: '"angular-asset"' },
            }),
        },
      },
    );
    const response = await handleRequest(
      new Request("https://competios.com/assets/angular/main-ABCDEFGH.js", {
        headers: { "if-none-match": '"angular-asset"' },
      }),
      env,
    );

    expect(response.status).toBe(304);
    expect(response.headers.get("etag")).toBe('"angular-asset"');
    expect(response.headers.get("cache-control")).toBe(
      "public, max-age=31536000, immutable",
    );
  });

  it("never makes a missing content-hashed Angular asset immutable", async () => {
    const env = testEnv(
      { requests: [] },
      {
        ASSETS: { fetch: async () => new Response("missing", { status: 404 }) },
      },
    );
    const response = await handleRequest(
      new Request("https://competios.com/assets/angular/main-ABCDEFGH.js"),
      env,
    );

    expect(response.status).toBe(404);
    expect(response.headers.get("cache-control")).toBe("no-store");
  });

  it("publishes a static, truthful hosted-games catalogue without consulting the competition API", async () => {
    const observation: ApiObservation = { requests: [] };
    const response = await handleRequest(
      new Request("https://competios.com/games"),
      testEnv(observation),
    );
    const page = await response.text();

    expect(response.status).toBe(200);
    expect(response.headers.get("cache-control")).toContain("s-maxage=300");
    expect(response.headers.get("content-security-policy")).toContain(
      "default-src 'none'",
    );
    expect(page).toContain("<h1>Games on Competios.</h1>");
    expect(page).toContain(
      "This is a catalogue of hosted and planned game integrations.",
    );
    expect(page).toContain("<h2>Coming next</h2>");
    expect(page).toContain('aria-current="page">Games</a>');
    expect(page).toContain('href="/games/chess-raiders"');
    expect(page).toContain('href="/games/bidding-tic-tac-toe"');
    expect(page).toContain("In preparation");
    expect(page).toContain(
      "Chess Raiders is preparing its first Competios Cups.",
    );
    expect(page).toContain(
      "Creator and bot competition details will appear here when their official entries and dates are published.",
    );
    expect(page).toContain("Upcoming · Not yet hosted");
    expect(page).toContain(
      "Not yet hosted on Competios. No competitions or entries are available.",
    );
    expect(page).toContain(
      'rel="canonical" href="https://competios.com/games"',
    );
    expect(page).not.toContain('href="/cups/');
    expect(observation.requests).toHaveLength(0);
  });

  it("serves static game readiness details and treats unknown games like every other unlisted public page", async () => {
    const observation: ApiObservation = { requests: [] };
    const chess = await handleRequest(
      new Request("https://competios.com/games/chess-raiders"),
      testEnv(observation),
    );
    const bidding = await handleRequest(
      new Request("https://competios.com/games/bidding-tic-tac-toe"),
      testEnv(observation),
    );
    const unknown = await handleRequest(
      new Request("https://competios.com/games/not-a-provider"),
      testEnv(observation),
    );

    expect(chess.status).toBe(200);
    expect(await chess.text()).toContain(
      "This is a readiness page. It does not offer a provider, game, Cup entry, match, or replay",
    );
    expect(bidding.status).toBe(200);
    expect(await bidding.text()).toContain(
      "Not yet hosted on Competios. No competitions or entries are available.",
    );
    expect(unknown.status).toBe(404);
    expect(await unknown.text()).toContain("That public page is unavailable.");
    expect(observation.requests).toHaveLength(0);
  });

  it("canonicalises static game routes without changing their complete query string", async () => {
    const redirect = await handleRequest(
      new Request(
        "https://preview.example/games/?source=verify&source=partner&label=Chess%20Raiders%2FBots",
      ),
      testEnv({ requests: [] }),
    );
    const headRedirect = await handleRequest(
      new Request("https://preview.example/games/?source=verify", {
        method: "HEAD",
      }),
      testEnv({ requests: [] }),
    );
    const head = await handleRequest(
      new Request("https://competios.com/games", { method: "HEAD" }),
      { ASSETS: testEnv().ASSETS },
    );

    expect(redirect.status).toBe(308);
    expect(redirect.headers.get("location")).toBe(
      "https://preview.example/games?source=verify&source=partner&label=Chess%20Raiders%2FBots",
    );
    expect(headRedirect.status).toBe(308);
    expect(headRedirect.headers.get("location")).toBe(
      "https://preview.example/games?source=verify",
    );
    expect(await headRedirect.text()).toBe("");
    expect(head.status).toBe(200);
    expect(head.headers.get("content-type")).toContain("text/html");
    expect(head.headers.get("cache-control")).toContain("s-maxage=300");
    expect(await head.text()).toBe("");
  });

  it("canonicalises network-path-looking paths on the request origin", async () => {
    const get = await handleRequest(
      new Request(
        "https://competios.com//evil.example/?source=verify&source=partner",
      ),
      testEnv({ requests: [] }),
    );
    const head = await handleRequest(
      new Request("https://competios.com/\\evil.example/?source=verify", {
        method: "HEAD",
      }),
      testEnv({ requests: [] }),
    );
    const encodedBackslash = await handleRequest(
      new Request("https://competios.com/%5Cevil.example/?source=verify"),
      testEnv({ requests: [] }),
    );

    expect(get.status).toBe(308);
    expect(get.headers.get("location")).toBe(
      "https://competios.com//evil.example?source=verify&source=partner",
    );
    expect(get.headers.get("content-security-policy")).toContain(
      "default-src 'none'",
    );
    expect(head.status).toBe(308);
    expect(head.headers.get("location")).toBe(
      "https://competios.com//evil.example?source=verify",
    );
    expect(await head.text()).toBe("");
    expect(encodedBackslash.status).toBe(308);
    expect(encodedBackslash.headers.get("location")).toBe(
      "https://competios.com/%5Cevil.example?source=verify",
    );
  });

  it("orders the backend-verified, explicitly ranked CRCC series before a lookalike", async () => {
    const response = await handleRequest(
      new Request("https://competios.com/competitions"),
      testEnv(),
    );
    const page = await response.text();
    expect(response.status).toBe(200);
    expect(page.indexOf("Chess Raiders Creators Cup")).toBeLessThan(
      page.indexOf("CRCC Community Nights"),
    );
    expect(page).toContain("Official association");
    expect(page).not.toContain("seriesSpaceID");
    expect(page).not.toContain("/assets/site.js");
  });

  it("uses host-configured product copy without changing projection routes", async () => {
    const response = await handleRequest(
      new Request(`https://preview.example/series/${seriesSlug}`),
      testEnv({ requests: [] }, { PRODUCT_NAME: "Competios.com" }),
    );
    const page = await response.text();
    expect(page).toContain(
      "<title>Chess Raiders Creators Cup · Competios.com</title>",
    );
    expect(page).toContain(
      `href="/series/${seriesSlug}/apply?edition=season-1"`,
    );
    expect(page).toContain(`href="/series/${seriesSlug}#rules"`);
    expect(page).not.toContain("https://competios.com");
  });

  it("renders the Season 1 null state, qualifiers, and creator/champion explanation from authoritative reads", async () => {
    const observation: ApiObservation = { requests: [] };
    const response = await handleRequest(
      new Request(
        `https://competios.com/series/${seriesSlug}/editions/${editionSlug}`,
      ),
      testEnv(observation),
    );
    const page = await response.text();
    expect(page).toContain("Dates not announced");
    expect(page).toContain("8 minimum · 16 target · 16 maximum");
    expect(page).toContain("Community Champion");
    expect(page).toContain(
      "The bracket appears after entries lock. Nobody needs to do anything here yet.",
    );
    expect(
      observation.requests.map((request) => new URL(request.url).pathname),
    ).toEqual([
      expect.stringContaining("/v0/api4competios/v1/public/event-routes/"),
      `/v0/api4competios/v1/public/series/${seriesSlug}`,
      `/v0/api4competios/v1/public/series/${seriesSlug}/editions/${editionSlug}`,
    ]);
  });

  it("serves an anonymous application form with local-draft support and no pre-submit auth request", async () => {
    const observation: ApiObservation = { requests: [] };
    const response = await handleRequest(
      new Request(
        `https://competios.com/series/${seriesSlug}/apply?edition=${editionSlug}`,
      ),
      testEnv(observation),
    );
    const page = await response.text();
    expect(response.headers.get("cache-control")).toBe("private, no-store");
    expect(page).toContain("Fill this in without an account");
    expect(page).toContain("Sign in and submit");
    expect(page).toContain("data-creator-application");
    expect(page).toContain("Self-reported primary-channel metrics");
    expect(page).toContain('name="audienceMetricType"');
    expect(page).toContain('name="audienceCount"');
    expect(page).toContain('name="monthlyViews"');
    expect(page).toContain("creator-reported, not verified by the platform");
    expect(page).toContain('name="applicationNoticeAccepted"');
    expect(page).toContain(
      'name="applicationNoticeVersion" value="application-privacy-v1"',
    );
    expect(page).toContain(
      `/series/${seriesSlug}/application-privacy-notices/application-privacy-v1`,
    );
    expect(page).toContain(
      "Edition participation requirements are sent separately",
    );
    expect(page).not.toContain('name="termsAccepted"');
    expect(page).toContain("/assets/site.js");
    expect(observation.requests).toHaveLength(2);
    expect(
      observation.requests.every(
        (request) => request.headers.get("authorization") === null,
      ),
    ).toBe(true);
  });

  it("renders origin-neutral immutable document pages from bounded public routes", async () => {
    const notice = await handleRequest(
      new Request(
        `https://preview.example/series/${seriesSlug}/application-privacy-notices/${applicationPrivacyNotice.version}`,
      ),
      testEnv(),
    );
    const requirements = await handleRequest(
      new Request(
        `https://preview.example/series/${seriesSlug}/editions/${editionSlug}/participation-requirements/${participationRequirements.version}`,
      ),
      testEnv(),
    );
    expect(notice.status).toBe(200);
    expect(notice.headers.get("cache-control")).toContain("s-maxage=300");
    expect(await notice.text()).toContain(
      "Contacts and free text are never public",
    );
    expect(requirements.status).toBe(200);
    expect(await requirements.text()).toContain(
      "Edition participation requirements",
    );
  });

  it("serves private creator-status and reviewer shells without embedding protected data", async () => {
    const observation: ApiObservation = { requests: [] };
    const env = testEnv(observation);
    const creator = await handleRequest(
      new Request(
        `https://competios.com/series/${seriesSlug}/my-application?edition=${editionSlug}`,
      ),
      env,
    );
    const reviewer = await handleRequest(
      new Request(
        `https://competios.com/series/${seriesSlug}/admin/applications?edition=${editionSlug}`,
      ),
      env,
    );
    const creatorPage = await creator.text();
    const reviewerPage = await reviewer.text();

    expect(creator.status).toBe(200);
    expect(creator.headers.get("cache-control")).toBe("private, no-store");
    expect(creatorPage).toContain("data-creator-application-status");
    expect(creatorPage).toContain("Sign in and view status");
    expect(creatorPage).toContain(`data-edition="${editionSlug}"`);
    expect(reviewer.status).toBe(200);
    expect(reviewer.headers.get("cache-control")).toBe("private, no-store");
    expect(reviewerPage).toContain("data-reviewer-queue");
    expect(reviewerPage).toContain("Reviewer sign-in is required");
    expect(reviewerPage).toContain(
      `data-reviewer-edition required maxlength="64" pattern="[a-z0-9](?:[a-z0-9-]{0,62}[a-z0-9])?" value="${editionSlug}"`,
    );
    expect(reviewerPage).not.toContain("Private contact");
    expect(observation.requests).toHaveLength(0);
  });

  it("renders an organiser shell that accepts only protected selection handles", async () => {
    const observation: ApiObservation = { requests: [] };
    const response = await handleRequest(
      new Request(
        `https://competios.com/series/${seriesSlug}/admin/operations?edition=${editionSlug}`,
      ),
      testEnv(observation),
    );
    const page = await response.text();
    expect(response.status).toBe(200);
    expect(response.headers.get("cache-control")).toBe("private, no-store");
    expect(page).toContain("Protected operation choices");
    expect(page).toContain("Organisers never type internal IDs");
    expect(page).not.toContain('name="creatorID"');
    expect(page).not.toContain('name="championUserID"');
    expect(page).toContain("data-organiser-operations");
    expect(observation.requests).toHaveLength(0);
  });

  it("rejects malformed private-shell context and links status from the public series", async () => {
    const malformed = await handleRequest(
      new Request(
        `https://competios.com/series/${seriesSlug}/my-application?edition=../../secret`,
      ),
      testEnv(),
    );
    const seriesResponse = await handleRequest(
      new Request(`https://competios.com/series/${seriesSlug}`),
      testEnv(),
    );
    expect(malformed.status).toBe(404);
    expect(await seriesResponse.text()).toContain(
      `/series/${seriesSlug}/my-application?edition=${editionSlug}`,
    );
  });

  it("redirects a backend-resolved legacy alias and strips unsafe query data", async () => {
    const response = await handleRequest(
      new Request(
        `https://competios.com/${competitionSlug}?token=leak&action=player-qualifier&ref=season-1`,
      ),
      testEnv(),
    );
    expect(response.status).toBe(308);
    expect(response.headers.get("location")).toBe(
      `https://competios.com/competitions/${competitionSlug}?action=player-qualifier&ref=season-1`,
    );
  });

  it("normalises trailing slashes without changing the incoming origin or query", async () => {
    const response = await handleRequest(
      new Request(
        `https://preview.example/series/${seriesSlug}/?ref=first&ref=second&next=%2Fbracket`,
      ),
      testEnv(),
    );
    expect(response.status).toBe(308);
    expect(response.headers.get("location")).toBe(
      `https://preview.example/series/${seriesSlug}?ref=first&ref=second&next=%2Fbracket`,
    );
  });

  it("redirects the www custom domain to the HTTPS apex without losing route context", async () => {
    const response = await handleRequest(
      new Request(`http://www.competios.com/series/${seriesSlug}?ref=season-1`),
      testEnv(),
    );
    expect(response.status).toBe(308);
    expect(response.headers.get("location")).toBe(
      `https://competios.com/series/${seriesSlug}?ref=season-1`,
    );
  });

  it("uses the same not-found page for absent and unlisted resources", async () => {
    const env = testEnv();
    const absent = await handleRequest(
      new Request("https://competios.com/competitions/missing"),
      env,
    );
    const unlisted = await handleRequest(
      new Request("https://competios.com/series/not-published"),
      env,
    );
    expect(absent.status).toBe(404);
    expect(await absent.text()).toBe(await unlisted.text());
    expect(absent.headers.get("cache-control")).toBe("no-store");
  });

  it("preserves body-free HEAD semantics for misses and public client configuration", async () => {
    const missing = await handleRequest(
      new Request("https://competios.com/series/missing", { method: "HEAD" }),
      testEnv(),
    );
    const config = await handleRequest(
      new Request("https://competios.com/api/v1/public/client-config", {
        method: "HEAD",
      }),
      testEnv(),
    );
    expect(missing.status).toBe(404);
    expect(await missing.text()).toBe("");
    expect(config.status).toBe(200);
    expect(config.headers.get("content-type")).toContain("application/json");
    expect(await config.text()).toBe("");
  });

  it("keeps non-root public projections unavailable when the service binding is absent", async () => {
    const response = await handleRequest(
      new Request(`https://competios.com/series/${seriesSlug}`),
      { ASSETS: testEnv().ASSETS },
    );
    expect(response.status).toBe(503);
    expect(await response.text()).toContain("Public listings are catching up");
  });

  it("derives ETags from both authoritative revisions and safe deep-link context", async () => {
    const plain = await handleRequest(
      new Request(`https://competios.com/series/${seriesSlug}`),
      testEnv(),
    );
    const deepLink = await handleRequest(
      new Request(
        `https://competios.com/series/${seriesSlug}?action=creator-application&ref=season-1`,
      ),
      testEnv(),
    );
    const etag = plain.headers.get("etag");
    expect(etag).toMatch(/^W\//);
    expect(deepLink.headers.get("etag")).not.toBe(etag);
    expect(plain.headers.get("cache-control")).toContain("s-maxage=300");
    const replay = await handleRequest(
      new Request(`https://competios.com/series/${seriesSlug}`, {
        headers: { "if-none-match": etag ?? "" },
      }),
      testEnv(),
    );
    expect(replay.status).toBe(304);
  });

  it("proxies protected APIs with bearer/idempotency context but never cookies or cacheability", async () => {
    const observation: ApiObservation = {
      requests: [],
      response: async (request) =>
        Response.json(
          { accepted: true, body: await request.json() },
          { status: 202 },
        ),
    };
    const response = await handleRequest(
      new Request(
        `https://competios.com/api/v1/series/${seriesSlug}/creator-applications`,
        {
          method: "POST",
          headers: {
            authorization: "Bearer verified-token",
            cookie: "private=session",
            "content-type": "application/json",
            "idempotency-key": "stable-command",
            "x-firebase-appcheck": "verified-app-token",
            "x-competios-client-key": "spoofed-browser-value",
          },
          body: JSON.stringify({ displayName: "Creator" }),
        },
      ),
      testEnv(observation),
    );
    expect(response.status).toBe(202);
    expect(response.headers.get("cache-control")).toBe("private, no-store");
    const upstream = observation.requests[0];
    expect(new URL(upstream?.url ?? "").pathname).toBe(
      `/v0/api4competios/v1/series/${seriesSlug}/creator-applications`,
    );
    expect(upstream?.headers.get("authorization")).toBe(
      "Bearer verified-token",
    );
    expect(upstream?.headers.get("idempotency-key")).toBe("stable-command");
    expect(upstream?.headers.get("x-firebase-appcheck")).toBe(
      "verified-app-token",
    );
    expect(upstream?.headers.get("cookie")).toBeNull();
    expect(upstream?.headers.get("x-competios-client-key")).toBeNull();
  });

  it("publishes only validated client auth configuration", async () => {
    const siteKey = "6LcPublicKey_123456789012345678901234567890";
    const valid = await handleRequest(
      new Request("https://competios.com/api/v1/public/client-config"),
      testEnv(
        { requests: [] },
        {
          FIREBASE_WEB_CONFIG: JSON.stringify({
            apiKey: "key",
            authDomain: "auth.example",
            projectId: "project",
            appId: "app",
          }),
          FIREBASE_APP_CHECK_SITE_KEY: siteKey,
        },
      ),
    );
    const withoutAppCheck = await handleRequest(
      new Request("https://competios.com/api/v1/public/client-config"),
      testEnv(
        { requests: [] },
        {
          FIREBASE_WEB_CONFIG: JSON.stringify({
            apiKey: "key",
            authDomain: "auth.example",
            projectId: "project",
            appId: "app",
          }),
        },
      ),
    );
    const invalid = await handleRequest(
      new Request("https://competios.com/api/v1/public/client-config"),
      testEnv(
        { requests: [] },
        {
          FIREBASE_WEB_CONFIG: "{secret-broken",
          FIREBASE_APP_CHECK_SITE_KEY: "unsafe key",
        },
      ),
    );
    expect(await valid.json()).toMatchObject({
      productName: "Competios.com",
      firebase: { projectId: "project" },
      appCheck: { siteKey },
    });
    expect(await withoutAppCheck.json()).toEqual({
      productName: "Competios.com",
      firebase: {
        apiKey: "key",
        authDomain: "auth.example",
        projectId: "project",
        appId: "app",
      },
    });
    expect(await invalid.json()).toEqual({ productName: "Competios.com" });

    for (const rejectedSiteKey of [
      ` ${siteKey}`,
      `${siteKey} `,
      "https://example.com/app-check",
      "secret_app_check_value_12345678901234567890",
    ]) {
      const rejected = await handleRequest(
        new Request("https://competios.com/api/v1/public/client-config"),
        testEnv(
          { requests: [] },
          {
            FIREBASE_WEB_CONFIG: JSON.stringify({
              apiKey: "key",
              authDomain: "auth.example",
              projectId: "project",
              appId: "app",
            }),
            FIREBASE_APP_CHECK_SITE_KEY: rejectedSiteKey,
          },
        ),
      );
      expect(await rejected.json()).not.toHaveProperty("appCheck");
    }
  });

  it("keeps deep links non-authoritative and applies security headers", async () => {
    const page = await handleRequest(
      new Request(
        `https://competios.com/series/${seriesSlug}?tg_user_id=42&action=creator-application&ref=season-1`,
      ),
      testEnv(),
    );
    expect(await page.text()).toContain("It grants no authority");
    const csp = page.headers.get("content-security-policy") ?? "";
    expect(csp).toContain(
      "script-src 'self' https://www.google.com/recaptcha/ https://www.gstatic.com/recaptcha/",
    );
    expect(csp).toContain("https://content-firebaseappcheck.googleapis.com");
    expect(csp).toContain("https://www.google.com/recaptcha/");
    expect(csp).toContain("https://recaptcha.google.com/recaptcha/");
    expect(csp).not.toContain("https://*.googleapis.com");
    expect(page.headers.get("permissions-policy")).toContain("camera=()");
  });

  it("does not turn an unsafe projected channel URL into a link", async () => {
    const unsafeSeries = {
      ...series,
      creators: [
        {
          ...series.creators?.[0],
          displayName: "Unsafe Creator",
          status: "applied",
          primary: { platform: "Other", url: "javascript:alert(1)" },
        },
      ],
    };
    const response = await handleRequest(
      new Request(`https://competios.com/series/${seriesSlug}`),
      testEnv({
        requests: [],
        response: (request) =>
          new URL(request.url).pathname ===
          `/v0/api4competios/v1/public/series/${seriesSlug}`
            ? Response.json(unsafeSeries)
            : Response.json({ error: {} }, { status: 404 }),
      }),
    );
    const page = await response.text();
    expect(page).toContain("Unsafe Creator");
    expect(page).not.toContain("javascript:");
  });

  it("serves static assets with security headers", async () => {
    const response = await handleRequest(
      new Request("https://competios.com/assets/site.css"),
      testEnv(),
    );
    expect(response.status).toBe(200);
    expect(response.headers.get("x-content-type-options")).toBe("nosniff");
  });

  // --- Offline tournament competition page ---

  it("renders offline competition overview with status label, dates and capacity", async () => {
    const offlineCompetition: PublicCompetitionProjection = {
      ...competition,
      slug: competitionSlug,
      status: "in-progress",
      dates: { startsAt: "2026-09-01" },
    };
    const response = await handleRequest(
      new Request(`https://competios.com/competitions/${competitionSlug}`),
      testEnv({
        requests: [],
        response: (request) =>
          new URL(request.url).pathname ===
          `/v0/api4competios/v1/public/competitions/${competitionSlug}`
            ? Response.json(offlineCompetition)
            : Response.json({ error: {} }, { status: 404 }),
      }),
    );
    const page = await response.text();
    expect(response.status).toBe(200);
    expect(page).toContain("In progress");
    expect(page).toContain("Starts 2026-09-01");
    // capacity
    expect(page).toContain("1 confirmed");
  });

  it("renders offline competition with person-participant entrants (displayName only)", async () => {
    const offlineCompetition: PublicCompetitionProjection = {
      ...competition,
      status: "locked",
      entrants: [
        {
          displayName: "Alice",
          creatorDisplayName: "",
          communityChampionDisplayName: "",
        },
        {
          displayName: "Bob",
          creatorDisplayName: "",
          communityChampionDisplayName: "",
        },
        {
          displayName: "Charlie",
          creatorDisplayName: "",
          communityChampionDisplayName: "",
        },
      ],
      fixtures: [],
    };
    const response = await handleRequest(
      new Request(`https://competios.com/competitions/${competitionSlug}`),
      testEnv({
        requests: [],
        response: (request) =>
          new URL(request.url).pathname ===
          `/v0/api4competios/v1/public/competitions/${competitionSlug}`
            ? Response.json(offlineCompetition)
            : Response.json({ error: {} }, { status: 404 }),
      }),
    );
    const page = await response.text();
    expect(page).toContain("Alice");
    expect(page).toContain("Bob");
    expect(page).toContain("Charlie");
    // no spurious empty + separator for person participants
    expect(page).not.toContain(" + <");
  });

  it("renders fixtures grouped by round with participant names and winner", async () => {
    const offlineCompetition: PublicCompetitionProjection = {
      ...competition,
      status: "in-progress",
      entrants: [
        {
          displayName: "Alice",
          creatorDisplayName: "",
          communityChampionDisplayName: "",
        },
        {
          displayName: "Bob",
          creatorDisplayName: "",
          communityChampionDisplayName: "",
        },
      ],
      fixtures: [
        {
          label: "Match 1",
          round: 1,
          position: 1,
          status: "completed",
          participantDisplayNames: ["Alice", "Bob"],
          winnerDisplayName: "Alice",
        },
        {
          label: "Match 2",
          round: 2,
          position: 1,
          status: "pending",
          participantDisplayNames: ["Alice", "Charlie"],
        },
      ],
    };
    const response = await handleRequest(
      new Request(`https://competios.com/competitions/${competitionSlug}`),
      testEnv({
        requests: [],
        response: (request) =>
          new URL(request.url).pathname ===
          `/v0/api4competios/v1/public/competitions/${competitionSlug}`
            ? Response.json(offlineCompetition)
            : Response.json({ error: {} }, { status: 404 }),
      }),
    );
    const page = await response.text();
    expect(page).toContain("Round 1");
    expect(page).toContain("Round 2");
    expect(page).toContain("Match 1");
    expect(page).toContain("Alice vs Bob");
    expect(page).toContain("Winner: Alice");
    expect(page).toContain("Match 2");
    expect(page).toContain("pending");
  });

  it("renders round-robin standings derived from completed fixtures", async () => {
    const offlineCompetition: PublicCompetitionProjection = {
      ...competition,
      status: "in-progress",
      entrants: [
        {
          displayName: "Alice",
          creatorDisplayName: "",
          communityChampionDisplayName: "",
        },
        {
          displayName: "Bob",
          creatorDisplayName: "",
          communityChampionDisplayName: "",
        },
        {
          displayName: "Charlie",
          creatorDisplayName: "",
          communityChampionDisplayName: "",
        },
      ],
      fixtures: [
        {
          label: "Match 1",
          round: 1,
          position: 1,
          status: "completed",
          participantDisplayNames: ["Alice", "Bob"],
          winnerDisplayName: "Alice",
        },
        {
          label: "Match 2",
          round: 1,
          position: 2,
          status: "completed",
          participantDisplayNames: ["Charlie", "Bob"],
          winnerDisplayName: "Charlie",
        },
        {
          label: "Match 3",
          round: 2,
          position: 1,
          status: "pending",
          participantDisplayNames: ["Alice", "Charlie"],
        },
      ],
    };
    const response = await handleRequest(
      new Request(`https://competios.com/competitions/${competitionSlug}`),
      testEnv({
        requests: [],
        response: (request) =>
          new URL(request.url).pathname ===
          `/v0/api4competios/v1/public/competitions/${competitionSlug}`
            ? Response.json(offlineCompetition)
            : Response.json({ error: {} }, { status: 404 }),
      }),
    );
    const page = await response.text();
    // standings table present
    expect(page).toContain("Standings");
    expect(page).toContain("Points table");
    // Alice and Charlie both have 3 points; Bob has 0
    expect(page).toContain("Alice");
    expect(page).toContain("Charlie");
    expect(page).toContain("Bob");
    // tie-break caption present
    expect(page).toContain("Tie-break");
  });

  it("shows no standings section when no fixtures are completed", async () => {
    const offlineCompetition: PublicCompetitionProjection = {
      ...competition,
      status: "locked",
      entrants: [
        {
          displayName: "Alice",
          creatorDisplayName: "",
          communityChampionDisplayName: "",
        },
        {
          displayName: "Bob",
          creatorDisplayName: "",
          communityChampionDisplayName: "",
        },
      ],
      fixtures: [
        {
          label: "Match 1",
          round: 1,
          position: 1,
          status: "pending",
          participantDisplayNames: ["Alice", "Bob"],
        },
      ],
    };
    const response = await handleRequest(
      new Request(`https://competios.com/competitions/${competitionSlug}`),
      testEnv({
        requests: [],
        response: (request) =>
          new URL(request.url).pathname ===
          `/v0/api4competios/v1/public/competitions/${competitionSlug}`
            ? Response.json(offlineCompetition)
            : Response.json({ error: {} }, { status: 404 }),
      }),
    );
    const page = await response.text();
    expect(page).not.toContain("Points table");
    // fixtures still shown
    expect(page).toContain("Match 1");
    expect(page).toContain("Alice vs Bob");
  });

  it("shows champion on completion", async () => {
    const offlineCompetition: PublicCompetitionProjection = {
      ...competition,
      status: "completed",
      champion: "Alice",
      fixtures: [
        {
          label: "Final",
          round: 1,
          position: 1,
          status: "completed",
          participantDisplayNames: ["Alice", "Bob"],
          winnerDisplayName: "Alice",
        },
      ],
    };
    const response = await handleRequest(
      new Request(`https://competios.com/competitions/${competitionSlug}`),
      testEnv({
        requests: [],
        response: (request) =>
          new URL(request.url).pathname ===
          `/v0/api4competios/v1/public/competitions/${competitionSlug}`
            ? Response.json(offlineCompetition)
            : Response.json({ error: {} }, { status: 404 }),
      }),
    );
    const page = await response.text();
    expect(page).toContain("Champion");
    expect(page).toContain("Alice");
    expect(page).toContain("Completed");
  });

  it("shows honest empty states for configured-but-no-entrants competition", async () => {
    const offlineCompetition: PublicCompetitionProjection = {
      ...competition,
      status: "enrolling",
      entrants: [],
      fixtures: [],
    };
    const response = await handleRequest(
      new Request(`https://competios.com/competitions/${competitionSlug}`),
      testEnv({
        requests: [],
        response: (request) =>
          new URL(request.url).pathname ===
          `/v0/api4competios/v1/public/competitions/${competitionSlug}`
            ? Response.json(offlineCompetition)
            : Response.json({ error: {} }, { status: 404 }),
      }),
    );
    const page = await response.text();
    expect(page).toContain("Enrolling");
    expect(page).toContain("No entrants have been confirmed yet");
    expect(page).toContain("Fixtures appear once entries lock");
    expect(page).toContain("Not decided yet");
  });

  it("renders the series back-link when competition belongs to a series", async () => {
    const response = await handleRequest(
      new Request(`https://competios.com/competitions/${competitionSlug}`),
      testEnv(),
    );
    const page = await response.text();
    expect(page).toContain(`/series/${seriesSlug}`);
    expect(page).toContain("its public series");
  });

  it("includes canonical SEO meta for the competition page", async () => {
    const response = await handleRequest(
      new Request(`https://competios.com/competitions/${competitionSlug}`),
      testEnv(),
    );
    const page = await response.text();
    expect(page).toContain(
      `rel="canonical" href="https://competios.com/competitions/${competitionSlug}"`,
    );
  });

  // --- scheduledAt on fixtures ---

  it("shows scheduledAt as a time element when the fixture has a scheduled time", async () => {
    const offlineCompetition: PublicCompetitionProjection = {
      ...competition,
      status: "in-progress",
      fixtures: [
        {
          label: "Match 1",
          round: 1,
          position: 1,
          status: "pending",
          participantDisplayNames: ["Alice", "Bob"],
          scheduledAt: "2026-09-10T14:00:00Z",
        },
      ],
    };
    const response = await handleRequest(
      new Request(`https://competios.com/competitions/${competitionSlug}`),
      testEnv({
        requests: [],
        response: (request) =>
          new URL(request.url).pathname ===
          `/v0/api4competios/v1/public/competitions/${competitionSlug}`
            ? Response.json(offlineCompetition)
            : Response.json({ error: {} }, { status: 404 }),
      }),
    );
    const page = await response.text();
    // A <time> element with the ISO value as datetime attribute must appear.
    expect(page).toContain('datetime="2026-09-10T14:00:00Z"');
    expect(page).toContain('class="scheduled-at"');
    // The fixture is still rendered with its label and participants.
    expect(page).toContain("Match 1");
    expect(page).toContain("Alice vs Bob");
  });

  it("omits the time element when the fixture has no scheduledAt", async () => {
    const offlineCompetition: PublicCompetitionProjection = {
      ...competition,
      status: "in-progress",
      fixtures: [
        {
          label: "Match 1",
          round: 1,
          position: 1,
          status: "pending",
          participantDisplayNames: ["Alice", "Bob"],
        },
      ],
    };
    const response = await handleRequest(
      new Request(`https://competios.com/competitions/${competitionSlug}`),
      testEnv({
        requests: [],
        response: (request) =>
          new URL(request.url).pathname ===
          `/v0/api4competios/v1/public/competitions/${competitionSlug}`
            ? Response.json(offlineCompetition)
            : Response.json({ error: {} }, { status: 404 }),
      }),
    );
    const page = await response.text();
    expect(page).not.toContain("scheduled-at");
    expect(page).not.toContain("<time");
    // fixture still renders
    expect(page).toContain("Match 1");
    expect(page).toContain("Alice vs Bob");
  });

  // --- server-authoritative standings ---

  it("renders server-authoritative standings from competition.standings when format is round-robin", async () => {
    const offlineCompetition: PublicCompetitionProjection = {
      ...competition,
      status: "in-progress",
      format: "round-robin",
      standings: [
        {
          entryID: "Alice",
          rank: 1,
          points: 6,
          wins: 2,
          draws: 0,
          losses: 0,
          played: 2,
        },
        {
          entryID: "Charlie",
          rank: 2,
          points: 3,
          wins: 1,
          draws: 0,
          losses: 1,
          played: 2,
        },
        {
          entryID: "Bob",
          rank: 3,
          points: 0,
          wins: 0,
          draws: 0,
          losses: 2,
          played: 2,
        },
      ],
      fixtures: [
        {
          label: "Match 1",
          round: 1,
          position: 1,
          status: "completed",
          participantDisplayNames: ["Alice", "Bob"],
          winnerDisplayName: "Alice",
        },
        {
          label: "Match 2",
          round: 1,
          position: 2,
          status: "completed",
          participantDisplayNames: ["Alice", "Charlie"],
          winnerDisplayName: "Alice",
        },
        {
          label: "Match 3",
          round: 2,
          position: 1,
          status: "completed",
          participantDisplayNames: ["Charlie", "Bob"],
          winnerDisplayName: "Charlie",
        },
      ],
    };
    const response = await handleRequest(
      new Request(`https://competios.com/competitions/${competitionSlug}`),
      testEnv({
        requests: [],
        response: (request) =>
          new URL(request.url).pathname ===
          `/v0/api4competios/v1/public/competitions/${competitionSlug}`
            ? Response.json(offlineCompetition)
            : Response.json({ error: {} }, { status: 404 }),
      }),
    );
    const page = await response.text();
    // server-authoritative label present
    expect(page).toContain("Server-authoritative standings");
    // Standings table with all three participants
    expect(page).toContain("Alice");
    expect(page).toContain("Charlie");
    expect(page).toContain("Bob");
    // Points from server (6, 3, 0)
    expect(page).toContain(">6<");
    // Format label present
    expect(page).toContain("Round-robin");
  });

  it("falls back to derived standings when format is not round-robin and no server standings", async () => {
    const offlineCompetition: PublicCompetitionProjection = {
      ...competition,
      status: "in-progress",
      // no format, no standings
      fixtures: [
        {
          label: "Match 1",
          round: 1,
          position: 1,
          status: "completed",
          participantDisplayNames: ["Alice", "Bob"],
          winnerDisplayName: "Alice",
        },
        {
          label: "Match 2",
          round: 1,
          position: 2,
          status: "completed",
          participantDisplayNames: ["Charlie", "Bob"],
          winnerDisplayName: "Charlie",
        },
      ],
    };
    const response = await handleRequest(
      new Request(`https://competios.com/competitions/${competitionSlug}`),
      testEnv({
        requests: [],
        response: (request) =>
          new URL(request.url).pathname ===
          `/v0/api4competios/v1/public/competitions/${competitionSlug}`
            ? Response.json(offlineCompetition)
            : Response.json({ error: {} }, { status: 404 }),
      }),
    );
    const page = await response.text();
    expect(page).toContain("Points table");
    expect(page).toContain("Tie-break");
    // does NOT show server-authoritative label
    expect(page).not.toContain("Server-authoritative standings");
    // Format label absent when format not set
    expect(page).not.toContain("Round-robin");
  });

  // --- format label ---

  it("shows knockout format label when competition.format is knockout", async () => {
    const offlineCompetition: PublicCompetitionProjection = {
      ...competition,
      status: "in-progress",
      format: "knockout",
      fixtures: [
        {
          label: "Semi 1",
          round: 1,
          position: 1,
          status: "pending",
          participantDisplayNames: ["Alice", "Bob"],
        },
      ],
    };
    const response = await handleRequest(
      new Request(`https://competios.com/competitions/${competitionSlug}`),
      testEnv({
        requests: [],
        response: (request) =>
          new URL(request.url).pathname ===
          `/v0/api4competios/v1/public/competitions/${competitionSlug}`
            ? Response.json(offlineCompetition)
            : Response.json({ error: {} }, { status: 404 }),
      }),
    );
    const page = await response.text();
    expect(page).toContain("Knockout (bracket)");
  });

  it("omits format label when competition.format is absent", async () => {
    const response = await handleRequest(
      new Request(`https://competios.com/competitions/${competitionSlug}`),
      testEnv(),
    );
    const page = await response.text();
    // No format label in overview when absent
    expect(page).not.toContain('class="format"');
  });
});
