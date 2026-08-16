import { describe, expect, it } from "vitest";
import {
  requireActivityDescriptors,
  requireEventProjection,
  requireEventRoute,
  requireSportDescriptors,
  requireTournamentDetail,
  validCanonicalEventPath,
  validCanonicalTournamentPath,
} from "../src/event-projections";

const tournament = {
  slug: "main",
  canonicalPath: "/events/summer-games/tournaments/main",
  name: "Community Cup",
  activityKey: "organiser-scored",
  entryKind: "individual",
  format: "single-elimination",
  capacity: 8,
  admission: "open",
  lifecycle: "published",
  status: "active",
  version: 2,
  competitionVersion: 18,
  enrolledCount: 8,
  waitlistedCount: 0,
  price: {
    offerID: "offer-1",
    offerVersion: 1,
    amountMinor: 0,
    currency: "EUR",
    chargeBasis: "per_entry",
    offerChecksum: "sha256:free",
    fulfilmentMode: "direct",
    providerReceipt: "must-not-cross-public-boundary",
  },
  tournamentID: "tournament-private",
  competitionID: "competition-private",
};

const event = {
  slug: "summer-games",
  canonicalPath: "/events/summer-games",
  name: "Summer Games",
  kind: "other",
  tags: ["community"],
  status: "published",
  version: 2,
  tournaments: [tournament],
  eventID: "event-private",
  coordinationReceipt: { receiptID: "receipt-private" },
};

describe("public Event projection boundary", () => {
  it("reconstructs only the public allow-list at every nested level", () => {
    const projection = requireEventProjection(event);

    expect(projection).toEqual({
      slug: "summer-games",
      canonicalPath: "/events/summer-games",
      name: "Summer Games",
      kind: "other",
      tags: ["community"],
      status: "published",
      version: 2,
      tournaments: [
        {
          slug: "main",
          canonicalPath: "/events/summer-games/tournaments/main",
          name: "Community Cup",
          activityKey: "organiser-scored",
          entryKind: "individual",
          format: "single-elimination",
          capacity: 8,
          admission: "open",
          lifecycle: "published",
          status: "active",
          version: 2,
          competitionVersion: 18,
          enrolledCount: 8,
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
        },
      ],
    });
    expect(JSON.stringify(projection)).not.toMatch(
      /eventID|tournamentID|competitionID|receiptID|providerReceipt/,
    );
  });

  it("requires coherent classification and standard-Linkage-derived paths", () => {
    expect(() =>
      requireEventProjection({ ...event, kind: "sport", sport: "tennis" }),
    ).toThrow("invalid Event classification");
    expect(() =>
      requireEventProjection({
        ...event,
        tournaments: [
          {
            ...tournament,
            canonicalPath: "/events/another-event/tournaments/main",
          },
        ],
      }),
    ).toThrow("invalid Event Tournament linkage");
  });

  it("keeps one server-authored offer per Tournament and enforces the fulfilment rule", () => {
    // An Event carries no aggregate price, so one Event may mix a free and a
    // paid Tournament; each offer is validated on its own.
    const mixed = requireEventProjection({
      ...event,
      tournaments: [
        tournament,
        {
          ...tournament,
          slug: "doubles",
          canonicalPath: "/events/summer-games/tournaments/doubles",
          price: {
            offerID: "offer-2",
            offerVersion: 3,
            amountMinor: 2500,
            currency: "EUR",
            chargeBasis: "per_entry",
            offerChecksum: "sha256:paid",
            fulfilmentMode: "book-online",
          },
        },
      ],
    });
    expect(mixed.tournaments.map((each) => each.price.amountMinor)).toEqual([
      0, 2500,
    ]);
    expect(mixed.tournaments[1]?.price.offerVersion).toBe(3);

    // The price is required, not optional: an absent offer is a defect, never
    // a free Tournament.
    const { price: _omitted, ...priceless } = tournament;
    expect(() =>
      requireEventProjection({ ...event, tournaments: [priceless] }),
    ).toThrow("invalid participation offer");
    expect(() =>
      requireEventProjection({
        ...event,
        tournaments: [
          { ...tournament, price: { ...tournament.price, offerVersion: 0 } },
        ],
      }),
    ).toThrow("invalid participation offer");
    expect(() =>
      requireEventProjection({
        ...event,
        tournaments: [
          { ...tournament, price: { ...tournament.price, fulfilmentMode: "cash" } },
        ],
      }),
    ).toThrow("invalid participation offer");
    expect(() =>
      requireEventProjection({
        ...event,
        tournaments: [
          { ...tournament, price: { ...tournament.price, amountMinor: 2500 } },
        ],
      }),
    ).toThrow("invalid participation offer fulfilment");
  });

  it("reserves only paths that collide with Event application routes", () => {
    expect(validCanonicalEventPath("/events/manage")).toBe(true);
    expect(validCanonicalEventPath("/events/register")).toBe(true);
    expect(validCanonicalEventPath("/events/sport-descriptors")).toBe(true);
    expect(validCanonicalEventPath("/events/series/new")).toBe(true);
    expect(validCanonicalEventPath("/events/new")).toBe(false);
    expect(validCanonicalEventPath("/events/cup/manage")).toBe(false);
    expect(validCanonicalEventPath("/events/cup/register")).toBe(false);
    expect(validCanonicalEventPath("/events/cup/tournaments")).toBe(false);
    expect(validCanonicalTournamentPath("/events/cup/tournaments/new")).toBe(
      true,
    );
    expect(validCanonicalTournamentPath("/events/cup/tournaments/manage")).toBe(
      true,
    );
    expect(
      validCanonicalTournamentPath("/events/cup/tournaments/tournaments"),
    ).toBe(false);

    expect(() =>
      requireEventProjection({
        ...event,
        slug: "manage",
        canonicalPath: "/events/manage",
        tournaments: [
          {
            ...tournament,
            slug: "new",
            canonicalPath: "/events/manage/tournaments/new",
          },
        ],
      }),
    ).not.toThrow();
  });

  it("keeps dedicated Tournament, route, and descriptor projections exact", () => {
    const detail = requireTournamentDetail({
      eventCanonicalPath: "/events/summer-games",
      tournament,
      matches: [
        {
          round: 3,
          roundName: "Final",
          position: 1,
          status: "completed",
          schedulingStatus: "confirmed",
          scheduledAt: "2026-08-15T19:30:00Z",
          contestID: "contest-private",
          participants: [
            {
              displayName: "Contestant 1",
              rank: 1,
              result: "finished",
              advanced: true,
              entryID: "entry-private-1",
            },
            {
              displayName: "Ada",
              rank: 2,
              result: "finished",
              advanced: false,
              participantID: "participant-private",
            },
          ],
        },
      ],
      standings: [
        {
          rank: 1,
          displayName: "Contestant 1",
          played: 3,
          wins: 3,
          draws: 0,
          losses: 0,
          points: 9,
          competitionID: "competition-private",
        },
      ],
      champion: "Contestant 1",
      organiserCommand: "private",
    });
    expect(detail).toMatchObject({
      champion: "Contestant 1",
      matches: [
        {
          roundName: "Final",
          scheduledAt: "2026-08-15T19:30:00Z",
          participants: [
            { displayName: "Contestant 1", advanced: true },
            { displayName: "Ada", advanced: false },
          ],
        },
      ],
      standings: [{ displayName: "Contestant 1", points: 9 }],
    });
    expect(JSON.stringify(detail)).not.toMatch(
      /eventID|tournamentID|competitionID|contestID|entryID|participantID|organiserCommand|providerReceipt|publicDisplayName/,
    );
    expect(() =>
      requireTournamentDetail({
        eventCanonicalPath: "/events/another-event",
        tournament,
        matches: [],
      }),
    ).toThrow("invalid Tournament detail linkage");
    expect(() =>
      requireTournamentDetail({
        eventCanonicalPath: "/events/summer-games",
        tournament,
        matches: [
          {
            round: 1,
            roundName: "Final",
            position: 1,
            status: "ready",
            schedulingStatus: "confirmed",
            participants: [{ displayName: "Contestant 1" }],
          },
        ],
      }),
    ).toThrow("invalid Tournament match");
    expect(() =>
      requireTournamentDetail({
        eventCanonicalPath: "/events/summer-games",
        tournament,
        matches: [],
        champion: "Unknown private name",
      }),
    ).toThrow("invalid Tournament champion");

    expect(
      requireEventRoute({
        canonicalPath: "/events/summer-games",
        alias: false,
        eventID: "private",
      }),
    ).toEqual({ canonicalPath: "/events/summer-games", alias: false });
    expect(
      requireSportDescriptors([
        {
          key: "other",
          labelKey: "sportius.sport.other",
          allowsOther: true,
          internalID: "private",
        },
      ]),
    ).toEqual([
      {
        key: "other",
        labelKey: "sportius.sport.other",
        allowsOther: true,
      },
    ]);
    expect(
      requireActivityDescriptors([
        {
          key: "organiser-scored",
          label: "Organiser scored",
          description: "The organiser records results.",
          supportedEntryKinds: ["individual", "team-space"],
          supportedFormats: ["single-elimination"],
          engineCommand: "private",
        },
      ]),
    ).toEqual([
      {
        key: "organiser-scored",
        label: "Organiser scored",
        description: "The organiser records results.",
        supportedEntryKinds: ["individual", "team-space"],
        supportedFormats: ["single-elimination"],
      },
    ]);
  });

  it("accepts the live organiser-scored activity descriptor wire shape", () => {
    expect(
      requireActivityDescriptors([
        {
          key: "organiser-scored",
          label: "Organiser-scored activity",
          description:
            "The organiser records results for an in-person or otherwise externally played activity.",
          supportedEntryKinds: ["individual", "pair", "team-space"],
          supportedFormats: ["single-elimination", "round-robin"],
        },
      ]),
    ).toHaveLength(1);
  });
});
