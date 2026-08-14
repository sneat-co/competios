import type { PublicFixture, PublicStandingRow } from "../contracts";

/**
 * Renders a standings table for a round-robin competition.
 *
 * When the server provides authoritative `standings` (and `format === "round-robin"`),
 * those rows are rendered directly — rank and tie-break order come from the backend.
 *
 * When server standings are absent (e.g. format not set, or format is knockout),
 * standings are derived from completed fixtures as a fallback. This fallback path
 * is kept for backward compatibility and for competitions that do not yet expose
 * the server projection. If there are no completed fixtures the section is omitted.
 *
 * Derived tie-break order (mirrors backend ComputeRoundRobinStandings):
 *   1. Points (win=3, draw=1, loss=0)
 *   2. Head-to-head record against tied opponents
 *   3. Total wins
 *   4. Participant display name (stable, deterministic)
 */

type DerivedRow = {
  name: string;
  played: number;
  wins: number;
  draws: number;
  losses: number;
  points: number;
};

function buildDerivedStandings(fixtures: readonly PublicFixture[]): DerivedRow[] {
  const completedWithTwoParticipants = fixtures.filter(
    (f) => f.status === "completed" && f.participantDisplayNames && f.participantDisplayNames.length === 2,
  );
  if (completedWithTwoParticipants.length === 0) return [];

  const rows = new Map<string, DerivedRow>();

  function ensureRow(name: string): DerivedRow {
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

function tableFromRows(
  rows: ReadonlyArray<{ rank: number; name: string; played: number; wins: number; draws: number; losses: number; points: number }>,
  caption: string,
  escapeHtml: (v: string) => string,
): string {
  const tableRows = rows
    .map(
      (row) =>
        `<tr><td>${row.rank}</td><td>${escapeHtml(row.name)}</td><td>${row.played}</td><td>${row.wins}</td><td>${row.draws}</td><td>${row.losses}</td><td><strong>${row.points}</strong></td></tr>`,
    )
    .join("");
  return `<div class="standings-table" role="region" aria-label="Standings">
  <table>
    <caption>${escapeHtml(caption)}</caption>
    <thead><tr><th scope="col">#</th><th scope="col">Participant</th><th scope="col">P</th><th scope="col">W</th><th scope="col">D</th><th scope="col">L</th><th scope="col">Pts</th></tr></thead>
    <tbody>${tableRows}</tbody>
  </table>
</div>`;
}

export function competitionStandingsMarkup(
  fixtures: readonly PublicFixture[] | undefined,
  escapeHtml: (v: string) => string,
  format?: string,
  standings?: readonly PublicStandingRow[],
): string {
  // Server-authoritative path: use projection standings when format is round-robin and standings present.
  if (format === "round-robin" && standings && standings.length > 0) {
    const rows = [...standings]
      .sort((a, b) => a.rank - b.rank)
      .map((s) => ({ rank: s.rank, name: s.displayName ?? s.entryID, played: s.played, wins: s.wins, draws: s.draws, losses: s.losses, points: s.points }));
    return tableFromRows(rows, "Points table · Server-authoritative standings", escapeHtml);
  }

  // Derived fallback: derive standings from completed fixtures.
  if (!fixtures || fixtures.length === 0) return "";
  const derived = buildDerivedStandings(fixtures);
  if (derived.length === 0) return "";
  const rows = derived.map((row, i) => ({ rank: i + 1, name: row.name, played: row.played, wins: row.wins, draws: row.draws, losses: row.losses, points: row.points }));
  return tableFromRows(rows, "Points table · Tie-break: head-to-head → wins → name", escapeHtml);
}
