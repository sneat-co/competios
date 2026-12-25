# Offline Tournament Pilot — Organiser Runbook

This runbook walks an authenticated organiser through the full lifecycle of a
**participant-scheduled** offline tournament.  Every step requires:

- `Authorization: Bearer <firebase-id-token>` — organiser's Firebase JWT
- `X-Firebase-AppCheck: <token>` — App Check token
- `Content-Type: application/json` (for POST bodies)

Host: `https://api.sneat.cloud`

---

## 1. Prerequisites

A competition must already exist (pre-configured by an admin bootstrap).
The series slug and edition slug are fixed by the bootstrap:

| Variable | Example |
|---|---|
| `{slug}` | `crcc` |
| `{editionSlug}` | `season-1` |
| `{contestID}` | returned by standings / bracket read |

---

## 2. Enroll a Participant

Adds a display-name-only entrant (no Competios account required).

```
POST /v1/series/{slug}/editions/{editionSlug}/offline/entries
Idempotency-Key: <uuid>

{
  "expectedVersion":   0,
  "entryID":           "entry-alice",
  "displayName":       "Alice",
  "publicDisplayName": true
}
```

**Response 202**

```json
{ "competitionVersion": 1 }
```

Set `publicDisplayName` only if the participant agreed to be named on public
pages. Without it the pages show them as "Contestant N".

Repeat for each participant.  `entryID` must be unique within the competition.

---

## 3. Lock Enrollment → Generate Bracket

Use the existing organiser-operation route:

```
POST /v1/series/{slug}/editions/{editionSlug}/organiser-operations/lock-bracket
Idempotency-Key: <uuid>
If-Match: "v<N>"

{
  "expectedVersion": <N>,
  "selectionHandle":  "<handle from workspace>"
}
```

**Response 200** — bracket is generated; contest IDs are now available via
`GET /v1/public/competitions/{competitionSlug}`.

---

## 4. Request a Match Schedule

```
POST /v1/series/{slug}/editions/{editionSlug}/offline/contests/{contestID}/request-schedule
Idempotency-Key: <uuid>

{
  "expectedVersion": <N>,
  "contestID":       "{contestID}",
  "windowStartsAt":  "2026-09-01T09:00:00Z",
  "windowEndsAt":    "2026-09-01T11:00:00Z",
  "deadlineAt":      "2026-09-01T10:30:00Z"
}
```

**Response 202**

```json
{ "competitionVersion": <N+1> }
```

---

## 5. Confirm the Match Schedule

```
POST /v1/series/{slug}/editions/{editionSlug}/offline/contests/{contestID}/confirm-schedule
Idempotency-Key: <uuid>

{
  "expectedVersion": <N>,
  "contestID":       "{contestID}",
  "startsAt":        "2026-09-01T10:00:00Z"
}
```

**Response 202**

```json
{ "competitionVersion": <N+1> }
```

---

## 6. Enter the Match Result

```
POST /v1/series/{slug}/editions/{editionSlug}/offline/contests/{contestID}/result
Idempotency-Key: <uuid>

{
  "expectedVersion": <N>,
  "contestID":       "{contestID}",
  "resultID":        "result-r1m1",
  "placements": [
    { "entryID": "entry-alice", "rank": 1, "status": "winner" },
    { "entryID": "entry-bob",   "rank": 2, "status": "loser"  }
  ]
}
```

**Response 202**

```json
{ "competitionVersion": <N+1> }
```

For a 1-round knockout this also completes the competition.

---

## 7. Adjudicate (Void / Replay / Forfeit)

Use this to correct a recorded result before standings are final, or to handle
a no-show.

```
POST /v1/series/{slug}/editions/{editionSlug}/offline/contests/{contestID}/adjudication
Idempotency-Key: <uuid>

{
  "expectedVersion":  <N>,
  "adjudicationID":   "adj-r1m1-void",
  "contestID":        "{contestID}",
  "action":           "void",
  "reason":           "Score entry error — will re-enter correct result.",
  "expectedRevision": <current contest revision>
}
```

Valid `action` values: `void`, `replay`, `forfeit`.

For `forfeit` include:

```json
{ "forfeitedEntryID": "entry-bob" }
```

**Response 202**

```json
{ "competitionVersion": <N+1> }
```

---

## 8. Read Standings / Champion

```
GET /v1/public/competitions/{competitionSlug}
```

No auth required.  When `status` is `"completed"` the champion entry is
identified by the `rank: 1` placement in the final contest's result.

---

## Error Reference

| HTTP | Code | Meaning |
|---|---|---|
| 400 | `invalid_request` | Body failed validation (missing field, bad ID format, mismatched contestID) |
| 401 | `unauthorized` | Missing or invalid Firebase token |
| 403 | `forbidden` | App Check failed or organiser not authorised for this series |
| 409 | `conflict` | `expectedVersion` / `expectedRevision` stale — re-read and retry |
| 429 | `rate_limited` | Slow down and retry with back-off |
