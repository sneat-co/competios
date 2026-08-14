export type FormatSlug =
  | 'single-elimination'
  | 'double-elimination'
  | 'round-robin'
  | 'swiss'
  | 'groups-playoffs';

export type AvailabilityStatus = 'supported' | 'coming-soon' | 'on-roadmap' | 'unsupported';

export const AVAILABILITY: Readonly<Record<AvailabilityStatus, Readonly<{ label: string; explanation: string }>>> = {
  supported: { label: 'Supported', explanation: 'Creatable and runnable in Competios now.' },
  'coming-soon': { label: 'Coming soon', explanation: 'Actively scheduled or under implementation.' },
  'on-roadmap': { label: 'On roadmap', explanation: 'Intended, without a delivery promise.' },
  unsupported: { label: 'Unsupported', explanation: 'Educational only; explained here with no product commitment.' },
};

export const AVAILABILITY_LEGEND = (Object.keys(AVAILABILITY) as AvailabilityStatus[]).map((status) => ({ status, ...AVAILABILITY[status] }));

export type MatchState = 'scheduled' | 'complete' | 'advances' | 'eliminated';

export interface ScenarioMatch {
  readonly round: string;
  readonly pairing: string;
  readonly result: string;
  readonly state: MatchState;
}

export interface Standing {
  readonly rank: number;
  readonly competitor: string;
  readonly record: string;
}

export interface ScenarioSnapshot {
  readonly label: string;
  readonly headline: string;
  readonly hint: string;
  readonly consequence: string;
  readonly matches: readonly ScenarioMatch[];
  readonly standings?: readonly Standing[];
}

export interface FormatScenario {
  readonly slug: FormatSlug;
  readonly name: string;
  readonly eyebrow: string;
  readonly availability: AvailabilityStatus;
  readonly summary: string;
  readonly illustrativeRules: readonly string[];
  readonly bestFor: string;
  readonly fairness: string;
  readonly operations: string;
  readonly matchEstimate: string;
  readonly defaultSnapshot: number;
  readonly snapshots: readonly ScenarioSnapshot[];
}

const standings = (rows: readonly [string, string][]): readonly Standing[] =>
  rows.map(([competitor, record], index) => ({ rank: index + 1, competitor, record }));

export const FORMAT_SCENARIOS: readonly FormatScenario[] = [
  {
    slug: 'single-elimination',
    name: 'Single elimination',
    eyebrow: 'Knockout · play-offs',
    availability: 'supported',
    summary: 'One loss ends a run; each winner advances into a smaller field.',
    illustrativeRules: ['Eight seeded contestants.', 'A loss eliminates a contestant.', 'Winners advance until one champion remains.'],
    bestFor: 'Fast finals, limited venue time, and a decisive champion.',
    fairness: 'Simple and exciting, but one bad draw or early matchup can end a strong contestant’s run.',
    operations: 'Seven matches for eight entrants; three rounds when the field is a power of two.',
    matchEstimate: '8 entrants → 7 matches · roughly 3 round windows.',
    defaultSnapshot: 2,
    snapshots: [
      { label: 'Setup', headline: 'Eight contestants enter the quarterfinals.', hint: 'Seeds place the field into four opening matches.', consequence: 'Nobody has been eliminated yet.', matches: [
        { round: 'Quarterfinal', pairing: 'A vs H', result: 'Scheduled', state: 'scheduled' }, { round: 'Quarterfinal', pairing: 'D vs E', result: 'Scheduled', state: 'scheduled' }, { round: 'Quarterfinal', pairing: 'B vs G', result: 'Scheduled', state: 'scheduled' }, { round: 'Quarterfinal', pairing: 'C vs F', result: 'Scheduled', state: 'scheduled' },
      ] },
      { label: 'Middle', headline: 'The semifinalists are set.', hint: 'A beat H, D beat E, B beat G and C beat F.', consequence: 'H, E, G and F are eliminated; A faces D and B faces C next.', matches: [
        { round: 'Quarterfinal', pairing: 'A vs H', result: 'A advances', state: 'advances' }, { round: 'Quarterfinal', pairing: 'D vs E', result: 'D advances', state: 'advances' }, { round: 'Quarterfinal', pairing: 'B vs G', result: 'B advances', state: 'advances' }, { round: 'Quarterfinal', pairing: 'C vs F', result: 'C advances', state: 'advances' }, { round: 'Semifinal', pairing: 'A vs D · B vs C', result: 'Next round', state: 'scheduled' },
      ] },
      { label: 'Semifinals', headline: 'Two finalists emerge from the four survivors.', hint: 'A beat D and B beat C in the semifinal round.', consequence: 'D and C are eliminated. A and B advance to the one-match final.', matches: [
        { round: 'Semifinal', pairing: 'A vs D', result: 'A advances', state: 'advances' }, { round: 'Semifinal', pairing: 'B vs C', result: 'B advances', state: 'advances' }, { round: 'Final', pairing: 'A vs B', result: 'Scheduled', state: 'scheduled' },
      ] },
      { label: 'Champion', headline: 'A wins the final over B.', hint: 'A beat D and B beat C in the semifinals before the final.', consequence: 'B is runner-up; A is champion. Every other contestant was eliminated by one loss.', matches: [
        { round: 'Semifinal', pairing: 'A vs D', result: 'A advances', state: 'advances' }, { round: 'Semifinal', pairing: 'B vs C', result: 'B advances', state: 'advances' }, { round: 'Final', pairing: 'A vs B', result: 'A champion', state: 'complete' },
      ] },
    ],
  },
  {
    slug: 'double-elimination', name: 'Double elimination', eyebrow: 'Winners + lower bracket', availability: 'on-roadmap',
    summary: 'A contestant exits only after a second loss, giving an early loss a recovery path.',
    illustrativeRules: ['Eight seeded contestants.', 'The first loss moves a contestant to the lower bracket.', 'The second loss eliminates them; this example uses no grand-final reset.'],
    bestFor: 'When entrants should have a recovery chance without a full league schedule.',
    fairness: 'More forgiving than knockout, but lower-bracket finalists play more often and the reset rule must be published.',
    operations: 'Fourteen matches for eight entrants without a reset; fifteen if the lower-bracket finalist forces a grand-final reset.', matchEstimate: '8 entrants → 14 matches (or 15 with reset) · several overlapping paths.', defaultSnapshot: 2,
    snapshots: [
      { label: 'Setup', headline: 'Everyone begins in the winners bracket.', hint: 'Opening results decide who stays undefeated and who drops once.', consequence: 'A first loss is not elimination.', matches: [{ round: 'Winners round 1', pairing: 'A–H, D–E, B–G, C–F', result: 'Scheduled', state: 'scheduled' }, { round: 'Lower round 1', pairing: 'Waiting for first-loss contestants', result: 'Scheduled', state: 'scheduled' }] },
      { label: 'Middle', headline: 'D has a recovery route after losing to A.', hint: 'E beat H and G beat F in lower round 1; D and C now join the lower path after winners semifinals.', consequence: 'H and F have their second loss and are eliminated. D and C are still alive with one loss.', matches: [{ round: 'Winners semifinal', pairing: 'A vs D', result: 'A stays undefeated', state: 'advances' }, { round: 'Winners semifinal', pairing: 'B vs C', result: 'B stays undefeated', state: 'advances' }, { round: 'Lower round 2', pairing: 'D vs G · C vs E', result: 'One loss each', state: 'scheduled' }] },
      { label: 'Bracket crossing', headline: 'The winners and lower brackets meet at the final gates.', hint: 'A beat B in the winners final. D survived G then C; B beat D in the lower final.', consequence: 'D receives a second loss and is eliminated. B earns the right to challenge unbeaten A.', matches: [{ round: 'Winners final', pairing: 'A vs B', result: 'A advances', state: 'advances' }, { round: 'Lower final', pairing: 'B vs D', result: 'B advances', state: 'advances' }, { round: 'Grand final', pairing: 'A vs B', result: 'Scheduled', state: 'scheduled' }] },
      { label: 'Champion', headline: 'A stays unbeaten and wins the grand final.', hint: 'D eliminated G then C; B lost the winners final to A but beat D in the lower final.', consequence: 'A is champion. B finishes second with two losses; every eliminated contestant reached a second loss.', matches: [{ round: 'Winners final', pairing: 'A vs B', result: 'A stays undefeated', state: 'advances' }, { round: 'Lower final', pairing: 'B vs D', result: 'B advances', state: 'advances' }, { round: 'Grand final', pairing: 'A vs B', result: 'A champion', state: 'complete' }] },
    ],
  },
  {
    slug: 'round-robin', name: 'Round robin', eyebrow: 'Everyone plays everyone', availability: 'supported',
    summary: 'Every contestant meets every other contestant; standings decide the winner.',
    illustrativeRules: ['Single round robin with eight contestants.', 'Seven rounds and 28 matches.', 'This illustrative schedule awards one point per win; the live product’s two-sided format has 56 ordered-pair contests.'],
    bestFor: 'Leagues where complete comparison and standings matter more than speed.', fairness: 'Strong schedule fairness because everyone meets everyone, at the cost of many matches.', operations: 'For n entrants, a single round robin has n(n−1)/2 matches.', matchEstimate: '8 entrants → 28 matches · 7 rounds.', defaultSnapshot: 2,
    snapshots: [
      { label: 'Setup', headline: 'The circle schedule creates seven rounds.', hint: 'Round 1 starts A–H, B–G, C–F and D–E.', consequence: 'No-one is eliminated; every result feeds the table.', matches: [{ round: 'Round 1', pairing: 'A–H · B–G · C–F · D–E', result: 'Scheduled', state: 'scheduled' }] },
      { label: 'Middle', headline: 'Standings update after each round.', hint: 'After four rounds, A is unbeaten while B, C and D remain close behind.', consequence: 'Everyone continues; the next round can change rank and tie-break position.', matches: [{ round: 'Round 4', pairing: 'A–E · F–D · G–C · H–B', result: 'Results recorded', state: 'complete' }], standings: standings([['A', '4–0'], ['B', '3–1'], ['C', '3–1'], ['D', '3–1'], ['E', '2–2']]) },
      { label: 'Late rounds', headline: 'A remains first with two rounds left.', hint: 'Rounds 5 and 6 keep the circle schedule intact without a repeat pairing.', consequence: 'Everyone continues; B can still challenge first place in the final standings.', matches: [{ round: 'Round 6', pairing: 'A–C · D–B · E–H · F–G', result: 'Results recorded', state: 'complete' }], standings: standings([['A', '6–0'], ['B', '5–1'], ['C', '4–2'], ['D', '3–3'], ['E', '2–4'], ['F', '1–5'], ['G', '0–6'], ['H', '0–6']]) },
      { label: 'Champion', headline: 'A tops the final table at 7–0.', hint: 'The final round includes A–B, C–H, D–G and E–F.', consequence: 'No bracket elimination occurred; rank comes from the completed standings.', matches: [{ round: 'Round 7', pairing: 'A vs B', result: 'A wins', state: 'complete' }], standings: standings([['A', '7–0'], ['B', '6–1'], ['C', '5–2'], ['D', '4–3'], ['E', '3–4'], ['F', '2–5'], ['G', '1–6'], ['H', '0–7']]) },
    ],
  },
  {
    slug: 'swiss', name: 'Swiss system', eyebrow: 'Pair by current score', availability: 'on-roadmap',
    summary: 'A fixed number of rounds pairs contestants with similar records, without eliminating them.',
    illustrativeRules: ['Eight contestants and three announced rounds.', 'Avoid rematches and prefer score-group pairings.', 'Tie-breaks order equal scores; this illustration uses Buchholz as a named example.'],
    bestFor: 'Large fields needing meaningful pairings in a fixed number of rounds.', fairness: 'Efficient and competitive, but rankings depend on pairings and declared tie-breaks, not a complete schedule.', operations: 'For an even field, each Swiss round has n/2 matches; round count and bye policy must be announced.', matchEstimate: '8 entrants → 12 matches across 3 announced rounds.', defaultSnapshot: 2,
    snapshots: [
      { label: 'Setup', headline: 'Round 1 starts from seeds.', hint: 'A–H, B–G, C–F and D–E establish the first score groups.', consequence: 'Nobody is eliminated; winners and losers are paired near their scores next.', matches: [{ round: 'Round 1', pairing: 'A–H · B–G · C–F · D–E', result: 'Scheduled', state: 'scheduled' }] },
      { label: 'Middle', headline: 'Score groups guide the next pairings.', hint: 'After round 1, A plays D and B plays C among the leaders; E–H and F–G pair lower score groups.', consequence: 'No repeats are used in this illustration. Every contestant remains in the standings.', matches: [{ round: 'Round 2', pairing: 'A–D · B–C · E–H · F–G', result: 'Current score groups', state: 'scheduled' }], standings: standings([['A', '1 point'], ['B', '1 point'], ['C', '1 point'], ['D', '1 point'], ['E', '0 points']]) },
      { label: 'After round 2', headline: 'The last score groups create the final pairings.', hint: 'A beat D, B beat C, E beat H and F beat G; round 3 pairs A–B, C–E, D–F and G–H.', consequence: 'All eight contestants play the announced third round. No-one is eliminated.', matches: [{ round: 'Round 2', pairing: 'A–D · B–C · E–H · F–G', result: 'Results recorded', state: 'complete' }, { round: 'Round 3', pairing: 'A–B · C–E · D–F · G–H', result: 'Scheduled without rematches', state: 'scheduled' }], standings: standings([['A', '2 points'], ['B', '2 points'], ['C', '1 point'], ['D', '1 point'], ['E', '1 point'], ['F', '1 point'], ['G', '0 points'], ['H', '0 points']]) },
      { label: 'Final ranking', headline: 'A finishes 3–0 after the announced rounds.', hint: 'Round 3 pairs A–B, C–E, D–F and G–H; equal scores use the published tie-break.', consequence: 'Nobody is knocked out. A is first; B, C and D are ordered by the illustrative tie-break.', matches: [{ round: 'Round 3', pairing: 'A vs B', result: 'A wins', state: 'complete' }], standings: standings([['A', '3 points'], ['B', '2 points'], ['C', '2 points'], ['D', '2 points'], ['E', '1 point'], ['F', '1 point'], ['G', '1 point'], ['H', '0 points']]) },
    ],
  },
  {
    slug: 'groups-playoffs', name: 'Group stage + playoffs', eyebrow: 'Qualify, then knockout', availability: 'on-roadmap',
    summary: 'Group standings earn playoff places; the qualified field then moves into knockout matches.',
    illustrativeRules: ['Two groups of four play a single round robin.', 'Top two in each group qualify for cross-group semifinals.', 'A third-place playoff is optional and not included in the 15-match illustration.'],
    bestFor: 'Balancing guaranteed group matches with a short, high-stakes finish.', fairness: 'Early group losses are recoverable, while the final stage creates a clear knockout climax.', operations: 'Two groups of four make 12 group matches, then three playoff matches for four qualifiers.', matchEstimate: '8 entrants → 15 matches · group phase plus 2 semifinals and final.', defaultSnapshot: 2,
    snapshots: [
      { label: 'Setup', headline: 'Two groups guarantee each contestant three matches.', hint: 'Group A: A, D, E, H. Group B: B, C, F, G.', consequence: 'The top two from each table qualify; no group contestant is out yet.', matches: [{ round: 'Group stage', pairing: 'Group A and Group B round robins', result: 'Scheduled', state: 'scheduled' }] },
      { label: 'Middle', headline: 'The qualification line is visible.', hint: 'A leads Group A and B leads Group B. D and C currently hold the second qualifying places.', consequence: 'E, H, F and G must improve their group standing to qualify; A–C and B–D are projected cross-group semifinals.', matches: [{ round: 'Group A', pairing: 'A first · D second', result: 'Qualifying positions', state: 'advances' }, { round: 'Group B', pairing: 'B first · C second', result: 'Qualifying positions', state: 'advances' }], standings: standings([['A (Group A)', '9 points'], ['D (Group A)', '6 points'], ['B (Group B)', '9 points'], ['C (Group B)', '6 points']]) },
      { label: 'Playoff semifinals', headline: 'Group qualification now becomes knockout.', hint: 'First-place finishers play the other group’s runner-up: A–C and B–D.', consequence: 'C and D are eliminated by their semifinal losses; A and B advance to the final.', matches: [{ round: 'Semifinal', pairing: 'A vs C', result: 'A advances', state: 'advances' }, { round: 'Semifinal', pairing: 'B vs D', result: 'B advances', state: 'advances' }, { round: 'Final', pairing: 'A vs B', result: 'Scheduled', state: 'scheduled' }] },
      { label: 'Champion', headline: 'A beats B after the cross-group playoffs.', hint: 'A beat C and B beat D in the semifinals.', consequence: 'A is champion; the group stage determined who reached the knockout phase.', matches: [{ round: 'Semifinal', pairing: 'A vs C', result: 'A advances', state: 'advances' }, { round: 'Semifinal', pairing: 'B vs D', result: 'B advances', state: 'advances' }, { round: 'Final', pairing: 'A vs B', result: 'A champion', state: 'complete' }] },
    ],
  },
];

export function findFormatScenario(slug: string | null | undefined): FormatScenario | undefined {
  return FORMAT_SCENARIOS.find((scenario) => scenario.slug === slug);
}

export function snapshotAt(scenario: FormatScenario, index: number): ScenarioSnapshot {
  return scenario.snapshots[Math.min(Math.max(index, 0), scenario.snapshots.length - 1)]!;
}
