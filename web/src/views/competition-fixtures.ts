import type { PublicFixture, PublicNavigationTarget } from "../contracts";

function navigationHref(target: PublicNavigationTarget): string | undefined {
  if (target.kind === "battle") {
    return `/competitions/${encodeURIComponent(target.competitionSlug)}?action=battle&ref=${encodeURIComponent(target.battleReference)}`;
  }
  return undefined;
}

function scheduledAtMarkup(scheduledAt: string | undefined, escapeHtml: (v: string) => string): string {
  if (!scheduledAt) return "";
  // Render as a human-friendly local date/time. Intl.DateTimeFormat is available
  // in the Worker runtime (V8). Fall back to the raw ISO string if parsing fails.
  try {
    const date = new Date(scheduledAt);
    if (!Number.isFinite(date.getTime())) return "";
    const formatted = new Intl.DateTimeFormat("en", {
      dateStyle: "medium",
      timeStyle: "short",
    }).format(date);
    return `<time class="scheduled-at" datetime="${escapeHtml(scheduledAt)}">${escapeHtml(formatted)}</time>`;
  } catch {
    return `<time class="scheduled-at" datetime="${escapeHtml(scheduledAt)}">${escapeHtml(scheduledAt)}</time>`;
  }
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
  const timeMarkup = scheduledAtMarkup(fixture.scheduledAt, escapeHtml);
  return `<li class="fixture">
  <span class="status">${escapeHtml(fixture.status)}</span>
  <strong>${escapeHtml(fixture.label)}</strong>
  <span>${escapeHtml(participants)}</span>
  ${timeMarkup}${winnerMarkup}${battleMarkup}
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
