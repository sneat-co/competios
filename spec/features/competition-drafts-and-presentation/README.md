---
format: https://specscore.org/feature-specification
status: Implementing
---

# Feature: Competition drafts and presentation API

> [SpecsCore.**Studio**](https://specscore.studio): | [Explore](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/competition-drafts-and-presentation?op=explore) | [Edit](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/competition-drafts-and-presentation?op=edit) | [Ask question](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/competition-drafts-and-presentation?op=ask) | [Request change](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/competition-drafts-and-presentation?op=request-change) |
**Status:** Implementing
**Source Ideas:** —

## Summary

Provide durable resumable competition drafts, authorised projections and surface-neutral commands for Telegram wizards and Mini Apps.

## Problem

Telegram wizards and Mini Apps need to edit and resume the same competition
without storing authoritative business state in a chat record or importing the
Competios implementation package. The current published contract covers game
launch and result delivery only. It does not expose durable drafts, authorised
application commands, format capabilities or redacted projections.

Without this boundary, each client would duplicate domain validation, trust raw
Telegram identifiers, create partial competitions on intermediate button
clicks, or couple itself to Competios repositories. Switching surfaces midway
through a wizard would either lose progress or require copying mutable state
between Telegram and a Mini App.

## Behavior

### Contract boundary

Competios publishes a narrow, versioned application contract from its contract
package. Sneat Bots, Mini Apps and host adapters import that contract only;
they never import Competios repositories, domain aggregates or persistence
implementations.

The contract exposes:

- durable draft commands and projections;
- approved game/ruleset/format capabilities;
- competition, entry, waitlist, contest and bracket projections;
- surface-neutral participation and organiser commands needed by the free
  competition lifecycle.

The host supplies a trusted principal and Space context. A principal is one of:

- an authenticated application actor;
- a provisional Telegram principal derived from a server-validated bot profile
  and Telegram user identity, without creating an anonymous application
  account;
- explicitly anonymous/read-only.

Caller DTOs never assert roles, ownership or team authority. Competios resolves
authority through configured actor/Space and team-authority ports before
returning or mutating data. Anonymous principals may read public projections
only. A provisional Telegram principal may create and edit only its own
pre-submit drafts; it cannot submit a competition or access protected
competition/team projections. An unlisted, missing or unauthorised resource
returns the same not-found response so the API does not become an existence
oracle.

Telegram continuation tokens, Mini App `initData` validation and chat-record
storage remain surface/host responsibilities. They resolve to an authenticated
actor or provisional Telegram principal plus an opaque draft or competition
reference before invoking Competios. Competios does not accept a Telegram chat ID
as authorisation evidence.

The host also owns the stable opaque provisional-owner and chat-context
references used after Telegram validation. Their values must remain stable
across host signing or identity-derivation key rotation; their derivation and
rotation mechanism is outside Competios. Competios never derives an identity
from, persists or falls back to a raw Telegram bot, user or chat ID.

The released two-field `CallerContext` remains source-compatible and carries
only the host-validated principal plus an optional intended `SpaceID`. It never
carries a provisional chat context and `SpaceID` is never overloaded with one.
For a provisional caller, an additive trusted authority port supplies exactly
one context discriminator from host request context: either an intended
`SpaceID` resolved from trusted chat mapping, or an opaque
`ProvisionalContextRef`. Authenticated callers require an authorised `SpaceID`
and cannot resolve a provisional context. The stable provisional owner is the
opaque bot-profile/user tuple supplied by the host; neither component may be a
raw Telegram numeric identifier.

The application resolves provisional edit authority and claim authority
through additive ports. Ordinary provisional operations resolve the
server-validated provisional owner and its one context discriminator from
trusted host request context; the public command supplies only the stable
`CallerContext`. Claim resolution is deliberately split: the existing
authenticated authority resolves the actor and authorised target Space from
the command caller, while a separate claim-source authority resolves current
server-validated Telegram proof from the host request context and returns the
provisional source owner/context. The claim command contains no source owner,
chat context, token or authority flag that a client could substitute.

### Durable drafts

A draft is authoritative Competios data with:

- stable draft ID, opaque version and lifecycle state;
- authenticated owner and owning Space derived from trusted context, or a
  provisional owner reference before account linking;
- game and pinned ruleset version;
- title, participant kind, visibility and enrolment policy;
- approved format template and parameters;
- seeding and scheduling policy;
- declared service/economic mode.

The initial economic mode is `free`. Gold commitments and paid participant
eligibility are capability-gated dependent Features and cannot be selected
until their providers are configured.

Draft states are `active`, `submitted`, `abandoned` and `expired`. Active
drafts remain editable. Submitted drafts are immutable and retain their
competition ID. Abandoning a draft never deletes its command history.

Before account linking, the provisional owner reference is keyed by stable
opaque references resolved from the bot profile and validated Telegram user.
Its intended Space may come from a trusted chat mapping but remains unclaimed
and unauthorised. A provisional start without an intended Space must instead
carry a stable opaque chat-context reference; missing both fails closed so
unrelated chats cannot share one resume slot.

At submit, sign-in is required. `ClaimAndSubmitDraft` carries two independently
resolved trusted contexts: the currently authenticated actor and authorised
target Space, plus server-validated proof of the provisional source owner and
its intended-Space/chat context. Possession of a draft ID is never source-owner
proof. One atomic claim operation binds the draft to the authenticated actor
and target Space, revalidates every selection and provider attestation, closes
the provisional resume slot, and submits the competition. A failed claim
preserves the provisional draft unchanged.

If the authenticated actor already has another primary active draft for the
target Space/game tuple, `ClaimAndSubmitDraft` preserves that slot and draft.
The newly claimed draft is submitted history, not an active replacement. If no
primary exists, the operation still does not point an active slot at the now
submitted draft; the actor's next normal start creates a new active draft.

The immutable creation snapshot continues to identify the provisional source.
The binding is an append-only ownership-claim record containing the source
owner/context, authenticated target actor/Space, command fingerprint, submitted
outcome and claim timestamp. The effective owner after claim is the
authenticated target; repository owner indexes and projections must use that
effective owner. This preserves pre-claim command fingerprints and audit
history without rewriting genesis. A valid ownership claim is terminal and is
present only on a submitted draft with its atomically created competition.

The Milestone 3 application capability accepts provisional callers for
`StartOrResumeDraft`, `GetDraft`, `ListDrafts`, `UpdateDraft` and
`AbandonDraft`. It rejects provisional direct submit, additional-draft and
make-primary operations. `ClaimAndSubmitDraft` accepts only an authenticated
caller plus independently resolved provisional source proof. Existing
Milestone 1 and Milestone 2 interfaces remain source-compatible; provisional
and claim support are additive capabilities.

The normal `New competition` action resumes the primary active draft for the
same principal, intended/owning Space context and game. The repository owns one
atomic active slot for that tuple; concurrent normal starts with different
command IDs must resolve to the same slot and draft. The provisional and
authenticated slots are distinct: the atomic ownership claim closes the
provisional slot and preserves any existing authenticated primary slot.

An explicit `Create another draft` command creates a distinct draft through an
atomic `CreateAdditionalDraft` operation covering the draft and command
receipt. Additional drafts never replace or move the primary resume slot merely
because they are created or edited. Clients reach them through `Other drafts`;
making one primary requires a separate explicit idempotent command. Submitted,
abandoned and expired drafts are never silently reused.

The first slice sets `expiresAt` to 30 days after the latest successful draft
mutation. A successful edit extends it by 30 days. Read-only access does not.
Expiry becomes effective at `now >= expiresAt` inside the same repository
operation that reads or mutates the draft; a background sweep is only cleanup.
A command that loses a race with expiry cannot revive the draft and must start
or explicitly copy into a new one.

Expiry is a successful lifecycle mutation: it increments `aggregateVersion`
and changes `contentRevision` because the projected state and available actions
changed. An idempotent command replay is not a new mutation and changes
neither value nor `expiresAt`.

Chat records store only navigation state such as draft ID, stage, menu and last
rendered revision. Every authoritative selection is reloaded from Competios.
This lets Telegram and a Mini App alternate on the same draft at any stage.

### Commands and consistency

Every mutation carries a durable business command ID, expected draft or
competition version and canonical payload. Its receipt fingerprint binds the
trusted principal subject, context, action, target aggregate, expected version
and canonical payload. For an authenticated principal the subject/context are
application actor and trusted Space. For a provisional principal they are
host-supplied stable opaque provisional-owner and intended-Space/chat-context
references; that context does not assert Space authority. Competios persists
that fingerprint and semantic outcome:

- an identical retry returns the original semantic outcome;
- reuse with another payload fails closed;
- a stale expected version returns the current opaque version without applying
  a partial update.

For `ClaimAndSubmitDraft`, the fingerprint binds the host-supplied stable opaque
provisional-owner and intended-Space/chat-context references, the independently
resolved authenticated target principal and Space authority, target draft,
expected version, deterministic competition ID and complete submitted terms.
A transient Telegram proof, continuation token or Mini App `initData` value is
never persisted or fingerprinted.

Current principal authorisation always runs before returning a receipt replay,
command conflict or current-version detail. A provisional principal is
authorised only for its own pre-submit draft. A caller who lost access cannot
use an old command ID to recover a protected outcome.

Deterministic expiry is evaluated after current authorisation and before
receipt replay. Once `now >= expiresAt`, expiry wins: even an otherwise
identical historical retry returns the expired outcome and cannot revive or
extend the draft.

Application preflight for a durable creation-command replay may resolve only
the candidate's immutable ruleset pin through a physically read-only port. It
must not call a lifecycle-projecting draft read or list operation before the
repository command: no unrelated expiry, transactional write, commit or
post-commit response hook may precede the authoritative replay decision.

Milestone 2 shared-command namespace activation has an explicit deployment
fence. An aggregate-only Milestone 1 writer does not know the new owner-wide
ledger and therefore MUST NOT receive draft-write traffic concurrently with
Milestone 2 activation. Rollout first closes the draft-write gate, drains all
M1 requests and retries, deploys the M2 repository everywhere, and only then
reopens writes. A rolling mixed-writer deployment is unsupported and must fail
the release checklist. M2 reads existing flat M1 receipts, and new normal-start
receipts keep their flat M1 payload so a binary rollback can read them; that
forward-readable shape does not replace the write-traffic fence.

The one-time seal is staged outside the initiating command transaction in
bounded immutable pages. It includes both the complete pre-ledger draft-ID set
and an exact, digest-bound legacy command directory. Initial discovery reads
one bounded owner page per read-only transaction and the activating command
revalidates the owner revision/count before publishing the constant-size
manifest. Rejected or superseded attempts may leave unreachable immutable
staging pages, but can never publish a partial directory.

Online sealing is intentionally limited to 512 pre-ledger owner drafts so one
user request has a tested, realistic Cloud Run time and memory bound. A larger
persisted owner remains valid but returns the explicit
`ErrDraftMigrationRequired` operational result; while the same write fence is
closed, an offline migration must pre-seal that owner before traffic reopens.
The million-record persistence ceiling is corruption/resource protection, not
a claim that a million aggregates can be migrated synchronously.

Once the manifest is active, normal command lookup must not reload namespace
ID pages, owner pages, draft aggregates or aggregate-local receipt history.
The manifest first proves an empty hash bucket exactly; an occupied bucket
loads one digest-bound directory and at most one bounded command page. Missing,
malformed, reordered or digest-mismatched directory data fails closed rather
than being interpreted as command absence.

The repository contract provides explicit atomic operations:

- `StartOrResumeDraft`, covering the active slot, draft and command receipt;
- `CreateAdditionalDraft`, covering the additional draft and command receipt;
- `MakePrimaryDraft`, covering both affected slots/drafts and its receipt;
- ordinary draft/competition mutation, covering aggregate and receipt;
- `ClaimAndSubmitDraft`, covering provisional/authenticated ownership, resume
  slot, draft, competition and receipt (`SubmitDraft` is the already-linked
  specialization).

Draft submission validates the complete immutable terms and uses
`SubmitDraft` to create the competition in the same transaction that marks the
draft `submitted`. No competition record exists while the user moves between
wizard steps. A repeated final confirmation returns the same competition ID.
Repository conformance injects failure before each write, before commit and
after commit to prove retry recovery and absence of partial records.

Format, ruleset, roster and economic capabilities are loaded before submission
through trusted configured providers. Mutable provider decisions return a
durable attestation containing provider identity, subject, decision and
revision/expiry. The commit atomically binds that attestation and rejects an
obsolete revision; otherwise the operation uses a durable reserve/call/bind
protocol. A validation result that is merely observed before the transaction
is insufficient. No network call occurs inside a repository transaction.

### Approved format capabilities

The presentation contract describes only approved templates and their bounded
parameters:

- fixed knockout: 1–8 rounds, deriving capacity 2, 4, 8, 16, 32, 64, 128 or
  256;
- Preferans 9: three three-player semifinals advancing one each to a
  three-player final.

Each format descriptor represents participant count per contest, advancement
count and stable qualification destinations. This supports future Poker,
Preferans and GreedGame templates without assuming two players or one
qualifier. Contract conformance includes an N-player fixture that advances at
least two entrants to distinct destination slots. An arbitrary graph editor is
not exposed in the first slice. Advanced format controls appear only when the
selected game adapter advertises the matching capability.

### Enrolment workflow

The application boundary adds the enrolment lifecycle that the current core
does not yet model. Entry states are:

- `invited`;
- `awaiting-team-acceptance`;
- `awaiting-organiser-approval`;
- `enrolled` or `waitlisted`;
- `rejected`;
- `withdrawn`.

Transitions are explicit, authorised and append an audit record with command,
trusted actor, prior/new state and timestamp:

| From | Command and authority | To / capacity outcome |
|---|---|---|
| none | organiser invites an individual | `invited` |
| none | organiser invites a Team Space | `awaiting-team-acceptance` with invitation reference |
| none, `rejected`, `withdrawn` | individual requests under `open` | `enrolled` if capacity exists, otherwise `waitlisted` |
| none, `rejected`, `withdrawn` | individual requests under `approval-required` | `awaiting-organiser-approval` |
| none, `rejected`, `withdrawn` | user requests a Team Space under `open` or `approval-required` | `awaiting-team-acceptance` |
| `invited` | invited individual accepts | `enrolled` if capacity exists, otherwise `waitlisted` |
| `awaiting-team-acceptance` | trusted captain/manager accepts | `awaiting-organiser-approval` when required; otherwise `enrolled` or `waitlisted` by capacity |
| `awaiting-organiser-approval` | organiser approves | `enrolled` if capacity exists, otherwise `waitlisted` |
| `awaiting-organiser-approval` | organiser rejects a request | `rejected` |
| `invited`, `awaiting-team-acceptance` created by an invitation | organiser revokes that invitation | `rejected` |
| `invited`, any awaiting state, `enrolled`, `waitlisted` | participant/team authority withdraws | `withdrawn` |

Open enrolment may progress from a valid request/team acceptance directly to
`enrolled` or `waitlisted`. Approval-required enrolment waits for an organiser
decision. Invite-only enrolment requires an invitation and, for Team Spaces,
trusted team acceptance; the invitation itself is the organiser approval.
Direct individual or team requests under `invite-only` have no transition and
fail closed.
Reapplication from `rejected` or `withdrawn` creates a new audited attempt and
is allowed only while enrolment remains open. Pre-lock withdrawal from
`enrolled` promotes the next eligible waitlisted entry through the existing
atomic policy, regardless of whether the withdrawn or promoted entry was
created by the legacy, M4a or M4b enrolment path. Both lifecycle projections
are advanced in the same aggregate commit. Post-lock withdrawal enters the
existing forfeit/adjudication flow. Every other source/command pair fails
closed.

Surface team commands contain only the requested Team Space and selected member
references. A direct Team Space request first requires the configured
team-authority port to authorise the current actor to propose that Team; this
does not accept or commit the Team. A later acceptance independently resolves
current captain/manager authority, evidence timestamp and the immutable roster
snapshot. An organiser invitation may name a Team Space without Team authority,
but cannot enrol it until that independent Team acceptance succeeds.
Caller-supplied roles, evidence, acceptance timestamps or roster snapshots do
not exist in the published command types. Team discovery and roster
projections are themselves authorised and redacted.

Managed mutations use a short-lived, command-scoped authority reservation
issued by the configured People/Space or Team provider before Competios enters
the repository transaction. The reservation binds provider ID, reservation ID,
command, subject, role, authority scope and decision, provider revision,
evidence ID, issuance time and expiry. The provider guarantees that this exact
decision remains bindable until expiry even if current membership changes
immediately after issuance. Competios persists the complete reservation with
the transition and rejects missing, expired, overlong or mismatched proofs.
Repository transaction callbacks never call an authority provider, so a
Firestore retry reuses the same immutable proof rather than performing network
I/O or observing a different revision mid-transaction. Each callback attempt
does recheck the reservation expiry against the current application clock; a
retry that outlives the proof fails without committing. Replays reserve current
authority again but retain the original committed transition proof.
Organiser authority is reserved before an entry lookup or competition-dependent
participant-kind/roster-fit check can return existence, configuration or
command-conflict detail. Participant mutations may use an internal attempt
candidate only to route the correct individual or Team authority check; a
failed candidate lookup and a rejected authority check both fail as not found,
and protected fit/conflict detail is returned only after current authority
succeeds.

M4b includes both individual and Team Space invitations. The opaque invitation
reference is derived from and bound to the durable invite command ID, entry ID
and participant; conflicting reuse fails closed. `RejectEntry` applies only to
non-invitation attempts awaiting organiser approval. `RevokeInvitation`
applies only to an invitation-origin attempt that has not enrolled. Neither
command can substitute for the other.

### Defaults and progressive disclosure

The initial Chess Raiders default is a free four-Team-Space Cup:

- title `Chess Raiders Cup`;
- current approved ruleset;
- team participants, including teams of one;
- two knockout rounds and four entries;
- random seeding;
- public visibility with approval-required enrolment;
- scheduling after the draw.

Clients may override these values before submission. Common values are in the
primary projection; manual seeding, larger formats, invite-only access and
other uncommon policies are marked as advanced capabilities so clients can
place them under `More` or `Advanced` without inventing product policy.

### Authorised projections

Projections are purpose-specific and redacted. Draft owner views may include
editable selections and validation errors. Public competition cards contain
only published terms, capacity, enrolment status and bracket progress. Organiser
views additionally contain approval queues, waitlist position, scheduling
state and authorised actions. Team views contain only roster information the
actor may manage.

Queries return two explicitly distinct opaque values:

- `aggregateVersion`, used for mutation preconditions and deterministic
  business command IDs;
- `contentRevision`, used only to avoid overwriting a newer Telegram or Mini
  App card.

`aggregateVersion` increments for every committed business mutation, including
automatic expiry. `contentRevision` changes whenever projection-visible
content, state or available actions change; it is opaque and must not be used
as a mutation precondition. Persisting or replaying a receipt without a new
business mutation changes neither value.

Continuation/Mini App launch tokens identify and authorise a resource, then
load its latest projection. They never pin a screen to an obsolete aggregate
version. A projection never exposes internal command receipts, authority
evidence, wallet account identifiers or another team's private roster.

Bot, standalone-web and Mini App links may use surface-specific envelopes, but
each resolves through the host to the same stable opaque Competios draft or
competition reference and intended action. Link tokens are revocable and
expiring authority envelopes; they are not resource identity, do not make chat
state authoritative and cannot grant an action that the currently resolved
principal is not allowed to perform. Returning from one surface reloads the
latest Competios projection instead of restoring copied business state.

### Delivery slices

The Feature is delivered as reviewable vertical slices:

1. Milestone 1 — core authenticated draft lifecycle:
   start/resume, read, list, update, abandon, deterministic expiry and atomic
   submit into exactly one competition, with approved defaults/capabilities and
   owner projections. Its editable fields are title, visibility and enrolment
   policy; later fields remain representable in the versioned contract but are
   absent from advertised capabilities and fail closed;
2. Milestone 2 — additional drafts and atomic primary-slot switching;
3. Milestone 3 — provisional Telegram ownership, account/Space claim and atomic
   claim-and-submit without anonymous application accounts;
4. Milestone 4 — purpose-specific competition, entry, approval, waitlist and bracket
   projections plus the audited enrolment lifecycle, withdrawal, lock and
   seeding commands;
5. Milestone 5 — provider-attestation binding and capability extension points for
   separately delivered economic and paid-eligibility Features.

Milestone 4 is delivered without widening one review into the full state
machine:

- M4a adds authenticated individual requests for an `open` competition,
  enrolled/waitlisted placement, participant withdrawal, deterministic
  pre-lock waitlist promotion, public competition cards and the participant's
  own entry projection;
- M4b adds invitation, Team Space acceptance from trusted team-authority
  snapshots, organiser approval/rejection/revocation and reapplication for
  approval-required and invite-only competitions. It also adds the smallest
  authorised organiser queue needed to discover and act on pending entry IDs;
- M4c adds separately authorised enrolment lock, manual/random seeding, bracket
  projections and the complete public/participant/team-manager/organiser
  projection matrix.

Each sub-slice grows through a new narrow application capability. Existing
application and repository interfaces and released aggregate data shapes remain
source-compatible. Unsupported commands, policies and projection purposes fail
closed until their owning sub-slice exists.

M4a expands the persisted competition command vocabulary. An M3-or-older
instance rejects those commands during aggregate validation and therefore
MUST NOT serve competition reads or writes once M4a writes are enabled. Rollout
closes the competition-write gate, drains requests and retries, deploys the M4a
reader/writer everywhere, and only then wires and opens the new participation
capability. A rollback first closes and drains competition writes; mixed M3/M4
competition traffic is unsupported. No host composition may expose M4a before
this release check passes.

M4b repeats that same closed-gate rollout between M4a and M4b binaries because
it adds persisted attempt records and command actions that M4a cannot validate.
The M4b reader/writer is deployed everywhere before invitation, Team Space or
organiser-action capabilities are wired. A binary rollback likewise closes and
drains competition traffic before restoring M4a.

Each slice runs the shared repository and application conformance suites before
the next surface is wired. A slice may be published independently but the
Feature remains `Implementing` until all acceptance criteria below pass.

Scheduling, launch and result projections reuse the existing competition
lifecycle. The first capability response advertises `free` only. Gold
economics, paid verification, service fees and Telegram Stars service payment
are four distinct future capabilities. Coins are never a competition
commitment; Stars pay only for an eligible service and never mint Gold or
Coins. Crafted, unknown or unavailable economic modes fail closed. Clients
must hide an unavailable capability rather than render a control that fails
later.

## Implementation Plan

1. Publish surface-neutral draft, command, capability and projection types in
   the Competios contract package.
2. Implement and validate the authenticated free draft aggregate, canonical
   principal/context-bound receipts and exact expiry/version semantics.
3. Add atomic active-slot, aggregate+receipt and submit-draft operations to the
   repository contract, memory adapter, DALgo adapter and shared
   failure-injection conformance suite.
4. Expose the authorised core-draft application service and owner projections, then
   prove atomic submit-to-competition and cross-surface continuity.
5. Add explicit additional drafts/primary switching, followed by provisional
   ownership with stable opaque no-Space context and the dual-authority
   authenticated ownership-claim transaction.
6. Extend the domain with the audited enrolment state machine and trusted
   team-authority translation boundary; adapt enrolment, lock, seeding and
   competition queries behind purpose-specific projections.
7. Bind mutable provider attestations and publish only configured dependent
   capabilities.
8. Add crash-boundary, conflict, stale-version, authority-loss, expiry,
   N-player/multiple-qualifier and cross-surface conformance tests before
   wiring any Telegram client.

## Dependencies

- competitions

The free first slice has no hard money dependency. The separately specified
`competition-gold-economy` and `paid-participant-eligibility` Features are
future capability providers referenced by name only and do not gate this
Feature.

## Acceptance Criteria

### AC1 — Resume without duplicate records

**Given** an actor has one active Chess Raiders competition draft
**When** Telegram or a Mini App invokes normal start/resume repeatedly
**Then** Competios returns the same draft ID and no competition is created.

**When** two normal starts with distinct command IDs race
**Then** the atomic active slot still returns one draft to both callers.

**Given** that draft was submitted, abandoned or expired
**When** the actor starts again
**Then** Competios creates a new active draft rather than reusing the closed one.

### AC2 — Explicit additional draft

**Given** an actor already has an active draft
**When** `Create another draft` is confirmed with a distinct durable command ID
**Then** a second draft is created and both appear in the actor's authorised
draft list, while the normal resume slot still points to the original primary
draft.

**When** the actor explicitly makes the additional draft primary
**Then** one atomic operation moves the slot, and retries return the same
outcome without losing either draft.

### AC3 — Cross-surface continuity

**Given** Telegram stores only the draft ID, stage and rendered revision
**When** the same authenticated actor opens the draft in a Mini App and edits
it
**Then** Telegram can reload the same authoritative draft and continue from
the new version without copying chat state.

**Then** both projections expose `aggregateVersion` for mutation and a separate
`contentRevision` for rendering, and a launch token loads the latest values.

**When** the user follows an exact bot, web or Mini App deep link
**Then** the host resolves the same opaque draft or competition and intended
action, Competios reauthorises the current principal, and the latest projection
is loaded without treating the link token or chat record as business state.

### AC4 — Idempotent and conflict-safe updates

**Given** a draft update or final submission succeeds
**When** the same command and payload are retried before deterministic expiry
**Then** Competios returns the original semantic outcome.

**When** the same command is retried at or after `expiresAt`
**Then** authorised expiry is committed first and the stale outcome is not
returned as current state.

**When** the command ID is reused with another payload or expected version
**Then** Competios rejects it without mutation.

**Given** the original actor has lost Space access
**When** the identical command is replayed
**Then** Competios reauthorises first and does not reveal the prior protected
outcome, conflict details or current version.

### AC5 — Atomic final creation

**Given** a complete valid draft
**When** final submission commits
**Then** exactly one competition is created and the draft becomes submitted in
the same transaction.

**Given** the draft has a provisional Telegram owner
**When** the user signs in and submits with current authenticated target-Space
authority and independently validated proof of the provisional source owner
**Then** `ClaimAndSubmitDraft` atomically binds the authenticated actor and
authorised Space, closes the provisional resume slot, revalidates the draft and
creates exactly one competition without replacing an existing authenticated
primary draft.

**When** only the draft ID is supplied, either authority resolution fails, the
stable provisional source/context differs, or the authenticated actor lost
target-Space access
**Then** the claim fails closed before a protected receipt or version is
revealed, and the provisional draft remains unchanged.

**Given** a process failure before commit
**When** submission retries
**Then** neither a partial competition nor a second competition exists.

Repository conformance injects failure before provisional-slot removal,
ownership binding, authenticated-slot read/preservation, source-owner
index/page removal, target-owner index/page addition, any moved owner-page
metadata, draft write, competition write, receipt write, commit and
response-after-commit. Repeated write boundaries have stable occurrence
identities and a Milestone 3-specific negative implementation proves these
assertions execute independently of earlier conformance checks. Every retry
converges to one submitted draft, one competition, one semantic receipt, no
provisional slot and the unchanged pre-existing authenticated primary slot.

### AC6 — Trusted authority

**Given** a caller supplies another Space, role or team reference in a command
**When** trusted actor/Space or team-authority ports do not authorise it
**Then** Competios returns no protected projection and applies no mutation.

**Given** a crafted team command attempts to include role, evidence, acceptance
time or roster snapshot fields
**Then** those fields are not representable by the contract and trusted team
discovery/authority supplies the stored snapshot.

**Given** a provider capability or authority changes after validation but before
commit
**Then** the provider-issued command reservation remains bindable only through
its bounded expiry, Competios commits that immutable provider revision or fails
closed, and a stale unreserved observation cannot commit.

**Given** a repository transaction callback is retried
**Then** it performs no authority-provider call and reuses the exact reserved
proof captured before the first callback attempt, while a retry at or after the
proof's expiry fails without committing.

### AC7 — Bounded approved formats

**Given** fixed knockout is selected
**When** the actor chooses 1–8 rounds
**Then** capacity is derived as 2–256 and cannot be supplied inconsistently.

**Given** Preferans 9 is selected
**Then** the projection describes three entrants per semifinal, one qualifier
per semifinal and three finalists without reducing the format to binary games.

**Given** a generic approved N-player descriptor
**When** one contest advances at least two entrants
**Then** the projection preserves participant count, advancement count and
distinct qualification destinations without inventing a binary winner.

### AC8 — Defaults remain editable

**Given** a new Chess Raiders draft
**Then** it contains the approved free four-team, two-round defaults.

**When** the actor changes an allowed value before submission
**Then** the override persists and is visible from both surfaces.

### AC9 — Capability-gated money features

**Given** Gold economics, paid verification, service-fee or Telegram Stars
service-payment providers are unavailable
**When** capabilities are queried
**Then** those options are absent and a crafted draft update selecting them
fails closed.

**Then** the first slice advertises `free` only; Coins cannot be selected for a
competition commitment, and no Stars payment can credit Gold or Coins.

### AC10 — Redacted projections

**Given** public, participant, team-manager and organiser actors view one
competition
**Then** each receives only its authorised projection and available actions,
while command receipts, private rosters and wallet internals remain hidden.

**Given** an anonymous principal
**Then** it may read a public projection only, and missing, unlisted and
unauthorised IDs are indistinguishable.

### AC11 — Audited enrolment lifecycle

**Given** approval-required team enrolment
**When** a team request is accepted by trusted team authority and then approved
by an authorised organiser
**Then** the append-only history records each state transition before the entry
becomes enrolled or waitlisted.

**Given** forged authority or an invalid transition
**Then** no state changes and no caller-supplied evidence is persisted.

The transition conformance suite covers every row in the specified graph,
capacity-to-waitlist outcomes, reapplication, pre-lock promotion and post-lock
forfeit/adjudication routing. Mixed legacy/M4a/M4b waitlists are covered in
both directions so one enrolment path cannot strand another path's oldest
eligible entry.

M4a proves the `open` individual subset first: a server-resolved individual may
request only for itself, receives `enrolled` or `waitlisted` by current
capacity, may withdraw before lock, and causes the oldest eligible waitlisted
entry to be promoted atomically. The command stores no caller-authored role or
authority evidence. Public reads expose counts and published terms only;
participant reads expose only that participant's current entry and audited
history. Approval-required, invite-only, Team Space, organiser-action,
post-lock, lock and seeding commands remain unavailable until M4b/M4c.

M4b proves individual and Team Space invitations, approval-required individual
and Team attempts, independent Team acceptance and reapplication before lock.
After lock, an enrolled managed individual or Team uses the same retained-entry
forfeit/adjudication withdrawal mechanics as every other entry path, while
persisting exactly one managed withdrawal receipt and immutable authority
snapshot. Replay does not repeat contest or withdrawal mutations.
An organiser can read only a minimal authorised queue containing the pending
entry identity, participant reference, state and available actions. A
participant or authorised Team manager can read only its own attempt and
history. Public projections continue to expose counts rather than pending
identities, and another Team's proposed members, accepted roster and authority
evidence remain hidden. The complete organiser and Team-manager projection
matrix remains M4c scope. M4b organiser mutation responses use the same minimal
redaction, and direct organiser entry-detail reads fail closed until M4c.

Managed attempt state is reconstructed from versioned, hash-bound,
one-transition delta receipts in the existing immutable competition command
ledger. Every receipt fingerprint binds the owning Competition ID as well as
the action, prior aggregate version and transition delta, so a valid receipt
cannot be grafted onto an otherwise aligned competition. Identity, selected
members and accepted-entry snapshots are included only when a transition
establishes or changes them; cumulative attempt history is never repeated in
later receipts. M4b does not add a field to the released `Competition`
aggregate shape. Receipt reconstruction fails closed on an unknown schema, an
invalid transition chain, a cross-competition graft or an invalid aggregate,
and covers promotion caused by M4a and legacy withdrawal commands.

The managed ledger accepts at most 512 attempts, 16 ordinary transitions and
18 total transitions per attempt, including reserved promotion and withdrawal
headroom. Each delta is at most 24 KiB and all managed receipt JSON together is
at most 3 MiB. Any aggregate containing managed receipts is at most 4 MiB of
serialized JSON, including accepted entries, withdrawal snapshots, stages and
other command families. Opaque IDs and evidence values are valid UTF-8 and at
most 128 bytes; actor roles are at most 64 bytes. This complete-aggregate bound
fits below the DAL's effective 8 MiB compressed 32-chunk capacity even for
high-entropy content; the separate 32 MiB decompressed safety limit is not
treated as writable capacity.

Aggregate validation sorts and reduces the managed command ledger once, builds
one compact lifecycle-event projection, and reuses the resulting attempts and
events for managed and M4a validation. It never reconstructs the complete
ledger once per receipt or once per cross-ledger event. A near-bound valid mixed
M4a/M4b fixture with more than 4,000 managed receipts is a required liveness and
persistence regression.

Attempt histories are bounded while reserving two terminal audit slots after
ordinary lifecycle work: one for an automatic waitlist promotion and one for a
final pre-lock withdrawal. Reaching the ordinary transition bound therefore
cannot strand an accepted entry merely because another entry promotes it.

For Team Space requests, proposal authority and acceptance authority are
separate current checks. Acceptance stores the canonical Team Space ID,
captain/manager role, evidence revision, acceptance time and immutable roster
returned by the trusted port. Teams of one are valid when the competition's
roster bounds permit them. A revoked authority cannot retrieve an old protected
receipt merely by replaying its command.

An individual invited into an `open` competition remains on the managed ledger
after withdrawal and reapplication; the M4a shortcut is used only when no
managed history exists for that entry or participant. Retrying an earlier
accept, approve, reject, revoke or withdrawal command after reapplication
reconstructs and authorises against that command's historical attempt, then
returns its original receipt without changing the current attempt.

### AC12 — Deterministic expiry

**Given** an active draft has not been successfully mutated for 30 days
**When** `now >= expiresAt`
**Then** it is expired atomically and cannot be revived by a racing stale
command.

**Given** a successful mutation before expiry
**Then** `expiresAt` advances by 30 days; reads alone do not extend it.

### AC13 — Fill before sign-in

**Given** a server-validated Telegram user without a linked application account
**When** the user fills a competition draft
**Then** Competios stores it under a provisional owner/slot without creating an
anonymous application account or claiming a Space.

**Given** that launch has no intended Space
**When** no stable opaque chat-context reference can be resolved
**Then** provisional start fails closed rather than sharing a global no-Space
slot.

**Given** a provisional owner, context, slot and draft already exist
**When** the host rotates a signing or identity-derivation key and validates
the same Telegram principal and chat
**Then** its authority port resolves the same stable opaque owner and context,
Competios resumes the same slot and draft, and no raw Telegram identifier or
transient proof is persisted.

**When** another Telegram user or bot profile presents that draft ID
**Then** access fails closed, and a failed sign-in/Space claim preserves the
original draft for a later retry.

### AC14 — Fenced persistence rollout

**Given** aggregate-only M1 instances can still receive draft writes
**When** an M2 revision is prepared
**Then** the release gate remains closed and no M2 command-namespace manifest
is activated.

**When** draft writes are closed, all M1 requests and retries are drained, M2
is deployed everywhere and writes are reopened
**Then** the first M2 command may atomically seal the complete legacy namespace.

**Given** the M2 namespace manifest is active
**When** a new or historical command ID is checked
**Then** lookup uses the manifest's exact bounded legacy-command directory and
does not scan legacy draft IDs, owner pages, aggregates or receipt history.

**Given** an unsealed M1 owner has more than 512 persisted drafts
**When** a user command would activate its M2 namespace
**Then** it returns `ErrDraftMigrationRequired` before the full namespace scan
or any staging write, and the deployment remains fenced until an offline seal
is complete.

**Given** an occupied legacy-command bucket has a missing, malformed or
digest-mismatched directory/page
**When** an M2 command checks that namespace
**Then** the command fails closed without a domain write; an authenticated empty
bucket or authenticated page search is the only valid proof of absence.

**Given** an emergency binary rollback after an M2 normal start
**When** the M1 reader loads that command receipt
**Then** it can decode and validate the unchanged flat M1 payload while safely
ignoring additive M2 manifest metadata.

**Given** M3-or-older instances can still receive competition traffic
**When** the M4a participation capability is prepared
**Then** the competition-write gate remains closed and no M4a enrolment command
is accepted.

**When** competition requests and retries are drained, the M4a reader/writer is
deployed everywhere and the participation capability is wired
**Then** competition writes may reopen; mixed M3/M4 competition traffic and an
open-gate binary rollback fail the release checklist.

## Open Questions

- Should organiser-editable title and visibility remain mutable after
  competition creation but before the first enrolment? The first slice keeps
  submitted terms immutable and directs changes through a new draft to avoid
  surprising participants.

---
*This document follows the https://specscore.org/feature-specification*
