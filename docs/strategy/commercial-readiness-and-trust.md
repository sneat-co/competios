# Commercial readiness and trust strategy

**Decision status:** Proposed
**Strategic role:** Define what Competios may sell and promise at each stage,
and turn “paid feels more trustworthy” into evidence-backed accountability.

## Trust decision

A price can signal that serious people stand behind a product. It does not, by
itself, make the product dependable. Trust comes from a coherent stack:

> truthful promise + clear scope + named accountability + safe operation +
> visible recovery + durable customer access + external proof

Competios should charge when it can fulfil that stack for a bounded first-event
onboarding and repeatable Venue subscription. Charging before the production
rehearsal, working enquiry path, legal seller, and subscription terms are ready
would reduce trust rather than increase it.

## What is real now

The current founder-assisted workflow can support:

- an administratively bootstrapped competition;
- organiser-authenticated entrant enrolment, bracket lock, scheduling, result
  entry, standings, and adjudication through HTTP endpoints;
- fixed knockout, knockout with recorded byes, complete round-robin, and the
  current preferans nine-deal format;
- retry-safe writes and version-fenced organiser updates;
- immutable results plus recorded void, replay, and forfeit actions;
- a public no-account competition page.

The [offline pilot runbook](../runbooks/offline-tournament-pilot.md) controls the
operating workflow. Current terms describe a pilot with no uptime or support
response commitment, and no billing is implemented.

## What must not be promised now

- self-service creation or a complete organiser dashboard;
- participant registration, registration payments, prizes, wallets, or
  identity verification;
- Swiss, seasons, every format, automated game scoring, or anti-cheat;
- public studio API, SDK, embed, white label, SSO, or production integration;
- uptime, response-time, recovery-time, or availability guarantees;
- “enterprise-grade,” data residency, dedicated support, or audited security;
- exports, backup/restore, or deletion controls until each is implemented and
  tested;
- customer scale, a live case study, or an event status without verified
  evidence.

## Gate to accept the first paid Venue subscription

All items must pass:

- production deployment smoke succeeds;
- a fictional full event rehearsal covers enrolment, lock, schedule, first
  result, retry, conflicting update, void/replay/forfeit, final standings, and
  public viewing on a phone;
- the public direct-email path reliably opens the intended recipient and its
  privacy description matches the actual website behaviour;
- the contracting and invoicing entity is chosen, including VAT treatment;
- subscription terms cover venue scope, organiser duties, data, cancellation,
  refund, the 100-participant per-event limit, support boundary, and the absence
  of a service-level agreement;
- a named event owner and backup contact are assigned;
- the first event's scope, format, and capacity fit the rehearsed path and stay
  at or below 100 participants;
- an incident log, escalation contact, rollback/recovery checklist, and
  post-event review template exist;
- the founder has capacity for initial onboarding without implying recurring
  event operation is included in €9.

If any item fails, continue discovery or an already-promised lighthouse proof;
do not take subscription payment for a live event that depends on it.

## Trust proof stack

### Before the first paid subscription

- named founder/operator and a direct incident channel;
- a written venue, first-event, subscription-term, and support boundary;
- the rehearsal record and signed operator checklist;
- plain-language limitations;
- stable public-page test from a participant device;
- refund boundary if Competios cannot perform the agreed founding workflow.

### Before broad organiser sales

- three subscribed venues with completed first events, at least two completed
  second events, and approved factual references;
- a public status surface or equally clear incident communication path;
- support and incident records with severity and recovery time;
- tested export and backup/restore where those are promised;
- privacy, retention, deletion, subprocessors, and data-processing position;
- documented cancellation and read-only behaviour;
- organiser-accessible audit history;
- measured capacity and a tested load boundary.

### Before a self-service subscription

- organiser-created and managed competitions without founder access;
- roles and access control appropriate to the package;
- an accurate activation/capacity meter;
- checkout or invoice, refund, cancellation, tax, renewal, and dunning paths;
- billing failures that cannot interrupt a live event;
- a support queue, ownership, and published response target that operations can
  consistently meet;
- tested customer data export and account closure.

### Before paid participation or a large event above proven capacity

- the applicable one-time-event price is accepted before activation—€99 for
  101–1,000 participants, €199 for 1,001–10,000, €399 for
  10,001–100,000, €599 for 100,001–1,000,000, or €999 above 1,000,000—and
  the requested capacity has a current load/operations receipt;
- registration, refund, tax, consent, dispute, and settlement responsibilities
  are specified in their owning products;
- Competios-handled payment proves the 5% platform-fee calculation end to end;
- connected Stripe proves current account authority and the €1-per-paid-
  participant calculation without exposing credentials;
- processor fees and total organiser/participant charges are shown before
  activation;
- a failed payment or fee collection cannot alter an active competition result.

### Before a platform or studio contract

- production API or SDK and a versioning/deprecation policy;
- separate service identities, scoped credentials, rotation, revocation, and
  replay protection;
- adapter conformance and negative tests;
- monitoring, audit access, incident response, and recovery evidence;
- reviewed security and data controls, including any DPA commitments;
- implementation ownership, acceptance criteria, and change control;
- a support model capable of meeting any contracted service levels.

The platform gate is intentionally demanding. A studio integration creates a
larger blast radius than an assisted local event and should be priced and
operated accordingly.

## Service promise for founding subscriptions

The scope may promise:

- founder-assisted initial configuration for one venue and first competition;
- one scheduled rehearsal;
- public pages without viewer accounts;
- use of the runbook's retry, conflict, and adjudication controls;
- a first-event handover and review;
- unlimited organiser-operated fitting events under the Venue policy, each at
  or below 100 participants;
- refund of the affected subscription fee when a Competios failure prevents the agreed
  workflow from completing.

Live coverage and material custom work receive separate scope. Competios
welcomes reusable requests aligned with the product direction, but €9 does not
buy unlimited engineering or priority over the agreed roadmap.

The scope must state that the organiser owns participant consent, event rules,
on-site operations, result decisions, connectivity, and timely use of the
workflow. Competios does not guarantee attendance, fairness of the organiser's
rules, prize fulfilment, or the commercial success of the event.

## Incident and billing principles

During an event, integrity and continuity outrank collection. A payment issue or
capacity surprise may stop a future activation but never disable recording,
adjudication, public history, or exit for an active event.

For each incident record: event, detection time, affected workflow, participant
impact, containment, recovery, data/result integrity, organiser communication,
and preventive action. A correction carried through the designed adjudication
path is not automatically an incident; an unexplained or lost outcome is.

Stop new sales when an integrity incident is unresolved, recovery is untested,
support capacity is exhausted, a promised control is missing, or legal/data
authority is unclear. Resume only with evidence that the condition is closed.

## Trust claims need receipts

Every high-value claim should point to a mechanism and evidence:

| Claim | Mechanism | Receipt |
|---|---|---|
| Retries do not duplicate a mutation | Durable idempotency key | Rehearsal or automated negative test |
| Organisers cannot silently overwrite a concurrent change | Version fence | Conflict-path test and operator demonstration |
| Corrections do not rewrite submitted history | Appended adjudication | Public or organiser-visible example |
| The public result is accessible | No-account public page | Device smoke and monitoring |
| Competios will be present for separately scoped live support | Named owner and scheduled window | Separate order form and support log |

Avoid badges, security adjectives, or SLA numbers that have no receipt. A small
specific promise kept repeatedly will create more perceived value than a large
unsupported promise.
