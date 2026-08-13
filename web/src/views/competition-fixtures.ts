import type { PublicFixture, PublicNavigationTarget } from "../contracts";

/**
 * Renders the fixtures / match list for a competition, grouped by round.
 *
 * Offline competitions are participant-scheduled: the organiser sets a
 * scheduled time before the contest launches. The backend currently does NOT
 * expose `scheduledAt` on PublicFixtureDTO / PublicFixture — that is a backend
 * follow-up item. When it lands, add `scheduledAt?: string` to PublicFixture
 * in contracts.ts and display it here.
 *
 * Backend follow-up: add `scheduledAt?: string` (ISO-8601) to PublicFixture
 * and PublicFixtureDTO so the worker can show organiser-set contest times.
 */

function navigationHref(target: PublicNavigationTarget): string | undefined {
  if (target.kind === "battle") {
    return `/competitions/${encodeURIComponent(target.competitionSlug)}?action=battle&ref=${encodeURIComponent(target.battleReference)}`;
  }
  return undefined;
}

function fixtureItemMarkup(fixture: PublicFixture, escapeHtml: (v: string) => string): string {
  const participants = fixture.participantDisplayNames?.join(" vs ") ??
    (fixture.status === "bye" ? "Explicit bye" : "Awaiting participants");
  const battle = fixture.battleTarget ? navigationHref(fixture.battleTarget) : undefined;
  const winnerMarkup = fixture.winnerDisplayName
    ? `<span class="winner">Winner: ${escapeHtml(fixture.winnerDisplayName)}</span>`
    : "";
  const battleMarkup = battle
    ? `<a href="${escapeHtml(battle)}">Open battle</a>`
    : "";
  // scheduledAt would go here once the backend exposes it (backend follow-up)
  return `<li class="fixture">
  <span class="status">${escapeHtml(fixture.status)}</span>
  <strong>${escapeHtml(fixture.label)}</strong>
  <span>${escapeHtml(participants)}</span>
  ${winnerMarkup}${battleMarkup}
</li>`;
}

export function competitionFixturesMarkup(fixtures: readonly PublicFixture[] | undefined, escapeHtml: (v: string) => string): string {
  if (!fixtures || fixtures.length === 0) {
    return '<p class="empty">Fixtures appear once entries lock and the bracket is set.</p>';
  }

  // Group by round for clear visual organisation.
  const byRound = new Map<number, PublicFixture[]>();
  for (const fixture of fixtures) {
    const group = byRound.get(fixture.round) ?? [];
    group.push(fixture);
    byRound.set(fixture.round, group);
  }

  const rounds = [...byRound.keys()].sort((a, b) => a - b);
  const sections = rounds.map((round) => {
    const items = (byRound.get(round) ?? [])
      .sort((a, b) => a.position - b.position)
      .map((f) => fixtureItemMarkup(f, escapeHtml))
      .join("");
    return `<section class="round" aria-label="Round ${round}">
  <h3>Round ${round}</h3>
  <ol class="fixture-list">${items}</ol>
</section>`;
  });

  return sections.join("");
}
