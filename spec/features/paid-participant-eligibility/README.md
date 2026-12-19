---
format: https://specscore.org/feature-specification
status: Draft
---

# Feature: Paid participant eligibility

> [SpecsCore.**Studio**](https://specscore.studio): | [Explore](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/paid-participant-eligibility?op=explore) | [Edit](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/paid-participant-eligibility?op=edit) | [Ask question](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/paid-participant-eligibility?op=ask) | [Request change](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/paid-participant-eligibility?op=request-change) |
**Status:** Draft
**Source Ideas:** —

## Summary

Allow approved competitions to require expiring paid-participant verification and direct service fees without converting payments into Gold or prize value.

## Problem

Some organisers want payment friction to discourage bots and disposable
accounts and some competitions charge a platform service fee. Payment is only a
weak participation signal, not proof of a unique human, and must not be confused
with Gold, entry stakes or redistributed prizes.

## Behavior

An approved competition eligibility template may require an active
`paid-participant` verification. Verification is account-level, reusable,
expiring and revocable. It records method, provider reference, creation time,
expiry, status and revocation/refund reason. It is described as paid participant
verification, never proof of humanity.

Competition service fees are independent from verification. A competition may
require neither, either or both. Both are platform revenue and never create
Gold, enter a prize pool or affect game ranking. Payment and verification facts
also never qualify an external subject, contribute community validation
evidence, influence marketplace rank or create a promotional placement.

Inside Telegram, digital verification and competition services are sold only
for Telegram Stars (`XTR`). A standalone web product may offer card payment
where provider rules and legal review permit it; the bot or Mini App must not
route around Telegram's digital-services payment policy.

Paid and prize-bearing competitions are disabled by jurisdiction feature flags
until legal review approves each market. They initially require an 18+
attestation. The attestation is not verified age; the policy can later require a
stronger age-assurance provider.

Eligibility is checked before invoicing and again before enrolment lock.
Successful payment alone never enrols a participant. Refunds, disputes,
chargebacks, account compromise or policy changes may revoke verification.

## Dependencies

- competitions

## Acceptance Criteria

1. A competition requiring paid verification rejects an entrant whose
   verification is absent, expired or revoked.
2. A valid verification can satisfy multiple competitions until expiry unless a
   competition requires a stronger method.
3. Competition service-fee payment and verification payment are distinct,
   idempotent orders and never credit `COIN` or `GOLD`.
4. Telegram flows accept `XTR` only for these digital services and persist the
   successful Telegram payment reference before granting eligibility.
5. Card payment is unavailable inside the bot and Mini App.
6. Paid/prize competitions remain unavailable in jurisdictions without an
   approved policy and require the configured age declaration.
7. A refunded or disputed verification can be revoked without rewriting its
   payment history.
8. Payment-provider fakes and real adapters run one shared conformance suite.
9. Paid eligibility and service-payment facts cannot satisfy community
   validation, influence game/market rank or create promotional placement
   evidence.

## Open Questions

None at this time. The initial verification duration is an approved policy value
rather than a hardcoded lifetime grant.

---
*This document follows the https://specscore.org/feature-specification*
