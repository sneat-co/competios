# Photo credits

Every photograph shipped in `landings/public/img/`, with its source, photo-page
URL, photographer and licence.

The pipeline is ToGethered's, applied unchanged
(`togethered/landings/PHOTO_CREDITS.md`):

- Photos come from **Unsplash and Pexels only**. Both licences permit free
  commercial use with no attribution legally required; credits are recorded
  anyway, as good practice and so a licence question can be answered without
  archaeology.
- **Every Unsplash candidate is checked for Unsplash+ (premium) status before
  use.** Unsplash+ assets are paid and are rejected outright.
- Picks come from the vetted shortlist in
  [`spec/research/landing-photo-shortlist-2026-08-14.md`](../spec/research/landing-photo-shortlist-2026-08-14.md);
  each is that scene's **recommended** candidate unless a note below says
  otherwise.

`scripts/photo-credits.mjs` runs on every build and fails it if a page
references an image that is missing from the build or missing a row here.

## Scene bands

| File | Source | Photo page | Photographer | Licence | Unsplash+ checked |
|---|---|---|---|---|---|
| `/img/scenes/board-games-1600.jpg`, `/img/scenes/board-games-800.jpg` | Pexels | https://www.pexels.com/photo/smiling-friends-playing-board-game-on-table-8111365/ | Pavel Danilyuk | Pexels License | n/a (Pexels) |
| `/img/scenes/league-1600.jpg`, `/img/scenes/league-800.jpg` | Unsplash | https://unsplash.com/photos/men-playing-basketball-VE2XViFNOP4 | Markus Spiske | Unsplash License (free) | **Checked — confirmed not Unsplash+** (see note below) |
| `/img/scenes/esports-1600.jpg`, `/img/scenes/esports-800.jpg` | Pexels | https://www.pexels.com/photo/a-group-of-gamers-looking-serious-in-a-tournament-9072212/ | Yan Krukau | Pexels License | n/a (Pexels) |
| `/img/scenes/in-game-1600.jpg`, `/img/scenes/in-game-800.jpg` | Pexels | https://www.pexels.com/photo/group-of-people-playing-online-games-9072205/ | Yan Krukau | Pexels License | n/a (Pexels) |
| `/img/scenes/chess-hall-1600.jpg` | Pexels | https://www.pexels.com/photo/chess-tournament-hall-with-players-gathering-28397728/ | Ruslan Alekso | Pexels License | n/a (Pexels) |

## Moments strip

| File | Source | Photo page | Photographer | Licence | Unsplash+ checked |
|---|---|---|---|---|---|
| `/img/moments/board-games-600.jpg` | Pexels | https://www.pexels.com/photo/friends-playing-uno-cards-and-jenga-9068986/ | Yan Krukau | Pexels License | n/a (Pexels) |
| `/img/moments/soccer-600.jpg` | Pexels | https://www.pexels.com/photo/excited-football-players-celebrating-a-goal-32110586/ | Franco Monsalvo | Pexels License | n/a (Pexels) |
| `/img/moments/chess-600.jpg` | Pexels | https://www.pexels.com/photo/happy-bonding-moment-between-grandmother-and-grandson-after-winning-a-chess-game-indoors-7799571/ | Kampus Production | Pexels License | n/a (Pexels) |
| `/img/moments/esports-600.jpg` | Pexels | https://www.pexels.com/photo/a-group-of-gamers-meeting-together-9072211/ | Yan Krukau | Pexels License | n/a (Pexels) |
| `/img/moments/basketball-600.jpg` | Pexels | https://www.pexels.com/photo/dynamic-basketball-team-victory-celebration-31788943/ | Chris Wade Ntezicimpa | Pexels License | n/a (Pexels) |

**Why two e-sports scenes.** The shortlist places one e-sports scene against
both `/online` and the `/for-games` teaser. Shipping one file in both places put
the same photograph in two adjacent cards of the home's door grid, which reads
as a bug rather than as a theme, so `/for-games` uses that scene's **candidate
C** (verified in the same pass) and `/online` keeps the recommended pick.

## How each entry was verified

Every photo page above was fetched and read before its row was written — no URL,
photographer name or licence here is inferred from a search result.

**The Unsplash entry (`league-*.jpg`), checked two ways.** Its photo page states
*"Free to use under the Unsplash License"*, and its public download endpoint
(`https://unsplash.com/photos/VE2XViFNOP4/download`) returns the
full-resolution asset with no subscription — which an Unsplash+ asset does not
do, since those are paywalled at exactly that endpoint. Recorded as **confirmed
not Unsplash+**. It is a documented real league fixture (Basketball Bundesliga
ProA), which is the register `/seasons` asks for: a league, not a stadium
spectacle.

## Sizes, and why there are two of some

Scene photographs ship at 1600×900 for the full-bleed bands and 800×450 for the
door cards, so a phone loading the home page does not download four 1600px
plates for three thumbnails. Moments ship at 600×450. Every crop was taken at
the source CDN with an explicit landscape width and height, which is the
Unsplash gotcha ToGethered's own credits file documents: a default response can
come back portrait.

## Shortfalls carried over from the shortlist

These are the compromises the sourcing pass found and refused to paper over.
They are copied here rather than left in the research document, so they stay
visible to whoever next touches the imagery.

1. **The club-night scene has no verified "several tables, wide room" shot.**
   The brief asks for a whole club night in one frame; roughly fifteen searches
   across both platforms returned close-ups of hands, single boards, or
   single-table group shots, never a wide room with multiple simultaneous
   tables and visible faces. `board-games-*.jpg` is a single-table shot, used as
   the best honest substitute — the same compromise ToGethered documents for its
   own board-game plates. Open Question 3 on the Feature: a founder call between
   shipping this and funding another sourcing pass.
2. **The moments strip's board-games and chess photos are not literal wins.**
   The strip's brief is the instant of winning. No verifiable photo of people
   celebrating a board-game win with the game in frame was found, and the one
   chess celebration that was verified
   (`moments/chess-600.jpg`) is a warm domestic scene rather than a tournament
   one. Both ship as honest substitutes for joy rather than padding the strip
   with a fabricated credit.
3. **The source mix skews Pexels.** Eight of the nine photographs are Pexels. That was
   not a deliberate exclusion — Pexels simply surfaced stronger, more specific
   matches for these scenes. Flagged in case there is a reason to prefer more
   Unsplash representation.
