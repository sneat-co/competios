import type { PublicFixture } from "../contracts";

/**
 * Derives a points table from completed fixtures and renders a standings
 * section. This is applicable to round-robin competitions.
 *
 * Backend follow-up: add a `format` field (e.g. `"knockout" | "round-robin"`)
 * to PublicCompetitionProjection so the worker can show this section only for
 * round-robin competitions and label the bracket section accordingly.
 * Also add a `standings` projection field so the server computes the authoritative
 * tie-break order (h2h → wins → id) rather than deriving it in the worker.
 *
 * In the absence of a `format` field we derive standings from fixtures when
 * there are completed fixtures. If there are no completed fixtures we omit the
 * section to avoid a confusing empty table.
 *
 * Tie-break order used here (mirrors backend ComputeRoundRobinStandings):
 *   1. Points (win=3, draw=1, loss=0)
 *   2. Head-to-head record against tied opponents
 *   3. Total wins
 *   4. Participant display name (stable, deterministic)
 */

type StandingsRow = {
  name: string;
  played: number;
  wins: number;
  draws: number;
  losses: number;
  points: number;
};

function buildStandings(fixtures: readonly PublicFixture[]): StandingsRow[] {
  const completedWithTwoParticipants = fixtures.filter(
    (f) => f.status === "completed" && f.participantDisplayNames && f.participantDisplayNames.length === 2,
  );
  if (completedWithTwoParticipants.length === 0) return [];

  const rows = new Map<string, StandingsRow>();

  function ensureRow(name: string): StandingsRow {
    if (!rows.has(name)) rows.set(name, { name, played: 0, wins: 0, draws: 0, losses: 0, points: 0 });
    return rows.get(name)!;
  }

  for (const fixture of completedWithTwoParticipants) {
    const [a, b] = fixture.participantDisplayNames!;
    const rowA = ensureRow(a!);
    const rowB = ensureRow(b!);
    rowA.played++;
    rowB.played++;
    if (fixture.winnerDisplayName === a) {
      rowA.wins++; rowA.points += 3;
      rowB.losses++;
    } else if (fixture.winnerDisplayName === b) {
      rowB.wins++; rowB.points += 3;
      rowA.losses++;
    } else {
      // draw
      rowA.draws++; rowA.points++;
      rowB.draws++; rowB.points++;
    }
  }

  // Head-to-head lookup for tie-breaking.
  const h2hPoints = new Map<string, Map<string, number>>();
  for (const fixture of completedWithTwoParticipants) {
    const [a, b] = fixture.participantDisplayNames!;
    if (!h2hPoints.has(a!)) h2hPoints.set(a!, new Map());
    if (!h2hPoints.has(b!)) h2hPoints.set(b!, new Map());
    const mapA = h2hPoints.get(a!)!;
    const mapB = h2hPoints.get(b!)!;
    if (fixture.winnerDisplayName === a) {
      mapA.set(b!, (mapA.get(b!) ?? 0) + 3);
      mapB.set(a!, mapB.get(a!) ?? 0);
    } else if (fixture.winnerDisplayName === b) {
      mapB.set(a!, (mapB.get(a!) ?? 0) + 3);
      mapA.set(b!, mapA.get(b!) ?? 0);
    } else {
      mapA.set(b!, (mapA.get(b!) ?? 0) + 1);
      mapB.set(a!, (mapB.get(a!) ?? 0) + 1);
    }
  }

  const sorted = [...rows.values()].sort((a, b) => {
    if (b.points !== a.points) return b.points - a.points;
    // Head-to-head tie-break between equal-points opponents only.
    const h2hA = h2hPoints.get(a.name)?.get(b.name) ?? 0;
    const h2hB = h2hPoints.get(b.name)?.get(a.name) ?? 0;
    if (h2hA !== h2hB) return h2hB - h2hA;
    // Wins tie-break.
    if (b.wins !== a.wins) return b.wins - a.wins;
    // Name for deterministic ordering.
    return a.name.localeCompare(b.name);
  });

  return sorted;
}

export function competitionStandingsMarkup(
  fixtures: readonly PublicFixture[] | undefined,
  escapeHtml: (v: string) => string,
): string {
  if (!fixtures || fixtures.length === 0) return "";

  const rows = buildStandings(fixtures);
  if (rows.length === 0) return "";

  const tableRows = rows
    .map(
      (row, i) =>
        `<tr><td>${i + 1}</td><td>${escapeHtml(row.name)}</td><td>${row.played}</td><td>${row.wins}</td><td>${row.draws}</td><td>${row.losses}</td><td><strong>${row.points}</strong></td></tr>`,
    )
    .join("");

  return `<div class="standings-table" role="region" aria-label="Standings">
  <table>
    <caption>Points table · Tie-break: head-to-head → wins → name</caption>
    <thead><tr><th scope="col">#</th><th scope="col">Participant</th><th scope="col">P</th><th scope="col">W</th><th scope="col">D</th><th scope="col">L</th><th scope="col">Pts</th></tr></thead>
    <tbody>${tableRows}</tbody>
  </table>
</div>`;
}
