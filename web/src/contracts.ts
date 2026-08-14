export type PublicationStatus = "enrolling" | "locked" | "in-progress" | "completed";

export type PublicDates = "not-announced" | Readonly<{
  startsAt: string;
  endsAt?: string;
}>;

export type PublicCapacity = Readonly<{
  minimum: number;
  target: number;
  maximum: number;
  confirmed: number;
}>;

export type PublicMetric = Readonly<{
  type: "subscribers" | "followers" | "monthly-views";
  exactValue: number;
  source: "creator-reported" | "organiser-entered" | "publicly-retrieved" | "platform-api" | "manually-verified";
  verificationStatus: "unverified" | "verified";
  reportedAt: string;
  verifiedAt?: string;
}>;

export type PublicCreator = Readonly<{
  displayName: string;
  avatarURL?: string;
  coarseRegion?: string;
  category?: string;
  primary: Readonly<{ platform: string; url: string }>;
  status: "applied" | "confirmed";
  metrics?: readonly PublicMetric[];
}>;

export type PublicMomentum = Readonly<{
  appliedCreators: number;
  confirmedCreators: number;
  subscribersFollowers: number;
  monthlyViews: number;
  byRegion?: Readonly<Record<string, number>>;
  byPlatform?: Readonly<Record<string, number>>;
  receipt: Readonly<{
    sourceRevision: string;
    countingRuleVersion: string;
  }>;
}>;

export type PublicNavigationTarget =
  | Readonly<{ kind: "series"; seriesSlug: string }>
  | Readonly<{ kind: "edition"; seriesSlug: string; editionSlug: string }>
  | Readonly<{ kind: "competition"; competitionSlug: string }>
  | Readonly<{ kind: "creator-application"; seriesSlug: string; editionSlug: string }>
  | Readonly<{ kind: "player-qualifier"; seriesSlug: string; editionSlug: string }>
  | Readonly<{ kind: "series-rules"; seriesSlug: string }>
  | Readonly<{ kind: "application-privacy-notice"; seriesSlug: string; documentVersion: string }>
  | Readonly<{ kind: "edition-participation-requirements"; seriesSlug: string; editionSlug: string; documentVersion: string }>
  | Readonly<{ kind: "battle"; competitionSlug: string; battleReference: string }>;

export type PublicDocument = Readonly<{
  version: string;
  title: string;
  blocks: readonly string[];
}>;

export type PublicAction = Readonly<{
  label: string;
  target: PublicNavigationTarget;
}>;

export type PublicQualifier = Readonly<{
  creatorDisplayName: string;
  status: "not-created" | "enrolling" | "in-progress" | "completed";
  sourceLabel?: string;
  competitionSlug?: string;
  communityChampionDisplayName?: string;
}>;

export type PublicEntrant = Readonly<{
  displayName: string;
  creatorDisplayName: string;
  communityChampionDisplayName: string;
}>;

export type PublicFixture = Readonly<{
  label: string;
  round: number;
  position: number;
  status: "pending" | "bye" | "ready" | "in-progress" | "completed";
  participantDisplayNames?: readonly string[];
  winnerDisplayName?: string;
  battleTarget?: Extract<PublicNavigationTarget, { kind: "battle" }>;
  /** ISO-8601 timestamp; absent when the organiser has not set a scheduled time. */
  scheduledAt?: string;
}>;

export type PublicStandingRow = Readonly<{
  entryID: string;
  displayName?: string;
  rank: number;
  points: number;
  wins: number;
  draws: number;
  losses: number;
  played: number;
}>;

export type PublicEditionProjection = Readonly<{
  slug: string;
  competitionSlug: string;
  title: string;
  revision: string;
  status: PublicationStatus;
  dates: PublicDates;
  capacity: PublicCapacity;
  champion?: string;
  entrants?: readonly PublicEntrant[];
  qualifiers?: readonly PublicQualifier[];
  fixtures?: readonly PublicFixture[];
}>;

export type PublicEditionSummary = Pick<
  PublicEditionProjection,
  "slug" | "competitionSlug" | "title" | "revision" | "status" | "dates" | "capacity" | "champion"
>;

export type PublicSeriesSummary = Readonly<{
  slug: string;
  title: string;
  revision: string;
  editorialRank?: number;
  official: boolean;
  description: string;
  currentEdition?: PublicEditionSummary;
}>;

export type PublicSeriesProjection = PublicSeriesSummary & Readonly<{
  rules?: readonly string[];
  currentEdition?: PublicEditionProjection;
  history?: readonly PublicEditionSummary[];
  creators?: readonly PublicCreator[];
  momentum: PublicMomentum;
  actions?: readonly PublicAction[];
}>;

export type PublicCompetitionProjection = Readonly<{
  slug: string;
  title: string;
  revision: string;
  status: PublicationStatus;
  dates: PublicDates;
  capacity: PublicCapacity;
  seriesSlug?: string;
  legacyAliases?: readonly string[];
  entrants?: readonly PublicEntrant[];
  fixtures?: readonly PublicFixture[];
  champion?: string;
  /** Competition format; "round-robin" or "knockout" (or a custom string). Absent when not set by the organiser. */
  format?: string;
  /** Server-authoritative standings; present when the backend has computed them (typically for round-robin). */
  standings?: readonly PublicStandingRow[];
}>;

export type PublicCatalogueProjection = Readonly<{
  revision: string;
  series: readonly PublicSeriesSummary[];
  competitions: readonly PublicCompetitionProjection[];
}>;

export type ClientConfiguration = Readonly<{
  productName: string;
  firebase?: Readonly<{
    apiKey: string;
    authDomain: string;
    projectId: string;
    appId: string;
  }>;
  appCheck?: Readonly<{
    siteKey: string;
  }>;
}>;
