---
format: https://specscore.md/decision-specification
status: In Review
---
# Decision: Public Navigation Is Origin Neutral

**Status:** In Review
**Date:** 2026-08-05
**Owner:** alex
**Tags:** navigation,public-contract,hosting
**Source Idea:** crcc-tournament-series
**Supersedes:** —
**Superseded By:** —

## Context

Competios public surfaces currently render under `competios.com`, while the
dedicated product is expected to move to Competios.com. Bot, Mini App and web
contracts need stable navigation without baking the current hostname into
domain projections, command receipts or persisted notifications. A hostname
also cannot prove that a Series, Event, Tournament or association is official.

## Decision

Competios domain and client contracts carry only validated typed route targets.
The host or surface renderer maps those targets to its currently configured
origin. Hostnames never convey resource identity, visibility or authority.

## Rationale

Typed targets keep Series, Event, exact Tournament, qualifier, Entry-roster,
pairing, battle and history navigation explicit and bounded while excluding
arbitrary URLs and internal identifiers. A Tournament target resolves through
its immutable Competition mapping; it never substitutes an Edition ID. The same
projection remains valid through an origin cutover, and every rendering surface
can apply its own canonical-origin and deep-link policy without changing
competition truth.

Authority remains with Competios and its trusted Space/link providers. Route
slugs and rendered origins are presentation values and must still pass the
resource's current visibility and authorization checks.

## Declined Alternatives

### Persist absolute competios.com URLs

Rejected because a hostname migration would invalidate durable receipts,
notifications and bot callbacks, and because accepting arbitrary URLs creates
an off-origin navigation and data-exfiltration boundary.

### Treat the new hostname as authority

Rejected because DNS/routing configuration is not proof of official
association, ownership, visibility or viewer permission.

## Consequences at Decision Time

Public and personal projections use a closed navigation-kind enum, validated
slugs and bounded opaque launch references. Host composition owns origin
selection: `competios.com` today and Competios.com only after its dedicated
cutover. Tests reject arbitrary schemes, hosts and internal-looking IDs. A
host renderer is required before a typed target becomes a clickable URL.
Current Edition-shaped navigation is pre-Event-cutover wire/storage only; the
provider-first migration reissues it as Event/Tournament targets and retains old
public paths only as visibility-preserving aliases.

## Observed Consequences

None observed yet.

## Affected Features

- tournament-series-and-creator-programme
- event-and-tournament-model

---
*This document follows the https://specscore.md/decision-specification*
