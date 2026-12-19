---
format: https://specscore.org/idea-specification
status: Draft
---

# Idea: Competition Integrity and Provenance

**Status:** Draft
**Date:** 2026-08-11
**Owner:** alex
**Promotes To:** —
**Supersedes:** —
**Related Ideas:** extends:automated-competition-platform

## Problem Statement

How might automated competitions prove what source, runtime and inputs produced a result without delaying the first Cup?

## Context

An official automated result is credible only if a visitor can tell which
immutable participant source, game/runtime release, rules, seed and resource
policy produced it. A frozen Git commit alone is insufficient: the executor,
resolved source tree, configuration and transcript may still drift. Conversely,
building a comprehensive anti-cheat, reproducible-build and signed-audit
platform before Season 1 would delay the learning event it is meant to protect.

The current Chess Raiders match history already retains authoritative events,
and Competios already binds trusted adapter/game identities to immutable
results. Neither currently binds a creator bot source digest, executor artifact
digest or deterministic seed to a public result receipt.

## Recommended Direction

Ship a small recorded-provenance envelope with every official execution:
participant-version IDs, repository and full commit identities, canonical
retained source-tree and entrypoint digests, manifest and protocol versions, provider
and game release digests, ruleset, resource policy, deterministic seed,
execution request/receipt IDs, transcript/event-log digest and ordered result.
Competios stores and exposes the generic envelope; the provider supplies and
authenticates the game-specific digest-bound evidence. Detached signed bundles
remain a later integrity layer.

The provider runs retained frozen Starlark with no network or filesystem
capability, bounded source/state/log sizes, a measured step limit, outer
cancellation and separate unprivileged per-bot failure domains sufficient for
hard memory/CPU/PID/wall ceilings. A post-freeze master-seed commitment prevents
commit grinding. Result identity,
request identity and token IDs are replay-protected and append-only. Public copy
calls this **recorded provenance**, not certified reproducibility or SLSA
compliance.

After Season 1, evaluate hosted build attestations, public transparency logs,
stronger network/process isolation, signed result bundles, reproducible build
recipes, suspicious-result analysis and a formal appeals/audit console as a
separate Feature.

## Alternatives Considered

- **Trust only a GitHub URL.** Lost because a branch can move and a URL says
  nothing about the runtime or inputs that produced the result.
- **Require full reproducible builds and supply-chain level certification for
  Season 1.** Lost because the Starlark source is interpreted by a controlled
  host; recorded, verified inputs deliver most MVP integrity at far lower cost.
- **Keep evidence private.** Lost because public source and shareable results
  are acquisition and trust features, while sensitive infrastructure details
  can remain redacted.

## MVP Scope

A developer and spectator can open an official match and verify that its public
result names one frozen source version for each entrant, one runtime/ruleset,
one seed and one immutable transcript digest; a retry cannot create a second
conflicting official fact.

## Not Doing (and Why)

- Comprehensive anti-cheat platform in the Bots Cup MVP — basic sandboxing and provenance ship first

## Key Assumptions to Validate

| Tier | Assumption | How to validate |
|------|------------|-----------------|
| Must-be-true | Canonical source and event-log digests reproduce byte-identically across retried ingestion and execution. | Golden fixtures on stock Go, TinyGo/WASM and the official headless runner. |
| Must-be-true | Hostile Starlark cannot escape its capability surface or stall a worker indefinitely. | Adversarial conformance corpus covering steps, recursion, large state/output, cancellation, panics and worker/process termination. |
| Should-be-true | The envelope is useful to developers without disclosing secrets or privileged fog state. | Threat-model and developer review of redacted public/private projections. |
| Might-be-true | Signed build attestations materially improve Season 2 trust. | Trial artifact attestations and enforced verification on the official judge release after MVP. |


## SpecScore Integration

- **New Features this would create:** a post-MVP integrity/provenance Feature after the Season 1 evidence envelope is measured
- **Existing Features affected:** automated-competitions; Chess Raiders Bots Cup and bot execution limits
- **Dependencies:** immutable participant versions, authenticated provider execution, append-only results and public replay/event evidence

## Open Questions

- Which evidence fields may be public before a match ends without exposing a
  private strategy or security-sensitive runtime detail?
- What hard memory/process isolation is available in the chosen production
  executor, and what measured limit preserves useful bots at acceptable cost?
- Is signed hosted-build provenance worth making a Season 1 launch gate after
  the unsigned recorded-provenance spike, or should it remain a Season 2 gate?

---
*This document follows the https://specscore.org/idea-specification*
