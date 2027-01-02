---
format: https://specscore.org/decision-specification
status: Approved
---
# Decision: Public Navigation Is Origin Neutral

**Status:** Approved
**Date:** 2026-08-05
**Owner:** alex
**Tags:** navigation,public-contract,hosting
**Source Idea:** crcc-tournament-series
**Supersedes:** —
**Superseded By:** —

## Context

Competios public surfaces render under the DNS origin `competios.com`.
`Competios.com` is the same case-insensitive DNS origin; its capitalisation is
display copy, not a host migration or architecture boundary. Bot, Mini App and
web contracts still need stable navigation without baking any configured
origin into domain projections, command receipts or persisted notifications.
A hostname also cannot prove that a Series, Event, Tournament or association
is official.

## Decision

Competios domain and client contracts carry only validated typed route targets.
The host or surface renderer maps those targets to its currently configured
origin. Hostnames never convey resource identity, visibility or authority.

## Rationale

Typed targets keep Series, Event, exact Tournament, qualifier, Entry-roster,
pairing, battle and history navigation explicit and bounded while excluding
arbitrary URLs and internal identifiers. A Tournament target resolves through
its immutable Competition mapping; it never substitutes an Edition ID. The same
projection remains valid through a real configured-origin change, and every
rendering surface can apply its own canonical-origin and deep-link policy
without changing competition truth.

Authority remains with Competios and its trusted Space/link providers. Route
slugs and rendered origins are presentation values and must still pass the
resource's current visibility and authorization checks.

## Declined Alternatives

### Persist absolute competios.com URLs

Rejected because a hostname migration would invalidate durable receipts,
notifications and bot callbacks, and because accepting arbitrary URLs creates
an off-origin navigation and data-exfiltration boundary.

### Treat a configured origin as authority

Rejected because DNS/routing configuration is not proof of official
association, ownership, visibility or viewer permission.

## Consequences at Decision Time

Public and personal projections use a closed navigation-kind enum, validated
slugs and bounded opaque launch references. Host composition owns configured
origin selection; display copy may use `Competios.com`, but that casing does not
identify another DNS origin or trigger a cutover. Tests reject arbitrary
schemes, hosts and internal-looking IDs. A host renderer is required before a
typed target becomes a clickable URL.
Current Edition-shaped navigation is pre-Event-cutover wire/storage only; the
provider-first migration reissues it as Event/Tournament targets and retains old
public paths only as visibility-preserving aliases.

## Observed Consequences

None observed yet.

## Affected Features

- tournament-series-and-creator-programme
- event-and-tournament-model

---
*This document follows the https://specscore.org/decision-specification*
