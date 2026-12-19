---
format: https://specscore.org/feature-specification
status: Implementing
---

# Feature: Tournament series and creator programme

> [SpecsCore.**Studio**](https://specscore.studio): | [Explore](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/tournament-series-and-creator-programme?op=explore) | [Edit](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/tournament-series-and-creator-programme?op=edit) | [Ask question](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/tournament-series-and-creator-programme?op=ask) | [Request change](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/tournament-series-and-creator-programme?op=request-change) |
**Status:** Implementing
**Source Ideas:** crcc-tournament-series

## Summary

Compose Competios competition profiles into linked Calendarius Happening series with reusable creator-programme, qualifier and public-discovery capabilities; CRCC is the configured first listing.

## Problem

Competitions already provide the game-agnostic authority for entries, stages,
contests, results and qualification. They do not provide a persistent public
series identity, a reusable creator programme, a safe bridge from a community
qualifier to an event-local party, or discoverable public evidence of a
series' momentum. Implementing CRCC directly in a game client would duplicate
that authority, create a second ACL and make its first creator workflow
unavailable to other Competios series.

CRCC therefore needs to be the first configuration of a reusable tournament
series capability: creators and organisers must be able to run a curated
series while players can safely discover it, qualify, follow its bracket and
open its battles from either web/Mini App or Telegram navigation.

## Behavior

### Boundaries and compatibility

This Feature composes, rather than replaces:

- `event-and-tournament-model` for Series/Edition/Tournament/Contest Happening
  identity, Linkage and Competition mappings,
  immutable season/route vocabulary, Series attachment, totals and canonical
  route migration;
- `competitions` for immutable competition terms, managed entries, ordered
  results, qualification, adjudication, schedules and game/battle launch;
- `competition-drafts-and-presentation` for surface-neutral commands,
  trusted principals, redacted projections, durable command receipts and
  Telegram/Mini-App continuity;
- `external-competition-coordination` for canonical Team/League Space and
  cross-domain reference boundaries.

Competios stores opaque references and immutable snapshots only. Spaces and the
host's standard link, role and trust providers remain authoritative for Space
type/capability, ownership, organiser/reviewer/moderator authority, sponsor
association, membership and official Chess Raiders association. A client never
asserts an official flag, a role or a Space relationship; neither a slug nor a
name grants official status. A trusted Chess Raiders-to-Series Space link is
the configured proof for the official badge.

Competios-owned Firestore persistence is global and lives only below
`/ext/competios/...`, using the stable contract extension ID; this storage
namespace is separate from public Competios routes and product copy. The
namespace decision remains valid, but the shipped Series/Edition/Competition
records and consumers now require the full migration in
`event-and-tournament-model`; the old greenfield/no-migration premise is
superseded. See [Decision 0005](../../decisions/0005-competios-firestore-namespace.md).

`TournamentSeries` is a long-lived profile on a Series/Cup Happening.
`SeriesHappeningID` is its sole Series identity and keys the profile, scoring
policy, totals and contribution receipts. `SeriesSpaceID` (wire field
`seriesSpaceID`) identifies only the validated owning Space; Competios allocates
neither a separate `SeriesID` nor an ownership aggregate. For the MVP the host
verifies an ordinary `space`
Space with the `competios` module enabled. The profile supplies public rules,
links, history, hall of fame, follower-facing announcements and catalogue
projections, while the Happening owns calendar identity, visibility and price
and Linkage owns the tree. An edition is an Edition Happening linked once to
the Series/Cup; it has child Tournament Happenings, each with a unique immutable
1:1 mapping to the Competition that remains authoritative for terms, Entries,
fixtures and results. The current Edition→one Competition binding is pre-cutover
storage only. A normal community-created Series uses the same profiles and
commands as CRCC; configured trust/link evidence makes CRCC official. Every
provisional and shipped caller follows the coordinated Happening/Linkage
migration; no second Edition-shaped contract is published.

### Happening hierarchy, Linkage and prices

Decision 0008 supersedes the former Competios-owned Series → Event → Tournament
tree. The public Series is a recurring Series/Cup Happening; every edition that
registers, prices, routes or contains children is a durable Edition Happening,
not merely a recurrence occurrence; each competitive category is a Tournament
Happening; and each game is a Contest Happening. Standard Sneat Linkage reciprocal
parent/child roles are the sole authority for this hierarchy. The series profile
may project the tree for catalogue, totals and routes, but it persists no
authoritative parent field/table, cannot infer ancestry from a slug/route, and
never authorises from a projection.

All nodes are in one Space, have at most one parent and reject cycles. Attachment
is immutable in the first release: a requested parent target is resolved through
Linkage at creation; a retry returns the same receipts; move, reparenting and
unlink commands are rejected. Every Happening has its own canonical Calendarius
pricing. The creator programme, catalogue and registration views may display a
resolved price/reference, but Competios stores neither an amount nor currency
and checkout/entry fail closed on unverifiable pricing.

Calendarius alone atomically creates or attaches Happenings and reciprocal
Linkage/`RelatedIDs`, returning a structural receipt. The receipt-keyed
Competios workflow then creates or recovers mappings, profiles, routes, scoring
and totals; it is not a shared transaction. A newly created node or newly
attached Edition stays draft, non-public and non-commandable until the exact
phase-complete receipt exists, while an already-active parent exposes no partial
child. Identical retry resumes without duplicate receipts; recovery is
forward-only and never invents a Competios parent authority or public partial
registration state.

Eventius RSVP and Bookius target the exact selected node. Eventius receives
`{spaceID, happeningID}`; Bookius resolves
`{spaceID, happeningID, priceID, happeningVersion}`. Neither may substitute a
parent node or parent price. RSVP, booking and payment facts never create
Competios eligibility, qualification, seeding or progression.

The Competition relation is an extension profile: a Tournament Happening maps
once to one Competition, and a Contest Happening maps to the authoritative
Competios Contest/Battle. Competition execution, Entries, results and
adjudication remain Competios authority. Existing Series totals, multi-kind
entry, registration, public routes and migration requirements are retained,
now keyed through Happening profiles and Linkage receipts rather than Event or
Tournament parent aggregates.

The existing fixed-knockout capability is extended, not copied, to generate a
deterministic power-of-two bracket for a permitted non-power-of-two confirmed
entry count. A bye is an explicit immutable generated contest/advance fact,
never a fabricated battle or result. It must pass through the existing graph,
seeding, entry-lock and audit rules. Exact-capacity formats retain their
published behaviour. Unsupported format versions fail closed. Format work does
not bypass or duplicate the Happening/Linkage reader/writer fence, migration
receipts or permanent public aliases.

After cutover, this Feature uses “edition” only as the human-facing role of an
Edition Happening linked to a Series/Cup Happening. It does not create or
address a legacy Edition aggregate. Series-wide creator applications are keyed
by `SeriesHappeningID`; commitments, eligibility, capacity, qualifier targets,
rosters, operations and completion facts are keyed by `EditionHappeningID` and,
where competitive state is needed, exact `TournamentHappeningID`. Migration
retains the prior Edition ID only in an internal immutable
legacy-EditionID→EditionHappeningID receipt. Public and bot contracts carry
typed Happening navigation, never that migration identifier.

### Series catalogue and configured CRCC reference

The public Series Catalogue projects only public Series Spaces after trusted
visibility and association checks. It exposes identity, approved public links,
current Event-edition summary, history and redacted public counts; it is not an
authority lookup. The configured bootstrap/seed procedure creates or links the
official CRCC Space, its trusted Chess Raiders association, public identity and
CRCC Season 1 Event with an immutable season descriptor and primary Tournament.
It validates the association on every bootstrap retry,
is idempotent by durable configuration command ID, and never relies on a
production ID, name or slug hard-coded in a client.

CRCC is placed first in the Competios public discovery/listing via an explicit
configured editorial rank within its trusted official association—not a
name/slug special case. The public CRCC page explains: creators host community
qualifiers; the winner becomes their Community Champion; creator and champion
fight together in CRCC. It offers the creator application and player qualifier
calls to action, series rules, configured dates, 8-team minimum / 16-team
target and maximum, consented public directory, honest metrics, qualifiers,
bracket, battle links and completed history. Web and Telegram are projections
and command clients; Chess Raiders battle gameplay remains web-only.

### competios.com public web contract

competios.com is the public competition product surface, not an internal
projection endpoint. The public web contract provides these canonical routes:

| Route | Public resource and required content |
|---|---|
| `https://competios.com/` | Public catalogue of discoverable competitions and series; CRCC appears first through configured editorial rank. |
| `https://competios.com/series/<series-slug>` | Public Series page: identity, official badge derived from trusted association, rules, current Event, history, consented creator directory/metrics, qualifiers and follow/action links. |
| `https://competios.com/events/<series-slug>/<immutable-season-path>` | Canonical CRCC Event page: overview, capacity/status, entrants and embedded primary Tournament. |
| the Event path plus `/tournaments/<tournament-slug>` | Canonical Tournament page: fixtures/bracket, standings/results, battle links and final champion from its mapped Competition. |

The shipped `/series/<series>/editions/<edition>`,
`/competitions/<competition>` and historical short Competition paths become
visibility-preserving permanent `308` aliases registered by the Event model's
global route registry. Slugs are public identifiers only: lookup additionally
checks visibility and Series/Event association, returns the same not-found
result for absent/private/unauthorised resources, and never exposes alias
inventory. The Series route must not infer official status from `crcc` or any
other slug.

Pages consume the existing redacted Competios presentation contract and expose
only public projections. Authenticated application/review actions use the same
origin's versioned command API and current trusted principal; no browser reads
repositories or Space authority directly. The route contract is cache-safe:
public revisions may be edge-cached and invalidated/versioned on published
projection revision, while personalised, review and command responses are
private/no-store. Deployment composes this route tree into the Competios
Cloudflare landing worker/root mount; it does not create Firebase Hosting or a
separate CRCC deployment. Deep links from Telegram target these canonical web
URLs, retaining an opaque action/reference and never embedding private notes,
raw Telegram identifiers or authority proof.

### Creator programme and application state machine

A Series may enable a reusable Creator Programme. An application belongs to a
creator principal plus series-programme scope and has one current record under
an atomic uniqueness key; Event-edition participation is a separate commitment that
references that reusable application. Its immutable history records durable
command ID, actor/authority snapshot, prior/new state, timestamp and optional
private data. Replaying the same command returns the original outcome;
conflicting use of a command ID or stale expected version fails closed.

Application states are `draft`, `submitted`, `under-review`, `shortlisted`,
`approved`, `declined` and `withdrawn`. `draft` and `submitted` are not
enrolment states. An applicant may edit allowed fields while draft, submit,
withdraw, update allowed public fields and view only their own redacted status.
Reviewer or organiser authority may move `submitted` to `under-review`,
shortlist, approve or decline; an authorised manual override is append-only and
requires a reason. Declined/withdrawn applications cannot remain invited,
accepted or confirmed.

Participation commitment is a distinct state machine: `none` → `invited` →
`accepted` → `confirmed`, with explicit invite decline/withdrawal and an
authorised revocation/correction path. Approval permits an invitation but
consumes no tournament capacity. Invitation records terms/version and recipient;
only that creator can accept. Confirmation checks current approved/accepted
status, Event eligibility and capacity atomically. Only `confirmed` creators
occupy one of CRCC's 16 creator slots. The capacity configuration supports 8
minimum, 16 target and 16 maximum without presenting 8 as a failed 16.

Private reviewer notes and decline reasons are encrypted/redacted organiser
material: they are available only to current authorised reviewers/organisers,
never public, never in applicant projection beyond an optional safe reason, and
never emitted to public analytics. Consent removal or moderation hides public
data immediately. For the MVP, private contact and free-text application data
are retained while active and for at most 90 days after decline/withdrawal,
then redacted while minimal state, command receipts and audit facts remain.
Review, moderation, status changes and
manual overrides append audit facts. The role adapter maps existing Space roles
or permissions to owner, organiser, reviewer, moderator and sponsor
capabilities; sponsor association alone grants no mutation. Applicant,
confirmed creator and community champion permissions are narrowly scoped to
their own application, permitted public fields, qualifier information and
entry obligations—no parallel tournament ACL exists.

Before submission, the public form links an immutable, versioned application
privacy notice and persists the exact acknowledged version with the
application. The notice is origin- and product-name-neutral: consented public
profile/metrics may be public; contact and free text are never public; on
decline/withdrawal the public listing disappears immediately; private
contact/free text are physically redacted no later than 90 days after the
terminal event; authentication occurs only at submit. An invitation's exact
participation-requirements version resolves to an immutable public document
before acceptance. Both document kinds are
bounded public projections supplied by trusted Event/programme configuration;
the applicant receives an origin-neutral typed relative target for the exact
invitation document, never a configured product hostname.

### Public data, moderation and honest metrics

The application separately records public-listing consent and public-metrics
consent. Neither is implied by submission, approval or confirmation. A
moderator/organiser can hide a public listing at any time for safety, quality,
legal or operational reasons; withdrawal removes it from public projections.
Public cards may show only consented and moderated avatar/display name, primary
platform/channel link, coarse region, category, safe status and metrics.
Contacts, private links, review notes, decline reasons, internal flags and
unconsented fields are excluded from public and Telegram projections. Public
text/links are validated and sanitised, and channel-control evidence has an
explicit trust level rather than implied platform endorsement.

Each creator chooses exactly one designated primary channel for headline
aggregation. A metric observation records platform, metric type, exact value,
measurement period, source, reported timestamp, verified timestamp and
verification status. Sources distinguish creator-reported, organiser-entered,
publicly retrieved, platform API and manually verified. Self-reported values
are labelled as such; approximate public rendering (for example `1.2K`) never
alters stored value or implies verification.

Public aggregate counts include only entries that are both consented and
currently publicly listable; they independently count unique creator identity,
primary-channel subscribers/followers, primary-channel monthly views, coarse
country/region and platform. They do not sum secondary accounts, hidden or
withdrawn applicants, nor cross-platform audiences. Separate internal
operational totals may exist but are not presented as public momentum. The
aggregate receipt binds the Series/Event, source projection revision and
counting-rule version; a recomputation uses the same inputs and rules. Public
ordering is editorial/recent/alphabetical or random within status group, never
automatic follower ranking; selection remains an accountable editorial decision.

### Qualifiers, entry roster and competition/battle composition

A confirmed creator receives one qualifier relationship for the relevant
Event. The qualifier may be a newly created reusable Competios Competition, a
linked existing Competios competition, or an externally managed qualifier with a
manual evidence record. `QualifierRelation` contains the source competition or
external evidence, exact target Tournament/Competition mapping, creator programme record, source
revision/result identity, rule/version, authorised actor and immutable audit
history. Competios owns the typed `qualifies-to` / `qualified-from` relation as
competition truth and mirrors it through a narrow standard-Linkage host port;
it never accepts arbitrary relationship strings. A relationship cannot point
to a different target or silently replace its source; correction appends a new
authorised relation that supersedes the effective fact while preserving the
old evidence.

The committed relation is placed in a Competios-owned at-least-once delivery
outbox. A trusted deployment/job/purpose-bound Competios worker—not an
organiser or browser request—repairs only immutable pending relations, then
acknowledges each one transactionally. The private ledger maintains a bounded
pending-count index with every writer so repair pages query pending targets in
deterministic order without scanning delivered history. Linkage deduplicates
by immutable relation ID; a mirror or acknowledgement failure remains
repairable and concurrent workers may repeat delivery but cannot lose a fact.
Every qualification writer maintains the pending index from its first write.
There is no pre-index record backfill or migration cursor because no deployed
ledger exists; conformance fails any writer that can create an unindexed pending
relation.

The qualifier winner becomes the creator's Community Champion only through an
idempotent qualification command that verifies source result provenance—or,
for a manual/external source, verifies safe organiser evidence, consent where
needed, reason and authority. Manual assignment/replacement is an append-only
adjudicated correction. It cannot accept a blank source, overwrite a completed
main-bracket contest, or make one person champion for two creator entries in
the same Event without an authorised explicit resolution.

CRCC's main participant is an event-local role-bearing entry roster:
`creator: 1` and `community-champion: 1`. It snapshots the two authorised
people, role assignment, creator-programme and qualifier provenance at entry
lock. It is deliberately not a new permanent Team Space: an existing Team
Space may be referenced where a ruleset requires it, but Competios must not
invent Team membership for a short-lived duo. The generic participant/roster
capability validates exact role cardinality, distinct people, eligibility and
one main-bracket slot before admitting the entry. Current Space membership is
never reconstructed for historical CRCC rosters.

CRCC Season 1 is one Event whose primary Tournament maps immutably to the
existing Competition model with a fixed single-elimination configuration,
8–16 confirmed event-local parties and explicit
byes when needed. It reuses existing seeding, contest graph, waitlist/lock,
ordered-result, tie/adjudication and audit semantics. Pairings request a
Chess Raiders battle only through the configured game adapter; Competios stores
the returned opaque battle/launch reference and accepts results only from the
authenticated adapter. A manual organiser result uses the existing
adjudication boundary and cannot masquerade as a battle result. Results advance
the mapped party and leave the completed Edition/Tournament Happening history
and champion immutable.

### Surfaces, operations and observability

Web/Mini App exposes the public catalogue and series page, creator application
and status, consent controls, qualifier registration/status, teams, bracket,
battle link and authorised organiser review. Telegram provides concise
discovery, status, invitation acceptance/decline, confirmation, qualifier and
bracket navigation, reminders and versioned compact deep links to the same web
surface; it does not render board gameplay, long forms or a full interactive
bracket. Callback and form commands use the existing trusted principal,
expected-version and durable business-ID rules so retries and concurrent web/
Telegram operations neither create duplicate applications nor consume capacity
twice. Not-found redaction and current-authority-before-receipt rules prevent
existence and private-status leakage.

Operational events include page viewed, application started/submitted,
consent changed, reviewed/approved/invited/accepted/confirmed, qualifier
created/linked/result corrected, champion assigned, team formed, bracket
published, battle opened/completed, advancement and Event completed. They
exclude private notes, contact data and decline reasons. Diagnostics surface
failed transitions, authorization failures, stale callbacks, duplicate command
replays, aggregate-recompute divergence and bracket/provenance inconsistencies.

### MVP and non-goals

The MVP delivers the reusable capability and CRCC configured first: Space
reference/catalogue, official association, Season 1 Event bootstrap, application and
commitment state machines, consented/moderated public directory and metrics,
qualifier relation/manual evidence, event-local duo roster, 8–16 bye-capable
knockout, battle adapter links, authorised web/Telegram flows, analytics,
Happening/Linkage migration and cutover tests, and an end-to-end thin slice.

It defers creator payouts, sponsor and paid-promotion marketplaces, automatic
social API verification or cross-platform audience de-duplication, automatic
audience-size approval, sponsorship contracts, regional pyramids, seasonal
rankings, double elimination, Swiss, round robin, native Telegram chessboards,
replay/spectator systems and broadcast tooling. Extension points must not be
implemented as speculative parallel models.

## Dependencies

- event-and-tournament-model
- competitions
- competition-drafts-and-presentation
- external-competition-coordination
- Backstage Calendarius [hierarchical happenings](https://github.com/sneat-co/backstage/blob/main/spec/features/calendarius/hierarchical-happenings/README.md)
- Eventius RSVP.express [competition event attendance](https://github.com/sneat-co/backstage/blob/main/spec/features/eventius/mini-products/rsvp-express/competition-events/README.md)
- Bookius [competition entry booking](https://github.com/sneat-co/backstage/blob/main/spec/features/bookius/competition-entry-booking/README.md)

## Acceptance Criteria

### AC: series-capability-and-public-crcc-discovery

**Given** an authorised bootstrap retries the configured CRCC setup while no
one takes an action<br>
**When** it resolves the trusted Series Space association and publishes the
catalogue projection<br>
**Then** exactly one official root Series/Cup Happening keyed by
`SeriesHappeningID`, owned by the CRCC `SeriesSpaceID`, and one reciprocally
linked durable Season 1 Edition Happening with a primary Tournament Happening
are visible; CRCC is the configured first Competios listing; and a similarly
named or slugged community Series receives neither official status nor elevated
rank.

### AC: exact-node-rsvp-booking-and-recurrence-boundaries

**Given** CRCC has a recurring root, a routed/priced Season 1 Edition, two
Tournament Happenings and independently priced Contests<br>
**When** a participant selects RSVP or Book Online on one exact Tournament<br>
**Then** Eventius receives exactly `{spaceID, happeningID}` and Bookius resolves
exactly `{spaceID, happeningID, priceID, happeningVersion}` for that Tournament;
no parent price substitutes; and RSVP/booking/payment alone changes no Entry,
eligibility, seeding, qualification, progression or standing.

**Given** the recurring root creates a later edition that registers, prices,
routes or contains Tournaments<br>
**When** the public series and creator workflows address it<br>
**Then** it is a durable Edition Happening with reciprocal standard Linkage,
not only a generated recurrence occurrence, and all programme facts use its
`EditionHappeningID`.

### AC: full-creator-to-champion-journey

**Given** a creator opens CRCC, signs in, submits an application with both
public consents, and a player opens the creator's qualifier<br>
**When** a reviewer records private notes, approves and invites the creator;
the creator accepts and confirms; community members register; the qualifier
result identifies a winner; and the creator/champion roster is locked<br>
**Then** the public creator appears as Applied before confirmation and
Confirmed only afterwards, only confirmation consumes one of 16 slots, the
winner has durable qualifier provenance, and exactly one role-bearing duo
occupies one main-bracket entry. Public aggregates use only that consented,
public creator's primary-channel observations.

### AC: null-action-and-privacy-branches

**Given** a creator submits without either public consent, or later removes
consent, is hidden by a moderator, withdraws, is declined, or never accepts an
invitation<br>
**When** the public catalogue, directory, metrics, Telegram status and capacity
are read<br>
**Then** no private field, review note or decline reason is exposed; public
aggregates exclude the creator; approval alone never consumes capacity; and the
private status remains visible only to the applicant and authorised staff.

### AC: honest-metrics-and-moderation

**Given** consented public creators provide multiple channels, one designated
primary channel each, and a mixture of self-reported and verified observations<br>
**When** the public momentum aggregate is rendered and independently recomputed<br>
**Then** subscriber/follower and monthly-view totals include only the designated
primary observations under the recorded rule version, preserve provenance and
freshness labels, do not double-count secondary accounts or hidden people, and
support a moderator's immediate public hide without deleting audit history.

### AC: qualifier-correction-and-roster-integrity

**Given** an organiser links an existing qualifier, records a manually operated
qualifier with evidence, or corrects a champion before the affected main contest
starts<br>
**When** a permitted authorised command is retried or races another correction<br>
**Then** one immutable effective provenance chain results, conflicting reuse
fails closed, the old evidence remains auditable, and the target entry has
exactly one distinct creator and one distinct community champion. An attempt to
replace a champion after a completed affected contest is rejected unless the
existing adjudication workflow authorises and records the correction.

### AC: bye-capable-bracket-and-battle-boundary

**Given** 8 through 16 confirmed CRCC parties, including a non-power-of-two
count, and an authenticated Chess Raiders battle adapter<br>
**When** enrolment locks, deterministic seeding generates the bracket and a
battle submits its immutable ordered result<br>
**Then** explicit byes advance the appropriate parties without fake battles,
each actual pairing links only to its adapter-issued battle reference, and the
winner advances through the existing qualification mapping. A failed or
unauthorised battle result cannot advance anyone; a safe manual outcome uses
audited adjudication instead.

### AC: cross-actor-surface-concurrency

**Given** an applicant uses web and Telegram concurrently while reviewers,
moderators and organisers act on the same programme record<br>
**When** duplicate callbacks, stale expected versions, conflicting command-ID
reuse or an authority change occur<br>
**Then** an identical retry returns its original authorised outcome, conflicting
reuse/stale action fails closed, current authorisation is checked before any
replay detail, and no duplicate application, invitation, confirmation, metric
or bracket entry exists.

### AC: completed-and-divergent-epilogues

**Given** a completed CRCC Season 1 and, separately, a community Series/Cup
Happening that closes its Edition Happening then configures another durable
Edition child<br>
**When** public visitors and participating actors revisit each series<br>
**Then** every actor sees the terminal bracket/champion and immutable history;
the closed CRCC Edition/Tournament Happenings remain visible; and the reusable
community Series/Cup Happening reuses the same capability for its next Edition
without inheriting CRCC
official association, branding or creator data.

### AC: event-tournament-contract-cutover

**Given** shipped Series/Edition/Competition records and consumers, a complete
Happening-model migration inventory and the provider-first contract<br>
**When** the Happening/Linkage writer fence, migration, host/Telegram switch and
public route cutover land in their coordinated order<br>
**Then** all creator-programme guarantees resolve through Series/Edition/
Tournament Happening identities and standard Linkage, unsupported persisted
envelopes fail closed, old paths remain only as
visibility-safe `308` aliases, and no Edition writer or non-alias reader remains.

### AC: competios-route-and-cache-contract

**Given** an anonymous visitor opens the competios.com catalogue, a CRCC
Series route, its canonical Event route, its nested Tournament route and a
historical Edition/Competition alias<br>
**When** public projection revisions change, an unlisted competition is
requested, or a Telegram deep link is followed<br>
**Then** the catalogue/page contract renders only the corresponding redacted
public data; CRCC is first solely through configured rank; each old alias
resolves canonically without a slug/official-status inference; public cache
entries are revision-safe; private command/review data is not cached; and the
deep link opens the same web surface without leaking trusted context.

## Open Questions

- **Resolved (founder, 2026-08-12): the production integration configuration
  binding Competios to the Sneat Go host.** The authoritative mapping is
  recorded in
  [the host-binding research](../../research/competios-host-binding-2026-08-12.md);
  `/v0/api4competios` is already mounted correctly through the standard
  module-extension pattern, so that base host binding remains; canonical
  Event/Tournament route and DTO cutover still belongs to the coordinated
  migration. The founder approved all five proposal decisions:
  1. reuse the existing `integration4spaces`/`sneat-core-modules` adapters for
     every Space, role, association, Happening/Linkage and bootstrap port rather than
     writing new host-side adapters — these need configuration values only;
  2. ship the first production cut with `Associations` returning "not
     official" (empty configuration) rather than blocking on a Core Linkage
     edge, accepting no "official" badge at launch;
  3. implement the launch and event grant issuer/verifier pairs as in-process
     asymmetric-key signing for Season 1 — Chess and Competios share one Cloud
     Run container — deferring any cross-service OAuth/JWKS design, while
     keeping Decision 0007's purpose separation and never reusing
     `SNEAT_PLATFORM_CRYPTO_KEY` or another integration credential;
  4. correct the Firestore deploy target to `sneat-eur3-1` and deploy the
     qualification-outbox composite index only there
     (`sneat-co/sneat-firebase#7`, merged 2026-08-12; the index itself landed
     in that repository's #6);
  5. ship `AppCheckMode` disabled with `ClientAppCheckConfigured` false unless
     the competios.com Cloudflare Worker's `FIREBASE_APP_CHECK_SITE_KEY` is
     confirmed published — the pair fails closed when mismatched, so it is set
     once against the live Worker state.

  The remaining work is implementation, not decision: the four grant
  issuer/verifier implementations, the enrolment, adjudication, ruleset and
  qualification authorizer ports, and registering the outbox sweep and
  qualification cron with `cronsweep` (`environment.go` currently discards the
  `*production.Application`, and `Now` is unset). Sneat Go still must not
  register a `/v0/api4competios` route that cannot serve the product, so the
  composition stays fail-closed until those land.

- **Which trusted-server agreement should `scheduling4togd.Authority` enforce
  for a participant-scheduled competition?** No implementation exists anywhere
  in the fleet, and the interface deliberately refuses browser identity and
  browser claims. This does not block the Bots Cup: `validateExecutionRequest`
  requires `SchedulingStatusNotRequested` for every provider-executed contest,
  so an automated Cup never enters the scheduling path. It blocks only the
  participant-scheduled profile, where CRCC's human matches need Competios to
  ask ToGethered whether a time was genuinely agreed.

CRCC dates, initial role assignments, channel-verification policy and
proactive-notification cadence remain in the owning Chess CRCC Feature beside
that event's product context.

---
*This document follows the https://specscore.org/feature-specification*
