---
format: https://specscore.org/feature-specification
status: Draft
---

# Feature: Provider security and federated identity

> [SpecsCore.**Studio**](https://specscore.studio): | [Explore](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/automated-competitions/provider-security-and-federated-identity?op=explore) | [Edit](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/automated-competitions/provider-security-and-federated-identity?op=edit) | [Ask question](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/automated-competitions/provider-security-and-federated-identity?op=ask) | [Request change](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/automated-competitions/provider-security-and-federated-identity?op=request-change) |
**Status:** Draft
**Source Ideas:** automated-competition-platform

## Summary

Authenticate game providers and players with distinct short-lived token protocols, least privilege, replay protection and explicit account linking.

## Problem

The existing game integration is an in-process Go port with trusted adapter
identity and durable command receipts. That proves business idempotency but is
not remote caller authentication. Competios also validates Firebase user
sessions, but a human identity token must never authorise a service to launch a
game, and a game execution token must never sign a player into Competios.

Permanent shared API keys would be broad, difficult to rotate and replayable
across contests. Accepting a game's password or raw proprietary session would
make Competios a credential custodian and fragment one person into unrelated
accounts.

**Mechanic:** games and Competios issue each other short-lived,
audience-and-scope-bound service tokens, while players use a separate shared
platform session or OIDC federation. **Real-world analogy:** a tournament
director carries a one-event venue permit, while each player presents their own
identity credential at registration; neither credential opens the other's
doors.

## Behavior

### Four separate trust domains

Validation rules, keys and token types are mutually exclusive:

1. **game-issued provider access tokens** — mutually exclusive manifest-plan,
   validate-and-retain, disclosure-match, exact-publish and launch purposes let
   Competios ask the game to plan/validate/publish one source artifact or create
   one automated contest;
2. **Competios-issued event access token** — permits that game provider to
   attest an allowed contest start or result;
3. **human platform/OIDC token** — identifies a player to Competios; and
4. **GitHub App installation token** — reads selected source repositories.

No token is accepted in another domain. Firebase App Check and the existing
trusted-client context remain application-integrity/configuration signals, not
service identities. The existing `SNEAT_PLATFORM_CRYPTO_KEY` remains private to
Competios local cursor/identity derivation and is never reused or shared for
inter-service signing.

### Game-issued token lets Competios trigger a bot match

Every automated game provider exposes a registered token issuer and execution
resource. Competios authenticates as a confidential service client with an
asymmetric key (OAuth `private_key_jwt`) and requests a short-lived OAuth
client-credentials access token issued by the game for one complete launch
operation. There is no shared client secret. The game decides which Competios
deployment, competition and exact contest request it authorises.

The game-issued JWT access token has explicit type and pinned algorithm/key and
contains:

- exact `iss`, `sub = svc:competios`, one exact game execution `aud`;
- `iat`, `nbf`, `exp` no more than five minutes later and random `jti`;
- scope `competition.contest.launch` (the Chess Raiders provider profile
  permits exactly a two-bot launch);
- registered game/provider/adapter, competition, contest, execution request,
  business command, canonical request-body SHA-256, HTTP method and resource;
  and
- key ID resolved only through the provider's pinned HTTPS issuer metadata and
  JWKS URI.

Competios sends it as a bearer access token over TLS with the immutable launch
command and idempotency key. The game hashes the exact versioned content type
and raw request bytes before parsing, then validates token type, fixed
algorithm, issuer, audience, time, scope, provider, contest, command, digest,
method/resource and current contest authority. It stores the business command
ID plus exact payload digest: an identical retry returns the original game
receipt; changed payload reuse fails. A token never replaces game-side
eligibility or invariant checks.

The generic scope authorises an N-slot provider request; the Chess Raiders
provider profile additionally enforces exactly two frozen bot versions. A token
valid for Chess Raiders cannot call Bidding Tic-Tac-Toe or another deployment.

### Separate source-plan, validation, disclosure and publication authority

Private source handling never reuses a launch grant. Competios first uses its
GitHub installation to fetch only the raw manifest under the provider-registered
bootstrap byte limit at the selected full commit. It preserves repository node
ID, commit, canonical manifest path, Git
entry kind and exact raw-manifest digest as source identity in request memory,
but never persists, logs or publishes the bytes. It then requests a game-issued
`participant.version.manifest.plan` token bound to deployment,
participant/version, that source identity, raw-manifest digest/limit, exact
request-body digest, method and plan resource. Competios sends only the
transient raw manifest to the game, never its GitHub token. The game returns a
canonical plan: ordered declared paths and expected entry kinds, limits and a
plan digest. Competios then fetches only those exact Git tree entries at the
same full commit, retaining their kinds and raw bytes in request memory only.

Competios requests a separate `participant.version.validate-and-retain` token
bound to the plan digest, exact tree entries, expected metadata, raw-body
digest, limits, method and validation resource. It passes the bounded candidate
over TLS and never passes the GitHub installation token. Chess Raiders alone
validates and stores encrypted digest-keyed immutable artifact bytes, returning
an authenticated artifact receipt/digest. A validate-and-retain token cannot
launch, publish or disclose, and a launch token cannot plan, ingest or retain
source.

For public disclosure, Competios obtains a clean unauthenticated fixed-commit
candidate and uses a separate `participant.version.disclosure.match` token;
Chess returns only a digest-bound disclosure-match receipt. After the deadline,
an exact `participant.version.publish` token bound to that retained artifact and
publication resource lets Chess publish the immutable public artifact URL and
return its receipt. Competios stores only GitHub metadata, provider receipts and
the URL/receipt—not executable bytes or a public copy. Cross-purpose,
cross-version, changed-plan/body, over-limit and digest-mismatch calls fail
before compilation or persistence.

### Competios-issued start/result token

The game authenticates as its registered confidential client and obtains a
separate short-lived Competios access token. Its exact audience is the
Competios contest-event resource and its scope is either
`competition.contest.started` or `competition.contest.result.submit`. It binds
the provider/adapter, competition, exact contest, execution request/launch
command, provider instance, event family, durable event command, exact body
digest, method and resource. The token cannot be swapped to another contest in
the same competition.

Competios validates the transport token before invoking the existing start or
result sink. The sink then reauthorises the stored game binding and frozen
participant-version slots and preserves
current business behavior: same durable command and body replay the original
acknowledgement; a different body conflicts. Transport `jti` protects a token
use, while durable command ID protects the product operation. If a delivery
token expires after an unknown outcome, the game obtains a new token and retries
the same command/body; it never invents another event identity.

### Replay, cancellation and key rotation

Each resource stores `(issuer, jti)` through expiry plus at most 30 seconds of
clock skew. Duplicate token use may return only the already recorded idempotent
outcome; the same `jti` with another operation or body is rejected. Durable
command receipts outlive token receipts according to competition retention.

Cancelling a contest closes its executable state immediately; an unexpired
token cannot revive it. Key compromise disables the affected `kid`. Issuers
publish the new public key before using it and retain old public verification
keys for maximum token lifetime plus skew. Verifiers refresh once for an
unknown `kid` and never follow token-supplied `jku` or `x5u` URLs.

Private signing keys live in the service's deployment secret/KMS boundary and
are distinct by issuer and purpose. Logs contain token fingerprint, issuer,
audience, `jti`, scope, command and verdict—never a bearer token, Firebase ID
token, GitHub token or private key.

### Player authentication and account linking

The default is one Sneat platform identity. Chess Raiders already converts a
verified game/portal login into a Firebase custom-token session, and Competios
already verifies the resulting Firebase ID token. A player signed into a game
therefore arrives at Competios with the same canonical platform user subject;
competition authorisation is still checked independently.

An independently operated game may act as an OpenID Connect provider. Competios
uses authorization-code flow with PKCE S256, exact registered redirect URI,
high-entropy `state` and one-time `nonce`. It verifies discovery/allowlisted
issuer, signature/JWKS, exact Competios audience, authorised party where
applicable, time and nonce. Implicit and resource-owner-password flows are
forbidden; Competios never receives a game password.

Federated identity is keyed by immutable `(issuer, subject)`, never email,
nickname or mutable game handle. Linking requires a fresh authenticated
Competios account plus fresh proof of the game identity and atomic uniqueness.
An identity already linked elsewhere fails closed; there is no silent merge.
Unlinking requires recent authentication, preserves at least one recovery
method, revokes dependent sessions as configured and appends an audit fact.

### Greenfield delivery boundary

`sneat-co/ext-competios` owns dependency-free grant/wire types, verification
ports and conformance only. Each game remains issuer and policy authority for
execution/validation grants; Competios remains issuer and policy authority for
event grants. Their service repositories use vetted OAuth/JWT libraries and own
keys/HTTP adapters. The host only binds issuer registries, keys, resources and
adapters. Do not reuse the existing `sneat-core-modules/auth/token4auth` JWT
helper: it does not verify with an admissible key and logs raw tokens. Current
in-process fakes and the Chess adapter must pass the same token-aware external
conformance suite.

Because there are no users or deployed records, replace provisional caller
authentication directly. No legacy static service key, dual authentication
mode or account migration ships.

## Acceptance Criteria

### AC: game-token-authorises-one-provider

**Given** Chess Raiders issues Competios a five-minute token scoped to its
registered execution resource and competition<br>
**When** Competios requests the exact authorised two-bot contest<br>
**Then** Chess validates token and business payload, creates one immutable game
receipt and returns the same receipt on an identical retry.

### AC: scope-audience-and-state-fail-closed

**Given** an otherwise valid token with a wrong audience, provider, scope,
competition, contest, command, body digest, method/resource, expiry, key, token
type or a contest cancelled after issuance<br>
**When** it is presented to a game execution endpoint<br>
**Then** no game or durable launch receipt is created and the typed rejection
identifies no private contestant facts.

### AC: callback-token-and-business-replay-are-distinct

**Given** a game retries one start/result command after its transport token
expires<br>
**When** it obtains a new token and sends the identical durable command/body<br>
**Then** Competios replays the original acknowledgement; reusing either token
ID or command ID with another body fails without a second lifecycle/result fact.

### AC: source-validation-authority-is-separate

**Given** private source at a selected repository version<br>
**When** Competios transiently fetches only the bounded raw manifest at the full
commit, obtains a manifest-plan grant bound to its source identity/digest/limit,
sends those bytes to Chess, fetches exactly the returned planned entries/kinds,
then requests validation and retention<br>
**Then** only the named bounded participant/version/commit/manifest/plan/body
facts reach Chess, Chess alone retains the artifact, Competios stores no source/
log/public copy and Chess receives no GitHub credential; launch-token,
cross-version, changed-manifest/plan/body and over-limit attempts fail before
compilation.

### AC: disclosure-and-publication-never-create-a-competios-source-copy

**Given** a Chess-retained frozen artifact and the owner later exposes the fixed
repository commit publicly<br>
**When** Competios sends an unauthenticated candidate under the disclosure-match
grant and later requests exact post-deadline publication<br>
**Then** Chess returns the disclosure-match receipt and immutable public-artifact
URL receipt, Competios derives eligibility/links from those receipts only, and
no Competios executable-byte retention, public mirror or live-ref launch exists.

### AC: event-token-cannot-cross-contests

**Given** two running contests in one competition and a valid start/result
token for the first<br>
**When** its token or body is swapped to the second contest, another provider
instance, event family, command, method or resource<br>
**Then** Competios rejects it before the sink; a fresh token may retry only the
same first-contest command/body and returns its idempotent acknowledgement.

### AC: signing-key-rotation

**Given** an issuer publishes a new key before switching and an old valid token
remains in flight<br>
**When** verifiers see both key IDs and later the old key retires after its
maximum lifetime<br>
**Then** both valid tokens pass during overlap, unknown/disabled keys fail, and
no verifier fetches a token-controlled key URL.

### AC: shared-game-sign-in

**Given** a player authenticates through Chess Raiders into the shared Sneat
platform identity<br>
**When** they follow `Submit to Competios` and sign in at form submission<br>
**Then** Competios receives the canonical platform subject, resumes the browser
draft and creates no second account or game-password record.

### AC: independent-game-oidc-link

**Given** an approved independent game issuer and a Competios account<br>
**When** authorization-code plus PKCE succeeds and the user confirms linking<br>
**Then** exactly one `(issuer, subject)` link exists; nonce/state replay,
audience mismatch, mutable-email matching and linking an already-owned identity
all fail closed.

### AC: token-families-never-cross

**Given** a valid human, GitHub, game-execution or Competios-event token<br>
**When** it is sent to any other token family's endpoint<br>
**Then** explicit type/audience/issuer validation rejects it and logs only a
safe fingerprint and verdict.

## Open Questions

- Which independent games, if any, need direct OIDC federation for launch? The
  default shared Sneat platform identity requires no per-game identity provider.

---
*This document follows the https://specscore.org/feature-specification*
