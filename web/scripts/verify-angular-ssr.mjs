const handler = (
  await import("../../frontend/dist/competios-web/server/server.mjs")
).default;

function inlineExecutableScripts(html) {
  return [...html.matchAll(/<script\b([^>]*)>([\s\S]*?)<\/script>/gi)].filter(
    ([, attributes, body]) => {
      if (/(?:^|\s)src\s*=/.test(attributes)) return false;
      if (/type\s*=\s*["']application\/json["']/i.test(attributes))
        return false;
      return body.trim().length > 0;
    },
  );
}

for (const [path, content] of [
  ["/tournament-formats", "Five ways to run a tournament"],
  ["/tournament-formats/single-elimination", "Show previous snapshot"],
]) {
  const response = await handler(new Request(`https://competios.com${path}`));
  const html = await response.text();
  if (
    response.status !== 200 ||
    !html.includes(content) ||
    !html.includes("ngh=")
  ) {
    throw new Error(
      `Angular SSR regression: ${path} lacks status, content, controls, or hydration markers`,
    );
  }
  if (/<style\b/i.test(html))
    throw new Error(
      `Angular SSR CSP regression: ${path} emitted a <style> tag`,
    );
  if (/\sstyle\s*=/i.test(html))
    throw new Error(
      `Angular SSR CSP regression: ${path} emitted an inline style attribute`,
    );
  const inline = inlineExecutableScripts(html);
  if (inline.length > 0)
    throw new Error(
      `Angular SSR CSP regression: ${path} emitted ${inline.length} inline executable script(s)`,
    );
}

const tournament = {
  slug: "main",
  canonicalPath: "/events/summer-games/tournaments/main",
  name: "Community Cup",
  description: "A free community knockout.",
  activityKey: "organiser-scored",
  entryKind: "individual",
  format: "single-elimination",
  capacity: 6,
  admission: "open",
  lifecycle: "published",
  status: "enrolling",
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
    fulfilmentMode: "direct",
  },
};
const event = {
  slug: "summer-games",
  canonicalPath: "/events/summer-games",
  name: "Summer Games",
  description: "A public Event rendered from the Worker request context.",
  kind: "other",
  tags: ["community"],
  status: "published",
  version: 2,
  tournaments: [tournament],
};
const calls = [];
const eventApi = {
  listEvents: async () => (calls.push("list"), [event]),
  getEvent: async (path) => (calls.push(`event:${path}`), event),
  getTournament: async (path, slug) => (
    calls.push(`tournament:${path}:${slug}`),
    {
      eventCanonicalPath: event.canonicalPath,
      tournament,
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
    }
  ),
  sports: async () => [],
  activities: async () => [],
};

for (const [path, content, expectedCall, secondaryContent] of [
  ["/events", "Summer Games", "list", "Summer Games"],
  [
    "/events/summer-games",
    "Community Cup",
    "event:summer-games",
    "Summer Games",
  ],
  [
    "/events/summer-games/tournaments/main",
    "6 places",
    "tournament:summer-games:main",
    "Contestant 2",
  ],
]) {
  calls.length = 0;
  const response = await handler(new Request(`https://competios.com${path}`), {
    eventApi,
  });
  const html = await response.text();
  if (
    response.status !== 200 ||
    !html.includes(content) ||
    html.includes("Loading event…") ||
    html.includes("Loading events…") ||
    !html.includes("ngh=") ||
    !html.includes(secondaryContent)
  ) {
    throw new Error(
      `Angular Event SSR regression: ${path} lacks authoritative content or hydration markers`,
    );
  }
  if (calls.length !== 1 || calls[0] !== expectedCall) {
    throw new Error(
      `Angular Event SSR regression: ${path} used ${JSON.stringify(calls)}`,
    );
  }
  if (/<style\b/i.test(html) || /\sstyle\s*=/i.test(html)) {
    throw new Error(
      `Angular Event SSR CSP regression: ${path} emitted inline style`,
    );
  }
  if (inlineExecutableScripts(html).length > 0) {
    throw new Error(
      `Angular Event SSR CSP regression: ${path} emitted inline executable script`,
    );
  }
  if (
    path.includes("/tournaments/") &&
    (!html.includes("Advances") ||
      !html.includes("Eliminated") ||
      !html.includes("Tournament standings") ||
      !html.includes("2026-08-15T19:30:00Z"))
  ) {
    throw new Error(
      `Angular Event SSR progression regression: ${path} lacks bracket, schedule, or standings`,
    );
  }
}

console.log(
  "Angular SSR: meaningful hydrated format and Event HTML with request-context projections and no inline executable script or inline style",
);
