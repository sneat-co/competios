---
format: https://specscore.org/decision-specification
status: Approved
---

# Decision: Venue content management requires member, not owner

**Status:** Approved
**Date:** 2026-08-19
**Owner:** alex
**Tags:** spaces,roles,security,architecture
**Source Idea:** —
**Supersedes:** —
**Superseded By:** —

## Context

Competios must decide who may create Events (and, by the same gate, add
Tournaments and Competitions) for a venue Space. The prior implementation
(`ManagedEventOwnerSpaceDirectory.ListEventOwnerSpaces`) required the caller
to hold `owner` or `admin` on the Space before it would even be listed as an
Event-owning Space — and `CreateEvent` trusts only Spaces on that list, so the
filter is the actual authorization gate for event creation, not merely a
listing convenience. In practice `admin` is never granted by
`facade4spaceus.CreateSpace` (a Space creator receives `member`, `creator`,
`owner`, `contributor` — never `admin`), so the filter was really `owner`
alone: only the one person who created or was later promoted on a Space could
manage its content.

## Decision

Content management on a venue Space — creating and editing Events,
Tournaments and Competitions — requires only the `member` role. `owner` is
reserved for membership changes (adding/removing members) and other critical
settings; it is not required for day-to-day content work. This is a
deliberately simple two-tier role model per the founder's ruling of
2026-08-19:

> "So, I don't want overcomplicated for now roles system. Any employee of
> venue is member and any member can manage venue content. The only privilege
> for owner is to ability to add/remove members and change some critical
> settings."

`ManagedEventOwnerSpaceDirectory.ListEventOwnerSpaces` now requests
`[]string{const4contactus.SpaceMemberRoleMember}` from
`ListActiveOrdinarySpacesForRoles` instead of `[owner, admin]`. The Competios
module filter (`contract4competios.ExtensionID`) is unchanged — this decision
is about the role dimension only. Because a Space creator also holds `member`
(alongside `creator`/`owner`/`contributor`), this is a strict widening: nobody
who could create Events before loses that ability.

As with the prior filter, the module and role constants stay hard-coded in
server code. Neither is ever accepted from an HTTP request — a caller cannot
widen or narrow the role filter that gates their own listing.

Per [0001](0001-tournament-series-is-a-space-reference.md), a tournament
series is itself an ordinary Space with the `competios` module enabled, so
this rule applies identically to Series content management: `member` is
sufficient there too, and `owner` is reserved the same way.

## Rationale

A venue's staff are its Space members — that is what "any employee of venue
is member" means operationally. Requiring `owner` for content management
would force every venue to funnel event/tournament/competition creation and
edits through a single promoted person (or through ad hoc `admin` grants that
nothing in the codebase currently issues), which does not match how venues
actually operate and does not match the founder's explicit instruction to
keep the role system simple: two tiers, not a bespoke content-permissions
matrix.

## Declined Alternatives

### Keep the `[owner, admin]` filter

Rejected. It already effectively required `owner` alone, since nothing grants
`admin` by default. That model does not reflect "any employee can manage
content" and would keep forcing content work through one promoted person per
venue.

### Introduce a dedicated content-management role or permission

Rejected per the founder's explicit ruling against an "overcomplicated ...
roles system." A third tier (or a fine-grained permission bit) is unnecessary
complexity while the two-tier member/owner model covers the actual
requirement.

### Grant `admin` broadly to venue staff instead of relying on `member`

Rejected. It still requires an explicit per-person elevation step for every
employee, which is exactly the friction the founder ruled out — plain
membership (already granted to every employee) is sufficient.

## Consequences at Decision Time

- Any caller holding `member` on a Competios-enabled venue Space can list it
  via `EventOwnerSpaces` and create/edit Events, Tournaments and Competitions
  against it. `owner` is no longer required for content management.
- No regression for existing owners/creators: `facade4spaceus.CreateSpace`
  grants a creator `member` alongside `creator`/`owner`/`contributor`, so
  every caller who could create Events under the old filter still can.
- **Stated precondition / risk to protect going forward:** this decision is
  only safe while `member` on a *venue* Space means "employee." If a
  non-employee — a player, customer, or other participant — is ever granted
  `member` on a venue Space, they would inherit full content-management
  rights over that venue by this same rule. This is not a hypothetical:
  `invitus/facade4invitus/claim_personal_invite.go` grants exactly the
  `member` role to anyone claiming a personal invite today. Player/customer
  participation in venue-hosted Events must therefore continue to be modelled
  **without** granting the participant `member` (or any role) on the venue's
  own Space — e.g. via Entries, registrations, or a separate
  participant-scoped record — never via a personal-invite claim onto the
  venue Space itself. Any future feature that would add venue-Space
  membership for participants must revisit this decision first.
- Adding a member to a venue Space is now equivalent to granting them
  content-management rights over that venue; membership-granting flows
  (invites, onboarding) for venue Spaces should be reviewed against that
  fact.

## Observed Consequences

None observed yet.

## Affected Features

- [Event and Tournament model](../features/event-and-tournament-model/README.md)
- [Tournament series and creator programme](../features/tournament-series-and-creator-programme/README.md)

---
*This document follows the https://specscore.org/decision-specification*
