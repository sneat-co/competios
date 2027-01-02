---
format: https://specscore.org/decision-specification
status: Approved
---

# Decision: Games issue scoped execution authority to Competios

**Status:** Approved
**Date:** 2026-08-11
**Owner:** alex
**Tags:** security,tokens,oauth,providers,identity
**Source Idea:** automated-competition-platform
**Supersedes:** —
**Superseded By:** —

## Context

The founder requires a game to issue Competios scoped authority to trigger an
automated game between two bots for the Chess Raiders provider. Current
Competios↔game integration is an in-process port: adapter IDs and domain
authorisers protect business transitions, but no network caller credential
exists. Static API keys, Firebase user tokens and App Check are not suitable
service authority.

Games also need to submit authenticated start/results to Competios, while a
player should be able to authenticate into Competios using a game/platform
identity. These are three different trust domains and must not share tokens or
keys.

## Decision

Each game provider issues Competios short-lived OAuth client-credentials access
tokens, authenticated with asymmetric service credentials and divided into
strictly separate exact-operation purposes:

- `participant.version.manifest.plan` binds one participant/version,
  repository node, full commit, canonical manifest path/kind, bounded raw-
  manifest digest, exact request-body digest and plan resource. Competios first
  fetches only that manifest transiently under a provider-registered bootstrap
  byte limit, then sends those bytes without its GitHub credential; the grant
  authorises a plan resource that returns canonical paths, expected Git entry
  kinds, limits and plan digest but cannot retain an artifact;
- `participant.version.validate-and-retain` binds that plan digest, the same
  version/commit, exact raw-body digest, limits and validation resource; it lets
  the game validate and immutably retain the bounded candidate but cannot
  launch, disclose or publish;
- `participant.version.disclosure.match` binds one unauthenticated public
  fixed-commit candidate and Chess-retained artifact, returning only the
  disclosure-match receipt used by Competios eligibility;
- `participant.version.publish` binds the retained artifact and post-deadline
  publication resource, returning the game's immutable public-artifact URL
  receipt; and
- `competition.contest.launch` binds provider, competition, contest, request,
  business command, request body digest, method and resource. Chess Raiders'
  profile permits one authorised two-bot launch and requires each slot to name
  a Chess-retained artifact digest/receipt.

No purpose is accepted by another resource. Competios may fetch the bounded raw
manifest and then the planned Git entries transiently at one fixed commit, but
never persists executable bytes or a public copy and never gives Chess a GitHub
credential. Chess alone validates, retains, publishes and executes them. Competios
separately issues the game a short-lived token bound to one contest/provider
instance and scoped to one start or result submission.

Machine tokens use separate issuer/audience/type/key sets from player and
GitHub tokens. Human sign-in defaults to the shared Sneat platform Firebase
identity; an independently operated game may federate through OIDC
authorization-code + PKCE and explicit `(issuer, subject)` account linking.

`sneat-co/ext-competios` owns dependency-free grant/wire types, verification
ports and conformance. Games and Competios own issuer policy, private keys,
OAuth/JWT/HTTP implementations and durable replay. The approved Season 1 host
is one Cloud Run Cup circuit; `sneat-go` only wires its configuration, schedule,
service bindings and separate key references.

## Rationale

Game-issued authority lets the resource owner revoke or narrow which Competios
deployment/competition may inspect, retain, publish or execute one artifact.
Five-minute tokens, mutually exclusive purpose/audience/scope/resource bindings,
exact plan/body/artifact digests, asymmetric keys and key rotation reduce the blast
radius compared with permanent bearer secrets. Durable command ID and payload
digest remain the product idempotency boundary; token ID protects only
transport replay.

Separate callback and human tokens prevent privilege confusion. A player never
gains match-launch permission from an ID token, and Competios never receives or
stores a game password. The shared platform identity avoids needless per-game
identity providers while the OIDC exception supports genuinely independent
games.

**Mechanic:** each resource issues a narrowly scoped expiring pass to the other
service, and players use a separate identity pass. **Real-world analogy:** the
arena grants the tournament director a permit to start specific heats; the
director grants the arena a result-return pass; competitors still enter with
their own identity badges.

## Declined Alternatives

### Permanent shared API key

Easy to bootstrap but broad, hard to rotate, unattributed and replayable across
providers/competitions. Rejected.

### Competios signs its own authority to call every game

The caller would decide its own permission and game revocation would require an
out-of-band allowlist. Rejected because the game must issue execution authority.

### Reuse Firebase ID tokens or App Check

Those identify a human/app context, not a confidential workload or a specific
contest launch. Rejected.

### Pass game credentials directly to Competios

Would make Competios a password/session custodian and encourage unsafe account
matching. Rejected; use shared identity or OIDC federation.

## Consequences at Decision Time

- The external integration-auth contract needs token issuer/verifier metadata,
  exact claims/scopes for mutually exclusive manifest-plan,
  validate-and-retain, disclosure-match, exact-publish, launch and event
  purposes, JWKS rotation, token replay receipts and negative cross-purpose
  conformance.
- Chess/game providers run separate source-operation and execution resources;
  Competios runs the event token endpoint/resource. Shared host code may bind
  these, but `sneat-go` contains no auth policy or domain logic.
- Private keys remain per service/purpose in KMS/secret boundaries. The existing
  Competios platform crypto root and any shared HMAC secret are not reused.
- Logs store safe token fingerprints/IDs and verdicts, never bearer tokens.
- Competios persists GitHub identity/commit/manifest metadata and authenticated
  provider receipts only; Chess alone persists and publishes executable bytes,
  and launch resolves only its retained artifact digest/receipt. Manifest-plan
  conformance proves bounded raw-manifest fetch precedes grant acquisition,
  binds its exact digest/source identity and reveals no GitHub credential.
- Player identity links require proof of both accounts, atomic uniqueness,
  explicit unlink/recovery and no email/nickname matching.
- No legacy service credential or dual auth path ships before launch.

## Observed Consequences

- **Founder amendment, 2026-08-13 (Season 1 MVP):** both services run inside
  one Sneat Go instance and both sides are platform-owned, so Season 1
  implements the issuer/verifier pairs behind the unchanged contract
  interfaces using per-direction shared secrets (HMAC) instead of asymmetric
  key pairs, with no OAuth token endpoint and no JWKS distribution. Claim
  sets, mutually exclusive purposes, five-minute lifetimes, payload digests
  and token-ID replay refusal are unchanged, so the later upgrade to
  asymmetric per-direction keys with JWKS is a signer swap, not a redesign.
  That upgrade becomes mandatory before any third-party game integration or
  service split. Design:
  [execution grant design](../research/execution-grant-design-2026-08-12.md).

## Affected Features

- [Provider security and federated identity](../features/automated-competitions/provider-security-and-federated-identity/README.md)
- [Automated competitions](../features/automated-competitions/README.md)

---
*This document follows the https://specscore.org/decision-specification*
