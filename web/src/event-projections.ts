export type EventProjection = Readonly<{
  slug: string;
  canonicalPath: string;
  name: string;
  description?: string;
  kind: "sport" | "other";
  sport?: string;
  otherSport?: string;
  tags?: readonly string[];
  status: "published";
  version: number;
  tournaments: readonly TournamentProjection[];
}>;

/**
 * How a participant completes registration. A positive price is always
 * fulfilled through Book Online; `direct` is reachable only for a free offer.
 */
export type FulfilmentMode = "direct" | "book-online";

/**
 * The exact server-authored participation offer for one Tournament. Every
 * field is owned by the server — including the checksum that binds the amount
 * — so a browser can echo the offer it saw but can never author one.
 */
export type ParticipationPriceProjection = Readonly<{
  offerID: string;
  offerVersion: number;
  amountMinor: number;
  currency: string;
  chargeBasis: string;
  offerChecksum: string;
  fulfilmentMode: FulfilmentMode;
}>;

/** Wire values for ParticipantKind — team entries use the Space id (`team-space`). */
export const ENTRY_KINDS = ["individual", "pair", "team-space"] as const;
export type EntryKind = (typeof ENTRY_KINDS)[number];

function isEntryKind(value: unknown): value is EntryKind {
  return (ENTRY_KINDS as readonly string[]).includes(String(value));
}

export type TournamentProjection = Readonly<{
  slug: string;
  canonicalPath: string;
  name: string;
  description?: string;
  activityKey: string;
  entryKind: EntryKind;
  format: string;
  capacity: number;
  admission: string;
  lifecycle: "published";
  status: "enrolling" | "locked" | "active" | "completed" | "cancelled";
  version: number;
  competitionVersion: number;
  enrolledCount: number;
  waitlistedCount: number;
  price: ParticipationPriceProjection;
}>;

export type TournamentMatchParticipantProjection = Readonly<{
  displayName: string;
  rank?: number;
  result?: "finished" | "forfeited" | "disqualified" | "did-not-finish";
  advanced?: boolean;
}>;

export type TournamentMatchProjection = Readonly<{
  round: number;
  roundName: string;
  position: number;
  status:
    | "pending"
    | "ready"
    | "awaiting-tiebreak"
    | "awaiting-adjudication"
    | "started"
    | "completed"
    | "voided";
  schedulingStatus:
    | "not-requested"
    | "negotiating"
    | "confirmed"
    | "awaiting-adjudication";
  scheduledAt?: string;
  participants: readonly TournamentMatchParticipantProjection[];
}>;

export type TournamentStandingProjection = Readonly<{
  rank: number;
  displayName: string;
  played: number;
  wins: number;
  draws: number;
  losses: number;
  points: number;
}>;

export type TournamentDetailProjection = Readonly<{
  eventCanonicalPath: string;
  tournament: TournamentProjection;
  matches: readonly TournamentMatchProjection[];
  standings?: readonly TournamentStandingProjection[];
  champion?: string;
}>;

export type SportDescriptor = Readonly<{
  key: string;
  labelKey: string;
  allowsOther?: boolean;
}>;

export type TournamentActivityDescriptor = Readonly<{
  key: string;
  label: string;
  description: string;
  supportedEntryKinds: readonly EntryKind[];
  supportedFormats: readonly string[];
}>;

export type EventRouteProjection = Readonly<{
  canonicalPath: string;
  alias: boolean;
}>;

const EVENT_SEGMENT = /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/;
const TOURNAMENT_DELIMITER = "tournaments";

function record(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function boundedString(
  value: unknown,
  minimum: number,
  maximum: number,
): value is string {
  return (
    typeof value === "string" &&
    value === value.trim() &&
    new TextEncoder().encode(value).length >= minimum &&
    new TextEncoder().encode(value).length <= maximum
  );
}

export function validEventSegment(value: string): boolean {
  return EVENT_SEGMENT.test(value) && value !== TOURNAMENT_DELIMITER;
}

function validProfileSlug(value: string): boolean {
  return EVENT_SEGMENT.test(value);
}

export function validCanonicalEventPath(path: string): boolean {
  if (
    !path.startsWith("/events/") ||
    path.length > 255 ||
    path.includes("%") ||
    path.includes("//")
  )
    return false;
  const segments = path.slice(1).split("/");
  if (segments[0] !== "events" || segments.length < 2 || segments.length > 6)
    return false;
  const eventSegments = segments.slice(1);
  return (
    eventSegments.every(validEventSegment) &&
    !(eventSegments.length === 1 && eventSegments[0] === "new") &&
    !(
      eventSegments.length > 1 &&
      (eventSegments.at(-1) === "manage" || eventSegments.at(-1) === "register")
    )
  );
}

export function validCanonicalTournamentPath(path: string): boolean {
  const marker = path.lastIndexOf("/tournaments/");
  return (
    marker > 0 &&
    validCanonicalEventPath(path.slice(0, marker)) &&
    validEventSegment(path.slice(marker + "/tournaments/".length))
  );
}

/**
 * A Tournament always carries exactly one offer — `amountMinor: 0` is a real
 * free offer, never an absent price — and the fulfilment rule the server
 * enforces travels with it, so a projection that claims a paid Tournament is
 * fulfilled directly is refused here rather than rendered.
 */
function requirePrice(value: unknown): ParticipationPriceProjection {
  if (
    !record(value) ||
    !boundedString(value.offerID, 1, 200) ||
    !Number.isSafeInteger(value.offerVersion) ||
    Number(value.offerVersion) < 1 ||
    !Number.isSafeInteger(value.amountMinor) ||
    Number(value.amountMinor) < 0 ||
    typeof value.currency !== "string" ||
    !/^[A-Z]{3}$/.test(value.currency) ||
    !boundedString(value.chargeBasis, 1, 64) ||
    !boundedString(value.offerChecksum, 1, 256) ||
    !["direct", "book-online"].includes(String(value.fulfilmentMode))
  ) {
    throw new Error("invalid participation offer");
  }
  if (Number(value.amountMinor) > 0 && value.fulfilmentMode !== "book-online")
    throw new Error("invalid participation offer fulfilment");
  return {
    offerID: value.offerID,
    offerVersion: Number(value.offerVersion),
    amountMinor: Number(value.amountMinor),
    currency: value.currency,
    chargeBasis: value.chargeBasis,
    offerChecksum: value.offerChecksum,
    fulfilmentMode: String(value.fulfilmentMode) as FulfilmentMode,
  };
}

function requireTournament(value: unknown): TournamentProjection {
  if (!record(value)) throw new Error("invalid Tournament projection");
  if (
    typeof value.slug !== "string" ||
    !validEventSegment(value.slug) ||
    typeof value.canonicalPath !== "string" ||
    !validCanonicalTournamentPath(value.canonicalPath) ||
    !boundedString(value.name, 1, 120) ||
    (value.description !== undefined &&
      !boundedString(value.description, 1, 4000)) ||
    !boundedString(value.activityKey, 1, 64) ||
    !isEntryKind(value.entryKind) ||
    !boundedString(value.format, 1, 64) ||
    !Number.isInteger(value.capacity) ||
    Number(value.capacity) < 0 ||
    Number(value.capacity) > 256 ||
    !boundedString(value.admission, 1, 64) ||
    value.lifecycle !== "published" ||
    !["enrolling", "locked", "active", "completed", "cancelled"].includes(
      String(value.status),
    ) ||
    !Number.isInteger(value.version) ||
    Number(value.version) < 1 ||
    !Number.isInteger(value.competitionVersion) ||
    Number(value.competitionVersion) < 1 ||
    !Number.isInteger(value.enrolledCount) ||
    Number(value.enrolledCount) < 0 ||
    !Number.isInteger(value.waitlistedCount) ||
    Number(value.waitlistedCount) < 0
  ) {
    throw new Error("invalid Tournament projection");
  }
  const entryKind = String(
    value.entryKind,
  ) as TournamentProjection["entryKind"];
  const status = String(value.status) as TournamentProjection["status"];
  return {
    slug: value.slug,
    canonicalPath: value.canonicalPath,
    name: value.name,
    ...(value.description === undefined
      ? {}
      : { description: value.description }),
    activityKey: value.activityKey,
    entryKind,
    format: value.format,
    capacity: Number(value.capacity),
    admission: value.admission,
    lifecycle: "published",
    status,
    version: Number(value.version),
    competitionVersion: Number(value.competitionVersion),
    enrolledCount: Number(value.enrolledCount),
    waitlistedCount: Number(value.waitlistedCount),
    price: requirePrice(value.price),
  };
}

export function requireEventProjection(value: unknown): EventProjection {
  if (!record(value) || !Array.isArray(value.tournaments))
    throw new Error("invalid Event projection");
  if (
    typeof value.slug !== "string" ||
    !validEventSegment(value.slug) ||
    typeof value.canonicalPath !== "string" ||
    !validCanonicalEventPath(value.canonicalPath) ||
    !boundedString(value.name, 1, 120) ||
    (value.description !== undefined &&
      !boundedString(value.description, 1, 4000)) ||
    !["sport", "other"].includes(String(value.kind)) ||
    value.status !== "published" ||
    !Number.isInteger(value.version) ||
    Number(value.version) < 1 ||
    value.tournaments.length < 1 ||
    value.tournaments.length > 64
  ) {
    throw new Error("invalid Event projection");
  }
  if (value.kind === "sport") {
    if (
      typeof value.sport !== "string" ||
      !validProfileSlug(value.sport) ||
      value.tags !== undefined ||
      (value.sport === "other"
        ? !boundedString(value.otherSport, 1, 80)
        : value.otherSport !== undefined)
    ) {
      throw new Error("invalid Event classification");
    }
  } else if (
    value.sport !== undefined ||
    value.otherSport !== undefined ||
    !Array.isArray(value.tags) ||
    value.tags.length < 1 ||
    value.tags.length > 16 ||
    value.tags.some((tag) => !boundedString(tag, 1, 32)) ||
    new Set(value.tags.map((tag) => String(tag).toLowerCase())).size !==
      value.tags.length
  ) {
    throw new Error("invalid Event classification");
  }
  const tournaments = value.tournaments.map(requireTournament);
  if (
    tournaments.some(
      (tournament) =>
        tournament.canonicalPath.slice(
          0,
          tournament.canonicalPath.lastIndexOf("/tournaments/"),
        ) !== value.canonicalPath,
    ) ||
    new Set(tournaments.map((tournament) => tournament.slug)).size !==
      tournaments.length
  ) {
    throw new Error("invalid Event Tournament linkage");
  }
  const kind = value.kind as EventProjection["kind"];
  return {
    slug: value.slug,
    canonicalPath: value.canonicalPath,
    name: value.name,
    ...(value.description === undefined
      ? {}
      : { description: value.description }),
    kind,
    ...(value.sport === undefined ? {} : { sport: value.sport as string }),
    ...(value.otherSport === undefined
      ? {}
      : { otherSport: value.otherSport as string }),
    ...(value.tags === undefined
      ? {}
      : { tags: [...(value.tags as string[])] }),
    status: "published",
    version: Number(value.version),
    tournaments,
  };
}

export function requireEventList(value: unknown): readonly EventProjection[] {
  if (!Array.isArray(value) || value.length > 100)
    throw new Error("invalid Event catalogue");
  return value.map(requireEventProjection);
}

export function requireTournamentDetail(
  value: unknown,
): TournamentDetailProjection {
  if (
    !record(value) ||
    typeof value.eventCanonicalPath !== "string" ||
    !validCanonicalEventPath(value.eventCanonicalPath) ||
    !Array.isArray(value.matches) ||
    value.matches.length > 65536 ||
    (value.standings !== undefined &&
      (!Array.isArray(value.standings) || value.standings.length > 256)) ||
    (value.champion !== undefined && !boundedString(value.champion, 1, 120))
  ) {
    throw new Error("invalid Tournament detail projection");
  }
  const tournament = requireTournament(value.tournament);
  const marker = tournament.canonicalPath.lastIndexOf("/tournaments/");
  if (tournament.canonicalPath.slice(0, marker) !== value.eventCanonicalPath)
    throw new Error("invalid Tournament detail linkage");
  const matches = value.matches.map(requireTournamentMatch);
  const standings =
    value.standings === undefined
      ? undefined
      : value.standings.map(requireTournamentStanding);
  if (value.champion !== undefined) {
    const labels = new Set([
      ...matches.flatMap((match) =>
        match.participants.map((participant) => participant.displayName),
      ),
      ...(standings ?? []).map((standing) => standing.displayName),
    ]);
    if (!labels.has(value.champion))
      throw new Error("invalid Tournament champion");
  }
  return {
    eventCanonicalPath: value.eventCanonicalPath,
    tournament,
    matches,
    ...(standings === undefined ? {} : { standings }),
    ...(value.champion === undefined ? {} : { champion: value.champion }),
  };
}

function requireTournamentMatch(value: unknown): TournamentMatchProjection {
  if (
    !record(value) ||
    !Number.isInteger(value.round) ||
    Number(value.round) < 1 ||
    Number(value.round) > 256 ||
    !boundedString(value.roundName, 1, 120) ||
    !Number.isInteger(value.position) ||
    Number(value.position) < 1 ||
    Number(value.position) > 65536 ||
    ![
      "pending",
      "ready",
      "awaiting-tiebreak",
      "awaiting-adjudication",
      "started",
      "completed",
      "voided",
    ].includes(String(value.status)) ||
    ![
      "not-requested",
      "negotiating",
      "confirmed",
      "awaiting-adjudication",
    ].includes(String(value.schedulingStatus)) ||
    (value.scheduledAt !== undefined &&
      (typeof value.scheduledAt !== "string" ||
        !/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$/.test(value.scheduledAt) ||
        Number.isNaN(Date.parse(value.scheduledAt)))) ||
    (value.schedulingStatus === "confirmed") !==
      (value.scheduledAt !== undefined) ||
    !Array.isArray(value.participants) ||
    value.participants.length < 1 ||
    value.participants.length > 256
  )
    throw new Error("invalid Tournament match");
  return {
    round: Number(value.round),
    roundName: value.roundName,
    position: Number(value.position),
    status: String(value.status) as TournamentMatchProjection["status"],
    schedulingStatus: String(
      value.schedulingStatus,
    ) as TournamentMatchProjection["schedulingStatus"],
    ...(value.scheduledAt === undefined
      ? {}
      : { scheduledAt: value.scheduledAt }),
    participants: value.participants.map(requireTournamentMatchParticipant),
  };
}

function requireTournamentMatchParticipant(
  value: unknown,
): TournamentMatchParticipantProjection {
  if (!record(value) || !boundedString(value.displayName, 1, 120))
    throw new Error("invalid Tournament match participant");
  const decided =
    value.rank !== undefined ||
    value.result !== undefined ||
    value.advanced !== undefined;
  if (
    decided &&
    (!Number.isInteger(value.rank) ||
      Number(value.rank) < 1 ||
      Number(value.rank) > 256 ||
      !["finished", "forfeited", "disqualified", "did-not-finish"].includes(
        String(value.result),
      ) ||
      typeof value.advanced !== "boolean")
  )
    throw new Error("invalid Tournament match participant result");
  return {
    displayName: value.displayName,
    ...(decided
      ? {
          rank: Number(value.rank),
          result: String(value.result) as NonNullable<
            TournamentMatchParticipantProjection["result"]
          >,
          advanced: Boolean(value.advanced),
        }
      : {}),
  };
}

function requireTournamentStanding(
  value: unknown,
): TournamentStandingProjection {
  if (
    !record(value) ||
    !Number.isInteger(value.rank) ||
    Number(value.rank) < 1 ||
    Number(value.rank) > 256 ||
    !boundedString(value.displayName, 1, 120) ||
    !Number.isInteger(value.played) ||
    Number(value.played) < 0 ||
    Number(value.played) > 65536 ||
    !Number.isInteger(value.wins) ||
    Number(value.wins) < 0 ||
    !Number.isInteger(value.draws) ||
    Number(value.draws) < 0 ||
    !Number.isInteger(value.losses) ||
    Number(value.losses) < 0 ||
    Number(value.wins) + Number(value.draws) + Number(value.losses) !==
      Number(value.played) ||
    !Number.isInteger(value.points) ||
    Number(value.points) < 0
  )
    throw new Error("invalid Tournament standing");
  return {
    rank: Number(value.rank),
    displayName: value.displayName,
    played: Number(value.played),
    wins: Number(value.wins),
    draws: Number(value.draws),
    losses: Number(value.losses),
    points: Number(value.points),
  };
}

export function requireSportDescriptors(
  value: unknown,
): readonly SportDescriptor[] {
  if (!Array.isArray(value) || value.length < 1 || value.length > 64)
    throw new Error("invalid sport descriptors");
  return value.map((descriptor) => {
    if (
      !record(descriptor) ||
      typeof descriptor.key !== "string" ||
      !validProfileSlug(descriptor.key) ||
      !boundedString(descriptor.labelKey, 1, 128) ||
      (descriptor.allowsOther !== undefined &&
        typeof descriptor.allowsOther !== "boolean")
    ) {
      throw new Error("invalid sport descriptor");
    }
    return {
      key: descriptor.key,
      labelKey: descriptor.labelKey,
      ...(descriptor.allowsOther === undefined
        ? {}
        : { allowsOther: descriptor.allowsOther }),
    };
  });
}

export function requireActivityDescriptors(
  value: unknown,
): readonly TournamentActivityDescriptor[] {
  if (!Array.isArray(value) || value.length < 1 || value.length > 32)
    throw new Error("invalid activity descriptors");
  return value.map((descriptor) => {
    if (
      !record(descriptor) ||
      !boundedString(descriptor.key, 1, 64) ||
      !boundedString(descriptor.label, 1, 120) ||
      !boundedString(descriptor.description, 1, 500) ||
      !Array.isArray(descriptor.supportedEntryKinds) ||
      descriptor.supportedEntryKinds.length < 1 ||
      descriptor.supportedEntryKinds.some((kind) => !isEntryKind(kind)) ||
      !Array.isArray(descriptor.supportedFormats) ||
      descriptor.supportedFormats.length < 1 ||
      descriptor.supportedFormats.some(
        (format) => !boundedString(format, 1, 64),
      )
    ) {
      throw new Error("invalid activity descriptor");
    }
    return {
      key: descriptor.key,
      label: descriptor.label,
      description: descriptor.description,
      supportedEntryKinds: [
        ...(descriptor.supportedEntryKinds as TournamentActivityDescriptor["supportedEntryKinds"]),
      ],
      supportedFormats: [...(descriptor.supportedFormats as string[])],
    };
  });
}

export function requireEventRoute(value: unknown): EventRouteProjection {
  if (
    !record(value) ||
    typeof value.canonicalPath !== "string" ||
    (!validCanonicalEventPath(value.canonicalPath) &&
      !validCanonicalTournamentPath(value.canonicalPath)) ||
    typeof value.alias !== "boolean"
  ) {
    throw new Error("invalid Event route projection");
  }
  return { canonicalPath: value.canonicalPath, alias: value.alias };
}
