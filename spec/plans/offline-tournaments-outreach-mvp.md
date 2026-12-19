---
format: https://specscore.org/plan-specification
status: Executing
---
# Plan: Offline Tournaments — Outreach MVP

**Status:** Executing
**Source:** none
**Date:** 2026-08-13
**Owner:** alex
**Supersedes:** —

## Summary

The leanest path from today's engine to **one real Limerick organiser running
one real offline tournament on Competios** — organiser-set match times,
organiser-entered results, live public bracket/standings page. This plan is
the product-side counterpart of the organiser go-to-market engagement
(backstage `consulting/engagements/2026-08-organiser-gtm/`): outreach doors
are opening now (game stores, university society tournaments, chess club),
the founder has chosen to wait ~2–3 weeks for a tailored Competios rather
than go without it, and this plan defines exactly what "ready" means. It is
a deliberate subset: the `participant-scheduled` execution policy path with
the organiser as the scheduler, reusing the engine (participants, brackets,
standings) and omitting all bot machinery.

**Founder decision this plan encodes (ratified by the founder adopting this
plan):** offline tournaments ship on a **lean organiser-scheduled
SchedulingAuthority** — the organiser sets fixed match times and records
results; no ToGethered-coordinated "trusted server agreement" flow is
required for the offline path. The ToGethered-coordinated authority remains
the later design for online participant-negotiated scheduling; nothing here
forecloses it.

## Approach

Unblock the single gate first (the SchedulingAuthority nil-guard that keeps
`/v0/api4competios` dark), because every other milestone is unverifiable in
production until the route serves. Then build the offline competition loop in
engine order — formats → results/standings → public page — and finish with a
production dress rehearsal that doubles as the sales demo for the GTM
engagement's Limerick conversations.

Sequencing and parallelism: task-1 unblocks everything; task-2 and task-3
can proceed in parallel after it; task-4 consumes task-3's projections;
task-5 hardens what task-1 lit up; task-6 can start any time after task-1;
task-7 (dress rehearsal) is the exit gate. task-8 (Swiss) is a deliberately
scoped fast-follow, not MVP.

Coordination constraints:

- **The CRCC/Bots Cup thread stays the active online build.** This plan
  touches shared surfaces (authority wiring, host composition, formats,
  public projections); sequence merges with the CRCC session rather than
  forking those files. Where a task below overlaps an existing
  `automated-competitions-mvp` task (its tasks 2, 7, 11, 12), implement once
  and let both plans reference the same delivered code.
- **Lighting the host lights everything.** Supplying any SchedulingAuthority
  registers the whole module — CRCC public routes start serving too. Empty
  states must render gracefully (today those URLs 404; after task-1 they
  must not 500 or show broken pages).
- **Timebox:** the founder accepts ~2–3 weeks. No per-task week-counts (no
  velocity data); if the timebox pressures scope, cut from the bottom of the
  task list, never from task-1/2/3.

Out of scope for this MVP (explicitly): prizes/sponsorship and any money
movement (legal-gated separately), ratings/rating pools, provider/bot
execution machinery (GitHub app, artifact retention, execution worker,
replay), participant self-enrollment and participant accounts (organiser
enters entrant display names; self-enrollment exists in the domain and can
be enabled later), waitlists, GameBoard.live links, Eventius/ToGethered
integration beyond sharing the public page link.

## Tasks

### Task 1: Lean organiser-scheduled SchedulingAuthority + host registration

**Id:** task-1
**Verifies:** —
**Depends-On:** —
**Status:** complete
**Note:** Lean in-process SchedulingAuthority + host mount; empty states harden CRCC routes. Also sneat-go#983, togethered#40 (backend/v0.8.0).
**Evidence:** 24c667434

Implement the organiser-scheduled authority variant: for
`participant-scheduled` competitions the organiser (competition admin) is the
trusted scheduling authority — fixed match times set and amendable by the
organiser, satisfying the existing authority port without any ToGethered
coordination. Wire it into `sneat-go` composition so the nil-guard passes and
`/v0/api4competios` registers and serves in production; verify
`authorizersFromEnv` completeness and the execution-grant ports needed for
the participant-scheduled path only (the provider-executed grant machinery is
not required here — confirm and document what the offline path actually
needs). Graceful empty states on all public routes that this lights up.

### Task 2: Offline formats — knockout and round-robin generation

**Id:** task-2
**Verifies:** —
**Depends-On:** 1
**Status:** complete
**Note:** Round-robin generator + FixedKnockout/ByeCapable reuse for organiser-entered entrants.
**Evidence:** 5545c1d39

Bracket/round generation for the offline loop under the participant-scheduled
policy: single-elimination knockout (reusing/adapting the existing
FixedKnockout and ByeCapableKnockoutV1 format code on main, which already
covers exact and non-power-of-two entrant counts) plus simple round-robin
with a points table. Entrants are organiser-entered display names (person
participants without accounts); seeding by organiser order or random draw.

### Task 3: Organiser result entry + standings

**Id:** task-3
**Verifies:** —
**Depends-On:** 1
**Status:** complete
**Note:** Immutable organiser result entry + void/replay/forfeit adjudication; knockout progression + round-robin points w/ head-to-head→wins tie-break.
**Evidence:** d20755b8d

The organiser records each match result directly (win/loss/draw or ordered
placement; N-participant contests supported by the existing contract).
Results are immutable with organiser adjudication (void/replay/forfeit) as
the correction path. Standings math for both formats: knockout progression
and round-robin points with a small, documented tie-break ladder
(head-to-head, then wins; keep it minimal and explicit).

### Task 4: Public tournament page

**Id:** task-4
**Verifies:** —
**Depends-On:** 3
**Status:** complete
**Note:** competios.com public page: overview/entrants/fixtures/standings/champion, fed by public projections.
**Evidence:** a536491e2, 9eda46da9, 5ba483c12

One shareable URL per competition uses the existing pre-cutover
`competios.com/competitions/<slug>` Worker route for this completed pilot task.
The coordinated Event-model migration wraps that unchanged Competition in an
Event and exact Tournament, makes `/events/<event-slug>` plus its nested
Tournament path canonical, and retains the current URL only as a visibility-
safe registered `308` alias. The page shows overview, entrants, fixtures with
organiser-set times, live bracket/standings and champion on completion. Reuse
the already-built Cloudflare worker HTML rendering (catalogue/edition/
competition/fixture templates exist) fed by the now-live public API
projections. Mobile-readable — this page is what participants at a pub table
will open.

### Task 5: Production deploy + minted-link smoke

**Id:** task-5
**Verifies:** —
**Depends-On:** 4
**Status:** in_progress
**Note:** Prod deploy LIVE: backend on Cloud Run (sneat-go#984 bump) + competios.com worker auto-deploy (competios#40). Automated create->follow minted-link smoke completes with the task-7 dress rehearsal.
**Evidence:** d8933fc3f

Deploy the offline configuration to production. Add one synthetic/smoke that
creates (or reads) a competition and follows its public URL asserting 200 +
expected content marker — per backstage lesson L2026-08-13-1220 (the
Eventius dead-link-host lesson: every feature whose output is a URL needs a
check that follows a freshly minted URL). Verify the API's non-obvious path
prefix (`/v0/api4competios/v1/...`) is documented for future debugging.

### Task 6: Organiser flow — create, enroll, schedule (minimal surface)

**Id:** task-6
**Verifies:** —
**Depends-On:** 1
**Status:** complete
**Note:** Protected offline organiser routes (enroll/schedule/confirm/result/adjudicate) + runbook.
**Evidence:** f6bfffc1a

The thinnest honest organiser surface to run the loop end-to-end: create a
competition (title, format, entrant list), set match times, enter results.
Prefer reusing the existing organiser-operations workspace/API routes over
building new UI; a founder-assisted flow (organiser talks, founder drives,
or a minimal admin page) is acceptable for pilot #1 — but the API calls must
be clean enough that a small UI can wrap them next. Document the exact
click/call path as a runbook in this repo so the GTM engagement's white-glove
script can include it.

### Task 7: Pilot dress rehearsal on production

**Id:** task-7
**Verifies:** —
**Depends-On:** 2, 3, 4, 5, 6
**Status:** planning

Run a full fictional tournament on production as the exit gate: 8-player
knockout ("Shannon Board Game Club Cup" — matching the GTM engagement's
seeded demo club), organiser-entered entrants, scheduled times, results
entered round by round, public page shared and watched on a phone. Then a
6-player round-robin variant. Every hesitation or embarrassment found is
either fixed or written into the demo plan's honest-answers list. This
rehearsal artifact is what the founder demos in Limerick conversations.

### Task 8: Swiss pairings (fast-follow, segment-critical)

**Id:** task-8
**Verifies:** —
**Depends-On:** 3
**Status:** planning

Swiss is the standard format for chess clubs and TCG stores — the two most
competition-hungry segments in the Limerick/Dublin prospect base — but it is
deliberately **not** MVP: knockout + round-robin cover casual club
tournaments, and shipping sooner beats format completeness. Trigger to pull
this forward: a committed chess/TCG pilot whose real event needs Swiss.
Scope when built: standard Swiss pairing constraints (no rematches, colour/
bye handling kept minimal), unrated (ICU/FIDE-rated play stays in
Swiss-Manager per the GTM glue strategy — Competios is the social/unrated
layer; a TRF export is a later credibility feature, not this task).

## Coordination with the GTM dev track

A second agent session (the organiser-GTM dev track) is working the same
window on Eventius, ToGethered bot surfaces and channel adapters. **Lane
ownership — source of truth:** backstage
`consulting/engagements/2026-08-organiser-gtm/coordination-togethered-lanes.md`
(includes a Mailbox section for async questions; the founder relays between
sessions). Summary binding on this plan:

- **Yours (this session):** `competios`, `ext-competios`, `chessraiders`,
  `sneat-go/pkg/modules/competios`, `togethered/backend/scheduling4togd`,
  and every Competios↔ToGethered integration seam (competition-driven
  scheduling, spot/club linkage driven by competitions) — wherever it lands.
- **GTM track (not yours):** Eventius (all of it — note
  `eventius/backend` moves fast right now; v0.9.0 shipped a share-link
  origin fix), ToGethered bot UX (`sneat-go` cmds4togd/convo4togd,
  `sneat-bots` togdactions), ToGethered NLP wiring, Assetus, WhatsApp/
  Discord/Facebook adapters.
- **Shared care:** `togethered/backend` facades/models *outside*
  scheduling4togd default to the GTM track — if your ToGethered integration
  needs new facade methods there, list them in the backstage Mailbox first
  and they'll stay clear of those files until you merge. In `sneat-go`,
  keep PRs over shared composition files (`sneat_main.go`) small and rebase
  before push.

## Open Questions

- Does the participant-scheduled path require any execution-grant
  issuer/verifier implementation at all, or can the offline loop run
  entirely on organiser commands + adjudication? (task-1 answers this
  explicitly; the audit could not trace `authorizersFromEnv` to completion.)
- Where does the organiser runbook live long-term (this repo's docs vs the
  backstage engagement workspace)? Default: this repo, linked from the
  engagement.

---

## Resolution

Founder-adopted (2026-08-13); tasks 1-4,6 delivered, merged, and live in prod.
*This document follows the https://specscore.org/plan-specification*

---
*This document follows the https://specscore.org/plan-specification*
