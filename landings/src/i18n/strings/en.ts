/**
 * The single English source for every translatable string on the landing.
 *
 * This object is the contract: its key set defines what "translated" means,
 * the strictness gate measures overlays against it, and a key missing from an
 * overlay renders the English value here. Nothing structural lives in this
 * file — slugs, routes, ordering and image references are in
 * `src/site/structure.ts` and are shared by every locale.
 *
 * ─────────────────────────────────────────────────────────────────────────
 * CLAIM DISCIPLINE — read before editing a sentence.
 *
 * Every product claim below traces to a row in
 * `spec/research/landing-copy-reconciliation-2026-08-14.md`, and its treatment
 * is fixed by that row's verdict (`REQ: claims-traceable-to-shipped`):
 *
 *   shipped     may be stated as a present capability
 *   partial     may be stated, with its caveat in the same sentence or the next
 *   not built   omitted, or explicitly forward-looking — never present tense
 *   unverified  policy or intent only, never a working mechanism
 *
 * Two rules fall out of that and are easy to break by accident:
 *
 *   1. **The primary CTA creates a competition.** Organiser self-service
 *      creation is live at `/events/new`. Header and hero CTAs use
 *      "Create competition" (or an equivalent) and resolve there
 *      (`REQ: create-competition-cta`). Participant registration for a
 *      *published* Event stays at `/events/…/register` via the catalogue.
 *   2. **The organiser subscription is a commercial policy, not an automated
 *      billing claim.** No checkout, renewal, billing or metering code exists
 *      for Venue subscriptions. Founding access is agreed with a person and
 *      paid by manual invoice (`REQ: organiser-pricing-is-honest`).
 *
 * When code makes a claim true, the sentence here and the reconciliation row
 * change in the same commit, so the document never drifts from what is
 * published.
 * ─────────────────────────────────────────────────────────────────────────
 */
export const en = {
  /** The site's own one-liner, in this page's language. */
  siteDescription: 'Pairings, standings and progression for competitions of any size.',

  chrome: {
    tagline: 'Competitions, stages, standings and brackets — for any game, in any room.',
    owner: 'Competios.com',
    ecosystemLabel: 'Sneat Co.',
    cta: 'Create competition',
    ctaShort: 'Create',
    nav: {
      home: 'Home',
      seasons: 'Seasons',
      oneNight: 'One night',
      online: 'Online',
      pricing: 'Pricing',
      howItWorks: 'How it works',
      about: 'About',
      techStack: 'Tech stack',
      faq: 'Questions',
      privacy: 'Privacy',
      terms: 'Terms',
      forGames: 'For games',
      competitions: 'Competitions',
      tournamentFormats: 'Tournament formats',
      games: 'Games',
    },
    footerGroups: {
      product: 'Product',
      explore: 'Explore',
      about: 'About',
    },
    a11y: {
      skipToContent: 'Skip to content',
      brandHome: 'Competios.com home',
      primaryNav: 'Primary',
      langSwitcher: 'Change language',
    },
  },

  /** Shared blocks that appear on more than one page. */
  common: {
    /** Organiser create is the primary path; email remains for assisted help. */
    waitlist: {
      eyebrow: 'The way in',
      heading: 'Create your competition.',
      lede: 'Name the event, add a tournament, set the entry offer, then publish when you are ready.',
      body: 'Participants register on the public event page once you publish. Prefer a hand-held first night? Email us with the date, format and likely entrant count.',
      contactHeading: 'Start on Competios',
      contactBody: 'The create form is the organiser front door. Published events still list Register for entrants at /events.',
      registerCta: 'Create competition',
      registerNote: 'Opens the Competios create form on this site.',
      emailCta: 'Email about organising',
      emailNote: 'Use your normal email account. You are not added to a mailing list or automated sales sequence.',
    },

    /** The capabilities the reconciliation found shipped and unclaimed. */
    strengths: {
      eyebrow: 'Already true',
      heading: 'Four things the engine does that a spreadsheet cannot.',
      lede: 'None of these are roadmap items. They are in the shipped organiser loop today, and they are the reason a competition survives contact with a real evening.',
      immutableTitle: 'Results are immutable, and corrections are recorded acts',
      immutableBody:
        'A wrong result is not edited away. It is voided, replayed or forfeited — an adjudication with a reason attached, kept beside the original. A mistake is fixable and stays visible.',
      idempotentTitle: 'Retries are idempotency-key safe',
      idempotentBody:
        'Every organiser write carries an idempotency key, so a phone that loses signal halfway through submitting a score cannot double-record it.',
      fencedTitle: 'Concurrent organiser writes are version-fenced',
      fencedBody:
        'Every write states the version it expected. Two co-organisers working at once cannot silently overwrite each other — the stale write is rejected rather than quietly winning.',
      publicTitle: 'The public page needs no account',
      publicBody:
        'Fixtures, standings, entrants and the champion open on a link anyone can follow. No app, no sign-up, no login wall for the people who only want to know who won.',
    },
  },

  home: {
    title: 'Competios — run the competition, we will run the bracket',
    description:
      'Pairings, standings, progression and disputes, handled by a real competition engine. Create a competition on Competios, then publish when the offers are ready.',
    eyebrow: 'For competition organisers',
    headingLead: 'Run the competition.',
    headingRest: 'We will run the ',
    headingAccent: 'bracket',
    lede: 'Pairings, standings, progression and disputes — handled by the engine instead of by a spreadsheet and a group chat.',
    ledeCaveat:
      'Create the event yourself on Competios, or email us if you want a hand with the first night. Participants register on the public event page after you publish.',
    ctaPrimary: 'Create competition',
    ctaSecondary: 'How a season runs',
    note: 'A commercial board-game venue is €9/month or €99/year for unlimited supported events with up to 100 participants in each event. Enquiries are open now; paid subscriptions begin only after the production dress rehearsal and written-order, legal and support readiness checks pass.',

    /** The sample broadsheet artifact beside the hero. */
    sample: {
      title: 'Thursday Night Cup',
      meta: '8 PLAYERS · KNOCKOUT · ROUND 2 OF 3',
      quarters: 'Quarters',
      semis: 'Semis',
      final: 'Final',
      finalState: 'Scheduled · 21:15',
      byeState: 'Bye · recorded',
      finalLabel: 'Final',
      decidedLabel: 'Just decided',
      playingLabel: 'Playing now',
      winnerPlaceholder: 'winner of SF2',
      byePlaceholder: 'bye',
      champLabel: 'Last month',
      champName: 'Ines O.',
      caption:
        'A sample bracket, not a live one. It is the shape a competition’s public page takes: every fixture, every result, and a bye that was recorded rather than invented.',
      reactionOne: 'Kate beat the top seed',
      reactionTwo: 'The bye is recorded, not invented',
    },

    doors: {
      eyebrow: 'Four shapes, one engine',
      heading: 'Which one are you running?',
      lede: 'The first three use the same model underneath — competition, stage, contest, enrolment, standings. Only the pace and the room change. The fourth is the one we are building next, and it is marked as such.',
      seasonsTitle: 'A season',
      seasonsBody:
        'Leagues and multi-day cups. One round-robin runs end to end today, with a table that recalculates itself; seasons across weeks are what we are building next.',
      seasonsGo: 'How a season runs',
      oneNightTitle: 'One night',
      oneNightBody:
        'A club night, a pub league, a school tournament. The bracket pairs itself, you type in results, and somebody is champion by closing time.',
      oneNightGo: 'How a night runs',
      onlineTitle: 'Online',
      onlineBody:
        'Players who never meet in a room. The organiser records each result and the bracket advances itself the moment the last one lands.',
      onlineGo: 'How online runs',
      forGamesTag: 'In development',
      forGamesTitle: 'Inside your game',
      forGamesBody:
        'Tournaments and leaderboards run by Competios inside your own game. Nothing of this is built yet — we are designing it with one studio first, in the open.',
      forGamesGo: 'What we are building',
      forGamesImageAlt: 'A row of players at a lit tournament stage, monitors facing away, under a GAME TIME banner.',
    },

    seasonBand: {
      eyebrow: 'A season',
      heading: 'Weeks of fixtures. One table that is always right.',
      lede: 'This is where a competition stops being an evening and becomes a commitment — and where a spreadsheet finally breaks. What runs today is one round-robin, end to end.',
      stepOne: 'We set the competition up with you and lock the entrant list.',
      stepTwo: 'The whole round-robin generates at once, with byes recorded honestly rather than invented.',
      stepThree:
        'Enter a score and the points table recalculates itself — played, wins, draws, losses, points, tie-broken head to head.',
      stepFour: 'Move a single match’s time when life happens; completed results are what count, not the calendar.',
      note: 'Seasons spanning weeks, promotion, home-and-away fixtures and playoff qualification are in development. No season entity exists in the product today.',
      imageAlt: 'A league basketball match in a packed hall, a player rising to the basket.',
    },

    oneNightBand: {
      eyebrow: 'One night',
      heading: 'Done by closing time.',
      lede: 'Nobody wants to run a tournament off a group chat and a napkin. Tell us who is playing, the bracket pairs itself, and the sheet keeps score from there.',
      stepOne: 'Round one pairs itself from the entrant list — knockout with honest byes, or a round-robin.',
      stepTwo: 'Type each result in as it happens; the next round pairs itself and the standings update.',
      stepThree: 'A no-show or a scoring mistake is voided, replayed or forfeited — a recorded act with a reason, never a quiet edit.',
      stepFour: 'The last result completes the competition, and the champion appears on the public page.',
      note: 'Each of those steps is an authenticated API call today — there is no organiser screen yet, which is why we run the first one alongside you.',
      imageAlt: 'Friends around a table mid board game, one of them celebrating a turn.',
    },

    onlineBand: {
      eyebrow: 'Online',
      heading: 'Players who never meet in a room.',
      lede: 'Set a match time once, record what happened, and let the bracket advance itself. Everybody reads the same page afterwards.',
      stepOne: 'The organiser sets each match’s time, and can move it later.',
      stepTwo: 'The organiser adds every player by name; public sign-up links are not built yet.',
      stepThree: 'Results are recorded after each match is played — nothing is captured from gameplay automatically.',
      stepFour: 'Enter the result and the bracket advances itself, with disputes going to adjudication and staying on the record.',
      note: 'Match times are stored precisely, but the public page currently shows one clock to every visitor: there is no per-viewer time-zone conversion yet.',
      imageAlt: 'A row of players at computers in a tournament room, headsets on, mid-match.',
    },

    gameboardBand: {
      eyebrow: 'Live-game companion',
      heading: 'The tournament lives here. The live game can live on GameBoard.live.',
      lede: 'Competios owns entrants, fixtures, progression, adjudication and standings. When one contest needs a live score, clock or spectator screen, GameBoard.live is the natural companion.',
      competitionTitle: 'Competios owns the competition',
      competitionBody: 'It decides who plays, records the accepted outcome, advances the bracket and keeps the public tournament record.',
      liveGameTitle: 'GameBoard.live owns the live game',
      liveGameBody: 'It focuses on the clock, score and game-day display. Its strongest live surface today is basketball, with separate over-the-board chess clock and PGN tools.',
      boundary:
        'The two products do not exchange results automatically today. We are showing the product boundary and direction, not claiming an integration that has not shipped.',
      cta: 'Explore GameBoard.live',
      imageAlt: 'A basketball team celebrating after a live-scored game.',
    },

    proof: {
      eyebrow: 'Where we actually are',
      heading: 'One pilot, run in the open.',
      lede: 'The offline organiser loop is built, tested and in production: enrolment, pairing, results, standings and adjudication. What it does not have yet is a screen — the pilot runs through the API with us beside the organiser.',
      body: 'The Chess Raiders Creators Cup is the series we are building next, and we are building it in public. It is not running yet, it is not taking applications yet, and this page will not say otherwise until it is.',
      cta: 'Be one of the first organisers',
      imageAlt: 'A tournament hall filled with chess boards and players between rounds.',
    },

    moments: {
      eyebrow: 'Why anybody bothers',
      heading: 'Somebody has to win. That is the whole point.',
      boardGamesAlt: 'Friends laughing around a table covered in board-game pieces.',
      soccerAlt: 'Footballers celebrating a goal together on the pitch.',
      chessAlt: 'A grandmother and grandson celebrating after a chess game at home.',
      esportsAlt: 'Players high-fiving at their desks after winning a match.',
      basketballAlt: 'A basketball team celebrating a win on an outdoor court.',
    },

    pricingTeaser: {
      eyebrow: 'Pricing',
      heading: 'One low subscription for every weekly event.',
      lede: 'A board-game store, café or venue pays €9/month or €99/year, then runs unlimited supported events with up to 100 participants in each one. Qualifying schools, nonprofits and genuine hobby groups keep a bounded free path. Spectators never pay to read the public result.',
      policyNote:
        'This is a founding subscription policy, not automated billing. Enquiries are open; paid subscriptions begin only after the production dress rehearsal and written-order, legal and support readiness checks pass. Until checkout exists, access and invoices are handled with a person.',
      link: 'See what each offer includes',
    },
  },

  seasons: {
    title: 'A season — leagues and multi-day cups on Competios',
    description:
      'One round-robin runs end to end today: fixtures, results, a table that recalculates itself, recorded adjudication and a public page. Seasons across weeks are in development.',
    crumb: 'A season',
    eyebrow: 'A season',
    heading: 'One league. One table. Always right.',
    lede: 'A league is not a long tournament — it is a commitment. Results arrive out of order, two teams finish level on points, and somebody has to know what that means. What Competios runs today is one round-robin, end to end.',
    ctaPrimary: 'Create competition',
    ctaSecondary: 'See organiser pricing',

    table: {
      title: 'Autumn League · Division 1',
      meta: 'ROUND-ROBIN · 6 ENTRANTS',
      rank: '#',
      team: 'Team',
      played: 'P',
      won: 'W',
      drawn: 'D',
      lost: 'L',
      points: 'Pts',
      foot: '3 points for a win, 1 for a draw. Tie-break: head-to-head, then wins.',
      caption: 'A sample table. Standings are computed from completed results, in the shape the public page renders.',
    },

    halves: {
      todayTag: 'Runs today',
      todayHeading: 'What the engine does now',
      todayLede: 'Every line here is in the shipped organiser loop and covered by tests.',
      today1Title: 'One round-robin, generated at once.',
      today1Body: 'Every entrant plays every other. Byes are recorded honestly rather than invented.',
      today2Title: 'Standings that recalculate themselves.',
      today2Body: 'Played, wins, draws, losses and points, tie-broken head to head, then by wins. No recount, no spreadsheet.',
      today3Title: 'Immutable results with a recorded adjudication path.',
      today3Body: 'Void, replay or forfeit, each with a reason attached and kept beside the original result.',
      today4Title: 'Idempotency-safe retries.',
      today4Body: 'A score submitted twice from a bad connection is recorded once.',
      today5Title: 'Version-fenced concurrent writes.',
      today5Body: 'Two organisers editing at once cannot clobber each other; the stale write is rejected.',
      today6Title: 'A public page with no account.',
      today6Body: 'Fixtures, standings, entrants and the champion, on a link anyone can open.',
      today7Title: 'Reschedule a single match.',
      today7Body: 'Move one match’s time without breaking the table — completed results are what count, not the calendar.',

      soonTag: 'In development',
      soonHeading: 'What we are building next',
      soonLede: 'None of this exists in the product today. It is written here as the roadmap it is, and the order is still open — tell us which one you need first.',
      soon1Title: 'Seasons across weeks.',
      soon1Body: 'There is no season entity yet: one competition is one self-contained format.',
      soon2Title: 'Promotion and relegation.',
      soon2Body: 'How many go up is not a setting anywhere in the product.',
      soon3Title: 'Home and away.',
      soon3Body: 'The round-robin that ships is a single complete round, not a double one.',
      soon4Title: 'Playoff qualification.',
      soon4Body: 'No format hands off into another yet, so a group stage cannot feed a knockout.',
      soonCta: 'Tell us which of these you need first',
    },

    why: {
      eyebrow: 'Why a season is different',
      heading: 'The week a spreadsheet breaks.',
      lede: 'One evening’s knockout fits on paper. A league does not — because a league has state, and state drifts the moment two people edit it.',
      tick1Strong: 'Results arrive out of order.',
      tick1Body: 'A rescheduled match gets played after the round that followed it. The table is computed from completed results, so it stays right either way.',
      tick2Strong: 'Ties need rules decided in advance.',
      tick2Body: 'Head-to-head first, then wins — settled before the first fixture, not argued about in December.',
      tick3Strong: 'Somebody disputes a result.',
      tick3Body: 'Adjudication is a recorded act with a reason attached, not a message that scrolls away in a group chat.',
      tick4Strong: 'Two people edit at once.',
      tick4Body: 'Every write states the version it expected, so the stale one is rejected instead of quietly winning.',
      imageAlt: 'A league basketball match in a packed hall, players contesting the ball at the rim.',
    },

    fixtures: {
      eyebrow: 'Fixtures',
      heading: 'The whole round generates at once, then bends when life happens.',
      lede: 'Every entrant plays every other, generated in one go at lock time. Move a single match and the table does not care: it counts completed results, not the calendar.',
      title: 'Round-robin · fixtures',
      meta: 'SAT 21 — SUN 22 NOV',
      toPlay: 'to play',
      rescheduled: 'rescheduled',
      caption: 'A sample fixture list. Times are set by the organiser and can be changed one match at a time.',
    },

    handoff: {
      eyebrow: 'Everyone else just watches',
      heading: 'A page your players will actually check on Sunday night.',
      lede: 'Standings, fixtures and results on a link anyone can open — no account, no app, no login wall. This one is shipped: the public competition page requires no authentication at all.',
      note: 'We are not linking one from here yet. Which competition is public and populated enough to show a stranger is a call we have not made, and a link to an empty page would undo the point of this one.',
    },
  },

  oneNight: {
    title: 'One night — club nights, pub leagues and school tournaments',
    description:
      'A single-evening bracket that pairs itself, keeps score, and produces a champion by closing time. We set the first one up with you.',
    crumb: 'One night',
    eyebrow: 'One night',
    heroImageAlt: 'Friends around a table mid board game, one of them celebrating a turn.',
    heading: 'Done by closing time.',
    lede: 'A club night, a pub league, a school tournament: one evening, one winner, and nobody arguing about the bracket at the bar. Create the competition on Competios before the night; from there the sheet keeps score.',
    ctaPrimary: 'Create competition',
    ctaSecondary: 'What the words mean',

    flow: {
      eyebrow: 'How a night runs',
      heading: 'Four steps from create to champion.',
      step1Title: 'You create the event',
      step1Body:
        'Open Create competition, name the event, add a tournament and set the entry offer. Prefer a hand-held first night? Email us and we will walk through it with you.',
      step2Title: 'Round one pairs itself',
      step2Body:
        'The bracket generates from the entrant list. Where the numbers do not divide, a bye is recorded honestly rather than invented, and it is visible on the public page as a bye.',
      step3Title: 'You type the result in',
      step3Body:
        'Each result is entered as the match ends — by you, or by us beside you. The next round pairs itself; a round-robin’s points table recalculates itself.',
      step4Title: 'The champion is on the page',
      step4Body:
        'The final result completes the competition and the champion appears on the public page, which anybody can open without an account.',
    },

    trouble: {
      eyebrow: 'When something goes wrong',
      heading: 'Mistakes are fixable, not fatal.',
      lede: 'A real evening produces a wrong score, a player who leaves early, and a phone with one bar. The engine was built for all three.',
      tick1Strong: 'Somebody enters the wrong score.',
      tick1Body: 'The result is not overwritten. It is voided or replayed as a recorded adjudication with a reason, kept beside the original.',
      tick2Strong: 'A player does not show.',
      tick2Body: 'A forfeit is a recorded act too, so the bracket advances honestly and the record says why.',
      tick3Strong: 'The connection drops mid-submit.',
      tick3Body: 'Every write carries an idempotency key, so submitting the same result twice records it once.',
      tick4Strong: 'Two of you are entering results.',
      tick4Body: 'Writes are version-fenced: the stale one is rejected instead of silently overwriting the other.',
    },

    closing: {
      heading: 'The next club night could be the pilot.',
      body: 'We are looking for organisers running a real evening with real people. If that is you, tell us what you run.',
    },
  },

  online: {
    title: 'Online — brackets for players in different rooms',
    description:
      'Match times the organiser sets and can move, results recorded after play, and a bracket that advances itself. Public sign-up links are not built yet.',
    crumb: 'Online',
    eyebrow: 'Online',
    heroImageAlt: 'A row of players at computers in a tournament room, headsets on, mid-match.',
    heading: 'Players who never meet in a room.',
    lede: 'Brackets for people in different cities, or different countries. The organiser sets each match’s time, records what happened, and the bracket advances itself the moment the last result lands.',
    ctaPrimary: 'Create competition',
    ctaSecondary: 'See organiser pricing',

    flow: {
      eyebrow: 'How online runs',
      heading: 'Scheduled, recorded, advanced.',
      step1Title: 'Times are set, and can move',
      step1Body:
        'Each match carries a start time the organiser proposes and confirms, and can change afterwards — one match at a time.',
      step2Title: 'The organiser adds every player',
      step2Body:
        'By name, one at a time. Invite-by-link and public sign-up are not built: there is no participant self-enrolment anywhere in the product yet.',
      step3Title: 'Results are recorded after play',
      step3Body:
        'Nothing is captured from gameplay automatically. When a match ends, the organiser records the result — and a dispute goes to adjudication and stays on the record.',
      step4Title: 'The bracket advances itself',
      step4Body:
        'Entering the result advances the bracket and recomputes the standings. Nobody re-types a table by hand.',
    },

    clocks: {
      eyebrow: 'One thing to know',
      heading: 'The bracket does not care where you are. The clock does, for now.',
      lede: 'Match times are stored precisely, so the data is time-zone correct. The public page, though, currently renders one clock for every visitor — there is no per-viewer conversion yet, so tell your players which time zone the time is in.',
      note: 'Viewer-local times are a small, well-scoped change we have not made yet. It is on the list, and this line changes the day it ships.',
    },

    schedule: {
      title: 'Quarter-finals · times',
      meta: 'SET BY THE ORGANISER',
      confirmed: 'confirmed',
      moved: 'moved once',
      foot: 'All times UTC+1 — one clock for everyone, so say which zone you mean.',
      caption: 'A sample schedule. The organiser proposes and confirms each match time, and can change one afterwards.',
    },

    closing: {
      heading: 'Running something across time zones?',
      body: 'Tell us the shape of it — how many players, how often, and where they are — and we will tell you honestly whether the engine fits yet.',
    },
  },

  howItWorks: {
    title: 'How it works — the words Competios uses',
    description:
      'Competition, stage, contest, enrolment, standings, adjudication, qualification: the vocabulary the product actually uses, and what runs today.',
    crumb: 'How it works',
    eyebrow: 'How it works',
    heading: 'The words Competios uses.',
    lede: 'Not a funnel — a vocabulary. If you recognised yourself in none of the doors, this is the page that answers whether your format fits, and what is honestly still missing.',

    glossary: {
      eyebrow: 'The model',
      heading: 'Seven words, and what each one really means.',
      competitionTitle: 'Competition',
      competitionBody:
        'The whole thing with a name: one cup, one league, one night. It owns its entrants, its format and its public page.',
      stageTitle: 'Stage',
      stageBody:
        'A phase inside a competition — a bracket round, or the single round of a round-robin. Today a competition has one format, and stages live inside it.',
      contestTitle: 'Contest',
      contestBody:
        'One match between two sides, with a scheduled time, a result and a state. A bye is a contest too, recorded as one rather than pretended away.',
      enrolmentTitle: 'Enrolment',
      enrolmentBody:
        'How an entrant gets in. Today the organiser enrols each entrant; participants cannot sign themselves up anywhere in the product.',
      standingsTitle: 'Standings',
      standingsBody:
        'The table computed from completed results — played, wins, draws, losses, points, tie-broken head to head, then by wins.',
      adjudicationTitle: 'Adjudication',
      adjudicationBody:
        'The recorded correction of a contest: void, replay or forfeit, with a reason. Results are immutable, so this is how a mistake gets fixed without erasing what happened.',
      qualificationTitle: 'Qualification',
      qualificationBody:
        'How an entrant earns a place. It exists today in the creator-programme application path; qualifying from a league table into a playoff does not exist yet.',
    },

    shapes: {
      eyebrow: 'The three shapes',
      heading: 'What each door actually gets today.',
      caption: 'Read the last column first — it is the one nobody else publishes.',
      colShape: 'Shape',
      colFormat: 'Format that runs',
      colResults: 'Who records results',
      colPublic: 'What is public',
      colMissing: 'What is not built yet',
      oneNightFormat: 'Knockout, with honest byes, or round-robin',
      oneNightResults: 'The organiser, through the API',
      oneNightPublic: 'Fixtures, standings, entrants, champion',
      oneNightMissing: 'Self-service setup; an organiser screen',
      seasonsFormat: 'One complete round-robin',
      seasonsResults: 'The organiser, through the API',
      seasonsPublic: 'Fixtures, the points table, entrants',
      seasonsMissing: 'Seasons, promotion, home and away, playoffs',
      onlineFormat: 'The same brackets, with match times',
      onlineResults: 'The organiser, after each match',
      onlinePublic: 'The same public page',
      onlineMissing: 'Invite links, self-enrolment, viewer-local times',
    },

    formats: {
      eyebrow: 'Formats',
      heading: 'What the engine can run right now.',
      lede: 'Four formats ship. Each is self-contained: one competition runs one of them, and no format hands off into another yet.',
      knockout: 'Fixed knockout — a clean power-of-two bracket.',
      byeKnockout: 'Knockout with byes — for entrant counts that do not divide, with each bye recorded rather than invented.',
      roundRobin: 'Round-robin — one complete round, every entrant against every other, points table with head-to-head tie-break.',
      preferans: 'Preferans, nine deals — a card format with its own scoring.',
      missingHeading: 'And what is not there',
      missing1: 'No automated season or multi-stage ladder yet: each Event runs one format at a time.',
      missing2: 'Pair and team roster checks still need every member’s signed-in account id.',
      missing3: 'No stage hand-off: a round-robin cannot feed a knockout playoff.',
      missing4: 'No game integration or leaderboard API: that is being built with one studio first.',
      missing5: 'No automated billing or metering: founding subscriptions and any separate work are agreed with a person and invoiced manually.',
    },

    closing: {
      heading: 'Does your format fit?',
      body: 'If you can describe it in a sentence, we can tell you honestly whether the engine runs it today or whether you would be waiting on us.',
    },
  },

  pricing: {
    title: 'Pricing for competition organisers',
    description:
      'A €9 monthly or €99 annual subscription for board-game stores and venues running unlimited supported events, with up to 100 participants per event.',
    crumb: 'Pricing',
    eyebrow: 'Organiser pricing',
    heading: 'One venue. Unlimited events. One small subscription.',
    lede: 'Competios is founder-assisted today, but a weekly board-game business should not receive an event-sized invoice every week. One Venue subscription covers unlimited supported events with up to 100 participants in each event. Enquiries are open; paid subscriptions begin only after the production dress rehearsal and written-order, legal and support readiness checks pass.',
    whoPaysHeading: 'The organiser with the business outcome pays.',
    whoPaysBody:
      'A board-game store, café or venue benefits through entries, table fees, food and drink, game sales and repeat visits. The venue holds the subscription; event frequency is not the meter. Schools, registered nonprofits, student societies and genuine hobby groups retain a bounded free path. Players and spectators never pay to open a public result.',
    policyNote:
      'The prices below are the founding commercial policy, not a claim that automated billing exists. We can check fit now. After the readiness gate passes, we confirm the venue, monthly or annual term, and boundaries in writing, then invoice manually. There is no online checkout, usage meter or card-on-file flow.',

    tiers: {
      communityWho: 'Community',
      communityPrice: '€0',
      communityCadence: 'while eligible',
      communityCap: 'Qualifying non-commercial school, nonprofit, student or genuine hobby organiser',
      communityNote: 'Free product access while eligible. Founder-assisted onboarding is subject to capacity; commercial use and live support are not included.',
      venueWho: 'Venue subscription',
      venuePrice: '€9',
      venueCadence: '/ month',
      venueAnnual: 'or €99 / year',
      venueCap: 'Unlimited supported events · up to 100 participants in each event · one business or venue',
      venueNote: 'Initial setup and rehearsal are included. The organiser runs each event. Live support and reusable, vision-aligned custom work are welcomed and scoped separately.',
      largeWho: 'One-time large event',
      largePrice: 'from €99',
      largeCadence: '/ event',
      largeCap: '101+ participants · five published capacity bands · no Venue subscription required',
      largeNote: 'Free participation has no transaction fee. When paid participation ships, the policy is 5% when Competios handles payment, or €1 per paid participant with the organiser’s connected Stripe account; processor fees are separate.',
      footnote:
        'Prices are in EUR and exclude VAT where it applies. The €9 and €99 options are the same Venue plan at different billing periods. There is no automatic renewal until billing exists, and a subscription never makes a completed public result disappear.',
    },

    scale: {
      eyebrow: 'One-time event pricing',
      heading: 'A clear price for each capacity band.',
      lede: 'The Venue subscription covers events up to 100 participants. A larger one-time event uses the band containing its confirmed participant capacity; it does not require a Venue subscription.',
      row1: '101–1,000 participants',
      price1: '€99 / event',
      row2: '1,001–10,000 participants',
      price2: '€199 / event',
      row3: '10,001–100,000 participants',
      price3: '€399 / event',
      row4: '100,001–1,000,000 participants',
      price4: '€599 / event',
      row5: 'More than 1,000,000 participants',
      price5: '€999 / event',
      note: 'These bands are pricing policy, not a claim that every capacity is technically ready today. Format, load, operations and support must be confirmed before a large event is accepted. The agreed band is set before activation, never as a surprise charge after the event starts.',
    },

    process: {
      eyebrow: 'How buying works',
      heading: 'A free fit check. One rehearsal. Then every fitting event.',
      lede: 'A subscription only works when the organiser can repeat the workflow. Before either side commits, we use fictional data to prove the current format fits and make the founder-assisted boundary explicit.',
      row1: 'Tell us about the venue, regular formats and largest expected event',
      verdict1: 'free fit check',
      row2: 'We demonstrate the workflow with fictional data and confirm whether it fits',
      verdict2: 'free rehearsal',
      row3: 'After the readiness gate passes, choose €9 monthly or €99 annual access',
      verdict3: 'manual invoice',
      row4: 'We configure the first event; you operate unlimited fitting events under the same plan',
      verdict4: 'repeat',
      note: 'A billing issue never interrupts an event already under way or removes its public history. If the current product cannot deliver the agreed founding workflow, the affected subscription fee is refunded.',
    },

    scope: {
      eyebrow: 'The boundary',
      heading: 'What the price covers today.',
      lede: 'The offer is narrow because the product is early. The narrowness is what makes the promise credible.',
      includedTitle: 'Included now',
      includedBody: 'One business or venue; unlimited supported-format events with no per-event software charge; up to 100 participants in each event; initial founder-assisted setup and rehearsal; organiser-entered schedules and results; recorded correction, replay and forfeit actions; and a public result page.',
      organiserTitle: 'The organiser owns',
      organiserBody: 'The entrant list, event rules, on-site operation, connectivity, result decisions, participant consent and timely use of the agreed workflow.',
      missingTitle: 'Not sold as ready',
      missingBody: 'An event above 100 participants, live operational coverage, participant registration or payments, Swiss pairings, custom integration, white label, prizes, SSO and service-level guarantees are not included in €9/month. Large one-time events use the published capacity bands and still require explicit acceptance. Reusable custom work aligned with the product direction is welcome, but receives its own scope.',
    },

    questions: {
      eyebrow: 'Questions',
      heading: 'The four everyone asks.',
      q1: 'Is the subscription billed online today?',
      a1: 'Not yet. €9/month and €99/year are the commercial policy, but there is no automated checkout, renewal, card-on-file flow or usage meter. Enquiries and fit checks are open; after the readiness gate passes, founding subscriptions are agreed and invoiced manually.',
      q2: 'Who qualifies for free Community access?',
      a2: 'A school, registered nonprofit, student society or genuine hobby group using Competios non-commercially may apply. Product access stays free while eligible; founder-assisted onboarding is subject to capacity. Paid entry, sponsorship, client funding or a material venue or retail outcome makes the use commercial.',
      q3: 'Can an early customer request product work?',
      a3: 'Yes. Real event feedback is part of the reason for founding access. We actively consider work that is reusable and aligned with the Competios direction. The subscription does not buy unlimited bespoke engineering; larger product or operational work is agreed separately, and a dead-end private fork is not the goal.',
      q4: 'What about more than 100 participants or paid entry?',
      a4: 'A one-time event costs €99 for 101–1,000 participants, €199 for 1,001–10,000, €399 for 10,001–100,000, €599 for 100,001–1,000,000, or €999 above 1,000,000. It does not require a Venue subscription, but capacity and operational fit are confirmed before commitment. Free participation has no transaction fee. Competios does not collect registration payments today, so no payment fee is charged today. When paid participation ships, the adopted policy is 5% when Competios handles payment, or €1 per paid participant when the organiser connects its own Stripe account; processor fees are separate and shown before activation.',
    },

    closing: {
      heading: 'Tell us about the board-game venue.',
      body: 'Send the regular formats, likely event sizes and what you use today. We will tell you whether the current engine fits, and we want to hear which aligned product work would make it genuinely useful every week.',
    },
  },

  techStack: {
    title: 'How Competios is built — tech stack',
    description: 'How the Competios Go engine, Angular app, Astro pages and Cloudflare Worker support a competition.',
    crumb: 'Tech stack',
    eyebrow: 'Inside Competios',
    heading: 'The technology behind the bracket',
    lede: 'A tech stack is the languages, libraries and services used to build a product. Competios helps an organiser create an event, publish it, and keep pairings, results and progression connected.',
    engineHeading: 'Competition rules in Go',
    engineBody: 'Go services model contests, entrants, results and standings. An ordered result advances the competition through explicit rules, so the next pairing comes from the event record rather than a spreadsheet copied between rounds.',
    appHeading: 'An organiser workspace',
    appBody: 'Angular powers the application where an organiser creates an event and participants see published competition pages. Shared Sneat platform services supply identity and space context; Competios owns the competition workflow.',
    siteHeading: 'One public domain',
    siteBody: 'Astro builds these multilingual information pages as static HTML. A Cloudflare Worker serves them alongside the application and its public event routes on competios.com.',
    sourceLabel: 'Explore the Competios source',
    contactLabel: 'Ask about Competios',
    contactHeading: 'Have a competition in mind?',
    contactBody: 'Tell us the format, likely number of entrants and what you use today. We can say whether the current product fits.',
  },

  about: {
    title: 'About Competios',
    description: 'Who builds Competios, what it runs today, and what it does not run yet.',
    crumb: 'About',
    eyebrow: 'About',
    heading: 'A tool for the person who runs the thing.',
    lede: 'Every competition has one of them: the person with the spreadsheet, the group chat and the mental model of who plays whom next. Competios is built for that person.',

    story: {
      heading: 'Why this exists',
      body1:
        'Pairings, standings and progression are a solved problem that nearly everybody re-solves badly, by hand, once a week. The interesting part is never the maths — it is that the state has to stay right while ten people touch it, results arrive out of order, and somebody has to be able to fix a mistake without erasing the record of it.',
      body2:
        'So the engine came first: an immutable result log, a real adjudication path, idempotent writes and version fences. The screens are coming after, which is an unusual order and the reason this site is careful about what it claims.',
      heading2: 'Where we are',
      body3:
        'The offline organiser loop is in production and tested: enrolment, bracket generation with honest byes, result entry, standings, adjudication, and a public page that needs no account. It is driven through an authenticated HTTP API, documented in a runbook, with no organiser screen yet.',
      body4:
        'That means a competition is set up for you rather than by you, and during the pilot we do it alongside the organiser. It also means we would rather have five organisers we talk to every week than five hundred sign-ups we cannot support.',
      heading3: 'Who we are',
      body5:
        'Competios is built by Sneat Co., which builds a small family of products in the open. The person who reads your message is the person who writes the code.',
    },

    closing: {
      heading: 'Want to be one of the first?',
      body: 'Tell us what you run. If the engine does not fit it yet, we will say so.',
    },
  },

  faq: {
    title: 'Questions about Competios',
    description: 'What Competios runs today, what it does not, who needs an account, and what it costs.',
    crumb: 'Questions',
    eyebrow: 'Questions',
    heading: 'The honest answers.',
    lede: 'Including the ones where the answer is "not yet".',

    q1: 'Can I set up a competition myself?',
    a1: 'Yes. Use Create competition to open `/events/new`, name the event, add a tournament and set the entry offer, then publish when you are ready. Participants register on the public event page. Email us if you want a hand with the first night.',
    q2: 'What can Competios actually run today?',
    a2: 'One competition, in one of four formats: a fixed knockout, a knockout with honest byes, a complete round-robin, or preferans over nine deals. Enrolment, fixture generation, result entry, standings, adjudication and the public page are all shipped and tested.',
    q3: 'Do players need an account?',
    a3: 'Not to read anything. Fixtures, standings, entrants and the champion are on a public link with no login wall. The organiser routes are authenticated, because they change the record.',
    q4: 'Is there an API?',
    a4: 'Yes — the organiser side is an authenticated HTTP API with idempotency keys and optimistic-concurrency version fencing, and it is how the pilot actually runs. There is no organiser dashboard on top of it yet, and no public integration surface for game studios.',
    q5: 'Can I run a league that lasts a season?',
    a5: 'You can run one complete round-robin today, with a points table that recalculates itself. Seasons that span weeks, promotion, home-and-away fixtures and playoff qualification are in development — no season entity exists in the product yet.',
    q6: 'Can I put tournaments inside my own game?',
    a6: 'Not yet. We are building that path with one studio first rather than publishing an SDK nobody has used. If you are a studio and that sounds like you, the direct email link is the way in.',
    q7: 'What happens if a result is wrong?',
    a7: 'It is corrected, not overwritten. Void, replay or forfeit is a recorded adjudication with a reason attached, kept beside the original result — so the table becomes right without the history becoming a fiction.',
    q8: 'What does it cost?',
    a8: 'A qualifying non-commercial Community organiser has a bounded €0 path. A commercial board-game store, café or venue is €9/month or €99/year for unlimited supported events with up to 100 participants in each event. Accepted one-time events above 100 use published bands from €99 to €999 per event and do not require a Venue subscription. Paid-participation fees are adopted future policy because registration and payment are not built yet. Enquiries are open now; paid founding subscriptions and manual invoices begin only after the readiness gate passes. There is no online checkout yet.',
    q9: 'What is the Chess Raiders Creators Cup?',
    a9: 'A creator competition series we are building on Competios, in public. It is not running yet and is not taking applications yet — when it is, this answer changes.',
    q10: 'How do I reach a person?',
    a10: 'Use the direct email link on any page. It opens your normal email app and goes to the person building the product.',
  },

  privacy: {
    title: 'Privacy — Competios.com',
    description: 'What these static pages collect, what the direct email link does, and how the product handles competition data.',
    crumb: 'Privacy',
    eyebrow: 'Privacy',
    heading: 'What we collect, which is very little.',
    lede: 'These marketing pages are static files. They run no analytics, load no third-party scripts, set no cookies of their own and submit no contact form.',
    updated: 'Last updated 15 August 2026.',

    s1Title: 'The direct email link',
    s1Body:
      'The contact button opens your normal email app with a subject filled in. The website receives and stores nothing when you click it. If you choose to send an email, your email provider delivers what you wrote directly to alex@sneat.co.',
    s2Title: 'Where it goes, and how long it is kept',
    s2Body:
      'This website does not copy a sent email into a website database, CRM or mailing-list integration. If you send one, your email provider and ours may retain delivery, security and backup records under their own policies. We keep the message we control only while it is needed for the conversation you started; ask us to delete it at the same address.',
    s3Title: 'Hosting and logs',
    s3Body:
      'The site is served by Cloudflare, which processes request data such as your IP address to deliver pages and protect the service. That is standard hosting telemetry, and we do not build profiles from it.',
    s4Title: 'The rest of the product',
    s4Body:
      'Public competition pages need no account and ask you for nothing. Signed-in organiser routes are part of the application rather than these marketing pages, and they hold the data an organiser puts into a competition — entrants, fixtures and results, which are published on the competition’s own public page by design.',
    s5Title: 'Your choices',
    s5Body:
      'Ask us what we hold, ask for a copy, or ask us to delete it. One email is enough, and there is no form to fill in first.',

    contactHeading: 'Contact',
    contactBody: 'Questions about any of this go to the same person who wrote it:',
  },

  terms: {
    title: 'Terms — Competios.com',
    description: 'The terms these pages and the pilot service are offered under.',
    crumb: 'Terms',
    eyebrow: 'Terms',
    heading: 'Plain terms for an early product.',
    lede: 'Competios is operated by Sneat Co. These terms cover this website and the pilot service behind it. They are deliberately short, because the product is early and pretending otherwise would be the first untrue thing on it.',
    updated: 'Last updated 15 August 2026.',

    s1Title: 'What is on offer',
    s1Body:
      'A competition engine that runs enrolment, fixtures, results, standings and adjudication. Organisers create Events on Competios at `/events/new`; participants register on published event pages. Venue subscriptions and invoices are still agreed with a person — there is no online checkout.',
    s2Title: 'Availability',
    s2Body:
      'This is a pilot. There is no uptime commitment, no support-response commitment and no guarantee that any feature described as being in development will ship on a particular date. We will tell you before anything you rely on changes.',
    s3Title: 'Price',
    s3Body:
      'Eligible non-commercial Community access is free and founder-assisted onboarding is subject to available places. The commercial Venue policy is €9/month or €99/year for unlimited supported events with up to 100 participants in each event. Accepted one-time events above 100 use the published €99/€199/€399/€599/€999 capacity bands and do not require a Venue subscription. Free participation has no transaction fee. Paid participation is not available today; when it ships, the adopted policy is 5% when Competios handles payment or €1 per paid participant with the organiser’s connected Stripe account, with processor fees separate. Separately requested support or product work receives its own scope. No paid subscription or invoice commitment is accepted until the production dress rehearsal and written-order, legal and support readiness checks pass. There is no online checkout, automatic renewal or usage meter. A payment issue will not stop a competition already under way or remove its public history.',
    s4Title: 'Your content',
    s4Body:
      'Entrants, fixtures, results and the competition’s name are yours. A competition’s public page publishes them by design — that is the point of it — so do not put anything into a competition that you would not want on a public link.',
    s5Title: 'Fair use',
    s5Body:
      'Do not use the service to break the law, to harass anybody, or to attack the infrastructure. We may suspend a competition that does, and we will say why.',
    s6Title: 'Liability',
    s6Body:
      'The service is provided as it is. To the extent the law allows, Sneat Co. is not liable for indirect or consequential loss arising from using it. Nothing here limits liability that cannot be limited by law.',
    s7Title: 'Changes',
    s7Body:
      'These terms will change as the product grows. The date above says when they last did, and material changes are announced to anybody actively running a competition.',

    contactHeading: 'Contact',
    contactBody: 'Anything here that reads unclearly is worth telling us about:',
  },

  forGames: {
    title: 'For games — tournaments inside your own game',
    description:
      'The integration path for game studios: what we are designing, what exists today (an accepted execution contract and nothing else), and how to be the studio we build it with.',
    crumb: 'For games',
    eyebrow: 'For games',
    tag: 'In development',
    heading: 'Not built yet. Being built with one studio.',
    lede: 'This is the page for a studio that wants tournaments and leaderboards inside its own game, run by somebody else. Every capability described below is something we are building, not something that exists to call today — there is no SDK, no endpoint and no dashboard behind this page, and we would rather say so than publish a gallery of integrations that do not exist.',
    ctaPrimary: 'Create competition',
    ctaSecondary: 'See organiser pricing',
    heroImageAlt: 'A row of players at a lit tournament stage, monitors facing away, under a GAME TIME banner.',

    state: {
      eyebrow: 'What exists today',
      heading: 'One accepted contract, and nothing else.',
      lede: 'Being precise about this is the whole point of the page.',
      existsTag: 'Exists',
      existsTitle: 'An execution contract, agreed with the first studio.',
      existsBody:
        'The shape of how an external system reports what happened in a match — the contract itself — is written and accepted, as one milestone of the Chess Raiders work. It is a document two teams agreed on, not a running endpoint.',
      missingTag: 'Does not exist',
      missing1: 'No public integration surface: no SDK, no client library, no sandbox, no keys to issue.',
      missing2: 'No provider result-report endpoint. The only result route that ships is the organiser one, authenticated as a person rather than as a game server.',
      missing3: 'No leaderboard of any kind, anywhere in the product.',
      missing4: 'No embed and no widget: nothing to drop into your game’s UI.',
      missing5: 'No provider-executed contest has run in production.',
    },

    shape: {
      eyebrow: 'What we are building',
      heading: 'The shape we are aiming at.',
      lede: 'Written in the future tense because that is where all of it lives. If a line here matters to you, that is the most useful thing you can tell us.',
      step1Title: 'You will report a result',
      step1Body:
        'Your game finishes a match and tells Competios who played and how it went. That is intended to be the whole integration — one call, from your backend, when a match ends.',
      step2Title: 'We will own the competition',
      step2Body:
        'Pairings, stages, standings, progression and the correction path stay ours: the parts you would otherwise rebuild, and the parts that are already built and tested for organisers today.',
      step3Title: 'You will read it back',
      step3Body:
        'Standings, brackets and leaderboards, returned in a shape you can render inside your own game so your players never leave it.',
      step4Title: 'We will do it with one studio first',
      step4Body:
        'Chess Raiders is that studio. A path proven with one real game beats a published SDK nobody has used, and it is why this page offers a direct conversation rather than documentation.',
    },

    pricing: {
      eyebrow: 'A separate market',
      heading: 'Organiser pricing is not an integration price.',
      lede: 'The published offers are for founder-assisted real-world events. A studio integration carries engineering, security and support work that must be scoped and priced separately once the production integration surface exists.',
      note: 'There is no studio API, SDK, checkout or platform package to buy today. We will not use organiser prices to imply otherwise.',
      link: 'See organiser pricing',
    },

    closing: {
      heading: 'Is your game the second one?',
      body: 'Tell us what you run, how many people play it, and what you would want Competios to take off your hands. If we are years from fitting, we will say that.',
    },
  },

  notFound: {
    title: 'Page not found',
    description: 'That page does not exist.',
    eyebrow: 'Not found',
    heading: 'That page does not exist.',
    lede: 'The link may be out of date, or the page may have moved. The doors below are all still there.',
    back: 'Go to the home page',
  },
} as const;

/** The shape every locale overlay is measured against. */
export type Copy = typeof en;

/** An overlay may translate any subset of keys, at any depth. */
export type PartialCopy<T> = {
  [K in keyof T]?: T[K] extends string ? string : PartialCopy<T[K]>;
};

/** A locale overlay: any subset of `Copy`, never a superset. */
export type Overlay = PartialCopy<Copy>;

export default en;
