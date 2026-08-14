---
format: https://specscore.md/feature-specification
status: Approved
---

# Feature: Landing waitlist capture

> [SpecScore.**Studio**](https://specscore.studio): | [Explore](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/landing-waitlist-capture?op=explore) | [Edit](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/landing-waitlist-capture?op=edit) | [Ask question](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/landing-waitlist-capture?op=ask) | [Request change](https://specscore.studio/app/github.com/sneat-co/competios/spec/features/landing-waitlist-capture?op=request-change) |
**Status:** Approved
**Source Ideas:** —
**Grade:** B

## Summary

The Worker route that receives the landing site's waitlist form, its abuse controls, and its honest responses.

## Problem

Competios has no self-service competition creation — competitions are
admin-bootstrapped, confirmed by PR #39's own limitation note and by
`docs/runbooks/offline-tournament-pilot.md` §1. The landing site therefore
cannot invite a visitor to start one, and instead asks them to be contacted
(`landing-pages-and-copy`, `REQ: no-self-service-cta`). Something has to
receive that.

The receiving end is the constrained part, and it is why this is its own
Feature rather than a paragraph in a copy Feature. It is the only runtime code
on the marketing surface, the only new infrastructure binding, and the only
security surface — and it lands in a Worker whose route inventory
`landing-site-foundation` enumerated exhaustively and now guards with a
build-time reserved-prefix check. A route added carelessly here re-opens the
namespace that Feature took four review rounds to close.

Three constraints shape every decision below:

- **The Worker's method guard rejects non-GET before landing routing runs.**
  `web/src/worker.ts:559` returns `405` for any method other than `GET`/`HEAD`
  on every path that has not already been matched by `/assets/*` (`:545`),
  `/api/v1/public/client-config` (`:553`) or `/api/*` (`:558`). A `POST` to any
  landing-side path is rejected before it reaches `handlePublic`.
- **No client-side JavaScript.** `landing-site-foundation` commits the landing
  to shipping none, so the form must be a native HTML `POST` and the response
  must be a navigation, not a fetch.
- **No datastore.** The founder's decision is email only — no CRM, no database.

## Behavior

### The route

#### REQ: route-placement

The endpoint is `POST /api/v1/public/waitlist`, handled **inside the Worker**
and matched immediately alongside `/api/v1/public/client-config` — that is,
after `/assets/*` and before both the `/api/*` proxy (`worker.ts:558`) and the
method guard (`worker.ts:559`).

That placement is chosen deliberately, and each alternative is rejected for a
concrete reason:

| Alternative | Why not |
|---|---|
| A single-segment path such as `/waitlist` | It lands in the namespace `landing-site-foundation`'s `REQ: single-segment-routing` governs — rule 2 would 308 it to `/en/waitlist`, and it would need a `manifest.sections` exemption. |
| Any path reaching the method guard | `POST` returns `405` before any handler runs. |
| A path under `/api/` matched after `:558` | It is forwarded to `COMPETIOS_API` and never handled locally. |

Because the path sits under the already-reserved `/api/` prefix, it introduces
**no new entry** to the landing's single-segment namespace and requires no
change to the route manifest, the reserved-prefix derivation, or any
foundation requirement.

#### REQ: method-and-shape

The route accepts `POST` with `application/x-www-form-urlencoded` — what a
native HTML form sends. `GET` and `HEAD` on the path return `405` with an
`allow: POST` header, matching the shape the neighbouring `client-config`
route already uses for its own method rejection.

Every response is a complete HTML document, because the browser is navigating,
not fetching. Responses are `private, no-store` and carry the Worker's existing
`SECURITY_HEADERS` unchanged.

#### REQ: csp-permits-the-post-unchanged

The submission works under the Worker's **existing, unmodified** policy: the
shipped header at `web/src/worker.ts:45` sets `form-action 'self'`, which
permits a same-origin form POST and forbids a cross-origin one. `form-action`
is a navigation directive with no `default-src` fallback, so `default-src
'none'` never blocked it.

Two facts this Feature records so they are not mis-implemented:

- **The form's target must be same-origin.** `form-action 'self'` is the
  load-bearing directive; a future "tightening" that drops it breaks the
  waitlist.
- **The shipped CSP is longer than the short form quoted in sibling
  Features.** It also allows Google reCAPTCHA in `script-src`, Firebase
  endpoints in `connect-src`, Firebase/Google origins in `frame-src`, plus
  `img-src`, `base-uri`, `form-action` and `frame-ancestors`. "Unchanged" means
  the literal shipped header — narrowing it to the short form would break App
  Check and Firebase sign-in on the application routes.

### Delivery

#### REQ: single-notification-email

A submission that passes the controls sends exactly one email, to
`alex@sneat.co`, carrying the submitted address, the optional free-text line if
present, and the submission time.

Delivery uses a Cloudflare **`send_email` binding pinned to a single
destination**, declared in `web/wrangler.jsonc`:

```jsonc
"send_email": [
  { "name": "WAITLIST_EMAIL", "destination_address": "alex@sneat.co" }
]
```

`destination_address` makes the binding structurally incapable of emailing
anyone else — the spam-relay concern is closed by configuration, not by code
that could regress.

**Prerequisites that are zone configuration, not code**, and must be done
before the AC can pass:

1. Email Routing enabled on the `competios.com` zone, which also provides the
   sender address the message is sent *from*.
2. `alex@sneat.co` verified as a destination address in the Cloudflare account.
   It sits on a different zone from `competios.com`; that is fine for a
   destination, which only needs account-level verification.

Sending to a verified destination address is **free on all plans**, including
with only Email Routing configured — so this path adds no per-email cost and
needs no sending-domain DNS records. Set `remote: true` on the binding if the
implementer wants `wrangler dev` to exercise real delivery.

**The visitor receives no automated reply.** An endpoint that emails arbitrary
strangers on request is a spam relay, and a confirmation message is not worth
that exposure.

#### REQ: no-persistence

No submitted address is written to any datastore, KV namespace, D1 database or
log line. The email is the record. A submission that cannot be emailed is not
recorded anywhere, which is exactly why the response must say so
(`REQ: honest-terminal-responses`).

### Abuse resistance

#### REQ: abuse-controls

Two controls, both stateless from the page's perspective:

1. **A honeypot field** that is present in the markup, hidden from humans by
   the stylesheet, and must arrive empty.
2. **Per-IP rate limiting** via a Cloudflare Workers Rate Limiting binding
   declared in `web/wrangler.jsonc`, so no counter has to be stored by this
   Feature and `REQ: no-persistence` holds. Note the binding counts
   **per-colo**, not globally — a threshold set as if it were global will be
   effectively looser than intended, which is the safe direction here.

   The starting policy is **deliberately generous**: 5 submissions per IP per
   hour. Because `REQ: rejection-is-indistinguishable` makes a false positive
   invisible to the visitor and silent to us, a tight limit would lose real
   leads with no signal anywhere. Tighten only in response to observed abuse.

**A minimum elapsed-time check is deliberately not used.** With no JavaScript
and no datastore it would require the render time to be carried in the form —
plaintext, which is trivially forged and therefore theatre, or HMAC-signed,
which needs a secret binding whose cost exceeds its value for a waitlist. The
honeypot and the rate limit are what this Feature ships.

No CAPTCHA and no third-party script is used. Note that the reason is **not**
CSP: the shipped policy already allows Google reCAPTCHA. The reason is the
landing's no-JavaScript commitment and the founder's preference to avoid a
third-party dependency on a marketing form.

#### REQ: rejection-is-indistinguishable

A submission rejected by the honeypot or the rate limit returns the **same**
terminal response as an accepted one, so probing cannot map the controls.

This is safe only because of `REQ: honest-terminal-responses`: the shared
response is worded to be true whether or not an email was sent. A false
positive — an autofilled hidden field, a shared corporate egress IP — must
never leave a visitor believing they are on a list they are not on.

### Honesty

#### REQ: honest-terminal-responses

Every terminal response, in every branch, names `alex@sneat.co` as the way to
reach a human, and none claims that a record was created.

The accepted-branch wording is chosen to be **literally true even when the
submission was quietly rejected** — it promises nothing the site cannot
deliver, and it hands every visitor a working path regardless of which branch
they landed in. "We'll be in touch" is specifically avoided for that reason.

| Branch | Response |
|---|---|
| Accepted, email sent | "Thanks. If you don't hear from us within a few days, email alex@sneat.co directly." |
| Rejected by a control | The same wording, so probing learns nothing. A visitor wrongly rejected still has a working path to a human. |
| Email binding absent, or delivery failed | States plainly that the message was **not** sent, and asks the visitor to email `alex@sneat.co` directly. Never a confirmation. |

The first two branches share wording; the third must not. A delivery failure is
a state the site knows about and the visitor can act on, so hiding it would be
a lie of a different kind from the deliberate ambiguity above.

#### REQ: consent-and-minimal-collection

The form collects an email address and, optionally, one free-text line. Nothing
else — no name, no company, no tracking field. Adjacent to the address field it
states what the address is used for and that it is not shared. `/privacy`
names the waitlist as a purpose and states the retention position.

## Architecture

| Unit | Does | Depends on |
|---|---|---|
| Waitlist handler in `web/src/worker.ts` | Matches `POST /api/v1/public/waitlist` beside `client-config`; validates; sends; renders the terminal document | Email binding, Rate Limiting binding |
| `web/wrangler.jsonc` | Declares the Email Sending binding and the Rate Limiting binding | — |
| Waitlist form markup | Rendered by `landing-pages-and-copy`; posts here | the pages Feature |

Request order is unchanged from `landing-site-foundation`'s contract. This
Feature inserts one matcher beside an existing one in the same position; it
does not reorder any step, touch the single-segment rules, or alter the alias
catch-all.

## Data flow

1. The visitor submits the form; the browser performs a same-origin `POST`
   navigation.
2. The Worker matches the path before the proxy and before the method guard.
3. It checks the honeypot, then the rate limit.
4. It sends one email to `alex@sneat.co`.
5. It returns a complete HTML document per `REQ: honest-terminal-responses`.

## Error handling and failure modes

| Failure | Behaviour |
|---|---|
| Email binding not configured | Terminal document states the message was not sent and gives the address. No confirmation. |
| Email send errors | Same as above. |
| Honeypot filled | No email; response identical to acceptance. |
| Rate limit exceeded | No email; response identical to acceptance. |
| Malformed body or missing address | `400` with a document explaining what was missing, and the fallback address. |
| Trailing-slash form of the path | The match is exact, so `/api/v1/public/waitlist/` falls through to the `/api/*` proxy at `worker.ts:558` and returns an upstream error rather than a local one. The trailing-slash 308 at `:560` sits after the `/api/` branches, so it cannot help. `client-config` has the identical exposure today, so this is house-consistent — the form's action must be the exact path. |
| `GET`/`HEAD` on the path | `405` with `allow: POST`. |

## Testing strategy

Worker request-pipeline tests, alongside the existing `web/test/worker.test.ts`
suite:

- `POST` to the path reaches the handler and is **not** `405`ed by the method
  guard, and `api.alias()` is never called for it.
- `GET` on the path returns `405` with `allow: POST`.
- Happy path dispatches exactly one email to `alex@sneat.co` and no reply to
  the visitor.
- Honeypot filled → no email, response byte-identical to the accepted branch.
- Rate limit exceeded → no email, response byte-identical to the accepted
  branch.
- Binding absent → the not-sent document, not a confirmation.
- No submitted address appears in any log line or storage call.

## Rehearse Integration

No Rehearse stubs. The repository has no Rehearse harness, and every AC below
is discharged by the Worker tests named above. Recorded deliberately.

## Not doing / out of scope

- Storing submissions, or forwarding them to a CRM or mailing-list provider.
- An automated reply to the visitor.
- A CAPTCHA, any third-party script, or any change to the CSP.
- Any change to the landing's routing, the route manifest or the
  reserved-prefix derivation — this route needs none.
- Double opt-in, unsubscribe handling, or marketing email of any kind.

## Dependencies

- `landing-site-foundation` — the Worker's request order and header behaviour
  this route sits inside.
- `landing-pages-and-copy` — renders the form that posts here.

**These two Features reference each other; the ordering is not a cycle.** This
route ships **first** and is independently testable, because every AC except
the two markup-facing ones is exercised by direct HTTP. The form markup is
wired second, in the pages Feature, and that is where
`AC: submission-works-without-javascript` and
`AC: collection-is-minimal-and-declared` are actually discharged. A planner
sequencing from the graph should read the edge to `landing-pages-and-copy` as
"verified alongside", not "blocked by".

## Acceptance Criteria

### AC: post-reaches-the-handler

**Given** the Worker is deployed
**When** a `POST` with `application/x-www-form-urlencoded` is sent to
`/api/v1/public/waitlist`
**Then** the waitlist handler processes it — the response is not `405`, it is
not proxied to `COMPETIOS_API`, and `api.alias()` is never called.

**When** `GET` or `HEAD` is sent to that path
**Then** the response is `405` with an `allow: POST` header.

*Verifies REQ: route-placement, REQ: method-and-shape.*

### AC: landing-namespace-untouched

**Given** this Feature is implemented
**When** the route manifest, the reserved-prefix derivation and the
single-segment rules are compared against `landing-site-foundation`
**Then** none has changed, and no new single-segment path is claimed.

*Verifies REQ: route-placement.*

### AC: submission-works-without-javascript

**Given** a browser with JavaScript disabled
**When** the waitlist form is submitted
**Then** the navigation completes and a complete HTML document is returned.

**When** the response headers are inspected
**Then** they carry the Worker's shipped `SECURITY_HEADERS` byte-for-byte,
including `form-action 'self'` and the reCAPTCHA, Firebase and `img-src`
directives, with no directive removed or narrowed.

*Verifies REQ: csp-permits-the-post-unchanged.*

### AC: exactly-one-email-to-the-founder

**Given** a submission passing every control
**When** it is processed
**Then** exactly one email is sent to `alex@sneat.co` carrying the address, the
optional line and the submission time, and no email is sent to the visitor.

*Verifies REQ: single-notification-email.*

### AC: nothing-is-persisted

**Given** any submission, accepted or rejected
**When** storage calls and log output are inspected
**Then** the submitted address appears in neither.

*Verifies REQ: no-persistence.*

### AC: controls-reject-quietly

**Given** a submission with the honeypot field non-empty
**When** it is processed
**Then** no email is sent and the response is byte-identical to the accepted
branch.

**Given** a submission exceeding the per-IP rate limit
**When** it is processed
**Then** no email is sent and the response is again byte-identical to the
accepted branch.

*Verifies REQ: abuse-controls, REQ: rejection-is-indistinguishable.*

### AC: every-response-reaches-a-human

**Given** any terminal response — accepted, quietly rejected, failed or
malformed
**When** the returned document is read
**Then** it names `alex@sneat.co` as a way to reach a human.

**Given** the email binding is absent or delivery fails
**When** a valid submission is processed
**Then** the document states plainly that the message was not sent, and no
confirmation wording appears.

*Verifies REQ: honest-terminal-responses.*

### AC: collection-is-minimal-and-declared

**Given** the rendered form
**When** its fields are enumerated
**Then** it collects an email address and at most one optional free-text line,
plus the hidden honeypot, and nothing else.

**When** the page around it is read
**Then** text adjacent to the address field states the purpose and that the
address is not shared, and `/privacy` names the waitlist as a purpose with a
retention position.

*Verifies REQ: consent-and-minimal-collection.*

## Open Questions

1. Retention for waitlist emails. They land in a mailbox, so the position is a
   sentence in `/privacy` rather than a mechanism, but it needs a founder line.
2. Whether the optional free-text line ships at launch. It qualifies leads
   usefully and costs one field; it also collects more than the minimum.
3. Whether 5 submissions per IP per hour is the right starting limit. It is
   committed in `REQ: abuse-controls` so implementation is not blocked, but it
   is a guess — and because rejections are invisible, nothing will tell us if
   it is wrong. A founder view is worth having before launch.

---
*This document follows the https://specscore.md/feature-specification*
