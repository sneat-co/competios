# Ecosystem and cross-sell strategy

**Decision status:** Proposed
**Strategic role:** Expand a board-game organiser relationship into adjacent
jobs without selling an integration that does not exist.

## Ecosystem decision

Land commercial board-game stores, cafés, venues, convention operators, and
recurring tournament organisers with Competios. Expand only when the same buyer
names an adjacent attendance, casual-play, or resource-booking problem.

Competios, GameBoard.live, Eventius, and ToGethered cover a useful organiser
lifecycle, but they are not a stitched-together product today. GameBoard.live
is the most natural competitive add-on when an individual contest needs live
scoring or a spectator screen. RSVP.express and book-online.app are not ready
to appear in a Competios bundle. The external promise is therefore:

> Competios is part of a growing set of organiser tools from Sneat Co. We will
> recommend an adjacent tool only when it fits a problem you actually have.

Do not promise automatic data movement, one checkout, one organiser console,
or a bundled workflow until it has been demonstrated end to end.

## Why board-game venues create an ecosystem wedge

A commercial board-game organiser often runs several related but distinct
activities:

- competitive tournaments that create pairings, results, corrections, and
  standings;
- casual recurring nights where the main problem is who wants to play;
- one-off events where attendance and bring-alongs matter;
- retail or café operations where tables, rooms, games, and capacity may
  eventually need booking.

The same buyer may value all four, and regular participants create repeated
opportunities. That makes the segment attractive. It does not make the jobs one
domain model or one product.

## Product ownership

| Customer job | Owning product | Truthful current handoff | Must not be claimed yet |
|---|---|---|---|
| Entrants, competition format, pairings, results, adjudication, standings, and public competition record | Competios | “Use Competios for the competitive programme and final public record.” | RSVP data automatically becomes entrants; integrated payment, prize, or game scoring |
| Live score, clock, scorekeeper controls, and game-day spectator display for one supported game | GameBoard.live | “When this contest needs a live scoreboard, GameBoard.live is the specialist companion.” | Competios automatically creates the live game or GameBoard.live automatically submits the official result today |
| One-off event invitation, attendance, guests, and RSVP | Eventius | “If knowing who will attend is the harder problem, ask us about Eventius.” | Recurring-event completeness, capacity/waitlist, or an automatic Eventius-to-Competios flow |
| Informal player intent and regular social coordination | ToGethered | “For casual nights—who wants to play what—ToGethered is the adjacent direction.” | A complete web organiser flow, tournament registration, or universal messaging-channel support |
| A simple standalone RSVP front door | RSVP.express | No Competios cross-sell until its own responder journey is independently ready | That RSVP.express currently owns the full Eventius responder flow |
| Tables, rooms, games, equipment, and time-slot reservations | book-online.app / Bookius | Discuss only when a venue identifies a costly capacity conflict; treat it as discovery | A working resource-booking add-on or bundled availability inside Competios |

This ownership preserves Competios as game-agnostic competitive truth. It must
not create a second event-attendance system, informal availability model, or
resource reservation store. GameBoard.live must not become a second bracket or
standings authority; Competios must not become a score clock or live-game UI.

## Need-triggered handoffs

### Competition to live game

Trigger: a scheduled contest uses a GameBoard.live-supported game and the
organiser needs a live score, clock, scorekeeper console, big-screen display,
or spectator experience.

Action now: present GameBoard.live as a separate specialist companion and state
plainly that results do not yet sync. The first product integration should let
Competios provide the contest identity, authorised participants and timing;
let GameBoard.live run the live game; then accept one idempotent final ordered
result back into Competios so the bracket advances or eliminates the correct
participants. Until that end-to-end path passes, the organiser confirms the
result through the existing Competios workflow.

### Competition to attendance

Trigger: during qualification or debrief the organiser says inaccurate
headcount, guests, or last-minute attendance creates more pain than pairings.

Action: keep Competios scoped to the tournament and introduce Eventius as a
separate conversation. Until an integration exists, the organiser explicitly
controls any entrant transfer. Never imply sync.

### Competition to casual play

Trigger: the venue also runs open play where people decide what to play and no
formal bracket is needed.

Action: explain ToGethered's informal coordination role. Verify the usable
surface and supported messaging channel before a demonstration. Do not force a
casual night into Competios merely to increase product usage.

### Competition to resource booking

Trigger: the organiser independently reports lost revenue or repeated conflict
around tables, rooms, loaner games, or time slots.

Action: record discovery for book-online.app / Bookius. Do not sell or include
it until the booking journey is verified on a live surface.

## Commercial motion

1. Subscribe one commercial venue to Competios.
2. Complete its first event and leave a credible public result.
3. At the debrief ask: “For the next month, is the harder problem running the
   competition, showing a live game, knowing who is coming, or coordinating
   casual play?”
4. Keep Competios central when competition operations remain the pain.
5. Introduce exactly one adjacent product when another problem is named.
6. Track the handoff as a separate qualified opportunity with its own success
   measure and product truth.

An organiser using two products is not an expansion success until the second
job reaches its own observable value. A link click or cross-product account is
not enough.

## Packaging policy

Do now:

- sell Competios as the low-cost recurring core for a commercial venue's
  fitting competitions, then let event frequency expand the audience;
- feature GameBoard.live as the specialist live-game direction, with the
  no-automatic-handoff caveat beside it;
- mention the Sneat Co. ecosystem as reassurance that adjacent organiser jobs
  have a long-term home;
- use the same founder relationship to make a warm, need-specific introduction;
- keep contracts, promises, onboarding, and success criteria product-specific.

Do not do now:

- publish a Competios + GameBoard.live + Eventius + ToGethered + RSVP.express +
  book-online.app bundle;
- discount several unfinished products into an apparent suite;
- demo five products in one sales meeting;
- claim shared data, identity, billing, or automated workflow merely because
  the architecture intends it;
- let an adjacent-product request change the first Competios event scope.

A future “Board-game Venue” package becomes credible only when the organiser
journey crosses products without duplicate entry, permissions are explicit,
failures isolate safely, and one support owner can fulfil the whole promise.

## Cross-sell metrics

Track:

- adjacent pain named per completed Competios organiser;
- qualified GameBoard.live, Eventius, or ToGethered introductions per retained
  organiser;
- second product reaching its own first value;
- founder support minutes created by the handoff;
- duplicate-entry or ownership confusion;
- organiser retention and revenue expansion after the second product;
- cross-sell declines because the adjacent product is not ready.

The last measure is healthy. Refusing a premature cross-sell preserves the
credibility needed to sell it later.

## Evidence provenance

This strategy was checked against the backstage organiser GTM research and the
accepted flagship-trio direction on 2026-08-15. Backstage remains the source
for ecosystem status. Before external copy or a demo names an adjacent product,
re-verify its current live journey in its owning repository. The board-game
prospect research identifies stores, recurring tournament calendars, retail
economics, and paid convention flows as the most concrete first-account pool.
