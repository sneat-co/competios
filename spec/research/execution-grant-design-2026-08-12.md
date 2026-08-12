# Research: execution grant issuer and verifier design

**Date:** 2026-08-12

**Scope:** how to implement the operation-grant issuer and verifier pairs that
`production.New` and `facade4chess.NewChessExecutionProvider` require — the
last hard blocker on the Competios host composition. Reads
[Decision 0007](../decisions/0007-games-issue-scoped-execution-authority.md)
as governing, and the shipped `contract4competios` grant types as the fixed
contract. Companion to
[the host-binding research](competios-host-binding-2026-08-12.md).

---

## 1. Scope correction: seven purposes, two pairs

The host-binding proposal described "four grant issuer/verifier
implementations". That undercounts the surface and misstates one direction.
The contract defines **seven mutually exclusive grant purposes**, and Decision
0007 assigns them to **two issuing services**:

| Purpose | Scope | Issued by | Presented to | Authorises |
|---|---|---|---|---|
| `manifest-closure-plan` | `participant.version.manifest.plan` | Chess Raiders | Chess Raiders | Competios sends bounded raw manifest bytes, receives canonical paths/kinds/limits/plan digest; cannot retain |
| `candidate-closure-validate-retain` | `participant.version.validate-and-retain` | Chess Raiders | Chess Raiders | Chess validates and immutably retains the bounded candidate; cannot launch, disclose or publish |
| `artifact-disclosure-verify` | `participant.version.disclosure.match` | Chess Raiders | Chess Raiders | one unauthenticated public fixed-commit candidate matched against the retained artifact; returns a disclosure receipt only |
| `artifact-publish` | `participant.version.publish` | Chess Raiders | Chess Raiders | post-deadline publication of the retained artifact; returns the immutable public URL receipt |
| `contest-launch` | `competition.contest.launch` | Chess Raiders | Chess Raiders | exactly one authorised two-bot launch, each slot naming a Chess-retained artifact digest/receipt |
| `contest-started-event` | `competition.contest.started` | Competios | Competios | the game reports one contest start |
| `contest-result-event` | `competition.contest.result.submit` | Competios | Competios | the game submits one contest result |

The direction matters and the earlier summary had it backwards for launch.
Decision 0007 is explicit — its declined alternative "Competios signs its own
authority to call every game" was **rejected because the game must issue
execution authority**. Chess Raiders is the resource owner: it grants Competios
narrow, revocable permission to inspect, retain, publish and execute *its*
artifacts. Competios reciprocally issues the game a token scoped to one start
or one result submission.

So each service needs **its own issuer and its own verifier** — it verifies the
tokens it issued when they come back on its own resources:

- **Chess Raiders pair** covers the five source/launch purposes. This is what
  `ExecutionCompositionConfig.LaunchIssuer`/`LaunchVerifier` bind, both handed
  to `facade4chess.NewChessExecutionProvider`.
- **Competios pair** covers the two event purposes, bound as
  `ExecutionCompositionConfig.EventIssuer`/`EventVerifier`.

Four Go implementations, seven purposes, two trust directions.

## 2. What the contract already gives us

Most of the security-critical logic is already shipped in `ext-competios` and
must not be re-implemented:

- `ValidateOperationGrant` enforces **per-purpose field presence and absence**.
  Each purpose has an exact required set and an exact forbidden set — a
  manifest-plan grant carrying any execution binding is invalid, a launch grant
  carrying source fields is invalid, and so on. Cross-purpose confusion is
  rejected by the contract, not by our implementations.
- `validGrantPurposeScope` binds each purpose to exactly one scope, so a grant
  cannot claim one purpose with another's scope.
- `GrantTokenTypeAccessJWT = "at+jwt"` fixes the token type to the RFC 9068
  OAuth access-token JWT profile. **The encoding decision is already made.**
- `OperationRouteBinding` pins issuer, subject, audience, scope, purpose,
  provider, adapter, content type, transport digest, method and resource —
  deliberately excluding token ID and timestamps, "so a fresh short-lived token
  can retry the same durable command after an unknown outcome". That is the
  idempotent-retry design, already expressed.
- Grants bind `TypedPayloadDigest` and `RawTransportDigest` (both SHA-256), so
  a token authorises exactly one payload, not a class of requests.

Our implementations therefore own only: claim assembly, signing, key selection
and rotation, parsing, signature verification, time-window checks, replay
receipts, and mapping failures to the contract's stable errors.

## 3. Token shape

One `at+jwt` per grant, claims mapped one-to-one from `OperationGrant`:
registered claims `iss`/`sub`/`aud`/`jti`/`iat`/`nbf`/`exp` from the
correspondingly named fields, `scope` from `Scope`, and the remaining
business bindings as namespaced private claims. `KeyID` travels in the JOSE
header `kid`. Lifetime is **five minutes**, per Decision 0007.

Signing is asymmetric: **Ed25519** unless a compatibility need forces
ECDSA P-256. Ed25519 gives small keys and signatures, has no
nonce-reuse failure mode, and is well supported in Go's standard library.

Verification order matters and must fail closed at the first failure: parse
header → resolve `kid` to a **currently trusted** key for that direction →
verify signature → check `typ` is `at+jwt` → check `iss`/`aud` against the
expected route binding → check the time window → decode claims into
`OperationGrant` → run `ValidateOperationGrant` → compare the route binding
and payload digests against the request actually received. A token valid in
isolation but bound to a different payload must be refused.

## 4. Keys

Per Decision 0007: separate issuer, audience, type and key sets from player
and GitHub tokens; private keys per service and purpose within KMS or secret
boundaries; **the Competios platform crypto root is not reused**, and neither
is any shared HMAC secret.

Recommended minimum: **two key pairs**, one per issuing direction
(Chess-issued, Competios-issued). Per-purpose keys are permitted by the
decision but buy little here — purpose separation is already enforced
cryptographically-adjacent by the contract's validation and by the `purpose`
claim being inside the signed payload — while multiplying rotation work by
five. Recommend per-direction keys with the purpose bound in-token.

Delivery follows the existing pattern exactly: GitHub Actions secret → synced
to Secret Manager in `sneat-eur3-1` by `deploy-cloudrun.yml` → bound to the
revision via `--set-secrets` → read from the environment at composition. New
secret names, never reusing `SNEAT_PLATFORM_CRYPTO_KEY`.

Rotation: each verifier trusts a **set** of keys by `kid`, not a single key,
so a new key can be published as trusted before it is used for signing and an
old key can stop signing before it stops being trusted. With five-minute
tokens, an overlap window of one hour is generous.

## 5. Replay

Decision 0007 draws the line precisely: "Durable command ID and payload digest
remain the product idempotency boundary; token ID protects only transport
replay." So the token layer must **not** try to make operations idempotent —
that is the domain's job, and `OperationRouteBinding` deliberately omits token
ID so a retry may carry a fresh token for the same command.

The token layer records consumed `jti` values with their expiry and refuses a
second presentation of the same `jti`. Retention only needs to exceed the
token lifetime; a small durable store keyed by `jti` with a five-minute-plus
TTL is sufficient. A rejected replay must be distinguishable in logs from an
expired token, because they mean different things operationally.

Logs store token fingerprints, `jti`, `kid` and verdicts — **never bearer
tokens**, per the decision.

## 6. The open tension the founder should settle

Decision 0007 (2026-08-11) specifies "short-lived **OAuth client-credentials**
access tokens" with "**JWKS rotation**" — that is, a token endpoint each
service calls to obtain a token, and a published key set each verifier fetches.
The founder's 2026-08-12 approval of the host-binding proposal chose an
"in-process asymmetric-key implementation for Season 1, deferring any
cross-service OAuth/JWKS design", on the grounds that Chess and Competios run
in one Cloud Run container today.

These are reconcilable but not identical, and the difference should be
explicit rather than assumed:

- **Preserved either way**: asymmetric signing, the `at+jwt` profile, exact
  claim sets, five-minute lifetimes, per-direction keys, purpose separation,
  payload-digest binding, `jti` replay refusal, safe logging.
- **Deferred by the in-process route**: the OAuth token *endpoint* (a service
  asks for a token over HTTP instead of calling an issuer interface directly)
  and *JWKS distribution* (a verifier fetches public keys from a published
  URL instead of holding configured trusted keys).

The recommendation is to build the issuer and verifier **behind the contract's
interfaces with no HTTP assumptions**, so the in-process wiring is a
composition choice rather than a design constraint. Adding a token endpoint
and a JWKS document later then becomes new transport in front of unchanged
issuance and verification logic — no claim, key or purpose rework. On that
basis the two decisions agree, and Decision 0007 needs only a recorded note
that Season 1 ships the in-process binding.

**This should be confirmed rather than assumed**, because Decision 0007 is a
recorded founder decision and shipping something narrower than it describes
without saying so is exactly the drift the decision log exists to prevent.

## 7. Work breakdown

| Item | Repo | Notes |
|---|---|---|
| Shared JWT claim mapping, signing, verification, key-set and `jti` store | undecided — see open questions | The logic is identical in both directions; only keys, issuer/audience and permitted purposes differ |
| Chess-side issuer + verifier (five purposes) | `chessraiders` | Wired into `facade4chess.NewChessExecutionProvider` |
| Competios-side issuer + verifier (two purposes) | `competios` | Wired into `production.New` |
| Negative cross-purpose conformance | `ext-competios` | Decision 0007 requires it; the contract already has the validation to test against, and a deliberately failing implementation must prove the suite can fail |
| Key provisioning and rotation runbook | `sneat-go` workflow + GCP | New Secret Manager entries, same sync pattern |

## 8. Open questions

- Does the shared JWT/key/replay machinery live in `ext-competios` beside the
  contract (one implementation, both directions, conformance-tested once), or
  is it written twice so the contract stays dependency-free? The contract
  currently promises to be "dependency-free grant/wire types, verification
  ports and conformance", which argues for a separate shared module rather
  than folding a JWT dependency into it.
- Ed25519 or ECDSA P-256 — any external verifier or compliance constraint that
  forces the latter?
- Where does the `jti` replay store live for each direction, and does it need
  to survive a revision restart (recommended yes, in the same durable store as
  the rest of that service's state)?
- Confirm the Decision 0007 reconciliation in section 6.
