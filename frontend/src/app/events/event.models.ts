export type EventKind = 'sport' | 'other';
/** Wire values for ParticipantKind — team entries use the Space id (`team-space`). */
export type EntryKind = 'individual' | 'pair' | 'team-space';

/**
 * How a participant completes registration. `direct` means the organiser
 * collects payment outside Competios and is only accepted for a free offer;
 * `book-online` routes capacity through Bookius and is forced by any positive
 * price.
 */
export type FulfilmentMode = 'direct' | 'book-online';

export const FULFILMENT_MODES: readonly FulfilmentMode[] = ['direct', 'book-online'];

export type SportDescriptor = Readonly<{
  key: string;
  labelKey: string;
  allowsOther?: boolean;
}>;

export type EventOwnerSpace = Readonly<{ spaceID: string; title: string; spaceType: string }>;

export type TournamentActivityDescriptor = Readonly<{
  key: string;
  label: string;
  description: string;
  supportedEntryKinds: readonly EntryKind[];
  supportedFormats: readonly string[];
}>;

/**
 * The exact server-authored offer for one Tournament. Every field is owned by
 * the server: the browser echoes the offer it displayed, it never authors one.
 */
export type ParticipationPrice = Readonly<{
  offerID: string;
  offerVersion: number;
  amountMinor: number;
  currency: string;
  chargeBasis: string;
  offerChecksum: string;
  fulfilmentMode: FulfilmentMode;
}>;

export type TournamentProjection = Readonly<{
  slug: string;
  canonicalPath: string;
  name: string;
  description?: string;
  activityKey: string;
  entryKind: EntryKind;
  format: string;
  /** Zero means that the format is not capacity-bounded. */
  capacity: number;
  admission: string;
  /** Event publication lifecycle. */
  lifecycle: string;
  /** Competios Competition execution status. */
  status: string;
  version: number;
  competitionVersion: number;
  enrolledCount: number;
  waitlistedCount: number;
  price: ParticipationPrice;
}>;

export type TournamentMatchParticipant = Readonly<{
  displayName: string;
  rank?: number;
  result?: string;
  advanced?: boolean;
}>;

export type TournamentMatch = Readonly<{
  round: number;
  roundName: string;
  position: number;
  status: string;
  schedulingStatus: string;
  scheduledAt?: string;
  participants: readonly TournamentMatchParticipant[];
}>;

export type TournamentStanding = Readonly<{
  rank: number;
  displayName: string;
  played: number;
  wins: number;
  draws: number;
  losses: number;
  points: number;
}>;

/**
 * An Event carries no aggregate price. Each Tournament owns its own offer, so
 * one Event may mix a free and a paid Tournament.
 */
export type EventProjection = Readonly<{
  slug: string;
  canonicalPath: string;
  name: string;
  description?: string;
  kind: EventKind;
  sport?: string;
  otherSport?: string;
  tags?: readonly string[];
  status: string;
  version: number;
  tournaments: readonly TournamentProjection[];
}>;

export type DeskEntry = Readonly<{
  entryID: string;
  displayName: string;
  publicDisplayName: boolean;
}>;
export type DeskContest = Readonly<{
  contestID: string;
  revision: number;
  round: number;
  position: number;
  status: string;
  schedulingStatus: 'not-requested' | 'negotiating' | 'confirmed' | 'awaiting-adjudication';
  entryIDs?: readonly string[];
  scheduledAt?: string;
}>;

export type TournamentManageProjection = TournamentProjection &
  Readonly<{
    champion?: string;
    tournamentID: string;
    competitionID: string;
    entries: readonly DeskEntry[];
    waitlist: readonly DeskEntry[];
    contests: readonly DeskContest[];
  }>;

export type EventManageProjection = Omit<EventProjection, 'tournaments'> &
  Readonly<{
    spaceID: string;
    eventID: string;
    primaryTournamentId?: string;
    tournaments: readonly TournamentManageProjection[];
  }>;

export type TournamentDetailProjection = Readonly<{
  eventCanonicalPath: string;
  tournament: TournamentProjection;
  matches: readonly TournamentMatch[];
  standings?: readonly TournamentStanding[];
  champion?: string;
}>;

/**
 * The organiser's price intent. Only the amount, currency and requested
 * fulfilment mode are accepted; the offer ID, version and checksum are
 * authored by the server.
 */
export type ParticipationPriceInput = Readonly<{
  amountMinor: number;
  currency: string;
  fulfilmentMode?: FulfilmentMode;
}>;

export type TournamentInput = Readonly<{
  name: string;
  description?: string;
  slug: string;
  activityKey: string;
  entryKind: EntryKind;
  format: string;
  capacity: number;
  admission: string;
  price: ParticipationPriceInput;
}>;

/** POST /organiser/events/{eventID}/tournaments — flat body plus the fence. */
export type AddTournamentRequest = TournamentInput &
  Readonly<{ expectedEventVersion: number }>;

export type CreateEventRequest = Readonly<{
  expectedVersion: 0;
  ownerSpaceID: string;
  name: string;
  slug: string;
  description: string;
  kind: EventKind;
  sportKey?: string;
  otherSport?: string;
  tags?: readonly string[];
  primaryTournament: TournamentInput;
}>;

/** POST /organiser/events/{eventID}/publish — versions keyed by tournamentID. */
export type PublishEventRequest = Readonly<{
  expectedEventVersion: number;
  expectedTournamentVersions: Readonly<Record<string, number>>;
}>;

export type EnrollTournamentRequest = Readonly<{
  expectedCompetitionVersion: number;
  entryID: string;
  participantID: string;
  displayName: string;
  publicDisplayName: boolean;
  rosterUserIDs?: readonly string[];
}>;

export type LockTournamentRequest = Readonly<{
  expectedCompetitionVersion: number;
  policy: 'admin' | 'random' | 'ranked';
  randomSeed?: number;
  adminOrder?: readonly string[];
  rankingSnapshotID?: string;
}>;

export type ScheduleContestRequest = Readonly<{
  expectedCompetitionVersion: number;
  windowStartsAt: string;
  windowEndsAt: string;
  deadlineAt: string;
}>;

export type ConfirmScheduleRequest = Readonly<{
  expectedCompetitionVersion: number;
  startsAt: string;
}>;

/**
 * One Tournament offer on the signed-out registration draft. Echoed back on
 * submit so a stale price is refused rather than silently charged.
 */
export type RegistrationOffer = Readonly<{
  tournamentId: string;
  slug: string;
  name: string;
  participantKind: EntryKind | string;
  fulfilmentMode: FulfilmentMode | string;
  amountMinor: number;
  currency: string;
  offerId: string;
  offerVersion: number;
  offerChecksum: string;
  chargeBasis?: string;
  tournamentVersion: number;
  registrationOpen: boolean;
}>;

/** GET /public/events/{path}/registration-draft/{slug}[/{slug2}] — writes nothing. */
export type RegistrationDraft = Readonly<{
  eventId: string;
  eventVersion: number;
  canonicalPath: string;
  offers: readonly RegistrationOffer[];
}>;

export type RegistrationSelectionInput = Readonly<{
  tournamentId: string;
  participantId: string;
  displayName: string;
  publicDisplayName?: boolean;
  rosterUserIds?: readonly string[];
  amountMinor: number;
  currency: string;
  offerId: string;
  offerVersion: number;
  offerChecksum: string;
  chargeBasis?: string;
}>;

export type SubmitRegistrationRequest = Readonly<{
  eventId: string;
  expectedEventVersion: number;
  selections: readonly RegistrationSelectionInput[];
}>;

export type RegistrationChild = Readonly<{
  tournamentId: string;
  status: string;
  phase: string;
  entryId?: string;
  bookingReference?: string;
  detail?: string;
  amountMinor: number;
  currency: string;
  fulfilmentMode: FulfilmentMode | string;
}>;

/** POST/GET /participant/registrations — no checkout secrets. */
export type EventRegistration = Readonly<{
  registrationId: string;
  eventId: string;
  eventVersion: number;
  complete: boolean;
  succeeded: boolean;
  children: readonly RegistrationChild[];
}>;

export type RecordResultRequest = Readonly<{
  expectedCompetitionVersion: number;
  resultID: string;
  placements: readonly Readonly<{ entryID: string; rank: number; status: string }>[];
}>;
