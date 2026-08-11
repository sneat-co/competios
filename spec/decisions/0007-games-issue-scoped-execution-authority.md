---
format: https://specscore.md/decision-specification
status: Draft
---

# Decision: Games issue scoped execution authority to Competios

**Status:** Draft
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

Each game provider issues Competios a short-lived OAuth client-credentials
access token, authenticated with asymmetric service credentials and scoped to
that game's exact execution operation: provider, competition, contest, request,
business command, body digest, method and resource. Chess Raiders' launch scope
permits one authorised two-bot launch. A separate game-issued
`participant.version.validate` scope binds private-source validation to one
version/commit/path/digest and cannot launch. Competios separately issues the
game a short-lived token bound to one contest/provider instance and scoped to
one start or result submission.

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
deployment/competition may consume its execution capacity. Five-minute tokens,
exact operation-bound audiences/scopes/digests, asymmetric keys and key
rotation reduce the blast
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
  exact operation claims/scopes, source-validation separation, JWKS rotation,
  token replay receipts and conformance.
- Chess/game providers run an execution token endpoint/resource; Competios runs
  the event token endpoint/resource. Shared host code may bind these, but
  `sneat-go` contains no auth policy or domain logic.
- Private keys remain per service/purpose in KMS/secret boundaries. The existing
  Competios platform crypto root and any shared HMAC secret are not reused.
- Logs store safe token fingerprints/IDs and verdicts, never bearer tokens.
- Player identity links require proof of both accounts, atomic uniqueness,
  explicit unlink/recovery and no email/nickname matching.
- No legacy service credential or dual auth path ships before launch.

## Observed Consequences

None observed yet.

## Affected Features

- [Provider security and federated identity](../features/automated-competitions/provider-security-and-federated-identity/README.md)
- [Automated competitions](../features/automated-competitions/README.md)

---
*This document follows the https://specscore.md/decision-specification*
