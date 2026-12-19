---
format: https://specscore.org/plan-specification
status: Draft
---
# Plan: Provider security and federated identity

**Status:** Draft
**Source Feature:** automated-competitions/provider-security-and-federated-identity
**Date:** 2026-08-11
**Owner:** alex
**Supersedes:** —
**Parent:** automated-competitions-mvp

## Summary

Deliver mutually exclusive game-issued manifest-plan, validate-and-retain,
disclosure-match, exact-publish and launch boundaries, plus Competios-event,
human-identity and GitHub token boundaries, including exact operation binding,
rotation/replay and shared-platform/OIDC account linking.

## End-to-end journey

| Stage | Action or null action | Observable good result | Isolation proof |
|---|---|---|---|
| No authority | No executable/validation command exists. | No token is issued and neither service is called. | Issuer/client observation count is zero. |
| Fetch manifest and plan | Competios fetches only a bounded raw manifest at one full commit, preserves its source identity/kind/digest transiently, then obtains `participant.version.manifest.plan` and sends those bytes to Chess. | Chess receives no GitHub credential, returns only canonical paths/kinds/limits/plan digest, and neither service persists source bytes. | Fixed-commit/raw-manifest digest and limit mutations, Git-kind substitution, credential-leak trap and persistence-spy negatives. |
| Validate and retain | Competios transiently fetches exactly the planned entries/kinds and presents `participant.version.validate-and-retain`. | Chess alone retains one digest-keyed artifact and returns its receipt; changed manifest/plan/body, extra/missing entry, wrong kind and another scope fail before retention. | Cross-purpose/source-identity/plan/body/size matrix plus Competios no-copy persistence spy. |
| Match disclosure | Competios fetches an unauthenticated public fixed-commit candidate and presents `participant.version.disclosure.match`. | Chess returns a digest-bound match/non-match receipt; Competios derives eligibility without retaining or mirroring bytes. | Privileged-token trap, candidate mutation and no-copy projection/cache assertions. |
| Publish exact artifact | After the deadline Competios presents `participant.version.publish` for the retained artifact. | Chess returns its immutable public-artifact URL receipt; Competios stores the receipt/link only and cannot publish another artifact. | Deadline/artifact/resource/cross-purpose negatives plus public-byte digest read-back. |
| Launch | Competios requests one game-issued token for one contest body. | One provider receipt is created/replayed; another contest/provider/body fails before execution. | Raw-body digest and cross-contest conformance. |
| Return events | The game obtains one Competios token for one start/result. | The stored provider instance/slots are reauthorised and one acknowledgement converges after safe retry. | Token-ID versus command-ID replay and cancellation race tests. |
| Sign in/link | A player uses shared identity or an approved game OIDC issuer at submit. | The draft resumes under one canonical subject/link; no password, email merge or duplicate account exists. | PKCE/state/nonce/link uniqueness browser and service tests. |
| Rotate/recover | A key changes or a response is lost. | Overlap tokens validate, disabled keys fail, a fresh token retries the same command, and no token family crosses. | Clock/unknown-key/replay/token-confusion vectors. |

## Approach

Publish the dependency-free grant semantics/conformance in `ext-competios`
first. Implement Competios clients/issuer/verifiers with separate key registries,
then human federation. Keep OAuth/JWT/HTTP adapters in service repos and policy
in the resource owner; `sneat-go` only binds configuration. Exercise every good
implementation beside a deliberately unsafe one before protected APIs rely on
it. Greenfield means one auth path per purpose, no static-key fallback.

## Tasks

### Task 1: Freeze exact grant and threat-model vectors

**Id:** task-1
**Verifies:** automated-competitions/provider-security-and-federated-identity#ac:scope-audience-and-state-fail-closed, automated-competitions/provider-security-and-federated-identity#ac:token-families-never-cross
**Depends-On:** —
**Status:** planning

Adopt the external contract's issuer/subject/audience/type/scope/key/time/token,
provider/contest/command/body/method/resource and source-version bindings. Freeze
raw-byte hashing, clock skew, OAuth client authentication, safe errors/logs and
cross-family negative fixtures before choosing handlers or persistence.

### Task 2: Acquire game source-operation and launch authority

**Id:** task-2
**Verifies:** automated-competitions/provider-security-and-federated-identity#ac:game-token-authorises-one-provider, automated-competitions/provider-security-and-federated-identity#ac:scope-audience-and-state-fail-closed, automated-competitions/provider-security-and-federated-identity#ac:source-validation-authority-is-separate, automated-competitions/provider-security-and-federated-identity#ac:disclosure-and-publication-never-create-a-competios-source-copy
**Depends-On:** 1
**Status:** planning

Implement the Competios confidential-client/token cache for game-issued
manifest-plan, validate-and-retain, disclosure-match, exact-publish and launch
purposes using asymmetric client authentication. Fetch only the raw manifest
under the provider-registered bootstrap limit before requesting
`participant.version.manifest.plan`; bind its fixed-commit source identity,
entry kind, digest, limit and request body, and never forward a GitHub
credential. Bind every later plan/body/artifact fact to its exact operation,
persist replay-safe token fingerprints only, and prove Competios neither stores
a source/public copy nor launches from a live GitHub ref.

### Task 3: Issue and verify exact Competios event tokens

**Id:** task-3
**Verifies:** automated-competitions/provider-security-and-federated-identity#ac:callback-token-and-business-replay-are-distinct, automated-competitions/provider-security-and-federated-identity#ac:event-token-cannot-cross-contests
**Depends-On:** 1
**Status:** planning

Implement Competios confidential-client registration, event token issuance and
verification for one provider instance/start or result. Verify the raw body,
then reauthorise stored contest/slots before the existing sink. Preserve durable
same-command acknowledgement across a fresh token after unknown outcome.

### Task 4: Implement replay storage, cancellation and key rotation

**Id:** task-4
**Verifies:** automated-competitions/provider-security-and-federated-identity#ac:signing-key-rotation, automated-competitions/provider-security-and-federated-identity#ac:token-families-never-cross
**Depends-On:** 2, 3
**Status:** planning

Add issuer registries, pinned metadata/JWKS, overlap/disable/unknown-key refresh,
token-ID receipts through expiry/skew and cancellation state checks. Store keys
in deployment secret/KMS boundaries and audit fingerprints/verdicts only. A bad
verifier following token URLs or accepting an algorithm/type mismatch must fail
the shared suite.

### Task 5: Deliver shared identity and independent-game OIDC linking

**Id:** task-5
**Verifies:** automated-competitions/provider-security-and-federated-identity#ac:shared-game-sign-in, automated-competitions/provider-security-and-federated-identity#ac:independent-game-oidc-link
**Depends-On:** 1
**Status:** planning

Keep the shared Sneat platform Firebase subject as default. For approved
independent games, implement authorization-code + PKCE S256, state/nonce,
allowlisted issuer/JWKS/audience/authorised-party validation and atomic
`(issuer, subject)` linking/unlink recovery. Never accept game passwords or
merge by email/nickname; preserve the form draft through redirect.

### Task 6: Run adversarial conformance and the cross-service journey

**Id:** task-6
**Verifies:** automated-competitions/provider-security-and-federated-identity#ac:game-token-authorises-one-provider, automated-competitions/provider-security-and-federated-identity#ac:scope-audience-and-state-fail-closed, automated-competitions/provider-security-and-federated-identity#ac:callback-token-and-business-replay-are-distinct, automated-competitions/provider-security-and-federated-identity#ac:source-validation-authority-is-separate, automated-competitions/provider-security-and-federated-identity#ac:disclosure-and-publication-never-create-a-competios-source-copy, automated-competitions/provider-security-and-federated-identity#ac:event-token-cannot-cross-contests, automated-competitions/provider-security-and-federated-identity#ac:signing-key-rotation, automated-competitions/provider-security-and-federated-identity#ac:shared-game-sign-in, automated-competitions/provider-security-and-federated-identity#ac:independent-game-oidc-link, automated-competitions/provider-security-and-federated-identity#ac:token-families-never-cross
**Depends-On:** 4, 5
**Status:** planning

Run Chess, fake-provider and real Competios adapters through wrong issuer/
audience/type/scope/purpose/contest/body, cross-family, expiry, rotation overlap,
unknown outcome and cancellation cases. Walk bounded fixed-commit raw-manifest
fetch → manifest-plan → exact planned-entry/kind fetch → validate-and-retain →
disclosure-match → exact-publish and assert no bearer/private source reaches
logs, public projections or caches, Chess receives no GitHub credential, and
Chess alone stores/publishes the executable closure.

### Task 7: Publish trust requirements and accept host binding

**Id:** task-7
**Verifies:** automated-competitions/provider-security-and-federated-identity#ac:signing-key-rotation, automated-competitions/provider-security-and-federated-identity#ac:token-families-never-cross
**Depends-On:** 6
**Status:** planning

Publish the owning services' issuer/client/resource/purpose/key-reference
manifest and released verification/issuance implementations. Accept the Sneat
Go child's receipt that it bound those exact references with separate
validation/launch purposes; this task authors no host file. Rehearse rotation/
disable and live safe probes, alert on auth verdict/replay anomalies and prove
every old static/trusted-context service-auth path is absent. Land provider-
first and clean every WB branch/worktree after remote receipt.

## Open Questions

No plan-local questions. Direct-game OIDC need remains in the source Feature.

---
*This document follows the https://specscore.org/plan-specification*
